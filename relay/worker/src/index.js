// S71 Relay as a Cloudflare Worker (free plan). The same job as relay/main.go: phones send sealed
// messages, the hub picks them up and answers. The hub stays connected over a WebSocket that the
// Durable Object lets "hibernate", so an idle connection costs nothing.
//
// Phones:  POST /v1/send   (a sealed message; the answer is the hub's sealed reply)
// The hub: GET  /v1/hub/ws (WebSocket, "Authorization: Bearer <RELAY_TOKEN>")
//          messages: {"type":"job","id","body"} to the hub, {"type":"reply","id","body"} back,
//          and "ping"/"pong", answered without waking the object.
// Anyone:  GET  /healthz

const MAX_BODY = 64 << 10;
const WAIT_REPLY = 55_000;
const SENDS_PER_IP = 60; // a minute

function json(status, obj) {
  return new Response(JSON.stringify(obj), { status, headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' } });
}

function sameToken(a, b) {
  if (typeof a !== 'string' || typeof b !== 'string' || a.length !== b.length) return false;
  let d = 0;
  for (let i = 0; i < a.length; i++) d |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return d === 0;
}

export default {
  async fetch(req, env) {
    if (!env.RELAY_TOKEN || env.RELAY_TOKEN.length < 24) return json(500, { error: 'set the RELAY_TOKEN secret (24 characters or more)' });
    const stub = env.RELAY.get(env.RELAY.idFromName('relay'));
    return stub.fetch(req);
  },
};

export class Relay {
  constructor(ctx, env) {
    this.ctx = ctx;
    this.env = env;
    this.waiting = new Map(); // job id -> resolve
    this.rate = new Map();
    // the hub's keep-alive, answered by Cloudflare without waking this object
    ctx.setWebSocketAutoResponse(new WebSocketRequestResponsePair('ping', 'pong'));
  }

  hub() {
    const all = this.ctx.getWebSockets('hub');
    return all.length ? all[all.length - 1] : null; // the newest, if the hub reconnected
  }

  allow(ip) {
    const now = Date.now();
    let b = this.rate.get(ip);
    if (!b || now > b.reset) {
      if (this.rate.size > 10000) this.rate.clear();
      b = { n: 0, reset: now + 60_000 };
      this.rate.set(ip, b);
    }
    b.n++;
    return b.n <= SENDS_PER_IP;
  }

  async fetch(req) {
    const url = new URL(req.url);
    if (req.method === 'GET' && url.pathname === '/healthz') return json(200, { ok: true, hub: !!this.hub() });
    if (req.method === 'GET' && url.pathname === '/v1/hub/ws') return this.connect(req);
    if (req.method === 'POST' && url.pathname === '/v1/send') return this.send(req);
    return json(404, { error: 'not found' });
  }

  connect(req) {
    const auth = req.headers.get('Authorization') || '';
    if (!auth.startsWith('Bearer ') || !sameToken(auth.slice(7), this.env.RELAY_TOKEN)) return json(401, { error: 'wrong relay token' });
    if (req.headers.get('Upgrade') !== 'websocket') return json(426, { error: 'needs a WebSocket' });
    const [client, server] = Object.values(new WebSocketPair());
    for (const old of this.ctx.getWebSockets('hub')) {
      try { old.close(1000, 'the hub connected again'); } catch (_) { /* already gone */ }
    }
    this.ctx.acceptWebSocket(server, ['hub']);
    return new Response(null, { status: 101, webSocket: client });
  }

  async send(req) {
    if (!this.allow(req.headers.get('CF-Connecting-IP') || 'unknown')) return json(429, { error: 'too many requests: wait a minute' });
    const text = await req.text();
    if (text.length > MAX_BODY) return json(413, { error: 'too big' });
    let body;
    try { body = JSON.parse(text); } catch (_) { return json(400, { error: 'bad request' }); }
    const ws = this.hub();
    if (!ws) return json(503, { error: "the hub isn't connected to the relay" });
    if (this.waiting.size >= 100) return json(503, { error: 'the relay is busy: try again' });
    const id = crypto.randomUUID().replace(/-/g, '');
    const reply = new Promise((resolve) => {
      this.waiting.set(id, resolve);
      setTimeout(() => resolve(null), WAIT_REPLY);
    });
    try {
      ws.send(JSON.stringify({ type: 'job', id, body }));
    } catch (_) {
      this.waiting.delete(id);
      return json(503, { error: "the hub isn't connected to the relay" });
    }
    const out = await reply;
    this.waiting.delete(id);
    if (out == null) return json(504, { error: "the hub didn't answer in time" });
    return json(200, out);
  }

  async webSocketMessage(ws, msg) {
    if (typeof msg !== 'string' || msg.length > MAX_BODY + 1024) return;
    let m;
    try { m = JSON.parse(msg); } catch (_) { return; }
    if (m && m.type === 'reply' && typeof m.id === 'string') {
      const resolve = this.waiting.get(m.id);
      if (resolve) { this.waiting.delete(m.id); resolve(m.body); }
    }
  }

  async webSocketClose(ws, code) {
    try { ws.close(code === 1005 ? 1000 : code, 'bye'); } catch (_) { /* closed */ }
  }

  async webSocketError() {}
}
