'use strict';
// Live updates. One WebSocket to each Unraid, shared by every page that's open, and server-sent
// events from here to the pages. Unraid only measures while someone listens, so a subscription ends
// when the last page that shows it is gone. Nothing depends on this: a page is told every few seconds
// which topics are live, and asks for the rest itself, as it did before.
const { OPS, endpoint } = require('./unraid');

const PING = 15e3, GONE = 40e3; // ask after the connection, and give up on it
const IDLE = 5e3; // keep a topic this long after its last page
const WAITS = [1e3, 2e3, 5e3, 15e3, 60e3]; // before connecting again

const TOPICS = {
  metrics: {
    ops: ['LiveCpu', 'LiveMemory', 'LiveNetwork'], every: 1000, quiet: 10e3, latest: true,
    take(now, d) {
      if (d.systemMetricsCpu) now.cpu = d.systemMetricsCpu;
      if (d.systemMetricsMemory) now.memory = d.systemMetricsMemory;
      if (d.systemMetricsNetwork) now.network = d.systemMetricsNetwork;
      return now;
    },
  },
  stats: { ops: ['Stats'], every: 2000, quiet: 15e3, latest: true, take: (now, d) => { now[d.dockerContainerStats.id] = d.dockerContainerStats; return now; } },
  // These two are silent until something happens.
  notify: { ops: ['LiveNotify'], every: 300, take: (now, d) => d.notificationsOverview },
  log: {
    ops: ['LiveLog'], every: 200,
    // New lines come without a count. With one it's the end of the file: the page then reads it again.
    take: (now, { logFile: f }) => (f.totalLines || now.reload ? { reload: true } : { add: ((now.add || '') + f.content).slice(-500e3) }),
  },
};

class Live {
  constructor(client) { Object.assign(this, { client, subs: new Map(), feeds: new Map(), n: 0, tries: 0, heard: 0, ws: null, ready: false, retry: null }); }

  get up() { return this.ready && Date.now() - this.heard < GONE; }

  // on: { start, data, fail }. Gives a function that ends it.
  subscribe(op, variables, on) {
    const id = String(++this.n);
    this.subs.set(id, { op, variables, on });
    if (this.ready) this.start(id); else this.connect();
    return () => {
      this.subs.delete(id);
      this.send({ id, type: 'complete' });
      if (!this.subs.size) this.close();
    };
  }

  send(m) { if (this.ready) try { this.ws.send(JSON.stringify(m)); } catch (_) {} }
  start(id) { const { op, variables, on } = this.subs.get(id); on.start(); this.send({ id, type: 'subscribe', payload: { operationName: op, query: OPS[op], variables } }); }

  connect() {
    if (this.ws || this.retry || !this.subs.size) return;
    let ws;
    try { ws = new WebSocket(endpoint(this.client.server).replace(/^http/i, 'ws'), 'graphql-transport-ws'); } catch (_) { return this.again(); } // no WebSocket before Node 22
    this.ws = ws;
    this.heard = Date.now();
    const since = Date.now();
    const gone = () => {
      if (this.ws !== ws) return;
      if (Date.now() - since > 60e3) this.tries = 0; // it did work
      this.close();
      this.again();
    };
    this.ping = setInterval(() => { if (Date.now() - this.heard > GONE) gone(); else this.send({ type: 'ping' }); }, PING);
    ws.onopen = () => ws.send(JSON.stringify({ type: 'connection_init', payload: { 'x-api-key': this.client.keyFor('Stats') } }));
    ws.onclose = ws.onerror = gone;
    ws.onmessage = (ev) => {
      if (this.ws !== ws) return;
      let m; try { m = JSON.parse(ev.data); } catch (_) { return; }
      this.heard = Date.now();
      if (m.type === 'connection_ack') { this.ready = true; for (const id of this.subs.keys()) this.start(id); }
      else if (m.type === 'ping') this.send({ type: 'pong' });
      const sub = this.subs.get(m.id);
      if (!sub) return;
      if (m.type === 'next' && m.payload?.data) { this.tries = 0; sub.on.data(m.payload.data); }
      else sub.on.fail(); // an API without it, a key that may not, or the end of it
    };
  }

