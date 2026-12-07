package obligations

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The families of obligation.
const (
	FamilyFlag    = "flag"
	FamilyCommand = "command"
	FamilyRoute   = "route"
	FamilyEnv     = "env"
	FamilyFail    = "fail"
)

// maxSource is the largest source file the scan reads.
const maxSource = 1 << 20

var sourceExts = map[string]bool{
	".py": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".rb": true, ".php": true, ".java": true,
	".kt": true, ".cs": true, ".rs": true, ".go": true, ".c": true, ".cc": true, ".cpp": true, ".sh": true,
}

var skipDirs = map[string]bool{"go": true, "node_modules": true, "vendor": true, "target": true, "__pycache__": true, "dist": true, "build": true, "bin": true, "obj": true}

// Found is one detected obligation before it is merged into the registry.
type Found struct {
	ID     string
	Family string
	File   string
	Line   int
}

var (
	optionCallRE = regexp.MustCompile(`(?:add_argument|\.option|\.requiredOption|@click\.option|@Option|new Option<[^>]*>|\.flag|\.alias|\.positional)\(\s*(?:names\s*=\s*\{?)?\s*['"]([^'"]+)['"]`)
	flagTokenRE  = regexp.MustCompile(`--?[A-Za-z][\w-]*`)
	commandRE    = regexp.MustCompile(`(?:add_parser|\.command)\(\s*['"]([\w-]+)['"]`)
	clapLongRE   = regexp.MustCompile(`\.long\(\s*"([\w-]+)"`)
	getoptRE     = regexp.MustCompile(`getopt(?:_long)?(?:\.getopt)?\([^;]*?['"]([A-Za-z:]+)['"]`)
	decoratorRE  = regexp.MustCompile(`^\s*@\w+(?:\.\w+)*\.(get|post|put|delete|patch|route)\(\s*['"]([^'"]+)['"](?:[^)]*methods\s*=\s*\[([^\]]*)\])?`)
	callRouteRE  = regexp.MustCompile("\\b(?:app|router|server|api)\\.(get|post|put|delete|patch|head|options|all)\\(\\s*['\"`]([^'\"`]+)['\"`]")
	laravelRE    = regexp.MustCompile(`Route::(get|post|put|delete|patch)\(\s*['"]([^'"]+)['"]`)
	sinatraRE    = regexp.MustCompile(`^\s*(get|post|put|delete|patch)\s+['"]([^'"]+)['"]\s*(?:do\b|,|=>)`)
	springRE     = regexp.MustCompile(`@(Get|Post|Put|Delete|Patch|Request)Mapping\(\s*(?:value\s*=\s*)?\{?\s*["']([^"']*)["']`)
	aspRE        = regexp.MustCompile(`\.Map(Get|Post|Put|Delete|Patch)\(\s*"([^"]+)"|\[Http(Get|Post|Put|Delete|Patch)\("([^"]*)"`)
	ktorRE       = regexp.MustCompile(`^\s*(get|post|put|delete|patch)\(\s*"([^"]*)"\s*\)\s*\{`)
	axumRE       = regexp.MustCompile(`\.route\(\s*"([^"]+)"\s*,\s*(get|post|put|delete|patch)\(`)
	envREs       = []*regexp.Regexp{
		regexp.MustCompile(`process\.env\.([A-Za-z_][A-Za-z0-9_]*)`),
		regexp.MustCompile(`process\.env\[\s*['"]([A-Za-z_]\w*)['"]`),
		regexp.MustCompile(`os\.environ(?:\.get)?\s*[(\[]\s*['"]([A-Za-z_]\w*)['"]`),
		regexp.MustCompile(`os\.getenv\(\s*['"](\w+)['"]`),
		regexp.MustCompile(`ENV(?:\.fetch)?\s*[(\[]\s*['"](\w+)['"]`),
		regexp.MustCompile(`\bgetenv\(\s*['"](\w+)['"]`),
		regexp.MustCompile(`System\.getenv\(\s*"(\w+)"`),
		regexp.MustCompile(`GetEnvironmentVariable\(\s*"(\w+)"`),
		regexp.MustCompile(`env::var(?:_os)?\(\s*"(\w+)"`),
		regexp.MustCompile(`\$_(?:ENV|SERVER)\[\s*['"](\w+)['"]`),
		regexp.MustCompile(`os\.Getenv\(\s*"(\w+)"`),
	}
	failREs = []*regexp.Regexp{
		regexp.MustCompile(`sys\.exit\(\s*([^)\s]+)\s*\)`),
		regexp.MustCompile(`process\.exit\(\s*([^)\s]+)\s*\)`),
		regexp.MustCompile(`os\.Exit\(\s*(\w+)\s*\)`),
		regexp.MustCompile(`System\.exit\(\s*(\w+)\s*\)`),
		regexp.MustCompile(`Environment\.Exit\(\s*(\w+)\s*\)`),
		regexp.MustCompile(`process::exit\(\s*(\w+)\s*\)`),
		regexp.MustCompile(`(?:^|[^.\w])exit\(\s*(\w+)\s*\)`),
		regexp.MustCompile(`^\s*exit\s+(\d+)\s*$`),
	}
)

