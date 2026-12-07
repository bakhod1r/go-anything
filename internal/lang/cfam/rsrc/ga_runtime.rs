// go-anything harness runtime for Rust: a small JSON reader and writer, stdout capture, and the
// record, serve and bench loops. It uses only the standard library (and libc through std's link).
use std::fs::File;
use std::io::{BufRead, BufReader, Write};
use std::os::unix::io::FromRawFd;

pub enum Val {
    Null,
    Bool(bool),
    Int(i128),
    Float(f64),
    Str(String),
    List(Vec<Val>),
    Obj(Vec<(String, Val)>),
    Other,
}

struct Parser<'a> {
    s: &'a [u8],
    i: usize,
}

impl<'a> Parser<'a> {
    fn ws(&mut self) {
        while self.i < self.s.len() && matches!(self.s[self.i], b' ' | b'\n' | b'\r' | b'\t') {
            self.i += 1;
        }
    }

    fn value(&mut self) -> Result<Val, String> {
        self.ws();
        match self.s.get(self.i) {
            None => Err("unexpected end of JSON".to_string()),
            Some(b'{') => {
                self.i += 1;
                let mut items = Vec::new();
                self.ws();
                if self.s.get(self.i) == Some(&b'}') {
                    self.i += 1;
                    return Ok(Val::Obj(items));
                }
                loop {
                    self.ws();
                    let k = self.string()?;
                    self.ws();
                    if self.s.get(self.i) != Some(&b':') {
                        return Err("expected a colon".to_string());
                    }
                    self.i += 1;
                    let v = self.value()?;
                    items.push((k, v));
                    self.ws();
                    match self.s.get(self.i) {
                        Some(b',') => self.i += 1,
                        Some(b'}') => {
                            self.i += 1;
                            return Ok(Val::Obj(items));
                        }
                        _ => return Err("expected a comma or a closing brace".to_string()),
                    }
                }
            }
            Some(b'[') => {
                self.i += 1;
                let mut items = Vec::new();
                self.ws();
                if self.s.get(self.i) == Some(&b']') {
                    self.i += 1;
                    return Ok(Val::List(items));
                }
                loop {
                    items.push(self.value()?);
                    self.ws();
                    match self.s.get(self.i) {
                        Some(b',') => self.i += 1,
                        Some(b']') => {
                            self.i += 1;
                            return Ok(Val::List(items));
                        }
                        _ => return Err("expected a comma or a closing bracket".to_string()),
                    }
                }
            }
            Some(b'"') => Ok(Val::Str(self.string()?)),
            Some(_) if self.s[self.i..].starts_with(b"true") => {
                self.i += 4;
                Ok(Val::Bool(true))
            }
            Some(_) if self.s[self.i..].starts_with(b"false") => {
                self.i += 5;
                Ok(Val::Bool(false))
            }
            Some(_) if self.s[self.i..].starts_with(b"null") => {
                self.i += 4;
                Ok(Val::Null)
            }
            Some(_) => {
                let start = self.i;
                let mut fp = false;
                while self.i < self.s.len() && b"+-0123456789.eE".contains(&self.s[self.i]) {
                    if b".eE".contains(&self.s[self.i]) {
                        fp = true;
                    }
                    self.i += 1;
                }
                let text = std::str::from_utf8(&self.s[start..self.i]).map_err(|e| e.to_string())?;
                if text.is_empty() {
                    return Err("unexpected character".to_string());
                }
                if fp {
                    text.parse::<f64>().map(Val::Float).map_err(|e| e.to_string())
                } else {
                    text.parse::<i128>().map(Val::Int).map_err(|e| e.to_string())
                }
            }
        }
    }

    fn string(&mut self) -> Result<String, String> {
        if self.s.get(self.i) != Some(&b'"') {
            return Err("expected a string".to_string());
        }
        self.i += 1;
        let mut out: Vec<u8> = Vec::new();
        loop {
            let c = *self.s.get(self.i).ok_or("unterminated string")?;
            self.i += 1;
            match c {
                b'"' => break,
                b'\\' => {
                    let e = *self.s.get(self.i).ok_or("bad escape")?;
                    self.i += 1;
                    match e {
                        b'n' => out.push(b'\n'),
                        b't' => out.push(b'\t'),
                        b'r' => out.push(b'\r'),
                        b'b' => out.push(8),
                        b'f' => out.push(12),
                        b'u' => {
                            let mut cp = self.hex4()?;
                            if (0xD800..0xDC00).contains(&cp) && self.s[self.i..].starts_with(b"\\u") {
                                self.i += 2;
                                let lo = self.hex4()?;
                                cp = 0x10000 + ((cp - 0xD800) << 10) + (lo - 0xDC00);
                            }
                            let ch = char::from_u32(cp).ok_or("bad code point")?;
                            let mut buf = [0u8; 4];
                            out.extend_from_slice(ch.encode_utf8(&mut buf).as_bytes());
                        }
                        other => out.push(other),
                    }
                }
                other => out.push(other),
            }
        }
        String::from_utf8(out).map_err(|e| e.to_string())
    }

