#!/usr/bin/env python3
"""go-anything driver for Python. A copy lives in go/<unit>/.go-anything/.

Subcommands: exports, record, serve, scan. Standard library only.
"""
import ast
import asyncio
import base64
import contextlib
import datetime as _dt
import importlib
import inspect
import io
import json
import math
import os
import random
import re
import signal
import sys
import time

REAL_STDOUT = sys.stdout
TWO63 = 2 ** 63


# ---------- pinned clock ----------
PINNED_SEED = None


def pin_clock():
    global PINNED_SEED
    spec = os.environ.get("GO_ANYTHING_PIN_CLOCK", "")
    if not spec:
        return
    stamp, _, rest = spec.partition(";")
    try:
        pinned = _dt.datetime.fromisoformat(stamp.replace("Z", "+00:00"))
    except ValueError:
        return
    seed = 1
    m = re.search(r"seed=(\d+)", rest)
    if m:
        seed = int(m.group(1))
    epoch = pinned.timestamp()
    PINNED_SEED = seed
    random.seed(seed)
    time.time = lambda: epoch
    time.time_ns = lambda: int(epoch * 1e9)
    real = _dt.datetime

    class PinnedDateTime(real):
        @classmethod
        def now(cls, tz=None):
            return pinned.astimezone(tz) if tz else pinned.replace(tzinfo=None)

        @classmethod
        def utcnow(cls):
            return pinned.replace(tzinfo=None)

        @classmethod
        def today(cls):
            return pinned.replace(tzinfo=None)

    _dt.datetime = PinnedDateTime


# ---------- tagged value codec ----------
class Unencodable(Exception):
    pass


def decode(j):
    if isinstance(j, list):
        return [decode(x) for x in j]
    if isinstance(j, dict):
        if next(iter(j), None) == "$t":
            return decode_tagged(j)
        return {k: decode(v) for k, v in j.items()}
    return j


def hashable(v):
    if isinstance(v, list):
        return tuple(hashable(x) for x in v)
    if isinstance(v, dict):
        return tuple((k, hashable(x)) for k, x in v.items())
    return v


def decode_tagged(j):
    t = j["$t"]
    if t == "nan":
        return float("nan")
    if t == "inf":
        return float("inf")
    if t == "-inf":
        return float("-inf")
    if t == "-0":
        return -0.0
    if t == "undefined":
        return None
    if t in ("int", "bigint"):
        return int(j["v"])
    if t == "bytes":
        return base64.b64decode(j["b64"])
    if t == "date":
        s = j["v"].replace("Z", "+00:00")
        m = re.match(r"^(.*?\.\d{6})\d*(.*)$", s)
        if m:
            s = m.group(1) + m.group(2)
        return _dt.datetime.fromisoformat(s)
    if t == "tuple":
        return tuple(decode(x) for x in j["items"])
    if t == "set":
        items = [decode(x) for x in j["items"]]
        try:
            return set(hashable(x) for x in items)
        except TypeError:
            return items
    if t == "map":
        return {hashable(decode(k)): decode(v) for k, v in j["entries"]}
    if t == "object":
        return {k: decode(v) for k, v in j["entries"]}
    if t == "instance":
        return {k: decode(v) for k, v in j["fields"].items()}
    raise ValueError("unknown tag " + str(t))


def enc_str(s):
    try:
        s.encode("utf-8")
    except UnicodeEncodeError:
        raise Unencodable("string is not valid UTF-8")
    return json.dumps(s, ensure_ascii=False)


def enc_float(f):
    if math.isnan(f):
        return '{"$t":"nan"}'
    if math.isinf(f):
        return '{"$t":"inf"}' if f > 0 else '{"$t":"-inf"}'
    if f == 0 and math.copysign(1.0, f) < 0:
        return '{"$t":"-0"}'
    r = repr(f)
    if "." not in r and "e" not in r:
        r += ".0"
    return r


