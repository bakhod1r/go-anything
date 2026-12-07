"""go-anything shim for Python.

`go-anything enable` copies this file to go/<unit>/bindings/shim.py and rebinds
the unit's functions with bind(). Do not edit the copy: run `go-anything enable`
again to refresh it.

GO_ANYTHING_MODE        go (default), shadow or original
GO_ANYTHING_UNIT_<U>    the same, for one unit (U is the unit directory name in capitals)
GO_ANYTHING_TRACE=1     log every call to stderr
GO_ANYTHING_SYNC=spawn  start the worker for every call instead of keeping one
"""
import atexit
import base64
import datetime as _dt
import functools
import inspect
import json
import math
import os
import re
import subprocess
import sys

UNIT = "__GA_UNIT__"
_HERE = os.path.dirname(os.path.abspath(__file__))
UNIT_DIR = os.path.dirname(_HERE)
WORKER = os.environ.get("GO_ANYTHING_WORKER") or os.path.join(os.path.dirname(UNIT_DIR), "bin", UNIT + "-worker")
TWO63 = 2 ** 63


# ---------- tagged value codec ----------
class Unencodable(Exception):
    pass


def _decode(j):
    if isinstance(j, list):
        return [_decode(x) for x in j]
    if isinstance(j, dict):
        if next(iter(j), None) == "$t":
            return _decode_tagged(j)
        return {k: _decode(v) for k, v in j.items()}
    return j


def _hashable(v):
    if isinstance(v, list):
        return tuple(_hashable(x) for x in v)
    if isinstance(v, dict):
        return tuple((k, _hashable(x)) for k, x in v.items())
    return v


def _decode_tagged(j):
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
        return tuple(_decode(x) for x in j["items"])
    if t == "set":
        items = [_decode(x) for x in j["items"]]
        try:
            return set(_hashable(x) for x in items)
        except TypeError:
            return items
    if t == "map":
        return {_hashable(_decode(k)): _decode(v) for k, v in j["entries"]}
    if t == "object":
        return {k: _decode(v) for k, v in j["entries"]}
    if t == "instance":
        return {k: _decode(v) for k, v in j["fields"].items()}
    raise ValueError("unknown tag " + str(t))


def _enc_str(s):
    try:
        s.encode("utf-8")
    except UnicodeEncodeError:
        raise Unencodable("string is not valid UTF-8")
    return json.dumps(s, ensure_ascii=False)


def _enc_float(f):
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


def _encode(v, stack=()):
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
        return _enc_float(v)
    if isinstance(v, str):
        return _enc_str(v)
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
        return "[" + ",".join(_encode(x, stack) for x in v) + "]"
    if isinstance(v, tuple):
        return '{"$t":"tuple","items":[' + ",".join(_encode(x, stack) for x in v) + "]}"
    if isinstance(v, (set, frozenset)):
        return '{"$t":"set","items":[' + ",".join(sorted(_encode(x, stack) for x in v)) + '],"ordered":false}'
    if isinstance(v, dict):
        if all(isinstance(k, str) for k in v):
            fields = [(k, _encode(x, stack)) for k, x in v.items()]
            if "$t" in v:
                return '{"$t":"object","entries":[' + ",".join("[%s,%s]" % (_enc_str(k), x) for k, x in fields) + "]}"
            return "{" + ",".join("%s:%s" % (_enc_str(k), x) for k, x in fields) + "}"
        return '{"$t":"map","entries":[' + ",".join("[%s,%s]" % (_encode(k, stack), _encode(x, stack)) for k, x in v.items()) + "]}"
    if hasattr(v, "__dict__") and not callable(v) and not inspect.ismodule(v):
        fields = ",".join("%s:%s" % (_enc_str(k), _encode(x, stack)) for k, x in vars(v).items())
        return '{"$t":"instance","class":%s,"fields":{%s}}' % (_enc_str(type(v).__qualname__), fields)
    raise Unencodable("%s values cannot be sent to the Go port" % type(v).__name__)


