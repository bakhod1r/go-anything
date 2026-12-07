'use strict';

const http = require('http');
const { slugify } = require('./slug');
const { orderTotal } = require('./order');

const webhook = process.env.WEBHOOK_URL;
if (!webhook) {
  console.error('WEBHOOK_URL is required');
  process.exit(1);
}

// A tiny router with the shape of express, so the fixture needs no packages.
const routes = [];
const app = {
  get: (path, handler) => routes.push(['GET', path, handler]),
  post: (path, handler) => routes.push(['POST', path, handler]),
};

function notify(payload) {
  return new Promise((resolve) => {
    const url = new URL('/order', webhook);
    const req = http.request(url, { method: 'POST', headers: { 'Content-Type': 'application/json' } }, (res) => {
      res.resume();
      res.on('end', resolve);
    });
    req.on('error', resolve);
    req.end(JSON.stringify(payload));
  });
}

app.get('/health', (req, res) => res.json({ ok: true }));
app.get('/slug/:text', (req, res) => res.json({ slug: slugify(req.params.text) }));
app.post('/order', async (req, res) => {
  let total;
  try {
    total = orderTotal(req.body.item, req.body.qty);
  } catch (err) {
    return res.json({ error: err.message }, 400);
  }
  await notify({ item: req.body.item, qty: req.body.qty, total });
  return res.json({ total }, 201);
});

function match(method, pathname) {
  for (const [m, pattern, handler] of routes) {
    if (m !== method) continue;
    const want = pattern.split('/');
    const got = pathname.split('/');
    if (want.length !== got.length) continue;
    const params = {};
    let ok = true;
    want.forEach((seg, i) => {
      if (seg.startsWith(':')) params[seg.slice(1)] = decodeURIComponent(got[i]);
      else if (seg !== got[i]) ok = false;
    });
    if (ok) return { handler, params };
  }
  return null;
}

const server = http.createServer((req, res) => {
  const chunks = [];
  req.on('data', (c) => chunks.push(c));
  req.on('end', async () => {
    const send = (body, status = 200) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(body));
    };
    const found = match(req.method, new URL(req.url, 'http://x').pathname);
    if (!found) return send({ error: 'not found' }, 404);
    let body = {};
    try {
      body = chunks.length ? JSON.parse(Buffer.concat(chunks).toString()) : {};
    } catch (err) {
      return send({ error: 'bad json' }, 400);
    }
    await found.handler({ params: found.params, body }, { json: send });
  });
});

server.listen(Number(process.env.PORT || 3000), '127.0.0.1');
