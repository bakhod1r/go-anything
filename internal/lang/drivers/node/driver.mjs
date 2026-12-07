// go-anything driver for Node.js. Generated copy lives in go/<unit>/.go-anything/.
// Subcommands: exports, record, serve, scan. No dependencies.
import vm from 'node:vm';
import fs from 'node:fs';
import path from 'node:path';
import readline from 'node:readline';
import { pathToFileURL } from 'node:url';

const RealDate = Date;
const realRandom = Math.random;
const realWrite = process.stdout.write.bind(process.stdout);

// ---------- pinned clock ----------
let resetRandom = () => {};
function pinClock() {
  const spec = process.env.GO_ANYTHING_PIN_CLOCK || '';
  if (!spec) return;
  const [stamp, rest = ''] = spec.split(';');
  const pinned = RealDate.parse(stamp);
  if (Number.isNaN(pinned)) return;
  let seed = 1;
  const m = /seed=(\d+)/.exec(rest);
  if (m) seed = Number(m[1]) >>> 0;
  globalThis.Date = new Proxy(RealDate, {
    construct(target, args, nt) {
      return args.length === 0 ? Reflect.construct(target, [pinned], nt) : Reflect.construct(target, args, nt);
    },
    get(target, prop, recv) {
      if (prop === 'now') return () => pinned;
      return Reflect.get(target, prop, recv);
    },
  });
  let a = seed;
  resetRandom = () => { a = seed; }; // every call starts the sequence again
  Math.random = () => { // mulberry32
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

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
    case 'function': case 'symbol': throw new Unencodable(`${typeof v} values cannot be recorded`);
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
      throw new Unencodable(`${tag.slice(8, -1)} values cannot be recorded`);
    }
    if (v instanceof Uint8Array) return `{"$t":"bytes","b64":"${Buffer.from(v).toString('base64')}"}`;
    if (Array.isArray(v)) {
      const parts = [];
      for (let i = 0; i < v.length; i++) parts.push(encode(v[i], stack));
      return `[${parts.join(',')}]`;
    }
    if (v instanceof Map) {
      const parts = [...v].map(([k, x]) => `[${encode(k, stack)},${encode(x, stack)}]`);
      return `{"$t":"map","entries":[${parts.join(',')}]}`;
    }
    if (v instanceof Set) {
      const parts = [...v].map((x) => encode(x, stack)).sort();
      return `{"$t":"set","items":[${parts.join(',')}],"ordered":false}`;
    }
    const proto = Object.getPrototypeOf(v);
    const keys = Object.keys(v);
    const fields = keys.map((k) => [k, encode(v[k], stack)]);
    if (proto !== null && proto !== Object.prototype) {
      const name = v.constructor && v.constructor.name ? v.constructor.name : 'Object';
      const body = fields.map(([k, x]) => `${JSON.stringify(k)}:${x}`).join(',');
      return `{"$t":"instance","class":${JSON.stringify(name)},"fields":{${body}}}`;
    }
    if (keys.includes('$t')) {
      return `{"$t":"object","entries":[${fields.map(([k, x]) => `[${JSON.stringify(k)},${x}]`).join(',')}]}`;
    }
    return `{${fields.map(([k, x]) => `${JSON.stringify(k)}:${x}`).join(',')}}`;
  } finally {
    stack.pop();
  }
}

// ---------- source reading helpers ----------
// stripBlock removes the block that `go-anything enable` appends: the lines
// from one containing ">>> go-anything:" through the next containing "<<< go-anything:".
function stripBlock(src) {
  if (!src.includes('>>> go-anything:')) return src;
  const out = [];
  let inBlock = false;
  for (const line of src.split(/(?<=\n)/)) {
    if (!inBlock && line.includes('>>> go-anything:')) inBlock = true;
    else if (inBlock && line.includes('<<< go-anything:')) inBlock = false;
    else if (!inBlock) out.push(line);
  }
  return out.join('');
}