def encode(v, stack=()):
    if v is None:
        return "null"
    if v is True:
        return "true"
    if v is False:
        return "false"
    if isinstance(v, int) and not isinstance(v, bool):
        if -TWO63 <= v < TWO63:
            return str(int(v))
        return '{"$t":"int","v":"%d"}' % v
    if isinstance(v, float):
        return enc_float(v)
    if isinstance(v, str):
        return enc_str(v)
    if isinstance(v, (bytes, bytearray)):
        return '{"$t":"bytes","b64":"%s"}' % base64.b64encode(bytes(v)).decode("ascii")
    if isinstance(v, _dt.datetime):
        s = v.isoformat()
        if v.tzinfo is None:
            s += "Z"
        return '{"$t":"date","v":"%s"}' % s
    if id(v) in stack:
        raise Unencodable("cyclic value")
    stack = stack + (id(v),)
    if isinstance(v, list):
        return "[" + ",".join(encode(x, stack) for x in v) + "]"
    if isinstance(v, tuple):
        return '{"$t":"tuple","items":[' + ",".join(encode(x, stack) for x in v) + "]}"
    if isinstance(v, (set, frozenset)):
        items = sorted(encode(x, stack) for x in v)
        return '{"$t":"set","items":[' + ",".join(items) + '],"ordered":false}'
    if isinstance(v, dict):
        if all(isinstance(k, str) for k in v):
            fields = [(k, encode(x, stack)) for k, x in v.items()]
            if "$t" in v:
                return '{"$t":"object","entries":[' + ",".join("[%s,%s]" % (enc_str(k), x) for k, x in fields) + "]}"
            return "{" + ",".join("%s:%s" % (enc_str(k), x) for k, x in fields) + "}"
        entries = ["[%s,%s]" % (encode(k, stack), encode(x, stack)) for k, x in v.items()]
        return '{"$t":"map","entries":[' + ",".join(entries) + "]}"
    if hasattr(v, "__dict__") and not callable(v) and not inspect.ismodule(v):
        fields = ",".join("%s:%s" % (enc_str(k), encode(x, stack)) for k, x in vars(v).items())
        return '{"$t":"instance","class":%s,"fields":{%s}}' % (enc_str(type(v).__qualname__), fields)
    raise Unencodable("%s values cannot be recorded" % type(v).__name__)


def strip_block(source):
    """Remove the block that `go-anything enable` appends to the original."""
    if ">>> go-anything:" not in source:
        return source
    out, in_block = [], False
    for line in source.splitlines(keepends=True):
        if not in_block and ">>> go-anything:" in line:
            in_block = True
        elif in_block and "<<< go-anything:" in line:
            in_block = False
        elif not in_block:
            out.append(line)
    return "".join(out)


# ---------- hints ----------
CALLBACK_NAME = re.compile(r"^(cb|callback|fn|func|handler|listener|predicate|key_func|reducer|mapper|comparator|on_\w+)$")
MUTATORS = {"append", "extend", "insert", "remove", "pop", "clear", "sort", "reverse", "update", "add", "discard", "setdefault", "popitem"}


def hint_of(node):
    if node is None:
        return "any"
    if isinstance(node, ast.Constant) and node.value is None:
        return "any"
    if isinstance(node, ast.BinOp) and isinstance(node.op, ast.BitOr):
        left, right = node.left, node.right
        l_none = isinstance(left, ast.Constant) and left.value is None
        r_none = isinstance(right, ast.Constant) and right.value is None
        if l_none or r_none:
            h = hint_of(right if l_none else left)
            return h if h in ("any",) or h.endswith("?") else h + "?"
        return "any"
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        try:
            return hint_of(ast.parse(node.value, mode="eval").body)
        except SyntaxError:
            return "any"
    base = node.value if isinstance(node, ast.Subscript) else node
    name = base.id if isinstance(base, ast.Name) else base.attr if isinstance(base, ast.Attribute) else ""
    sub = node.slice if isinstance(node, ast.Subscript) else None
    if name in ("Optional", "Union") and sub is not None:
        elts = sub.elts if isinstance(sub, ast.Tuple) else [sub]
        rest = [e for e in elts if not (isinstance(e, ast.Constant) and e.value is None)]
        if len(rest) == 1:
            h = hint_of(rest[0])
            return h if h == "any" or h.endswith("?") else h + "?"
        return "any"
    simple = {"str": "string", "int": "int", "float": "float", "bool": "bool", "bytes": "bytes",
              "bytearray": "bytes", "dict": "dict", "Dict": "dict", "Mapping": "dict", "set": "set",
              "frozenset": "set", "Set": "set", "tuple": "tuple", "Tuple": "tuple",
              "Callable": "function", "Any": "any", "object": "any"}
    if name in ("list", "List", "Sequence", "Iterable"):
        if sub is not None and not isinstance(sub, ast.Tuple):
            return "list<%s>" % hint_of(sub)
        return "list<any>"
    return simple.get(name, "any")


