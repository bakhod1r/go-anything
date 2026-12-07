// go-anything capture preload for Node.js. It is loaded with --import into every
// Node process a test command starts. It wraps the exports of one unit in memory
// and appends each call, as an input line, to GO_ANYTHING_CAPTURE_OUT. No file
// of the original is changed.
import fs from 'node:fs';
import Module, { register } from 'node:module';
import { pathToFileURL, fileURLToPath } from 'node:url';

const unit = process.env.GO_ANYTHING_CAPTURE_UNIT || '';
const names = (process.env.GO_ANYTHING_CAPTURE_EXPORTS || '').split(',').filter(Boolean);
const out = process.env.GO_ANYTHING_CAPTURE_OUT || '';
const { encode } = await import('./driver.mjs');

function record(name, args) {
  try {
    const enc = args.map((a) => encode(a));
    fs.appendFileSync(out, `{"fn":${JSON.stringify(name)},"args":[${enc.join(',')}]}\n`);
  } catch {
    // an argument that cannot be recorded is skipped, never fatal
  }
}

function wrap(name, fn) {
  if (typeof fn !== 'function') return fn;
  const wrapped = function (...args) {
    record(name, args);
    return fn.apply(this, args);
  };
  Object.defineProperty(wrapped, 'name', { value: fn.name });
  return wrapped;
}

globalThis.__goAnythingWrap = wrap;

if (unit && names.length > 0 && out) {
  register(pathToFileURL(fileURLToPath(new URL('./capture_hooks.mjs', import.meta.url))).href, {
    parentURL: import.meta.url,
    data: { unit, names },
  });
  const origLoad = Module._load;
  Module._load = function (request, parent, isMain) {
    const exp = origLoad.apply(this, arguments);
    try {
      if (exp && typeof exp === 'object' && Module._resolveFilename(request, parent, isMain) === unit) {
        for (const n of names) {
          if (typeof exp[n] === 'function' && !exp[n].__goAnythingWrapped) {
            exp[n] = wrap(n, exp[n]);
            exp[n].__goAnythingWrapped = true;
          }
        }
      }
    } catch {
      // resolution failures belong to the original code, not to capture
    }
    return exp;
  };
}