// blank returns src with comments and string contents replaced by spaces,
// keeping newlines and length, so offsets and line numbers still match.
function blank(src) {
  const out = src.split('');
  let i = 0;
  const n = src.length;
  const wipe = (a, b) => { for (let k = a; k < b; k++) if (out[k] !== '\n') out[k] = ' '; };
  while (i < n) {
    const c = src[i];
    const d = src[i + 1];
    if (c === '/' && d === '/') {
      let j = i;
      while (j < n && src[j] !== '\n') j++;
      wipe(i, j); i = j;
    } else if (c === '/' && d === '*') {
      let j = src.indexOf('*/', i + 2);
      j = j < 0 ? n : j + 2;
      wipe(i, j); i = j;
    } else if (c === '"' || c === "'" || c === '`') {
      let j = i + 1;
      while (j < n && src[j] !== c) { if (src[j] === '\\') j++; j++; }
      wipe(i + 1, Math.min(j, n)); i = j + 1;
    } else i++;
  }
  return out.join('');
}

function lineOf(src, offset) {
  let line = 1;
  for (let i = 0; i < offset && i < src.length; i++) if (src[i] === '\n') line++;
  return line;
}

// balanced returns the index of the bracket closing the one at src[open].
function balanced(src, open) {
  const pairs = { '(': ')', '[': ']', '{': '}' };
  const stack = [];
  for (let i = open; i < src.length; i++) {
    const c = src[i];
    if (pairs[c]) stack.push(pairs[c]);
    else if (c === ')' || c === ']' || c === '}') {
      stack.pop();
      if (stack.length === 0) return i;
    }
  }
  return -1;
}

function splitTop(text) {
  const parts = [];
  let depth = 0;
  let cur = '';
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if ('([{'.includes(c)) depth++;
    else if (')]}'.includes(c)) depth--;
    else if (c === '<') depth++;
    else if (c === '>' && text[i - 1] !== '=') depth--;
    if (c === ',' && depth === 0) { parts.push(cur); cur = ''; } else cur += c;
  }
  if (cur.trim() !== '') parts.push(cur);
  return parts.map((p) => p.trim()).filter((p) => p !== '');
}

// ---------- hints ----------
function hintOf(type) {
  let t = (type || '').trim();
  if (!t) return 'any';
  let nullable = false;
  if (t.startsWith('?')) { nullable = true; t = t.slice(1).trim(); }
  if (t.startsWith('(') && t.endsWith(')') && !t.includes('=>')) t = t.slice(1, -1).trim();
  const alts = splitUnion(t).filter((a) => {
    if (a === 'null' || a === 'undefined' || a === 'void') { nullable = true; return false; }
    return true;
  });
  if (alts.length !== 1) return 'any';
  t = alts[0];
  let base;
  let m;
  if (t.includes('=>') || /^function\b/i.test(t) || t === 'Function') base = 'function';
  else if ((m = /^(.*)\[\]$/.exec(t))) base = `list<${hintOf(m[1])}>`;
  else if ((m = /^(?:Array|ReadonlyArray)<(.*)>$/.exec(t))) base = `list<${hintOf(m[1])}>`;
  else if (/^(string|String)$/.test(t)) base = 'string';
  else if (/^(number|Number|float|double)$/.test(t)) base = 'number';
  else if (/^(int|integer)$/.test(t)) base = 'int';
  else if (/^(boolean|Boolean|bool)$/.test(t)) base = 'bool';
  else if (/^(Uint8Array|Buffer|ArrayBuffer)$/.test(t)) base = 'bytes';
  else if (/^(Record<.*>|object|Object|\{.*\})$/s.test(t)) base = 'dict';
  else base = 'any';
  return nullable && base !== 'any' ? `${base}?` : base;
}

function splitUnion(t) {
  const parts = [];
  let depth = 0;
  let cur = '';
  for (const c of t) {
    if ('([{<'.includes(c)) depth++;
    else if (')]}>'.includes(c)) depth--;
    if (c === '|' && depth === 0) { parts.push(cur.trim()); cur = ''; } else cur += c;
  }
  parts.push(cur.trim());
  return parts;
}