    fn hex4(&mut self) -> Result<u32, String> {
        let t = std::str::from_utf8(self.s.get(self.i..self.i + 4).ok_or("bad \\u escape")?).map_err(|e| e.to_string())?;
        self.i += 4;
        u32::from_str_radix(t, 16).map_err(|e| e.to_string())
    }
}

fn decode_tagged(v: Val) -> Val {
    match v {
        Val::List(items) => Val::List(items.into_iter().map(decode_tagged).collect()),
        Val::Obj(items) => {
            if items.first().map(|(k, _)| k == "$t").unwrap_or(false) {
                let tag = match &items[0].1 {
                    Val::Str(s) => s.clone(),
                    _ => String::new(),
                };
                match tag.as_str() {
                    "nan" => Val::Float(f64::NAN),
                    "inf" => Val::Float(f64::INFINITY),
                    "-inf" => Val::Float(f64::NEG_INFINITY),
                    "-0" => Val::Float(-0.0),
                    "int" | "bigint" => {
                        for (k, x) in &items {
                            if k == "v" {
                                if let Val::Str(s) = x {
                                    return s.parse::<i128>().map(Val::Int).unwrap_or(Val::Other);
                                }
                            }
                        }
                        Val::Other
                    }
                    _ => Val::Other,
                }
            } else {
                Val::Obj(items.into_iter().map(|(k, x)| (k, decode_tagged(x))).collect())
            }
        }
        other => other,
    }
}

pub fn parse(text: &str) -> Result<Val, String> {
    let mut p = Parser { s: text.as_bytes(), i: 0 };
    let v = p.value()?;
    p.ws();
    if p.i != p.s.len() {
        return Err("trailing characters in JSON".to_string());
    }
    Ok(decode_tagged(v))
}

pub fn get<'a>(v: &'a Val, key: &str) -> Option<&'a Val> {
    if let Val::Obj(items) = v {
        items.iter().find(|(k, _)| k == key).map(|(_, x)| x)
    } else {
        None
    }
}

// ---------- encoding ----------
pub fn enc_str(s: &str, out: &mut String) {
    out.push('"');
    for c in s.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            '\u{8}' => out.push_str("\\b"),
            '\u{c}' => out.push_str("\\f"),
            c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
            c => out.push(c),
        }
    }
    out.push('"');
}

pub fn enc_f64(f: f64, out: &mut String) {
    if f.is_nan() {
        out.push_str("{\"$t\":\"nan\"}");
    } else if f.is_infinite() {
        out.push_str(if f > 0.0 { "{\"$t\":\"inf\"}" } else { "{\"$t\":\"-inf\"}" });
    } else if f == 0.0 && f.is_sign_negative() {
        out.push_str("{\"$t\":\"-0\"}");
    } else {
        let t = format!("{:?}", f);
        out.push_str(&t);
        if !t.contains('.') && !t.contains('e') && !t.contains('E') {
            out.push_str(".0");
        }
    }
}

pub fn enc_int(i: i128, out: &mut String) {
    if i > i64::MAX as i128 || i < i64::MIN as i128 {
        out.push_str(&format!("{{\"$t\":\"int\",\"v\":\"{}\"}}", i));
    } else {
        out.push_str(&i.to_string());
    }
}

// ---------- argument helpers ----------
pub fn arg_int(v: &Val, min: i128, max: i128) -> Result<i128, String> {
    match v {
        Val::Int(i) if *i >= min && *i <= max => Ok(*i),
        Val::Int(i) => Err(format!("argument {} is out of range for its Rust type", i)),
        _ => Err("expected an integer".to_string()),
    }
}

pub fn arg_f64(v: &Val) -> Result<f64, String> {
    match v {
        Val::Float(f) => Ok(*f),
        Val::Int(i) => Ok(*i as f64),
        _ => Err("expected a number".to_string()),
    }
}

pub fn arg_bool(v: &Val) -> Result<bool, String> {
    match v {
        Val::Bool(b) => Ok(*b),
        _ => Err("expected a boolean".to_string()),
    }
}

pub fn arg_str(v: &Val) -> Result<String, String> {
    match v {
        Val::Str(s) => Ok(s.clone()),
        _ => Err("expected a string".to_string()),
    }
}

pub fn arg_list(v: &Val) -> Result<&Vec<Val>, String> {
    match v {
        Val::List(l) => Ok(l),
        _ => Err("expected a list".to_string()),
    }
}