def literal_hint(value):
    if isinstance(value, bool):
        return "bool"
    if isinstance(value, int):
        return "int"
    if isinstance(value, float):
        return "float"
    if isinstance(value, str):
        return "string"
    if isinstance(value, bytes):
        return "bytes"
    if isinstance(value, list):
        return "list<any>"
    if isinstance(value, dict):
        return "dict"
    return "any"


def rel_of(unit, repo):
    return os.path.relpath(unit, repo).replace(os.sep, "/")


def analyze_function(node, rel, source_lines):
    params = []
    a = node.args
    positional = list(a.posonlyargs) + list(a.args)
    defaults = [None] * (len(positional) - len(a.defaults)) + list(a.defaults)
    for arg, dflt in zip(positional, defaults):
        hint = hint_of(arg.annotation)
        native = ast.unparse(arg.annotation) if arg.annotation is not None else ""
        dj = "null"
        optional = dflt is not None
        if dflt is not None:
            try:
                dv = ast.literal_eval(dflt)
                dj = encode(dv)
                if hint == "any":
                    hint = literal_hint(dv)
            except (ValueError, SyntaxError, Unencodable):
                dj = "null"
        params.append({"name": arg.arg, "hint": hint, "native": native, "optional": optional, "default": json.loads(dj), "out": False})
    return params


def walk_body(node):
    """Yield the nodes of a function body without descending into nested defs."""
    stack = list(node.body)
    while stack:
        n = stack.pop()
        yield n
        if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef, ast.Lambda, ast.ClassDef)):
            continue
        stack.extend(ast.iter_child_nodes(n))


def exc_name(exc):
    if isinstance(exc, ast.Call):
        exc = exc.func
    if isinstance(exc, ast.Name):
        return exc.id
    if isinstance(exc, ast.Attribute):
        return exc.attr
    return ""


def discover(unit, repo):
    with open(unit, "r", encoding="utf-8") as f:
        source = strip_block(f.read())
    tree = ast.parse(source, filename=unit)
    rel = rel_of(unit, repo)
    all_names = None
    for n in tree.body:
        if isinstance(n, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "__all__" for t in n.targets):
            try:
                all_names = set(ast.literal_eval(n.value))
            except (ValueError, SyntaxError):
                pass
    exports, kept = [], []
    for n in tree.body:
        if isinstance(n, ast.ClassDef) and not n.name.startswith("_") and (all_names is None or n.name in all_names):
            kept.append({"name": n.name, "reason": "class export: instances are not supported"})
            continue
        if not isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef)):
            continue
        if n.name.startswith("_") or (all_names is not None and n.name not in all_names):
            continue
        a = n.args
        body = list(walk_body(n))
        reason = None
        if any(isinstance(x, (ast.Yield, ast.YieldFrom)) for x in body):
            reason = "returns a generator"
        elif a.vararg or a.kwarg:
            reason = "takes *args or **kwargs"
        elif a.kwonlyargs:
            reason = "has keyword-only parameters"
        elif any(isinstance(x, ast.Global) for x in body):
            reason = "writes module state (global)"
        elif any(isinstance(x, ast.Attribute) and x.attr in ("environ", "getenv") and isinstance(x.value, ast.Name) and x.value.id == "os" for x in body):
            reason = "reads the environment (os.environ)"
        elif reads_command_line(n, body):
            reason = "reads the command line (sys.argv or argparse): it is not an argument of a port"
        params = analyze_function(n, rel, None)
        if reason is None:
            for p, arg in zip(params, list(a.posonlyargs) + list(a.args)):
                ann = arg.annotation
                if p["hint"] == "function" or CALLBACK_NAME.match(p["name"]):
                    reason = "takes a callback (%s)" % p["name"]
                    break
        if reason:
            kept.append({"name": n.name, "reason": reason})
            continue
        throws = []
        mutates = []
        prints = False
        names = {p["name"]: p for p in params}
        for x in body:
            if isinstance(x, ast.Raise) and x.exc is not None:
                t = exc_name(x.exc)
                if t:
                    throws.append({"type": t, "line": x.lineno})
            elif isinstance(x, ast.Call):
                if isinstance(x.func, ast.Name) and x.func.id == "print" and not any(k.arg == "file" for k in x.keywords):
                    prints = True
                if isinstance(x.func, ast.Attribute) and isinstance(x.func.value, ast.Name) and x.func.attr in MUTATORS:
                    nm = x.func.value.id
                    if nm in names and nm not in mutates:
                        mutates.append(nm)
            elif isinstance(x, (ast.Assign, ast.AugAssign, ast.Delete)):
                targets = x.targets if isinstance(x, (ast.Assign, ast.Delete)) else [x.target]
                for t in targets:
                    if isinstance(t, (ast.Subscript, ast.Attribute)) and isinstance(t.value, ast.Name):
                        nm = t.value.id
                        if nm in names and nm not in mutates:
                            mutates.append(nm)
        throws.sort(key=lambda t: (t["line"], t["type"]))
        exports.append({
            "name": n.name, "owner": "", "file": rel, "line": n.lineno,
            "params": params, "returns_hint": hint_of(n.returns),
            "throws": throws, "mutates": sorted(mutates), "prints": prints,
            "async": isinstance(n, ast.AsyncFunctionDef),
        })
    return {"module_kind": "py", "exports": exports, "kept": sorted(kept, key=lambda k: k["name"])}