function literalDefault(text) {
  const t = text.trim();
  if (/^-?\d+$/.test(t)) return { json: t, hint: 'number' };
  if (/^-?(\d+\.\d*|\.\d+|\d+)(e[+-]?\d+)?$/i.test(t)) {
    const n = Number(t);
    return { json: encNumber(n), hint: 'number' };
  }
  if (/^(['"])(?:(?!\1)[^\\]|\\.)*\1$/s.test(t)) {
    try { return { json: JSON.stringify(Function(`return ${t}`)()), hint: 'string' }; } catch { /* fall through */ }
  }
  if (t === 'true' || t === 'false') return { json: t, hint: 'bool' };
  if (t === 'null') return { json: 'null', hint: 'any' };
  if (t === '[]') return { json: '[]', hint: 'list<any>' };
  if (t === '{}') return { json: '{}', hint: 'dict' };
  return null;
}

function parseJsdoc(src, declOffset) {
  const before = src.slice(0, declOffset).trimEnd();
  if (!before.endsWith('*/')) return { params: {}, returns: '' };
  const start = before.lastIndexOf('/**');
  if (start < 0) return { params: {}, returns: '' };
  const block = before.slice(start);
  const params = {};
  let returns = '';
  for (const m of block.matchAll(/@param\s+\{([^}]*)\}\s+(\[?[\w$.]+\]?(?:=[^\s\]]*)?)/g)) {
    const name = m[2].replace(/^\[/, '').replace(/[\]=].*$/, '');
    params[name] = { type: m[1], optional: m[2].startsWith('[') || m[1].trim().endsWith('=') };
  }
  const r = /@returns?\s+\{([^}]*)\}/.exec(block);
  if (r) returns = r[1];
  return { params, returns };
}