/// panic_text turns a panic payload into text.
pub fn panic_text(p: &Box<dyn std::any::Any + Send>) -> String {
    if let Some(s) = p.downcast_ref::<&str>() {
        s.to_string()
    } else if let Some(s) = p.downcast_ref::<String>() {
        s.clone()
    } else {
        "panic".to_string()
    }
}

/// err_json writes {"err":{"type":..,"message":..}} for the Debug text of an error value.
pub fn err_json(debug: &str, out: &mut String) {
    let (typ, msg) = if let Some(rest) = debug.strip_prefix('"') {
        ("String".to_string(), rest.trim_end_matches('"').to_string())
    } else {
        let end = debug.find(|c: char| c == '(' || c == '{' || c == ' ').unwrap_or(debug.len());
        (debug[..end].to_string(), debug.to_string())
    };
    out.push_str("{\"err\":{\"type\":");
    enc_str(&typ, out);
    out.push_str(",\"message\":");
    enc_str(&msg, out);
    out.push_str("}}");
}

pub fn panic_json(msg: &str, out: &mut String) {
    out.push_str("{\"err\":{\"type\":\"panic\",\"message\":");
    enc_str(msg, out);
    out.push_str("}}");
}

// ---------- the loops ----------
pub type Arm = fn(&[Val], &mut String, &mut String) -> Result<(), String>;

pub struct Entry {
    pub name: &'static str,
    pub arm: Arm,
}

extern "C" {
    fn dup(fd: i32) -> i32;
    fn dup2(a: i32, b: i32) -> i32;
    fn close(fd: i32) -> i32;
    fn tmpfile() -> *mut u8;
    fn fileno(f: *mut u8) -> i32;
    fn lseek(fd: i32, off: i64, whence: i32) -> i64;
    fn read(fd: i32, buf: *mut u8, n: usize) -> isize;
    fn ftruncate(fd: i32, len: i64) -> i32;
}

struct Capture {
    tmp: *mut u8,
    saved: i32,
}

impl Capture {
    fn new() -> Capture {
        Capture { tmp: unsafe { tmpfile() }, saved: -1 }
    }

    fn begin(&mut self) {
        let _ = std::io::stdout().flush();
        unsafe {
            self.saved = dup(1);
            let fd = fileno(self.tmp);
            ftruncate(fd, 0);
            lseek(fd, 0, 0);
            dup2(fd, 1);
        }
    }

    fn end(&mut self) -> Vec<u8> {
        let _ = std::io::stdout().flush();
        unsafe {
            dup2(self.saved, 1);
            close(self.saved);
            let fd = fileno(self.tmp);
            let size = lseek(fd, 0, 1);
            lseek(fd, 0, 0);
            let mut buf = vec![0u8; size.max(0) as usize];
            let mut got = 0usize;
            while got < buf.len() {
                let r = read(fd, buf.as_mut_ptr().add(got), buf.len() - got);
                if r <= 0 {
                    break;
                }
                got += r as usize;
            }
            buf.truncate(got);
            buf
        }
    }
}

struct Outcome {
    res: String,
    after: String,
    out: String,
}

fn call(table: &[Entry], cap: &mut Capture, name: &str, args: &[Val]) -> Result<Outcome, String> {
    let e = table.iter().find(|e| e.name == name).ok_or_else(|| format!("{} is not an exported function", name))?;
    let mut res = String::new();
    let mut after = String::new();
    cap.begin();
    let r = (e.arm)(args, &mut res, &mut after);
    let out = cap.end();
    r?;
    let out = String::from_utf8(out).map_err(|_| "stdout is not valid UTF-8".to_string())?;
    Ok(Outcome { res, after, out })
}

fn setup() -> (File, Capture) {
    std::panic::set_hook(Box::new(|_| {}));
    let real = unsafe {
        let fd = dup(1);
        dup2(2, 1);
        File::from_raw_fd(fd)
    };
    (real, Capture::new())
}

fn request(line: &str) -> Result<(String, Vec<Val>, Option<i128>), String> {
    let v = parse(line)?;
    let name = match get(&v, "fn") {
        Some(Val::Str(s)) => s.clone(),
        _ => return Err("the request has no fn".to_string()),
    };
    let args = match get(&v, "args") {
        Some(Val::List(l)) => l.iter().map(|x| clone_val(x)).collect(),
        _ => Vec::new(),
    };
    let id = match get(&v, "id") {
        Some(Val::Int(i)) => Some(*i),
        _ => None,
    };
    Ok((name, args, id))
}

