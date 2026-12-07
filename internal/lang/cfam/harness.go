package cfam

import (
	"embed"
	"fmt"
	"sort"
	"strings"
)

//go:embed csrc/ga_json.h csrc/ga_json.c csrc/harness_main.inc
var csrc embed.FS

// limit gives the C expressions for the range of an integer type.
type limit struct {
	min, max string
	unsigned bool
}

var limits = map[string]limit{
	"char": {"CHAR_MIN", "CHAR_MAX", false}, "signed char": {"SCHAR_MIN", "SCHAR_MAX", false}, "unsigned char": {"0", "UCHAR_MAX", true},
	"short": {"SHRT_MIN", "SHRT_MAX", false}, "short int": {"SHRT_MIN", "SHRT_MAX", false}, "unsigned short": {"0", "USHRT_MAX", true},
	"int": {"INT_MIN", "INT_MAX", false}, "unsigned": {"0", "UINT_MAX", true}, "unsigned int": {"0", "UINT_MAX", true},
	"long": {"LONG_MIN", "LONG_MAX", false}, "long int": {"LONG_MIN", "LONG_MAX", false}, "unsigned long": {"0", "ULONG_MAX", true},
	"long long": {"LLONG_MIN", "LLONG_MAX", false}, "unsigned long long": {"0", "ULLONG_MAX", true},
	"int8_t": {"INT8_MIN", "INT8_MAX", false}, "uint8_t": {"0", "UINT8_MAX", true}, "int16_t": {"INT16_MIN", "INT16_MAX", false},
	"uint16_t": {"0", "UINT16_MAX", true}, "int32_t": {"INT32_MIN", "INT32_MAX", false}, "uint32_t": {"0", "UINT32_MAX", true},
	"int64_t": {"INT64_MIN", "INT64_MAX", false}, "uint64_t": {"0", "UINT64_MAX", true}, "size_t": {"0", "SIZE_MAX", true},
	"ssize_t": {"(-SSIZE_MAX - 1)", "SSIZE_MAX", false}, "ptrdiff_t": {"PTRDIFF_MIN", "PTRDIFF_MAX", false},
	"intptr_t": {"INTPTR_MIN", "INTPTR_MAX", false}, "uintptr_t": {"0", "UINTPTR_MAX", true},
}

type gen struct {
	b   strings.Builder
	cpp bool
}

func (g *gen) p(format string, args ...any) { fmt.Fprintf(&g.b, format, args...) }

// scalarDecode writes code that reads args[idx-expression] into the variable
// target (already declared) of the scalar type t.
func (g *gen) scalarDecode(indent, target, from string, kind kind, base string) {
	switch kind { //nolint:exhaustive // the other kinds do not apply here
	case kInt:
		lim := limits[base]
		if lim.unsigned {
			g.p("%s{ unsigned long long v; if (ga_arg_uint(%s, (unsigned long long)%s, &v, err)) return 1; %s = (%s)v; }\n", indent, from, lim.max, target, base)
		} else {
			g.p("%s{ long long v; if (ga_arg_int(%s, (long long)%s, (long long)%s, &v, err)) return 1; %s = (%s)v; }\n", indent, from, lim.min, lim.max, target, base)
		}
	case kFloat:
		g.p("%s{ double v; if (ga_arg_double(%s, &v, err)) return 1; %s = (%s)v; }\n", indent, from, target, base)
	case kBool:
		g.p("%s{ int v; if (ga_arg_bool(%s, &v, err)) return 1; %s = v != 0; }\n", indent, from, target)
	}
}

func (g *gen) scalarEncode(buf, expr string, kind kind, base string) {
	switch kind { //nolint:exhaustive // the other kinds do not apply here
	case kInt:
		if limits[base].unsigned {
			g.p("ga_enc_uint(%s, (unsigned long long)(%s));", buf, expr)
		} else {
			g.p("ga_enc_int(%s, (long long)(%s));", buf, expr)
		}
	case kFloat:
		g.p("ga_enc_double(%s, (double)(%s));", buf, expr)
	case kBool:
		g.p("ga_enc_bool(%s, (%s) ? 1 : 0);", buf, expr)
	}
}

func cBase(base string) string {
	if base == "bool" {
		return "bool"
	}
	return base
}

