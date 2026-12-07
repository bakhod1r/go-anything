// Module customization hooks used by capture.mjs. They rewrite the source of one
// unit while it loads, so its exported functions are the wrapped ones.
import { fileURLToPath } from 'node:url';

let target = '';
let exported = [];

export function initialize(data) {
  target = data.unit;
  exported = data.names;
}

const escape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

export function transform(src, names) {
  let out = src;
  const wrapped = [];
  for (const n of names) {
    const fn = new RegExp(`^(\\s*)export\\s+((?:async\\s+)?function\\b\\s*\\*?\\s*${escape(n)}\\b)`, 'm');
    const decl = new RegExp(`^(\\s*)export\\s+((?:const|let|var)\\s+${escape(n)}\\b)`, 'm');
    if (fn.test(out)) out = out.replace(fn, '$1$2');
    else if (decl.test(out)) out = out.replace(decl, '$1$2');
    else continue;
    wrapped.push(n);
  }
  if (wrapped.length === 0) return src;
  const lines = wrapped.map((n, i) => `const __ga_w${i} = globalThis.__goAnythingWrap(${JSON.stringify(n)}, ${n});`);
  const list = wrapped.map((n, i) => `__ga_w${i} as ${n}`).join(', ');
  return `${out}\n${lines.join('\n')}\nexport { ${list} };\n`;
}

export async function load(url, context, nextLoad) {
  const result = await nextLoad(url, context);
  if (!url.startsWith('file:') || result.source == null || result.format === 'commonjs') return result;
  let file = '';
  try { file = fileURLToPath(url); } catch { return result; }
  if (file !== target) return result;
  return { ...result, source: transform(String(result.source), exported) };
}
