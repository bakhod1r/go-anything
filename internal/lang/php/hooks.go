package php

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/script"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

// capture runs cmd with an auto_prepend_file that rewrites the unit in memory
// when it is included and records the calls made to its exports. A test command
// that starts php itself (vendor/bin/phpunit is a PHP script with a shebang)
// inherits the setting through PHP_INI_SCAN_DIR.
func capture(ctx context.Context, x script.Exec, repo string, m *manifest.Manifest, cmd []string, out string) error {
	tmp, err := os.MkdirTemp("", "go-anything-capture-*")
	if err != nil {
		return fmt.Errorf("capture: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for name, data := range map[string][]byte{"driver.php": x.Driver, "capture.php": drivers.PHPCapture()} {
		if err := fsutil.WriteFileAtomic(filepath.Join(tmp, name), data, 0o644); err != nil {
			return err
		}
	}
	iniDir := filepath.Join(tmp, "ini")
	if err := os.MkdirAll(iniDir, 0o755); err != nil {
		return fmt.Errorf("capture: %w", err)
	}
	ini := "auto_prepend_file=" + filepath.Join(tmp, "capture.php") + "\n"
	if err := fsutil.WriteFileAtomic(filepath.Join(iniDir, "go-anything.ini"), []byte(ini), 0o644); err != nil {
		return err
	}
	scan := iniDir
	if cur := script.Getenv(x.Environ, "PHP_INI_SCAN_DIR"); cur != "" {
		scan = cur + string(os.PathListSeparator) + iniDir
	} else {
		scan = string(os.PathListSeparator) + iniDir // an empty first entry keeps the default directory
	}
	env := script.SetEnv(x.Environ,
		"PHP_INI_SCAN_DIR="+scan,
		"GO_ANYTHING_CAPTURE_CHILD=1",
		"GO_ANYTHING_CAPTURE_UNIT="+filepath.Join(repo, filepath.FromSlash(m.Unit)),
		"GO_ANYTHING_CAPTURE_EXPORTS="+strings.Join(script.ExportNames(m), ","),
		"GO_ANYTHING_CAPTURE_OUT="+out,
	)
	if err := fsutil.WriteFileAtomic(out, nil, 0o644); err != nil {
		return err
	}
	return script.RunHook(ctx, repo, env, cmd)
}