# ---------- mode, trace ----------
def _mode():
    per = os.environ.get("GO_ANYTHING_UNIT_" + re.sub(r"[^A-Z0-9]", "_", UNIT.upper()))
    m = (per or os.environ.get("GO_ANYTHING_MODE") or "go").lower()
    if m not in ("go", "shadow", "original"):
        raise RuntimeError('go-anything: unknown mode "%s" (use go, shadow or original)' % m)
    return m


def _trace(fn, via):
    if os.environ.get("GO_ANYTHING_TRACE"):
        sys.stderr.write("go-anything: %s.%s -> %s\n" % (UNIT, fn, via))
        sys.stderr.flush()


class GoAnythingError(RuntimeError):
    pass


def _fail(msg):
    raise GoAnythingError("go-anything: %s (set GO_ANYTHING_MODE=original to bypass the Go port)" % msg)


# ---------- the worker ----------
_proc = None
_next_id = 0


def _start():
    global _proc
    _proc = subprocess.Popen([WORKER], stdin=subprocess.PIPE, stdout=subprocess.PIPE, cwd=UNIT_DIR)
    atexit.register(_stop)


def _stop():
    global _proc
    if _proc is None:
        return
    try:
        _proc.stdin.close()
        _proc.wait(timeout=2)
    except Exception:  # noqa: BLE001 - at exit there is nobody left to tell
        _proc.kill()
    _proc = None


def _call_worker(fn, encoded_args):
    global _next_id
    if not os.path.exists(WORKER):
        _fail("the Go worker %s is missing; run `go-anything build go/%s`" % (WORKER, UNIT))
    _next_id += 1
    line = '{"id":%d,"fn":%s,"args":[%s]}\n' % (_next_id, json.dumps(fn), ",".join(encoded_args))
    if os.environ.get("GO_ANYTHING_SYNC") == "spawn":
        r = subprocess.run([WORKER], input=line.encode("utf-8"), stdout=subprocess.PIPE, cwd=UNIT_DIR, check=False)
        answer = r.stdout.split(b"\n", 1)[0]
    else:
        if _proc is None or _proc.poll() is not None:
            _start()
        _proc.stdin.write(line.encode("utf-8"))
        _proc.stdin.flush()
        answer = _proc.stdout.readline()
    if not answer.strip():
        _fail("the Go worker gave no answer")
    return json.loads(answer)


def _go_outcome(name, encoded):
    resp = _call_worker(name, encoded)
    if resp.get("panic"):
        _fail("the Go port panicked in %s: %s" % (name, resp["panic"]))
    return resp


_NAMESPACES = {}


def _make_error(type_name, message, ns=None):
    """Build the exception the original would have raised: a class the unit's module defines under
    that name (the recording may qualify it, roman.OutOfRangeError), else a builtin, else a new one."""
    import builtins

    short = type_name.rsplit(".", 1)[-1]
    for holder in (ns or {}, vars(builtins)):
        cls = holder.get(short)
        if isinstance(cls, type) and issubclass(cls, BaseException):
            try:
                return cls(message)
            except Exception:  # noqa: BLE001 - some exception types take other arguments
                pass
    return type(short, (Exception,), {})(message)


def _copy_back(args, after):
    if not isinstance(after, list) or len(after) != len(args):
        return
    for cur, raw in zip(args, after):
        nxt = _decode(raw)
        if isinstance(cur, list) and isinstance(nxt, list):
            cur[:] = nxt
        elif isinstance(cur, dict) and isinstance(nxt, dict):
            cur.clear()
            cur.update(nxt)


def _via_go(name, args):
    try:
        encoded = [_encode(a) for a in args]
    except Unencodable as e:
        _fail("%s: %s" % (name, e))
    resp = _go_outcome(name, encoded)
    _copy_back(args, resp.get("args_after"))
    if resp.get("stdout"):
        sys.stdout.write(resp["stdout"])
    err = (resp.get("result") or {}).get("err")
    if err:
        raise _make_error(err["type"], err["message"], _NAMESPACES.get(name))
    return _decode(resp["result"]["ok"])


# ---------- shadow mode ----------
_logged = {}


