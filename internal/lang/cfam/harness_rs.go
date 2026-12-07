package cfam

import (
	"fmt"
	"strings"
)

//nolint:gochecknoglobals // embedded text is read-only
var rustIntRange = map[string][2]string{
	"i8": {"i8::MIN", "i8::MAX"}, "i16": {"i16::MIN", "i16::MAX"}, "i32": {"i32::MIN", "i32::MAX"}, "i64": {"i64::MIN", "i64::MAX"},
	"isize": {"isize::MIN", "isize::MAX"}, "u8": {"0", "u8::MAX"}, "u16": {"0", "u16::MAX"}, "u32": {"0", "u32::MAX"},
	"u64": {"0", "u64::MAX"}, "usize": {"0", "usize::MAX"},
}

// rsDecode returns a Rust expression that reads args[i] as the scalar kind k of Rust type rname.
func rsDecode(k kind, rname, from string) string {
	switch k { //nolint:exhaustive // only scalars and strings are decoded here
	case kInt:
		r := rustIntRange[rname]
		return fmt.Sprintf("arg_int(%s, %s as i128, %s as i128)? as %s", from, r[0], r[1], rname)
	case kFloat:
		return fmt.Sprintf("arg_f64(%s)? as %s", from, rname)
	case kBool:
		return fmt.Sprintf("arg_bool(%s)?", from)
	default: // kString
		return fmt.Sprintf("arg_str(%s)?", from)
	}
}

// rsEncode returns Rust statements that append the value expr (of scalar kind k) to buf.
func rsEncode(k kind, expr, buf string) string {
	switch k { //nolint:exhaustive // only scalars and strings are encoded here
	case kInt:
		return fmt.Sprintf("enc_int(%s as i128, %s);", expr, buf)
	case kFloat:
		return fmt.Sprintf("enc_f64(%s as f64, %s);", expr, buf)
	case kBool:
		return fmt.Sprintf("%s.push_str(if %s { \"true\" } else { \"false\" });", buf, expr)
	default:
		return fmt.Sprintf("enc_str(&%s.to_string(), %s);", expr, buf)
	}
}

func rsEncodeValue(t ctype, expr, buf string) string {
	switch t.kind { //nolint:exhaustive // the other kinds are not Rust values
	case kVoid:
		return fmt.Sprintf("let _ = %s; %s.push_str(\"null\");", expr, buf)
	case kInt, kFloat, kBool:
		return rsEncode(t.kind, expr, buf)
	case kStdStr:
		return rsEncode(kString, expr, buf)
	case kOption:
		return fmt.Sprintf("match %s { None => %s.push_str(\"null\"), Some(x) => { %s } }", expr, buf, rsEncode(t.elem, "x", buf))
	case kVector:
		return fmt.Sprintf("%s.push('['); for (i, x) in %s.iter().enumerate() { if i > 0 { %s.push(','); } %s } %s.push(']');",
			buf, expr, buf, rsEncode(t.elem, "(*x)", buf), buf)
	}
	return ""
}

// rsArm writes the arm of one export.
func rsArm(b *strings.Builder, f cfunc, idx int) {
	fmt.Fprintf(b, "fn arm_%d(args: &[Val], res: &mut String, after: &mut String) -> Result<(), String> {\n", idx)
	fmt.Fprintf(b, "    if args.len() != %d { return Err(format!(\"expected %d arguments, got {}\", args.len())); }\n", len(f.params), len(f.params))
	var call []string
	for i, p := range f.params {
		v, from := fmt.Sprintf("a%d", i), fmt.Sprintf("&args[%d]", i)
		text := f.rs.paramTexts[i]
		switch p.t.kind { //nolint:exhaustive // the other kinds are not Rust parameters
		case kInt, kFloat, kBool:
			fmt.Fprintf(b, "    let %s: %s = %s;\n", v, map[kind]string{kBool: "bool"}[p.t.kind]+orName(p.t), rsDecode(p.t.kind, p.t.rname, from))
			call = append(call, v)
		case kStdStr:
			fmt.Fprintf(b, "    let %s: String = %s;\n", v, rsDecode(kString, "", from))
			if text == "String" {
				call = append(call, v+".clone()")
			} else {
				call = append(call, "&"+v)
			}
		case kVector:
			elemT := p.t.rname
			dec := rsDecode(p.t.elem, p.t.rname, "x")
			switch p.t.elem { //nolint:exhaustive // only strings and booleans change the element type
			case kString:
				elemT = "String"
			case kBool:
				elemT = "bool"
			}
			fmt.Fprintf(b, "    let %s: Vec<%s> = { let mut v = Vec::new(); for x in arg_list(%s)? { v.push(%s); } v };\n", v, elemT, from, dec)
			if strings.HasPrefix(text, "Vec<") {
				call = append(call, v+".clone()")
			} else {
				call = append(call, "&"+v)
			}
		}
	}
	fmt.Fprintf(b, "    let r = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| unit::%s(%s)));\n", f.name, strings.Join(call, ", "))
	b.WriteString("    match r {\n        Err(p) => panic_json(&panic_text(&p), res),\n        Ok(v) => {\n")
	if f.rs.isResult {
		fmt.Fprintf(b, "            match v {\n                Ok(t) => { res.push_str(\"{\\\"ok\\\":\"); %s res.push('}'); }\n                Err(e) => err_json(&format!(\"{:?}\", e), res),\n            }\n", rsEncodeValue(f.ret, "t", "res"))
	} else {
		fmt.Fprintf(b, "            res.push_str(\"{\\\"ok\\\":\"); %s res.push('}');\n", rsEncodeValue(f.ret, "v", "res"))
	}
	b.WriteString("        }\n    }\n")
	for i, p := range f.params {
		v := fmt.Sprintf("a%d", i)
		if i > 0 {
			b.WriteString("    after.push(',');\n")
		}
		switch p.t.kind { //nolint:exhaustive // the other kinds are not Rust parameters
		case kInt, kFloat, kBool:
			fmt.Fprintf(b, "    %s\n", rsEncode(p.t.kind, v, "after"))
		case kStdStr:
			fmt.Fprintf(b, "    %s\n", rsEncode(kString, v, "after"))
		case kVector:
			fmt.Fprintf(b, "    %s\n", rsEncodeValue(ctype{kind: kVector, elem: p.t.elem}, v, "after"))
		}
	}
	b.WriteString("    Ok(())\n}\n\n")
}

func orName(t ctype) string {
	if t.kind == kBool {
		return ""
	}
	return t.rname
}

// rustMain writes the harness main.rs. uses declares the module `unit` that holds the functions.
func rustMain(funcs []cfunc, uses string) string {
	var b strings.Builder
	b.WriteString("// generated by go-anything: do not edit\n#![allow(unused_imports, dead_code, unused_variables, unused_mut)]\n#[allow(dead_code)]\nmod ga_runtime;\n")
	b.WriteString(uses + "\nuse ga_runtime::*;\n\n")
	for i, f := range funcs {
		rsArm(&b, f, i)
	}
	b.WriteString("fn main() {\n    let table = [\n")
	for i, f := range funcs {
		fmt.Fprintf(&b, "        Entry { name: %q, arm: arm_%d },\n", f.name, i)
	}
	b.WriteString("    ];\n    ga_runtime::run(&table);\n}\n")
	return b.String()
}
