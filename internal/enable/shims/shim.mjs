// go-anything shim for Node.js. `go-anything enable` copies this file to
// go/<unit>/bindings/shim.mjs and rebinds the unit's exports to __gaBind.
// Do not edit the copy: run `go-anything enable` again to refresh it.
//
// GO_ANYTHING_MODE      go (default) | shadow | original
// GO_ANYTHING_UNIT_<U>  the same, for one unit (U is the unit directory name in capitals)
// GO_ANYTHING_TRACE=1   log every call to stderr
// GO_ANYTHING_SYNC=spawn  start the worker for every call instead of keeping one
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const UNIT = '__GA_UNIT__';
const here = path.dirname(fileURLToPath(import.meta.url));
const unitDir = path.resolve(here, '..');
const workerPath = process.env.GO_ANYTHING_WORKER || path.join(unitDir, '..', 'bin', `${UNIT}-worker`);
const RealDate = Date;

// ---------- tagged value codec ----------
class Unencodable extends Error {}
const TWO63 = 2n ** 63n;

function decode(j) {
  if (j === null || typeof j !== 'object') return j;
  if (Array.isArray(j)) return j.map(decode);
  if (Object.keys(j)[0] === '$t') {
    switch (j.$t) {
      case 'nan': return NaN;
      case 'inf': return Infinity;
      case '-inf': return -Infinity;
      case '-0': return -0;
      case 'undefined': return undefined;
      case 'int': return Number(j.v);
      case 'bigint': return BigInt(j.v);
      case 'bytes': return Buffer.from(j.b64, 'base64');
      case 'date': return new RealDate(j.v);
      case 'tuple': return j.items.map(decode);
      case 'set': return new Set(j.items.map(decode));
      case 'map': return new Map(j.entries.map(([k, v]) => [decode(k), decode(v)]));
      case 'object': return Object.fromEntries(j.entries.map(([k, v]) => [k, decode(v)]));
      case 'instance': return Object.fromEntries(Object.entries(j.fields).map(([k, v]) => [k, decode(v)]));
      default: throw new Error(`unknown tag ${j.$t}`);
    }
  }
  const out = {};
  for (const [k, v] of Object.entries(j)) {
    Object.defineProperty(out, k, { value: decode(v), enumerable: true, writable: true, configurable: true });
  }
  return out;
}

function encNumber(n) {
  if (Number.isNaN(n)) return '{"$t":"nan"}';
  if (n === Infinity) return '{"$t":"inf"}';
  if (n === -Infinity) return '{"$t":"-inf"}';
  if (Object.is(n, -0)) return '{"$t":"-0"}';
  if (Number.isInteger(n)) {
    const b = BigInt(n);
    if (b >= TWO63 || b < -TWO63) return `{"$t":"int","v":"${b}"}`;
    return b.toString();
  }
  return String(n);
}

function encode(v, stack = []) {
  if (v === null) return 'null';
  switch (typeof v) {
    case 'undefined': return '{"$t":"undefined"}';
    case 'boolean': return v ? 'true' : 'false';
    case 'number': return encNumber(v);
    case 'bigint': return `{"$t":"bigint","v":"${v}"}`;
    case 'string':
      if (!v.isWellFormed()) throw new Unencodable('string is not valid UTF-8');
      return JSON.stringify(v);
    case 'function': case 'symbol': throw new Unencodable(`${typeof v} values cannot be sent to the Go port`);
    default:
  }
  if (stack.includes(v)) throw new Unencodable('cyclic value');
  stack.push(v);
  try {
    const tag = Object.prototype.toString.call(v);
    if (tag === '[object Date]') {
      if (Number.isNaN(v.getTime())) throw new Unencodable('invalid date');
      return `{"$t":"date","v":"${v.toISOString()}"}`;
    }
    if (tag === '[object RegExp]' || tag === '[object Promise]' || tag === '[object Generator]' || tag === '[object WeakMap]' || tag === '[object WeakSet]') {
      throw new Unencodable(`${tag.slice(8, -1)} values cannot be sent to the Go port`);
    }
    if (v instanceof Uint8Array) return `{"$t":"bytes","b64":"${Buffer.from(v).toString('base64')}"}`;
    if (Array.isArray(v)) return `[${v.map((x) => encode(x, stack)).join(',')}]`;
    if (v instanceof Map) return `{"$t":"map","entries":[${[...v].map(([k, x]) => `[${encode(k, stack)},${encode(x, stack)}]`).join(',')}]}`;
    if (v instanceof Set) return `{"$t":"set","items":[${[...v].map((x) => encode(x, stack)).sort().join(',')}],"ordered":false}`;
    const proto = Object.getPrototypeOf(v);
    const keys = Object.keys(v);
    const fields = keys.map((k) => [k, encode(v[k], stack)]);
    if (proto !== null && proto !== Object.prototype) {
      const name = v.constructor && v.constructor.name ? v.constructor.name : 'Object';
      return `{"$t":"instance","class":${JSON.stringify(name)},"fields":{${fields.map(([k, x]) => `${JSON.stringify(k)}:${x}`).join(',')}}}`;
    }
    if (keys.includes('$t')) return `{"$t":"object","entries":[${fields.map(([k, x]) => `[${JSON.stringify(k)},${x}]`).join(',')}]}`;
    return `{${fields.map(([k, x]) => `${JSON.stringify(k)}:${x}`).join(',')}}`;
  } finally {
    stack.pop();
  }
}