def _shadow_log(entry):
    try:
        d = os.path.join(UNIT_DIR, ".go-anything")
        os.makedirs(d, exist_ok=True)
        with open(os.path.join(d, "shadow.jsonl"), "a", encoding="utf-8") as f:
            f.write(json.dumps(entry, separators=(",", ":")) + "\n")
    except Exception:  # noqa: BLE001 - shadow logging must never break the caller
        pass


def _qualified(e):
    t = type(e)
    if getattr(t, "__module__", None) in (None, "builtins", "__main__"):
        return t.__qualname__
    return "%s.%s" % (t.__module__, t.__qualname__)


def _key(ok, err_type):
    if err_type:
        return "err:" + err_type
    try:
        return "ok:" + _encode(ok)
    except Unencodable:
        return "ok:unencodable"


def _shadow_finish(name, encoded, ok, thrown):
    orig_key = _key(ok, _qualified(thrown) if thrown is not None else None)
    try:
        resp = _go_outcome(name, encoded)
        err = (resp.get("result") or {}).get("err")
        go_key = _key(None if err else _decode(resp["result"]["ok"]), err["type"] if err else None)
        match = orig_key == go_key
        n = _logged.get(name, 0) + 1
        _logged[name] = n
        if not match:
            _shadow_log({"v": 1, "unit": UNIT, "fn": name, "match": False, "args": [json.loads(x) for x in encoded], "original": orig_key, "go": go_key})
        elif n <= 20:
            _shadow_log({"v": 1, "unit": UNIT, "fn": name, "match": True})
    except Exception as e:  # noqa: BLE001
        _shadow_log({"v": 1, "unit": UNIT, "fn": name, "match": False, "error": str(e)})
    if thrown is not None:
        raise thrown
    return ok


# ---------- binding ----------
def _positional(sig, args, kwargs):
    """Return the call as positional arguments, or None when it cannot be sent."""
    try:
        bound = sig.bind(*args, **kwargs)
    except TypeError:
        return None
    bound.apply_defaults()
    out = []
    for p in sig.parameters.values():
        if p.kind in (p.POSITIONAL_ONLY, p.POSITIONAL_OR_KEYWORD):
            out.append(bound.arguments[p.name])
        elif p.kind is p.VAR_POSITIONAL:
            out.extend(bound.arguments.get(p.name, ()))
        elif bound.arguments.get(p.name):
            return None  # keyword-only and **kwargs arguments have no place in the protocol
    return out


def _shadow_args(pos):
    try:
        return [_encode(a) for a in pos]
    except Unencodable:
        return None


def bind(name, orig):
    sig = inspect.signature(orig)
    _NAMESPACES[name] = getattr(orig, "__globals__", None)
    if inspect.iscoroutinefunction(orig):
        @functools.wraps(orig)
        async def wrapped(*args, **kwargs):
            mode = _mode()
            pos = None if mode == "original" else _positional(sig, args, kwargs)
            if pos is None:
                _trace(name, "original")
                return await orig(*args, **kwargs)
            if mode == "shadow":
                _trace(name, "shadow")
                encoded = _shadow_args(pos)
                if encoded is None:
                    return await orig(*args, **kwargs)
                try:
                    result = await orig(*args, **kwargs)
                except Exception as e:  # noqa: BLE001 - the original's exception is the outcome we compare
                    return _shadow_finish(name, encoded, None, e)
                return _shadow_finish(name, encoded, result, None)
            _trace(name, "go")
            return _via_go(name, pos)
        return wrapped

    @functools.wraps(orig)
    def wrapped(*args, **kwargs):
        mode = _mode()
        pos = None if mode == "original" else _positional(sig, args, kwargs)
        if pos is None:
            _trace(name, "original")
            return orig(*args, **kwargs)
        if mode == "shadow":
            _trace(name, "shadow")
            encoded = _shadow_args(pos)
            if encoded is None:
                return orig(*args, **kwargs)
            try:
                result = orig(*args, **kwargs)
            except Exception as e:  # noqa: BLE001 - the original's exception is the outcome we compare
                return _shadow_finish(name, encoded, None, e)
            return _shadow_finish(name, encoded, result, None)
        _trace(name, "go")
        return _via_go(name, pos)

    return wrapped


def call_go(name, args):
    """Always run the Go port; bench uses it to time the bridge."""
    return _via_go(name, list(args))