  again() {
    if (!this.subs.size || this.retry) return;
    this.retry = setTimeout(() => { this.retry = null; this.connect(); }, WAITS[Math.min(this.tries++, WAITS.length - 1)]);
  }

  close() {
    clearInterval(this.ping);
    clearTimeout(this.retry);
    const ws = this.ws;
    Object.assign(this, { ws: null, ready: false, retry: null });
    try { ws?.close(); } catch (_) {}
  }

  // The feed of a topic, made for the first page and gone with the last.
  feed(name, arg) {
    const key = `${name} ${arg || ''}`;
    let f = this.feeds.get(key);
    if (!f) this.feeds.set(key, f = new Feed(this, name, arg, () => this.feeds.delete(key)));
    return f;
  }

  // For when the server's address or key changes: the pages connect again by themselves.
  stop() { for (const f of [...this.feeds.values()]) for (const p of [...f.pages]) p.end(); }
}

class Feed {
  constructor(live, name, arg, gone) {
    const t = TOPICS[name];
    Object.assign(this, { live, name, t, gone, pages: new Set(), now: {}, last: {}, failed: false, timer: null });
    this.stops = t.ops.map((op) => live.subscribe(op, arg && { path: arg }, {
      data: (d) => { this.last[op] = Date.now(); this.now = t.take(this.now, d); this.timer ||= setTimeout(() => this.tell(), t.every); },
      start: () => { this.failed = false; },
      fail: () => { this.failed = true; },
    }));
  }

  get up() { return !this.failed && this.live.up && (!this.t.quiet || this.t.ops.every((op) => Date.now() - (this.last[op] || 0) < this.t.quiet)); }

  tell() {
    this.timer = null;
    for (const p of this.pages) p.event(this.name, this.now);
    if (!this.t.latest) this.now = {};
  }

  join(page) { clearTimeout(this.idle); this.pages.add(page); if (this.up && this.t.latest) page.event(this.name, this.now); }
  leave(page) {
    this.pages.delete(page);
    // a page that goes to another view, or connects again, is back in a moment
    if (!this.pages.size) this.idle = setTimeout(() => { clearTimeout(this.timer); this.gone(); this.stops.forEach((stop) => stop()); }, IDLE);
  }
}

const SAY = 5e3; // how often a page hears what's live
const STAY = 5 * 60e3; // then the page connects again, which checks its sign-in again
const MAX = 40;
let open = 0;

// Answers a page with server-sent events. topics: names out of TOPICS; path: the file for "log".
function stream(req, res, live, topics, path) {
  if (open >= MAX) throw Object.assign(new Error('Too many pages with live updates'), { status: 503 });
  open++;
  const feeds = topics.map((t) => live.feed(t, t === 'log' ? path : ''));
  const page = {
    event(name, data) {
      if (res.writableLength > 2e6) return page.end(); // a page that doesn't read
      res.write(`event: ${name}\ndata: ${JSON.stringify(data)}\n\n`);
    },
    end() { res.end(); done(); },
  };
  let said = '';
  const say = (always) => {
    const s = Object.fromEntries(feeds.map((f) => [f.name, f.up]));
    if (always || JSON.stringify(s) !== said) page.event('state', s);
    said = JSON.stringify(s);
  };
  let at = 0;
  const timer = setInterval(() => { at += 500; say(at % SAY === 0); }, 500);
  const stay = setTimeout(() => page.end(), STAY);
  let over = false;
  const done = () => {
    if (over) return;
    over = true;
    open--;
    clearInterval(timer);
    clearTimeout(stay);
    feeds.forEach((f) => f.leave(page));
  };
  res.on('close', done);
  res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store', 'X-Accel-Buffering': 'no' });
  res.write('retry: 2000\n\n');
  feeds.forEach((f) => f.join(page));
  say(true);
}

module.exports = { Live, stream, TOPICS };