// arm writes the C or C++ function that calls f for the harness.
func (g *gen) arm(f cfunc, idx int) {
	g.p("static int ga_arm_%d(const GaVal *args, size_t nargs, GaBuf *res, GaBuf *after, char *err) {\n", idx)
	g.p("    if (nargs != %d) { snprintf(err, 200, \"expected %d arguments, got %%zu\", nargs); return 1; }\n", len(f.params), len(f.params))
	var callArgs []string
	for i, p := range f.params {
		v := fmt.Sprintf("a%d", i)
		from := fmt.Sprintf("&args[%d]", i)
		t := p.t
		switch t.kind { //nolint:exhaustive // the other kinds do not apply here
		case kInt, kFloat, kBool:
			g.p("    %s %s = 0;\n", cBase(t.base), v)
			g.scalarDecode("    ", v, from, t.kind, t.base)
			callArgs = append(callArgs, v)
		case kString:
			g.p("    const char *%s = NULL;\n    if (ga_arg_str(%s, &%s, err)) return 1;\n", v, from, v)
			callArgs = append(callArgs, v)
		case kStdStr:
			g.p("    std::string %s;\n    { const char *sp; size_t sn; if (ga_arg_strn(%s, &sp, &sn, err)) return 1; %s.assign(sp, sn); }\n", v, from, v)
			callArgs = append(callArgs, v)
		case kOut:
			g.p("    %s %s = 0;\n", cBase(t.base), v)
			g.p("    if (args[%d].kind != GA_NULL) {\n", i)
			g.scalarDecode("        ", v, from, t.elem, t.base)
			g.p("    }\n")
			callArgs = append(callArgs, "&"+v)
		case kArray:
			g.p("    size_t %s_n = 0;\n    %s *%s = NULL;\n", v, cBase(t.base), v)
			g.p("    if (args[%d].kind != GA_LIST) { snprintf(err, 200, \"expected a list\"); return 1; }\n", i)
			g.p("    %s_n = args[%d].n;\n    %s = (%s *)calloc(%s_n + 1, sizeof(%s));\n", v, i, v, cBase(t.base), v, cBase(t.base))
			g.p("    for (size_t k = 0; k < %s_n; k++) {\n", v)
			g.scalarDecode("        ", v+"[k]", fmt.Sprintf("&args[%d].items[k]", i), t.elem, t.base)
			g.p("    }\n")
			callArgs = append(callArgs, v, fmt.Sprintf("(%s)%s_n", p.lenT, v))
		case kVector:
			g.p("    std::vector<%s> %s;\n", vecElem(t), v)
			g.p("    if (args[%d].kind != GA_LIST) { snprintf(err, 200, \"expected a list\"); return 1; }\n", i)
			g.p("    for (size_t k = 0; k < args[%d].n; k++) {\n", i)
			if t.elem == kString {
				g.p("        const char *sp; size_t sn; if (ga_arg_strn(&args[%d].items[k], &sp, &sn, err)) return 1;\n        %s.push_back(std::string(sp, sn));\n", i, v)
			} else {
				g.p("        %s x = 0;\n", cBase(t.base))
				g.scalarDecode("        ", "x", fmt.Sprintf("&args[%d].items[k]", i), t.elem, t.base)
				g.p("        %s.push_back(x);\n", v)
			}
			g.p("    }\n")
			callArgs = append(callArgs, v)
		}
	}
	call := f.name + "(" + strings.Join(callArgs, ", ") + ")"
	if f.cpp {
		g.p("    std::string ga_exc_type, ga_exc_msg;\n    int ga_threw = 0;\n")
	}
	g.p("    errno = 0;\n")
	retDecl := ""
	switch f.ret.kind {
	case kVoid:
	case kString:
		retDecl = "const char *r = "
	case kStdStr:
		retDecl = "std::string r = "
	case kVector:
		retDecl = "std::vector<" + vecElem(f.ret) + "> r = "
	default:
		retDecl = cBase(f.ret.base) + " r = "
	}
	if f.ret.kind != kVoid {
		zero := "{}"
		if !f.cpp {
			zero = "= 0"
			if f.ret.kind == kString {
				zero = "= NULL"
			}
		}
		g.p("    %s ga_r %s;\n", retType(f.ret), zero)
	}
	if f.cpp {
		g.p("    try { %s; } catch (const std::exception &e) { ga_threw = 1; ga_exc_type = ga_demangle(typeid(e).name()); ga_exc_msg = e.what(); } catch (...) { ga_threw = 1; ga_exc_type = \"unknown exception\"; }\n", callStmt(f, call))
	} else {
		g.p("    %s;\n", callStmt(f, call))
	}
	_ = retDecl
	g.p("    int ga_errno = errno;\n")
	// result
	if f.cpp {
		g.p("    if (ga_threw) {\n        ga_buf_puts(res, \"{\\\"err\\\":{\\\"type\\\":\"); if (ga_enc_str(res, ga_exc_type.c_str(), ga_exc_type.size())) { snprintf(err, 200, \"exception type is not text\"); return 1; }\n")
		g.p("        ga_buf_puts(res, \",\\\"message\\\":\"); if (ga_enc_str(res, ga_exc_msg.c_str(), ga_exc_msg.size())) ga_buf_puts(res, \"\\\"\\\"\"); ga_buf_puts(res, \"}}\");\n    } else ")
	}
	if f.hasErrn {
		g.p("    if (ga_errno != 0) {\n        char em[32]; snprintf(em, sizeof em, \"%%d\", ga_errno);\n        ga_buf_puts(res, \"{\\\"err\\\":{\\\"type\\\":\\\"errno\\\",\\\"message\\\":\\\"\"); ga_buf_puts(res, em); ga_buf_puts(res, \"\\\"}}\");\n    } else ")
	}
	g.p("{\n        ga_buf_puts(res, \"{\\\"ok\\\":\");\n")
	g.p("        %s\n", g.retEncode(f.ret))
	g.p("        ga_buf_putc(res, '}');\n    }\n")
	// args after
	for i, p := range f.params {
		v := fmt.Sprintf("a%d", i)
		if i > 0 {
			g.p("    ga_buf_putc(after, ',');\n")
		}
		switch p.t.kind { //nolint:exhaustive // the other kinds do not apply here
		case kInt, kFloat, kBool:
			g.p("    ")
			g.scalarEncode("after", v, p.t.kind, p.t.base)
			g.p("\n")
		case kOut:
			g.p("    ")
			g.scalarEncode("after", v, p.t.elem, p.t.base)
			g.p("\n")
		case kString:
			g.p("    if (ga_enc_str(after, %s, strlen(%s))) { snprintf(err, 200, \"argument is not valid UTF-8\"); return 1; }\n", v, v)
		case kStdStr:
			g.p("    if (ga_enc_str(after, %s.c_str(), %s.size())) { snprintf(err, 200, \"argument is not valid UTF-8\"); return 1; }\n", v, v)
		case kArray:
			g.p("    ga_buf_putc(after, '[');\n    for (size_t k = 0; k < %s_n; k++) { if (k) ga_buf_putc(after, ','); ", v)
			g.scalarEncode("after", v+"[k]", p.t.elem, p.t.base)
			g.p(" }\n    ga_buf_putc(after, ']');\n    free(%s);\n", v)
		case kVector:
			g.p("    ga_buf_putc(after, '[');\n    for (size_t k = 0; k < %s.size(); k++) { if (k) ga_buf_putc(after, ','); ", v)
			if p.t.elem == kString {
				g.p("if (ga_enc_str(after, %s[k].c_str(), %s[k].size())) { snprintf(err, 200, \"argument is not valid UTF-8\"); return 1; }", v, v)
			} else {
				g.scalarEncode("after", v+"[k]", p.t.elem, p.t.base)
			}
			g.p(" }\n    ga_buf_putc(after, ']');\n")
		}
	}
	g.p("    return 0;\n}\n\n")
}