// Scan walks the repo's source files and returns every obligation found, with
// duplicates (same id) merged to the first sighting. The result is sorted.
func Scan(repo string) ([]Found, error) {
	seen := map[string]Found{}
	err := filepath.WalkDir(repo, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != repo && (skipDirs[name] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !sourceExts[strings.ToLower(filepath.Ext(path))] || isTestFile(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxSource {
			return nil //nolint:nilerr // an unreadable or huge file is skipped
		}
		rel, _ := filepath.Rel(repo, path)
		return scanFile(path, filepath.ToSlash(rel), seen)
	})
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", repo, err)
	}
	out := make([]Found, 0, len(seen))
	for _, f := range seen {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func isTestFile(name string) bool {
	l := strings.ToLower(name)
	return strings.HasPrefix(l, "test_") || strings.Contains(l, "_test.") || strings.Contains(l, ".test.") || strings.Contains(l, ".spec.")
}

func scanFile(path, rel string, seen map[string]Found) error {
	f, err := os.Open(path) //nolint:gosec // the repo's own source
	if err != nil {
		return fmt.Errorf("open %s: %w", rel, err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), maxSource)
	line := 0
	add := func(family, id string) {
		if _, ok := seen[id]; !ok {
			seen[id] = Found{ID: id, Family: family, File: rel, Line: line}
		}
	}
	for sc.Scan() {
		line++
		text := sc.Text()
		if t := strings.TrimSpace(text); strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#[") || strings.HasPrefix(t, "//") {
			continue
		}
		scanLine(text, rel, add)
	}
	return sc.Err()
}

func scanLine(text, rel string, add func(family, id string)) {
	for _, m := range optionCallRE.FindAllStringSubmatch(text, -1) {
		toks := flagTokenRE.FindAllString(m[1], -1)
		if len(toks) == 0 && !strings.ContainsAny(m[1], " ") && strings.Contains(m[0], ".option") {
			toks = []string{"--" + m[1]} // yargs and commander accept a bare name
		}
		for _, t := range toks {
			add(FamilyFlag, "flag:"+t)
		}
	}
	for _, m := range commandRE.FindAllStringSubmatch(text, -1) {
		add(FamilyCommand, "command:"+m[1])
	}
	for _, m := range clapLongRE.FindAllStringSubmatch(text, -1) {
		add(FamilyFlag, "flag:--"+m[1])
	}
	for _, m := range getoptRE.FindAllStringSubmatch(text, -1) {
		for _, c := range strings.ReplaceAll(m[1], ":", "") {
			add(FamilyFlag, "flag:-"+string(c))
		}
	}
	scanRoutes(text, add)
	for _, re := range envREs {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			add(FamilyEnv, "env:"+m[1])
		}
	}
	for _, re := range failREs {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if m[1] == "0" || m[1] == "" {
				continue
			}
			add(FamilyFail, "fail:"+rel+":exit "+m[1])
		}
	}
	if strings.Contains(text, "raise SystemExit") {
		add(FamilyFail, "fail:"+rel+":SystemExit")
	}
}

func route(add func(family, id string), method, path string) {
	add(FamilyRoute, "route:"+strings.ToUpper(method)+" "+path)
}

func scanRoutes(text string, add func(family, id string)) {
	if m := decoratorRE.FindStringSubmatch(text); m != nil {
		if m[1] != "route" {
			route(add, m[1], m[2])
		} else {
			methods := []string{"GET"}
			if m[3] != "" {
				methods = nil
				methods = append(methods, regexp.MustCompile(`[A-Za-z]+`).FindAllString(m[3], -1)...)
			}
			for _, mm := range methods {
				route(add, mm, m[2])
			}
		}
		return
	}
	for _, m := range callRouteRE.FindAllStringSubmatch(text, -1) {
		route(add, m[1], m[2])
	}
	for _, re := range []*regexp.Regexp{laravelRE, sinatraRE, ktorRE} {
		if m := re.FindStringSubmatch(text); m != nil {
			route(add, m[1], m[2])
		}
	}
	if m := springRE.FindStringSubmatch(text); m != nil {
		method := strings.ToUpper(m[1])
		if method == "REQUEST" {
			method = "ANY"
		}
		route(add, method, m[2])
	}
	if m := aspRE.FindStringSubmatch(text); m != nil {
		if m[1] != "" {
			route(add, m[1], m[2])
		} else {
			route(add, m[3], m[4])
		}
	}
	if m := axumRE.FindStringSubmatch(text); m != nil {
		route(add, m[2], m[1])
	}
}