# ---------- scan ----------
RISK_MODULES = {"subprocess": "subprocess", "socket": "network", "urllib": "network", "http": "network", "requests": "network",
                "sqlite3": "filesystem", "shutil": "filesystem", "pathlib": "filesystem", "tempfile": "filesystem"}


def resolve_local(repo, unit_dir, module, level):
    parts = module.split(".") if module else []
    base = repo if level == 0 else unit_dir
    for _ in range(max(level - 1, 0)):
        base = os.path.dirname(base)
    path = os.path.join(base, *parts) if parts else base
    for cand in (path + ".py", os.path.join(path, "__init__.py")):
        if os.path.isfile(cand):
            return rel_of(cand, repo)
    return None


def scan_one(repo, rel):
    path = os.path.join(repo, rel)
    with open(path, "r", encoding="utf-8") as f:
        source = strip_block(f.read())
    tree = ast.parse(source, filename=path)
    local, external, risks = set(), set(), set()
    stdlib = getattr(sys, "stdlib_module_names", set())
    unit_dir = os.path.dirname(path)
    regex = False
    env_reads = 0
    for n in ast.walk(tree):
        mods = []
        if isinstance(n, ast.Import):
            mods = [(a.name, 0) for a in n.names]
        elif isinstance(n, ast.ImportFrom):
            mods = [(n.module or "", n.level)]
            if n.level == 0 and n.module is None:
                continue
        for mod, level in mods:
            top = mod.split(".")[0]
            hit = resolve_local(repo, unit_dir, mod, level) if (level or top not in stdlib) else None
            if not hit and level == 0 and mod:
                hit = resolve_local(repo, repo, mod, 0)
            if hit and hit != rel:
                local.add(hit)
            elif level == 0 and top and top not in stdlib:
                external.add(top)
            if top == "re":
                regex = True
            if top in RISK_MODULES:
                risks.add(RISK_MODULES[top])
            if top == "random":
                risks.add("randomness")
            if top in ("time", "datetime"):
                risks.add("clock")
        if isinstance(n, ast.Attribute) and isinstance(n.value, ast.Name) and n.value.id == "sys" and n.attr == "argv":
            risks.add("reads sys.argv")
        if isinstance(n, ast.Call) and isinstance(n.func, ast.Name) and n.func.id == "print":
            risks.add("writes to stdout")
        if isinstance(n, ast.Attribute) and isinstance(n.value, ast.Name) and n.value.id == "os" and n.attr in ("environ", "getenv"):
            env_reads += 1
            risks.add("environment")
    return {
        "unit": rel, "size": len(source), "lines": source.count("\n") + 1,
        "imports": {"local": sorted(local), "external": sorted(external)},
        "regex": regex, "env_reads": env_reads, "risks": sorted(risks),
    }


def reads_command_line(fn, body):
    """sys.argv, a bare parser.parse_args(), or a parameterless main()."""
    for x in body:
        if isinstance(x, ast.Attribute) and x.attr == "argv" and isinstance(x.value, ast.Name) and x.value.id == "sys":
            return True
        if isinstance(x, ast.Call) and isinstance(x.func, ast.Attribute) and x.func.attr in ("parse_args", "parse_known_args") and not x.args:
            return True
    return fn.name == "main" and not fn.args.args and not fn.args.posonlyargs