func vecElem(t ctype) string {
	if t.elem == kString {
		return "std::string"
	}
	return cBase(t.base)
}

func retType(t ctype) string {
	switch t.kind { //nolint:exhaustive // the other kinds do not apply here
	case kString:
		return "const char *"
	case kStdStr:
		return "std::string"
	case kVector:
		return "std::vector<" + vecElem(t) + ">"
	}
	return cBase(t.base)
}

func callStmt(f cfunc, call string) string {
	if f.ret.kind == kVoid {
		return call
	}
	return "ga_r = " + call
}

func (g *gen) retEncode(t ctype) string {
	var b strings.Builder
	sub := &gen{}
	switch t.kind { //nolint:exhaustive // the other kinds do not apply here
	case kVoid:
		return `ga_buf_puts(res, "null");`
	case kInt, kFloat, kBool:
		sub.scalarEncode("res", "ga_r", t.kind, t.base)
		return sub.b.String()
	case kString:
		return `if (ga_r == NULL) ga_buf_puts(res, "null"); else if (ga_enc_str(res, ga_r, strlen(ga_r))) { snprintf(err, 200, "the returned string is not valid UTF-8"); return 1; }`
	case kStdStr:
		return `if (ga_enc_str(res, ga_r.c_str(), ga_r.size())) { snprintf(err, 200, "the returned string is not valid UTF-8"); return 1; }`
	case kVector:
		b.WriteString("ga_buf_putc(res, '['); for (size_t k = 0; k < ga_r.size(); k++) { if (k) ga_buf_putc(res, ','); ")
		if t.elem == kString {
			b.WriteString(`if (ga_enc_str(res, ga_r[k].c_str(), ga_r[k].size())) { snprintf(err, 200, "a returned string is not valid UTF-8"); return 1; }`)
		} else {
			sub.scalarEncode("res", "ga_r[k]", t.elem, t.base)
			b.WriteString(sub.b.String())
		}
		b.WriteString(" } ga_buf_putc(res, ']');")
	}
	return b.String()
}