// ---------- declarations ----------
function findDeclarations(src) {
  const clean = blank(src);
  const decls = new Map();
  const add = (name, openParen, offset, isAsync, kind) => {
    if (decls.has(name)) return;
    const close = balanced(clean, openParen);
    if (close < 0) return;
    const tail = clean.slice(close + 1, close + 200);
    const rm = /^\s*:\s*([^{=;]+?)\s*(?:\{|=>)/.exec(tail);
    decls.set(name, {
      name, kind,
      offset,
      line: lineOf(src, offset),
      paramsText: src.slice(openParen + 1, close),
      returnType: rm ? rm[1] : '',
      async: isAsync,
      bodyStart: close + 1,
    });
  };
  for (const m of clean.matchAll(/^[ \t]*(?:export\s+(?:default\s+)?)?(async\s+)?function\s*(\*?)\s*([A-Za-z_$][\w$]*)\s*(?:<[^>(]*>)?\s*\(/gm)) {
    add(m[3], m.index + m[0].length - 1, m.index, !!m[1], m[2] ? 'generator' : 'function');
  }
  for (const m of clean.matchAll(/^[ \t]*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=\n]+)?=\s*(async\s+)?(?:function\s*(\*?)\s*[\w$]*\s*(?:<[^>(]*>)?\s*\(|(?:<[^>(]*>)?\s*\()/gm)) {
    add(m[1], m.index + m[0].length - 1, m.index, !!m[2], m[3] ? 'generator' : 'function');
  }
  for (const m of clean.matchAll(/^[ \t]*(?:module\.)?exports\.([A-Za-z_$][\w$]*)\s*=\s*(async\s+)?(?:function\s*(\*?)\s*[\w$]*\s*\(|\()/gm)) {
    add(m[1], m.index + m[0].length - 1, m.index, !!m[2], m[3] ? 'generator' : 'function');
  }
  return { decls, clean };
}

function singleArrowParam(clean) {
  const out = new Map();
  for (const m of clean.matchAll(/^[ \t]*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(async\s+)?([A-Za-z_$][\w$]*)\s*=>/gm)) {
    out.set(m[1], { name: m[1], kind: 'function', offset: m.index, line: 0, paramsText: m[3], returnType: '', async: !!m[2], bodyStart: m.index + m[0].length });
  }
  return out;
}

function parseParam(piece, i, jsdoc) {
  let text = piece;
  let rest = false;
  if (text.startsWith('...')) { rest = true; text = text.slice(3); }
  let name;
  let destructured = false;
  const nm = /^([A-Za-z_$][\w$]*)/.exec(text);
  if (nm) name = nm[1];
  else { name = `arg${i}`; destructured = true; }
  let tail = nm ? text.slice(nm[0].length) : '';
  let optional = false;
  if (tail.startsWith('?')) { optional = true; tail = tail.slice(1); }
  let annotation = '';
  let def = null;
  if (!nm) {
    const close = balanced(text, 0);
    tail = close >= 0 ? text.slice(close + 1) : '';
  }
  const parts = splitDefault(tail);
  if (parts.def !== null) { def = parts.def; }
  const am = /^\s*:\s*(.*)$/s.exec(parts.head);
  if (am) annotation = am[1].trim();
  const doc = jsdoc.params[name];
  let hint = 'any';
  let native = '';
  if (annotation) { hint = hintOf(annotation); native = annotation; }
  else if (doc) { hint = hintOf(doc.type); native = doc.type; if (doc.optional) optional = true; }
  let defJSON = 'null';
  let hasDefault = false;
  if (def !== null) {
    optional = true;
    const lit = literalDefault(def);
    if (lit) { defJSON = lit.json; hasDefault = true; if (hint === 'any') hint = lit.hint; }
  }
  if (destructured && hint === 'any') hint = 'dict';
  return { name, hint, native, optional, default: defJSON, hasDefault, out: false, rest, destructured };
}

function splitDefault(tail) {
  let depth = 0;
  for (let i = 0; i < tail.length; i++) {
    const c = tail[i];
    if ('([{<'.includes(c)) depth++;
    else if (')]}'.includes(c) || (c === '>' && tail[i - 1] !== '=')) depth--;
    else if (c === '=' && depth === 0 && tail[i + 1] !== '>') return { head: tail.slice(0, i), def: tail.slice(i + 1).trim() };
  }
  return { head: tail, def: null };
}

const CALLBACK_NAME = /^(cb|callback|fn|func|handler|listener|predicate|iteratee|reducer|mapper|comparator|done|next|onerror|on[A-Z]\w*)$/;

function analyzeBody(body, params) {
  const clean = blank(body);
  const mutates = [];
  for (const p of params) {
    if (!/^(list|dict|any)/.test(p.hint)) continue;
    const n = p.name.replace(/\$/g, '\\$');
    const re = new RegExp(`\\b${n}\\.(push|pop|shift|unshift|splice|sort|reverse|fill|copyWithin|set|add|delete|clear)\\(|\\b${n}(\\[[^\\]]*\\]|\\.[\\w$]+)\\s*(=(?!=)|\\+=|-=|\\+\\+|--)`);
    if (re.test(clean)) mutates.push(p.name);
  }
  const prints = /\bconsole\.(log|info|debug|table|dir)\s*\(|\bprocess\.stdout\.write\s*\(/.test(clean);
  const throws = [];
  const rawClean = clean;
  for (const m of rawClean.matchAll(/\bthrow\s+(?:new\s+)?([A-Za-z_$][\w$.]*)\s*\(/g)) {
    const type = m[1].split('.').pop();
    throws.push({ type, line: lineOf(body, m.index) - 1 });
  }
  return { mutates, prints, throws, readsEnv: /\bprocess\.env\b/.test(clean) };
}

// ---------- module loading ----------
function moduleKind(file, src) {
  const ext = path.extname(file);
  if (ext === '.cjs' || ext === '.cts') return 'cjs';
  if (ext === '.mjs' || ext === '.mts' || ext === '.ts') {
    return /^\s*(module\.exports|exports\.)/m.test(src) && !/^\s*export\s/m.test(src) ? 'cjs' : 'esm';
  }
  if (/^\s*(export\s|import\s[^(])/m.test(src)) return 'esm';
  if (/\bmodule\.exports\b|\bexports\.[A-Za-z_$]/.test(src)) return 'cjs';
  let dir = path.dirname(file);
  for (;;) {
    try {
      const pkg = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
      return pkg.type === 'module' ? 'esm' : 'cjs';
    } catch { /* keep walking */ }
    const up = path.dirname(dir);
    if (up === dir) return 'cjs';
    dir = up;
  }
}

async function loadTable(file, kind) {
  // Module top-level output must not reach the protocol on stdout.
  process.stdout.write = process.stderr.write.bind(process.stderr);
  let ns;
  try {
    ns = await import(pathToFileURL(file).href);
  } finally {
    process.stdout.write = realWrite;
  }
  let holder = ns;
  const table = {};
  if (kind === 'cjs' && ns.default && (typeof ns.default === 'object' || typeof ns.default === 'function')) {
    holder = ns.default;
    for (const k of Object.keys(ns.default)) table[k] = ns.default[k];
    if (typeof ns.default === 'function') {
      // module.exports = function () {}: the function itself is the export.
      table[exportNameOf(file, ns.default)] = ns.default;
    }
  }
  for (const k of Object.keys(ns)) if (k !== 'default' && k !== 'module.exports') table[k] = ns[k];
  return { table, holder };
}

function cleanReason(s) { return s; }

// exportNameOf names a module.exports function: its own name when it has one,
// else the file name (the directory name for index files).
function exportNameOf(file, fn) {
  const own = fn.name && /^[A-Za-z_$][\w$]*$/.test(fn.name) && fn.name !== 'default' ? fn.name : '';
  if (own) return own;
  let base = path.basename(file, path.extname(file));
  if (base === 'index') base = path.basename(path.dirname(file));
  base = base.replace(/[^\w$]/g, '_');
  return /^[A-Za-z_$]/.test(base) ? base : `_${base}`;
}

// usedAsOptional reports a parameter the body treats as possibly missing:
// name?.x, name ?? y, name === undefined, name == null, typeof name === 'undefined', { ...name }.
function usedAsOptional(text, name) {
  const n = name.replace(/\$/g, '\\$');
  const re = new RegExp(`(?:\\b${n}\\s*(?:\\?\\.|\\?\\?|[!=]==?\\s*(?:undefined|null)\\b)|\\b(?:undefined|null)\\s*[!=]==?\\s*${n}\\b|typeof\\s+${n}\\s*[!=]==?\\s*['"]undefined['"]|\\{[^{}]*\\.\\.\\.${n}\\b|\\b${n}\\s*=\\s*${n}\\s*\\|\\|)`);
  return re.test(blank(text));
}

async function discover(file, repo) {
  const src = stripBlock(fs.readFileSync(file, 'utf8'));
  const kind = moduleKind(file, src);
  const { decls, clean } = findDeclarations(src);
  const arrows = singleArrowParam(clean);
  const { table } = await loadTable(file, kind);
  const rel = path.relative(repo, file).split(path.sep).join('/');
  const exports = [];
  const kept = [];
  for (const name of Object.keys(table).sort()) {
    const fn = table[name];
    if (typeof fn !== 'function') continue;
    const decl = decls.get(name) || arrows.get(name);
    const text = Function.prototype.toString.call(fn);
    if (/^class\b/.test(text)) { kept.push({ name, reason: 'class export: instances are not supported' }); continue; }
    let line = decl && decl.line ? decl.line : 1;
    let paramsText;
    let returnType = '';
    let jsdoc = { params: {}, returns: '' };
    if (decl) {
      paramsText = decl.paramsText;
      returnType = decl.returnType;
      jsdoc = parseJsdoc(src, decl.offset);
      if (!decl.line) line = lineOf(src, decl.offset);
    } else {
      const open = text.indexOf('(');
      const arrow = /^(?:async\s+)?([A-Za-z_$][\w$]*)\s*=>/.exec(text);
      if (arrow) paramsText = arrow[1];
      else if (open >= 0) paramsText = text.slice(open + 1, balanced(text, open));
      else paramsText = '';
    }
    const pieces = splitTop(paramsText);
    const params = pieces.map((p, i) => parseParam(p, i, jsdoc));
    for (const p of params) {
      if (!p.optional && !p.destructured && usedAsOptional(text.slice(text.indexOf(')') + 1), p.name)) p.optional = true;
      // A left-out argument is undefined in JavaScript, which is not null.
      if (p.optional && !p.hasDefault) p.default = '{"$t":"undefined"}';
    }
    const isGen = (decl && decl.kind === 'generator') || /^(async\s+)?function\s*\*/.test(text);
    const body = text;
    const info = analyzeBody(body, params);
    const cb = params.find((p) => p.hint === 'function' || CALLBACK_NAME.test(p.name));
    if (isGen) { kept.push({ name, reason: 'returns a generator' }); continue; }
    if (params.some((p) => p.rest)) { kept.push({ name, reason: 'takes rest parameters' }); continue; }
    if (cb) { kept.push({ name, reason: `takes a callback (${cb.name})` }); continue; }
    if (info.readsEnv) { kept.push({ name, reason: 'reads the environment (process.env)' }); continue; }
    const isAsync = (decl ? decl.async : false) || fn.constructor.name === 'AsyncFunction';
    exports.push({
      name, owner: '', file: rel, line,
      params: params.map(({ rest, destructured, hasDefault, ...p }) => ({ ...p, default: JSON.parse(p.default) })),
      returns_hint: hintOf(returnType || jsdoc.returns),
      throws: info.throws.map((t) => ({ type: t.type, line: line + t.line })),
      mutates: info.mutates, prints: info.prints, async: isAsync,
    });
  }
  exports.sort((a, b) => a.line - b.line || (a.name < b.name ? -1 : 1));
  kept.sort((a, b) => (a.name < b.name ? -1 : 1));
  return { module_kind: kind, exports, kept: kept.map((k) => ({ name: k.name, reason: cleanReason(k.reason) })) };
}

// ---------- scan ----------
function scanOne(repo, rel) {
  const file = path.join(repo, rel);
  const src = stripBlock(fs.readFileSync(file, 'utf8'));
  const clean = blank(src);
  const local = new Set();
  const external = new Set();
  const specs = [];
  for (const m of src.matchAll(/(?:^|[;\s])(?:import|export)\s[^'"`;]*?\sfrom\s*['"]([^'"]+)['"]/g)) specs.push(m[1]);
  for (const m of src.matchAll(/(?:^|[;\s])import\s*['"]([^'"]+)['"]/g)) specs.push(m[1]);
  for (const m of clean.matchAll(/\b(?:require|import)\s*\(\s*(['"])/g)) {
    const m2 = /^\s*(['"])([^'"]+)\1/.exec(src.slice(m.index + m[0].length - 1));
    if (m2) specs.push(m2[2]);
  }
  for (const s of specs) {
    if (s.startsWith('.') || s.startsWith('/')) {
      const base = path.resolve(path.dirname(file), s);
      const cands = ['', '.js', '.mjs', '.cjs', '.ts', '.mts', '.json', '/index.js', '/index.ts'];
      const hit = cands.map((e) => base + e).find((c) => fs.existsSync(c) && fs.statSync(c).isFile());
      const r = hit ? path.relative(repo, hit).split(path.sep).join('/') : null;
      if (r && !r.startsWith('..')) local.add(r);
    } else if (s.startsWith('node:')) external.add(s);
    else external.add(s.startsWith('@') ? s.split('/').slice(0, 2).join('/') : s.split('/')[0]);
  }
  const risks = [];
  if (/\bMath\.random\s*\(/.test(clean)) risks.push('randomness');
  if (/\bDate\.now\s*\(|\bnew\s+Date\s*\(\s*\)/.test(clean)) risks.push('clock');
  if (/\bprocess\.env\b/.test(clean)) risks.push('environment');
  if (/\bprocess\.argv\b/.test(clean)) risks.push('reads process.argv');
  if (/\bconsole\.(log|info|table)\s*\(|\bprocess\.stdout\.write\s*\(/.test(clean)) risks.push('writes to stdout');
  if (/child_process|\bexecSync\b|\bspawn\s*\(/.test(src)) risks.push('subprocess');
  if (/\bfetch\s*\(|node:https?|from\s+['"]https?['"]|require\(['"]https?['"]\)/.test(src)) risks.push('network');
  if (/node:fs|from\s+['"]fs['"]|require\(['"]fs['"]\)/.test(src)) risks.push('filesystem');
  return {
    unit: rel, size: src.length, lines: src.split('\n').length,
    imports: { local: [...local].sort(), external: [...external].sort() },
    regex: /new\s+RegExp\s*\(|\.(test|exec|match|matchAll)\s*\(|\.replace(All)?\s*\(\s*\//.test(clean),
    env_reads: (clean.match(/\bprocess\.env\b/g) || []).length,
    risks,
  };
}

// ---------- execution ----------
function errInfo(e) {
  if (e === null || e === undefined) return { type: String(e), message: '' };
  if (typeof e === 'object' || typeof e === 'function') {
    const type = e.constructor && e.constructor.name ? e.constructor.name : 'Object';
    return { type, message: typeof e.message === 'string' ? e.message : String(e) };
  }
  return { type: typeof e === 'string' ? 'String' : typeof e === 'number' ? 'Number' : 'Object', message: String(e) };
}

class Drop extends Error {}

const TIMED_OUT = Symbol('timed out');

// callLimitMs is the per-call time limit: GO_ANYTHING_CALL_TIMEOUT seconds, 5 by default, 0 for none.
function callLimitMs() {
  const raw = process.env.GO_ANYTHING_CALL_TIMEOUT;
  const secs = raw === undefined || raw === '' ? 5 : Number(raw);
  return Number.isFinite(secs) && secs >= 0 ? Math.round(secs * 1000) : 5000;
}

// withTimer waits for a promise, but not longer than limit milliseconds (0 waits for ever).
function withTimer(promise, limit) {
  if (limit <= 0) return promise;
  let timer;
  const clock = new Promise((_, reject) => { timer = setTimeout(() => reject(TIMED_OUT), limit); });
  return Promise.race([promise, clock]).finally(() => clearTimeout(timer));
}

async function execute(ctx, name, rawArgs) {
  const fn = ctx.table[name];
  if (typeof fn !== 'function') throw new Drop(`${name} is not an exported function`);
  const args = rawArgs.map(decode);
  resetRandom();
  let out = '';
  process.stdout.write = (chunk, enc, cb) => {
    out += typeof chunk === 'string' ? chunk : Buffer.from(chunk).toString('utf8');
    if (typeof enc === 'function') enc();
    else if (typeof cb === 'function') cb();
    return true;
  };
  let result;
  let thrown = null;
  const limit = callLimitMs();
  try {
    result = limit > 0 ? vm.runInNewContext('fn.apply(holder, args)', { fn, holder: ctx.holder, args }, { timeout: limit }) : fn.apply(ctx.holder, args);
    if (result && typeof result.then === 'function') result = await withTimer(result, limit);
  } catch (e) {
    if (e && (e.code === 'ERR_SCRIPT_EXECUTION_TIMEOUT' || e === TIMED_OUT)) throw new Drop(`the call did not finish in ${limit / 1000}s (GO_ANYTHING_CALL_TIMEOUT)`);
    thrown = { e };
  } finally {
    process.stdout.write = realWrite;
  }
  let argsAfter;
  try {
    argsAfter = args.map((a) => encode(a));
  } catch (e) { throw new Drop(`arguments after the call: ${e.message}`); }
  let res;
  if (thrown) {
    const { type, message } = errInfo(thrown.e);
    res = `{"err":{"type":${JSON.stringify(type)},"message":${JSON.stringify(message.isWellFormed() ? message : message.toWellFormed())}}}`;
  } else {
    try { res = `{"ok":${encode(result)}}`; } catch (e) { throw new Drop(`result: ${e.message}`); }
  }
  if (!out.isWellFormed()) throw new Drop('stdout is not valid UTF-8');
  return { res, argsAfter, out };
}

async function load(unit) {
  const src = stripBlock(fs.readFileSync(unit, 'utf8'));
  const kind = moduleKind(unit, src);
  const { table, holder } = await loadTable(unit, kind);
  return { table, holder };
}

async function cmdRecord(unit, inFile, outFile) {
  const ctx = await load(unit);
  const lines = fs.readFileSync(inFile, 'utf8').split('\n').filter((l) => l.trim() !== '');
  const out = [];
  for (const line of lines) {
    const req = JSON.parse(line);
    try {
      const r = await execute(ctx, req.fn, req.args);
      out.push(`{"result":${r.res},"args_after":[${r.argsAfter.join(',')}],"stdout":${JSON.stringify(r.out)}}`);
    } catch (e) {
      if (!(e instanceof Drop)) throw e;
      out.push(`{"drop":${JSON.stringify(e.message)}}`);
    }
  }
  fs.writeFileSync(outFile, out.length ? `${out.join('\n')}\n` : '');
}

async function cmdServe(unit) {
  const ctx = await load(unit);
  const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
  const write = (s) => realWrite(`${s}\n`);
  for await (const line of rl) {
    if (line.trim() === '') continue;
    let req;
    try { req = JSON.parse(line); } catch (e) {
      write(`{"id":null,"result":{"err":{"type":"BadRequest","message":${JSON.stringify(e.message)}}},"panic":"","args_after":[],"stdout":""}`);
      continue;
    }
    const id = JSON.stringify(req.id ?? null);
    if (req.fn === '__exports') {
      const names = Object.keys(ctx.table).filter((k) => typeof ctx.table[k] === 'function').sort();
      write(`{"id":${id},"result":{"ok":${encode(names)}},"panic":"","args_after":[],"stdout":""}`);
      continue;
    }
    try {
      const r = await execute(ctx, req.fn, req.args || []);
      write(`{"id":${id},"result":${r.res},"panic":"","args_after":[${r.argsAfter.join(',')}],"stdout":${JSON.stringify(r.out)}}`);
    } catch (e) {
      if (!(e instanceof Drop)) throw e;
      write(`{"id":${id},"result":{"err":{"type":"Unencodable","message":${JSON.stringify(e.message)}}},"panic":"","args_after":[],"stdout":""}`);
    }
  }
}

// bench times the recorded calls against the original in process, then through
// the enable shim to the Go worker. Output goes to the real stdout as one JSON line.
async function cmdBench(unit, casesFile, shimPath, passes) {
  const ctx = await load(unit);
  const shim = await import(pathToFileURL(shimPath).href);
  const calls = [];
  for (const line of fs.readFileSync(casesFile, 'utf8').split('\n')) {
    if (line.trim() === '') continue;
    const c = JSON.parse(line);
    if (typeof ctx.table[c.fn] === 'function') calls.push({ fn: c.fn, args: c.args });
  }
  const timed = (run) => {
    const sets = calls.map((c) => c.args.map(decode)); // fresh arguments: calls may mutate them
    process.stdout.write = () => true;
    const t0 = process.hrtime.bigint();
    for (let i = 0; i < calls.length; i++) {
      try {
        const r = run(calls[i].fn, sets[i]);
        if (r && typeof r.then === 'function') r.catch(() => {});
      } catch { /* an error is an outcome too */ }
    }
    const took = process.hrtime.bigint() - t0;
    process.stdout.write = realWrite;
    return took;
  };
  const original = (fn, args) => ctx.table[fn].apply(ctx.holder, args);
  const viaShim = (fn, args) => shim.__gaCallGo(fn, args);
  timed(original);
  timed(viaShim);
  let a = 0n;
  let b = 0n;
  for (let p = 0; p < passes; p++) {
    a += timed(original);
    b += timed(viaShim);
  }
  realWrite(`${JSON.stringify({ calls: calls.length, passes, original_ns: Number(a), shim_ns: Number(b) })}\n`);
}

async function main() {
  const [cmd, ...args] = process.argv.slice(2);
  pinClock();
  switch (cmd) {
    case 'exports': {
      const [unit, repo] = args;
      const r = await discover(path.resolve(unit), path.resolve(repo || path.dirname(unit)));
      process.stdout.write(`${JSON.stringify(r)}\n`);
      break;
    }
    case 'record': await cmdRecord(path.resolve(args[0]), args[1], args[2]); break;
    case 'serve': await cmdServe(path.resolve(args[0])); break;
    case 'bench': await cmdBench(path.resolve(args[0]), args[1], path.resolve(args[2]), Math.max(1, Number(args[3]) || 3)); break;
    case 'scan': {
      const repo = path.resolve(args[0]);
      const units = fs.readFileSync(0, 'utf8').split('\n').filter((l) => l.trim() !== '');
      const result = [];
      for (const rel of units) {
        try {
          const s = scanOne(repo, rel);
          let ex = { module_kind: '', exports: [], kept: [] };
          let error = '';
          try { ex = await discover(path.join(repo, rel), repo); } catch (e) { error = String(e.message || e).split('\n')[0]; }
          result.push({ ...s, module_kind: ex.module_kind, exports: ex.exports, kept: ex.kept, error });
        } catch (e) {
          result.push({ unit: rel, error: String(e.message || e).split('\n')[0], exports: [], kept: [], imports: { local: [], external: [] }, risks: [] });
        }
      }
      process.stdout.write(`${JSON.stringify(result)}\n`);
      break;
    }
    default:
      process.stderr.write(`unknown subcommand ${cmd}\n`);
      process.exit(2);
  }
}

export { encode, Unencodable };

// capture.mjs imports this file for its codec and must not start a command.
if (process.env.GO_ANYTHING_CAPTURE_CHILD !== '1') {
  main().catch((e) => {
    process.stderr.write(`${e && e.stack ? e.stack : e}\n`);
    process.exit(1);
  });
}