// ---------- mode, trace ----------
function modeOf() {
  const per = process.env[`GO_ANYTHING_UNIT_${UNIT.toUpperCase().replace(/[^A-Z0-9]/g, '_')}`];
  const m = (per || process.env.GO_ANYTHING_MODE || 'go').toLowerCase();
  if (m !== 'go' && m !== 'shadow' && m !== 'original') {
    throw new Error(`go-anything: unknown mode "${m}" (use go, shadow or original)`);
  }
  return m;
}

function trace(fn, via) {
  if (process.env.GO_ANYTHING_TRACE) process.stderr.write(`go-anything: ${UNIT}.${fn} -> ${via}\n`);
}

// ---------- the worker, called synchronously ----------
let conn; // undefined: not started; null: the persistent connection is unavailable
let nextId = 0;

function fail(msg) {
  throw new Error(`go-anything: ${msg} (set GO_ANYTHING_MODE=original to bypass the Go port)`);
}

function startPersistent() {
  if (process.platform === 'win32' || process.env.GO_ANYTHING_SYNC === 'spawn') return null;
  if (!fs.existsSync(workerPath) || !fs.existsSync('/bin/sh')) return null;
  let dir;
  try {
    dir = fs.mkdtempSync(path.join(os.tmpdir(), 'go-anything-'));
    const reqPath = path.join(dir, 'req');
    const resPath = path.join(dir, 'res');
    if (spawnSync('mkfifo', [reqPath, resPath]).status !== 0) return null;
    // The shell opens the two fifos in the same order as we do, then becomes the worker.
    const child = spawn('/bin/sh', ['-c', 'exec "$0" <"$1" >"$2"', workerPath, reqPath, resPath], {
      stdio: ['ignore', 'ignore', 'inherit'], cwd: unitDir, env: process.env,
    });
    child.on('error', () => {});
    child.unref();
    const fdReq = fs.openSync(reqPath, 'w');
    const fdRes = fs.openSync(resPath, 'r');
    const c = { fdReq, fdRes, child, pending: Buffer.alloc(0) };
    process.on('exit', () => {
      for (const fd of [fdReq, fdRes]) { try { fs.closeSync(fd); } catch { /* already closed */ } }
      try { child.kill(); } catch { /* already gone */ }
    });
    return c;
  } catch {
    return null;
  } finally {
    if (dir) { try { fs.rmSync(dir, { recursive: true, force: true }); } catch { /* the open fds keep working */ } }
  }
}

function persistentCall(c, line) {
  const data = Buffer.from(`${line}\n`);
  for (let off = 0; off < data.length;) off += fs.writeSync(c.fdReq, data, off);
  const chunk = Buffer.alloc(65536);
  for (;;) {
    const nl = c.pending.indexOf(10);
    if (nl >= 0) {
      const out = c.pending.subarray(0, nl).toString('utf8');
      c.pending = c.pending.subarray(nl + 1);
      return out;
    }
    let n;
    try { n = fs.readSync(c.fdRes, chunk, 0, chunk.length, null); } catch (e) {
      if (e.code === 'EAGAIN') { Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 1); continue; }
      throw e;
    }
    if (n === 0) fail('the Go worker exited unexpectedly');
    c.pending = Buffer.concat([c.pending, chunk.subarray(0, n)]);
  }
}

function spawnCall(line) {
  const r = spawnSync(workerPath, [], { input: `${line}\n`, cwd: unitDir, encoding: 'utf8', maxBuffer: 1 << 30, stdio: ['pipe', 'pipe', 'inherit'] });
  if (r.error) fail(`cannot run the Go worker ${workerPath}: ${r.error.message}; run \`go-anything build go/${UNIT}\``);
  const first = (r.stdout || '').split('\n')[0];
  if (!first) fail('the Go worker gave no answer');
  return first;
}

function callWorker(fn, encodedArgs) {
  if (!fs.existsSync(workerPath)) fail(`the Go worker ${workerPath} is missing; run \`go-anything build go/${UNIT}\``);
  const line = `{"id":${++nextId},"fn":${JSON.stringify(fn)},"args":[${encodedArgs.join(',')}]}`;
  if (conn === undefined) conn = startPersistent();
  const answer = conn ? persistentCall(conn, line) : spawnCall(line);
  return JSON.parse(answer);
}