// harnessSource writes harness.c or harness.cpp for the exports of a unit.
func harnessSource(unitPath string, funcs []cfunc, cpp bool) string {
	g := &gen{cpp: cpp}
	g.p("/* generated by go-anything: do not edit */\n")
	g.p("#include <errno.h>\n#include <limits.h>\n#include <stdint.h>\n#include <stdio.h>\n#include <stdlib.h>\n#include <string.h>\n")
	if cpp {
		g.p("#include <cstdint>\n#include <cxxabi.h>\n#include <exception>\n#include <string>\n#include <typeinfo>\n#include <vector>\n")
	} else {
		g.p("#include <stdbool.h>\n")
	}
	g.p("#include \"ga_json.h\"\n\n")
	if cpp {
		g.p("static std::string ga_demangle(const char *name) {\n    int status = 0;\n    char *d = abi::__cxa_demangle(name, nullptr, nullptr, &status);\n    std::string out = status == 0 && d ? d : name;\n    free(d);\n    return out;\n}\n\n")
	}
	names := make([]string, 0, len(funcs))
	for _, f := range funcs {
		names = append(names, f.name)
	}
	g.p("/* The unit's own macros: with GO_ANYTHING_ON the originals are renamed and the Go exports take their names. */\n")
	g.p("#ifdef GO_ANYTHING_ON\n")
	for _, n := range names {
		g.p("#define %s __ga_orig_%s\n", n, n)
	}
	g.p("#endif\n")
	g.p("#define main ga_unit_main\n#include %q\n#undef main\n", unitPath)
	g.p("#ifdef GO_ANYTHING_ON\n")
	for _, n := range names {
		g.p("#undef %s\n", n)
	}
	g.p("#endif\n\n")
	g.p("#ifdef GO_ANYTHING_ON\n")
	for _, f := range funcs {
		g.p("extern %s;\n", prototype(f, cpp))
	}
	g.p("#endif\n\n")
	for i, f := range funcs {
		g.arm(f, i)
	}
	g.p("typedef int (*ga_fn)(const GaVal *args, size_t nargs, GaBuf *res, GaBuf *after, char *err);\ntypedef struct { const char *name; ga_fn fn; } GaEntry;\n")
	g.p("static const GaEntry ga_table[] = {\n")
	order := make([]int, len(funcs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return funcs[order[a]].name < funcs[order[b]].name })
	for _, i := range order {
		g.p("    {%q, ga_arm_%d},\n", funcs[i].name, i)
	}
	g.p("};\nstatic const size_t ga_table_n = sizeof ga_table / sizeof ga_table[0];\n\n")
	g.p("#include \"harness_main.inc\"\n")
	return g.b.String()
}

// prototype renders a prototype of f, for the extern declaration the harness
// needs when the Go export (or the C++ wrapper) replaces the original.
func prototype(f cfunc, cpp bool) string {
	var ps []string
	for _, p := range f.params {
		switch p.t.kind { //nolint:exhaustive // the other kinds do not apply here
		case kInt, kFloat, kBool:
			ps = append(ps, cBase(p.t.base)+" "+p.name)
		case kString:
			ps = append(ps, "const char *"+p.name)
		case kOut:
			ps = append(ps, cBase(p.t.base)+" *"+p.name)
		case kArray:
			ps = append(ps, cBase(p.t.base)+" *"+p.name, p.lenT+" "+p.name+"_len")
		case kStdStr:
			ps = append(ps, "const std::string &"+p.name)
		case kVector:
			ps = append(ps, "const std::vector<"+vecElem(p.t)+"> &"+p.name)
		}
	}
	if len(ps) == 0 && !cpp {
		ps = []string{"void"}
	}
	ret := "void"
	switch f.ret.kind { //nolint:exhaustive // the other kinds do not apply here
	case kString:
		ret = "const char *"
	case kInt, kFloat, kBool, kStdStr, kVector:
		ret = retType(f.ret)
	}
	return ret + " " + f.name + "(" + strings.Join(ps, ", ") + ")"
}