# ---------- execution ----------
class Drop(Exception):
    pass


class CallTimeout(BaseException):
    """Raised by the alarm in a call that runs too long; the original cannot catch it by accident."""


def call_timeout():
    try:
        return float(os.environ.get("GO_ANYTHING_CALL_TIMEOUT", "5"))
    except ValueError:
        return 5.0


def _on_alarm(signum, frame):
    raise CallTimeout()


def qualified_name(e):
    """The class of an exception with its module, except for builtins: roman.OutOfRangeError, ValueError."""
    t = type(e)
    mod = getattr(t, "__module__", None)
    if mod in (None, "builtins", "__main__"):
        return t.__qualname__
    return "%s.%s" % (mod, t.__qualname__)


def load(unit, repo):
    sys.path.insert(0, repo)
    rel = rel_of(unit, repo)
    modname = rel[:-3].replace("/", ".")
    if modname.endswith(".__init__"):
        modname = modname[: -len(".__init__")]
    real = sys.stdout
    sys.stdout = sys.stderr
    try:
        mod = importlib.import_module(modname)
    finally:
        sys.stdout = real
    return mod


def execute(mod, name, raw_args):
    fn = getattr(mod, name, None)
    if not callable(fn) or name.startswith("_"):
        raise Drop("%s is not an exported function" % name)
    args = [decode(a) for a in raw_args]
    if PINNED_SEED is not None:
        random.seed(PINNED_SEED)  # every call starts the sequence again
    buf = io.StringIO()
    thrown = None
    result = None
    limit = call_timeout()
    armed = False
    try:
        if limit > 0:
            try:
                signal.signal(signal.SIGALRM, _on_alarm)
                signal.setitimer(signal.ITIMER_REAL, limit)
                armed = True
            except (ValueError, AttributeError):  # not the main thread, or no SIGALRM here
                armed = False
        with contextlib.redirect_stdout(buf):
            result = fn(*args)
            if inspect.iscoroutine(result):
                result = asyncio.run(result)
    except CallTimeout:
        raise Drop("the call did not finish in %gs (GO_ANYTHING_CALL_TIMEOUT)" % limit)
    except KeyboardInterrupt:
        raise
    except BaseException as e:  # noqa: BLE001 - the original's exception is the recorded outcome
        thrown = e
    finally:
        if armed:
            signal.setitimer(signal.ITIMER_REAL, 0)
    try:
        after = [encode(a) for a in args]
    except Unencodable as e:
        raise Drop("arguments after the call: %s" % e)
    if thrown is not None:
        msg = str(thrown)
        try:
            msg.encode("utf-8")
        except UnicodeEncodeError:
            msg = msg.encode("utf-8", "replace").decode("utf-8")
        res = '{"err":{"type":%s,"message":%s}}' % (enc_str(qualified_name(thrown)), enc_str(msg))
    else:
        try:
            res = '{"ok":%s}' % encode(result)
        except Unencodable as e:
            raise Drop("result: %s" % e)
    out = buf.getvalue()
    try:
        out.encode("utf-8")
    except UnicodeEncodeError:
        raise Drop("stdout is not valid UTF-8")
    return res, after, out


def cmd_record(unit, repo, in_file, out_file):
    mod = load(unit, repo)
    lines = []
    with open(in_file, "r", encoding="utf-8") as f:
        reqs = [json.loads(line) for line in f if line.strip()]
    for req in reqs:
        try:
            res, after, out = execute(mod, req["fn"], req["args"])
            lines.append('{"result":%s,"args_after":[%s],"stdout":%s}' % (res, ",".join(after), enc_str(out)))
        except Drop as e:
            lines.append('{"drop":%s}' % enc_str(str(e)))
    with open(out_file, "w", encoding="utf-8") as f:
        f.write("".join(l + "\n" for l in lines))


def write(s):
    REAL_STDOUT.write(s + "\n")
    REAL_STDOUT.flush()