fn clone_val(v: &Val) -> Val {
    match v {
        Val::Null => Val::Null,
        Val::Bool(b) => Val::Bool(*b),
        Val::Int(i) => Val::Int(*i),
        Val::Float(f) => Val::Float(*f),
        Val::Str(s) => Val::Str(s.clone()),
        Val::List(l) => Val::List(l.iter().map(clone_val).collect()),
        Val::Obj(o) => Val::Obj(o.iter().map(|(k, x)| (k.clone(), clone_val(x))).collect()),
        Val::Other => Val::Other,
    }
}

pub fn run(table: &[Entry]) {
    let argv: Vec<String> = std::env::args().collect();
    let (mut real, mut cap) = setup();
    match argv.get(1).map(|s| s.as_str()) {
        Some("record") if argv.len() >= 4 => record(table, &mut cap, &argv[2], &argv[3]),
        Some("serve") => serve(table, &mut cap, &mut real),
        Some("bench") if argv.len() >= 4 => bench(table, &mut cap, &mut real, &argv[2], argv[3].parse().unwrap_or(1)),
        _ => {
            eprintln!("usage: harness record <inputs> <out> | serve | bench <cases> <passes>");
            std::process::exit(2);
        }
    }
}

fn record(table: &[Entry], cap: &mut Capture, input: &str, output: &str) {
    let f = File::open(input).expect("cannot open the input file");
    let mut out = File::create(output).expect("cannot create the output file");
    for line in BufReader::new(f).lines() {
        let line = line.expect("read error");
        if line.trim().is_empty() {
            continue;
        }
        let mut s = String::new();
        match request(&line).and_then(|(name, args, _)| call(table, cap, &name, &args)) {
            Ok(o) => {
                s.push_str("{\"result\":");
                s.push_str(&o.res);
                s.push_str(",\"args_after\":[");
                s.push_str(&o.after);
                s.push_str("],\"stdout\":");
                enc_str(&o.out, &mut s);
                s.push('}');
            }
            Err(reason) => {
                s.push_str("{\"drop\":");
                enc_str(&reason, &mut s);
                s.push('}');
            }
        }
        writeln!(out, "{}", s).expect("write error");
    }
}

fn serve(table: &[Entry], cap: &mut Capture, real: &mut File) {
    let stdin = std::io::stdin();
    for line in stdin.lock().lines() {
        let line = match line {
            Ok(l) => l,
            Err(_) => break,
        };
        if line.trim().is_empty() {
            continue;
        }
        let mut s = String::new();
        let parsed = request(&line);
        let id = match &parsed {
            Ok((_, _, Some(i))) => i.to_string(),
            _ => "null".to_string(),
        };
        s.push_str(&format!("{{\"id\":{},\"result\":", id));
        match &parsed {
            Ok((name, _, _)) if name == "__exports" => {
                s.push_str("{\"ok\":[");
                let mut names: Vec<&str> = table.iter().map(|e| e.name).collect();
                names.sort();
                for (i, n) in names.iter().enumerate() {
                    if i > 0 {
                        s.push(',');
                    }
                    enc_str(n, &mut s);
                }
                s.push_str("]},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
            }
            Ok((name, args, _)) => match call(table, cap, name, args) {
                Ok(o) => {
                    s.push_str(&o.res);
                    s.push_str(",\"panic\":\"\",\"args_after\":[");
                    s.push_str(&o.after);
                    s.push_str("],\"stdout\":");
                    enc_str(&o.out, &mut s);
                    s.push('}');
                }
                Err(reason) => {
                    s.push_str("{\"err\":{\"type\":\"Unencodable\",\"message\":");
                    enc_str(&reason, &mut s);
                    s.push_str("}},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
                }
            },
            Err(reason) => {
                s.push_str("{\"err\":{\"type\":\"BadRequest\",\"message\":");
                enc_str(reason, &mut s);
                s.push_str("}},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
            }
        }
        writeln!(real, "{}", s).expect("write error");
        let _ = real.flush();
    }
}

fn bench(table: &[Entry], cap: &mut Capture, real: &mut File, cases: &str, passes: usize) {
    let f = File::open(cases).expect("cannot open the cases file");
    let mut reqs: Vec<(String, Vec<Val>)> = Vec::new();
    for line in BufReader::new(f).lines() {
        let line = line.expect("read error");
        if let Ok((name, args, _)) = request(&line) {
            if table.iter().any(|e| e.name == name) {
                reqs.push((name, args));
            }
        }
    }
    let mut total: u128 = 0;
    for p in 0..=passes {
        let t0 = std::time::Instant::now();
        for (name, args) in &reqs {
            let _ = call(table, cap, name, args);
        }
        if p > 0 {
            total += t0.elapsed().as_nanos();
        }
    }
    writeln!(real, "{{\"calls\":{},\"passes\":{},\"ns\":{}}}", reqs.len(), passes, total).expect("write error");
}