// ---------- calling Go ----------
function makeError(type, message) {
  const C = globalThis[type];
  if (typeof C === 'function' && (C === Error || C.prototype instanceof Error)) return new C(message);
  const e = new Error(message);
  e.name = type;
  return e;
}

function copyBack(args, after) {
  if (!Array.isArray(after) || after.length !== args.length) return;
  after.forEach((raw, i) => {
    const cur = args[i];
    if (cur === null || typeof cur !== 'object') return;
    const next = decode(raw);
    if (Array.isArray(cur) && Array.isArray(next)) cur.splice(0, cur.length, ...next);
    else if (Object.getPrototypeOf(cur) === Object.prototype && next && typeof next === 'object') {
      for (const k of Object.keys(cur)) delete cur[k];
      Object.assign(cur, next);
    }
  });
}

function goOutcome(name, encodedArgs) {
  const resp = callWorker(name, encodedArgs);
  if (resp.panic) fail(`the Go port panicked in ${name}: ${resp.panic}`);
  return resp;
}

function viaGo(name, args) {
  let encoded;
  try { encoded = args.map((a) => encode(a)); } catch (e) { fail(`${name}: ${e.message}`); }
  const resp = goOutcome(name, encoded);
  copyBack(args, resp.args_after);
  if (resp.stdout) process.stdout.write(resp.stdout);
  if (resp.result && resp.result.err) throw makeError(resp.result.err.type, resp.result.err.message);
  return decode(resp.result.ok);
}

// ---------- shadow mode ----------
const logged = new Map();

function shadowLog(entry) {
  try {
    const dir = path.join(unitDir, '.go-anything');
    fs.mkdirSync(dir, { recursive: true });
    fs.appendFileSync(path.join(dir, 'shadow.jsonl'), `${JSON.stringify(entry)}\n`);
  } catch { /* shadow logging must never break the caller */ }
}

function outcomeKey(ok, err) {
  if (err) return `err:${err.type}`;
  try { return `ok:${encode(ok)}`; } catch { return 'ok:unencodable'; }
}

function compareShadow(name, encoded, orig, goResp) {
  const goErr = goResp.result && goResp.result.err ? { type: goResp.result.err.type } : null;
  const goOk = goErr ? undefined : decode(goResp.result.ok);
  const a = outcomeKey(orig.ok, orig.err);
  const b = outcomeKey(goOk, goErr);
  const match = a === b;
  const n = (logged.get(name) || 0) + 1;
  logged.set(name, n);
  if (!match) shadowLog({ v: 1, unit: UNIT, fn: name, match, args: encoded.map((x) => JSON.parse(x)), original: a, go: b });
  else if (n <= 20) shadowLog({ v: 1, unit: UNIT, fn: name, match });
}

function shadowFinish(name, encoded, orig) {
  try {
    compareShadow(name, encoded, orig, goOutcome(name, encoded));
  } catch (e) {
    shadowLog({ v: 1, unit: UNIT, fn: name, match: false, error: String(e && e.message ? e.message : e) });
  }
  if (orig.thrown) throw orig.thrown.e;
  return orig.ok;
}

function shadowCall(name, orig, self, args, isAsync) {
  let encoded;
  try { encoded = args.map((a) => encode(a)); } catch { return orig.apply(self, args); }
  const record = (fn) => {
    try { return { ok: fn() }; } catch (e) { return { thrown: { e }, err: { type: e && e.constructor ? e.constructor.name : 'Error' } }; }
  };
  if (!isAsync) {
    const r = record(() => orig.apply(self, args));
    return shadowFinish(name, encoded, r);
  }
  return (async () => {
    let r;
    try { r = { ok: await orig.apply(self, args) }; } catch (e) { r = { thrown: { e }, err: { type: e && e.constructor ? e.constructor.name : 'Error' } }; }
    return shadowFinish(name, encoded, r);
  })();
}

// ---------- binding ----------
export function __gaBind(name, orig, opts = {}) {
  const isAsync = Boolean(opts.async);
  const wrapped = function (...args) {
    const mode = modeOf();
    if (mode === 'original') { trace(name, 'original'); return orig.apply(this, args); }
    if (mode === 'shadow') { trace(name, 'shadow'); return shadowCall(name, orig, this, args, isAsync); }
    trace(name, 'go');
    if (isAsync) return (async () => viaGo(name, args))();
    return viaGo(name, args);
  };
  Object.defineProperty(wrapped, 'name', { value: orig.name, configurable: true });
  return wrapped;
}

// callGo always runs the Go port; bench uses it to time the bridge.
export function __gaCallGo(name, args) { return viaGo(name, args); }