def cmd_serve(unit, repo):
    mod = load(unit, repo)
    for line in sys.stdin:
        if not line.strip():
            continue
        try:
            req = json.loads(line)
        except ValueError as e:
            write('{"id":null,"result":{"err":{"type":"BadRequest","message":%s}},"panic":"","args_after":[],"stdout":""}' % enc_str(str(e)))
            continue
        rid = json.dumps(req.get("id"))
        if req.get("fn") == "__exports":
            names = sorted(n for n in dir(mod) if not n.startswith("_") and callable(getattr(mod, n)) and inspect.isfunction(getattr(mod, n)))
            write('{"id":%s,"result":{"ok":%s},"panic":"","args_after":[],"stdout":""}' % (rid, encode(names)))
            continue
        try:
            res, after, out = execute(mod, req["fn"], req.get("args", []))
            write('{"id":%s,"result":%s,"panic":"","args_after":[%s],"stdout":%s}' % (rid, res, ",".join(after), enc_str(out)))
        except Drop as e:
            write('{"id":%s,"result":{"err":{"type":"Unencodable","message":%s}},"panic":"","args_after":[],"stdout":""}' % (rid, enc_str(str(e))))


def cmd_bench(unit, repo, cases_file, shim_path, passes):
    """Time the recorded calls against the original in process, then through the enable shim."""
    import importlib.util

    mod = load(unit, repo)
    spec = importlib.util.spec_from_file_location("go_anything_bench_shim", shim_path)
    shim = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(shim)
    calls = []
    with open(cases_file, "r", encoding="utf-8") as f:
        for line in f:
            if line.strip():
                c = json.loads(line)
                fn = getattr(mod, c["fn"], None)
                if callable(fn) and not c["fn"].startswith("_"):
                    calls.append((c["fn"], c["args"]))

    def timed(run):
        sets = [[decode(a) for a in args] for _, args in calls]  # fresh arguments: calls may mutate them
        with contextlib.redirect_stdout(io.StringIO()):
            t0 = time.perf_counter_ns()
            for (fn, _), args in zip(calls, sets):
                try:
                    run(fn, args)
                except KeyboardInterrupt:
                    raise
                except BaseException:  # noqa: BLE001 - an error, even SystemExit, is an outcome too
                    pass
            return time.perf_counter_ns() - t0

    def original(fn, args):
        r = getattr(mod, fn)(*args)
        if inspect.iscoroutine(r):
            r.close()

    def via_shim(fn, args):
        shim.call_go(fn, args)

    timed(original)
    timed(via_shim)
    a = b = 0
    for _ in range(passes):
        a += timed(original)
        b += timed(via_shim)
    write(json.dumps({"calls": len(calls), "passes": passes, "original_ns": a, "shim_ns": b}))


def main(argv):
    if not argv:
        sys.stderr.write("usage: driver.py exports|record|serve|scan ...\n")
        return 2
    cmd, args = argv[0], argv[1:]
    pin_clock()
    repo = os.path.abspath(os.environ.get("GO_ANYTHING_REPO") or (args[1] if cmd == "exports" and len(args) > 1 else os.getcwd()))
    if cmd == "exports":
        unit = os.path.abspath(args[0])
        sys.path.insert(0, repo)
        REAL_STDOUT.write(json.dumps(discover(unit, os.path.abspath(args[1] if len(args) > 1 else repo))) + "\n")
    elif cmd == "record":
        cmd_record(os.path.abspath(args[0]), repo, args[1], args[2])
    elif cmd == "serve":
        cmd_serve(os.path.abspath(args[0]), repo)
    elif cmd == "bench":
        cmd_bench(os.path.abspath(args[0]), repo, args[1], os.path.abspath(args[2]), max(1, int(args[3]) if len(args) > 3 else 3))
    elif cmd == "scan":
        repo = os.path.abspath(args[0])
        result = []
        for rel in [l.strip() for l in sys.stdin if l.strip()]:
            entry = {"unit": rel, "error": "", "exports": [], "kept": [], "module_kind": "", "imports": {"local": [], "external": []}, "risks": []}
            try:
                entry.update(scan_one(repo, rel))
                d = discover(os.path.join(repo, rel), repo)
                entry.update(d)
            except Exception as e:  # noqa: BLE001
                entry["error"] = ("%s: %s" % (type(e).__name__, e)).split("\n")[0]
            result.append(entry)
        REAL_STDOUT.write(json.dumps(result) + "\n")
    else:
        sys.stderr.write("unknown subcommand %s\n" % cmd)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
