'use strict';
// nzb360 backup importer (port of ArrDeck's Importer.java and JavaSer.java), runs in the browser:
// the backup file never leaves this page; only the connections you pick are saved to the hub.
// It unwraps zip / gzip / base64 / Java serialization, reads JSON, Android prefs XML or key=value
// text, and looks for groups of settings that mention radarr / sonarr / prowlarr with a URL and key.
(() => {
  const SERVICES = ['radarr', 'sonarr', 'prowlarr', 'bazarr'];
  const norm = (s) => String(s).toLowerCase().replace(/nzbdrone/g, 'sonarr');
  const normalizeUrl = (u) => { u = String(u || '').trim(); if (!u) return u; if (!/^https?:\/\//i.test(u)) u = 'http://' + u; return u.replace(/\/+$/, ''); };

  // ---------------------------------------------------------------- Java serialization
  const TC = { NULL: 0x70, REFERENCE: 0x71, CLASSDESC: 0x72, OBJECT: 0x73, STRING: 0x74, ARRAY: 0x75, CLASS: 0x76, BLOCKDATA: 0x77, ENDBLOCKDATA: 0x78, RESET: 0x79, BLOCKDATALONG: 0x7a, EXCEPTION: 0x7b, LONGSTRING: 0x7c, PROXYCLASSDESC: 0x7d, ENUM: 0x7e };
  const BASE_HANDLE = 0x7e0000;
  class Block { constructor(d) { this.data = d; } }
  const isJavaSer = (d) => d.length > 4 && d[0] === 0xac && d[1] === 0xed;
  const MAPS = new Set(['java.util.HashMap', 'java.util.LinkedHashMap', 'java.util.Hashtable', 'java.util.TreeMap', 'java.util.concurrent.ConcurrentHashMap', 'java.util.Properties']);
  const isColl = (n) => ['java.util.ArrayList', 'java.util.HashSet', 'java.util.LinkedHashSet', 'java.util.LinkedList', 'java.util.TreeSet', 'java.util.Vector', 'java.util.ArrayDeque'].includes(n) || n.startsWith('java.util.Collections$');
  const utf8 = new TextDecoder('utf-8');

  function readJavaSer(bytes) {
    const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    let pos = 0, depth = 0;
    const handles = [];
    const need = (n) => { if (pos + n > bytes.length) throw new Error('truncated'); };
    const u8 = () => { need(1); return bytes[pos++]; };
    const i8 = () => { need(1); return dv.getInt8(pos++); };
    const u16 = () => { need(2); const v = dv.getUint16(pos); pos += 2; return v; };
    const i16 = () => { need(2); const v = dv.getInt16(pos); pos += 2; return v; };
    const i32 = () => { need(4); const v = dv.getInt32(pos); pos += 4; return v; };
    const i64 = () => { need(8); const v = dv.getBigInt64(pos); pos += 8; return Number(v); };
    const f32 = () => { need(4); const v = dv.getFloat32(pos); pos += 4; return v; };
    const f64 = () => { need(8); const v = dv.getFloat64(pos); pos += 8; return v; };
    const raw = (n) => { need(n); const b = bytes.subarray(pos, pos + n); pos += n; return b; };
    const utf = () => utf8.decode(raw(u16()));
    const newHandle = (o) => { handles.push(o); return handles.length - 1; };

    function content(tc) {
      if (tc === undefined) tc = u8();
      if (++depth > 200) throw new Error('too deep');
      try {
        switch (tc) {
          case TC.NULL: return null;
          case TC.REFERENCE: { const h = i32() - BASE_HANDLE; if (h < 0 || h >= handles.length) throw new Error('bad handle'); return handles[h]; }
          case TC.STRING: { const s = utf(); newHandle(s); return s; }
          case TC.LONGSTRING: { const n = i64(); if (n > 1e7) throw new Error('string too long'); const s = utf8.decode(raw(n)); newHandle(s); return s; }
          case TC.CLASSDESC: case TC.PROXYCLASSDESC: return classDesc(tc);
          case TC.CLASS: { const cd = classDescAny(); newHandle(cd); return cd && cd.name; }
          case TC.ENUM: { classDescAny(); const h = newHandle(null); const name = content(); handles[h] = name; return name; }
          case TC.ARRAY: return array();
          case TC.OBJECT: return object();
          case TC.BLOCKDATA: return new Block(raw(u8()));
          case TC.BLOCKDATALONG: { const n = i32(); if (n < 0 || n > 1e7) throw new Error('bad block'); return new Block(raw(n)); }
          case TC.RESET: handles.length = 0; return new Block(new Uint8Array(0));
          case TC.EXCEPTION: throw new Error('stream contains exception');
          default: throw new Error('unknown type code ' + tc);
        }
      } finally { depth--; }
    }
    function classDescAny() {
      const tc = u8();
      if (tc === TC.NULL) return null;
      if (tc === TC.REFERENCE) { const o = handles[i32() - BASE_HANDLE]; if (!o || !o.isDesc) throw new Error('expected class desc'); return o; }
      if (tc === TC.CLASSDESC || tc === TC.PROXYCLASSDESC) return classDesc(tc);
      throw new Error('expected class desc, got ' + tc);
    }
    function classDesc(tc) {
      const cd = { isDesc: true, name: '', flags: 0, fields: [], sup: null };
      if (tc === TC.PROXYCLASSDESC) {
        newHandle(cd);
        const n = i32();
        for (let i = 0; i < n; i++) utf();
        cd.name = '$Proxy';
      } else {
        cd.name = utf();
        raw(8); // serialVersionUID
        newHandle(cd);
        cd.flags = u8();
        const n = u16();
        for (let i = 0; i < n; i++) {
          const f = { type: String.fromCharCode(u8()), name: utf() };
          if (f.type === 'L' || f.type === '[') content();
          cd.fields.push(f);
        }
      }
      annotation(null);
      cd.sup = classDescAny();
      return cd;
    }
    function annotation(sink) {
      for (;;) {
        const tc = u8();
        if (tc === TC.ENDBLOCKDATA) return;
        const o = content(tc);
        if (sink) sink.push(o);
      }
    }
    function value(t) {
      switch (t) {
        case 'B': return i8();
        case 'C': return String.fromCharCode(u16());
        case 'D': return f64();
        case 'F': return f32();
        case 'I': return i32();
        case 'J': return i64();
        case 'S': return i16();
        case 'Z': return u8() !== 0;
        default: return content();
      }
    }
    function array() {
      const cd = classDescAny();
      const a = [];
      newHandle(a);
      const n = i32();
      if (n < 0 || n > 5e6) throw new Error('bad array length');
      const t = cd && cd.name.length > 1 ? cd.name[1] : 'L';
      for (let i = 0; i < n; i++) a.push(value(t));
      return a;
    }
    function object() {
      const cd = classDescAny();
      if (!cd) throw new Error('object without class');
      const chain = [];
      for (let c = cd; c; c = c.sup) chain.unshift(c);
      const map = MAPS.has(cd.name), coll = isColl(cd.name);
      const fields = {};
      const result = map ? {} : coll ? [] : fields;
      const h = newHandle(result);
      const extra = [];
      for (const c of chain) {
        if (c.flags & 0x04) { if (!(c.flags & 0x08)) throw new Error('old externalizable format'); annotation(extra); continue; }
        if (!(c.flags & 0x02)) continue;
        for (const f of c.fields) fields[f.name] = value(f.type);
        if (c.flags & 0x01) annotation(extra);
      }
      const objs = extra.filter((o) => !(o instanceof Block));
      if (map) { for (let i = 0; i + 1 < objs.length; i += 2) result[String(objs[i])] = objs[i + 1]; }
      else if (coll) result.push(...objs);
      else {
        if (cd.name.startsWith('java.lang.') && 'value' in fields && Object.keys(fields).length === 1) { handles[h] = fields.value; return fields.value; }
        fields['@class'] = cd.name;
        if (objs.length) fields['@data'] = objs;
      }
      return result;
    }

    if (u16() !== 0xaced) throw new Error('not a Java serialization stream');
    u16();
    const out = [];
    while (pos < bytes.length) { const o = content(); if (!(o instanceof Block)) out.push(o); }
    return out;
  }

  // ---------------------------------------------------------------- zip / gzip / base64
  async function inflate(data, format) {
    const ds = new DecompressionStream(format);
    const buf = await new Response(new Blob([data]).stream().pipeThrough(ds)).arrayBuffer();
    return new Uint8Array(buf);
  }
  async function unzip(d) {
    const dv = new DataView(d.buffer, d.byteOffset, d.byteLength);
    let eocd = -1;
    for (let i = d.length - 22; i >= Math.max(0, d.length - 65557); i--) if (dv.getUint32(i, true) === 0x06054b50) { eocd = i; break; }
    if (eocd < 0) throw new Error('not a zip');
    const n = dv.getUint16(eocd + 10, true);
    let p = dv.getUint32(eocd + 16, true);
    const out = [];
    for (let i = 0; i < n; i++) {
      if (dv.getUint32(p, true) !== 0x02014b50) break;
      const method = dv.getUint16(p + 10, true), csize = dv.getUint32(p + 20, true);
      const nl = dv.getUint16(p + 28, true), xl = dv.getUint16(p + 30, true), cl = dv.getUint16(p + 32, true);
      const off = dv.getUint32(p + 42, true);
      const name = utf8.decode(d.subarray(p + 46, p + 46 + nl));
      p += 46 + nl + xl + cl;
      if (name.endsWith('/')) continue;
      const lnl = dv.getUint16(off + 26, true), lxl = dv.getUint16(off + 28, true);
      const body = d.subarray(off + 30 + lnl + lxl, off + 30 + lnl + lxl + csize);
      try { out.push(method === 0 ? body : method === 8 ? await inflate(body, 'deflate-raw') : null); } catch { /* skip */ }
    }
    return out.filter(Boolean);
  }
  function b64(s) {
    s = s.replace(/-/g, '+').replace(/_/g, '/');
    while (s.length % 4) s += '=';
    const bin = atob(s);
    const u = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) u[i] = bin.charCodeAt(i);
    return u;
  }

  async function collect(data, groups, r, depth) {
    if (!data || !data.length || depth > 4) return;
    try {
      if (data.length > 2 && data[0] === 0x1f && data[1] === 0x8b) return collect(await inflate(data, 'gzip'), groups, r, depth + 1);
      if (isJavaSer(data)) { for (const o of readJavaSer(data)) walk(o, '', groups, r, depth + 1); return; }
      if (data.length > 4 && data[0] === 0x50 && data[1] === 0x4b) { for (const e of await unzip(data)) await collect(e, groups, r, depth + 1); return; }
    } catch { /* fall through to text */ }
    let text = utf8.decode(data).trim();
    if (text.startsWith('\uFEFF')) text = text.slice(1);
    const compact = text.replace(/\s/g, '');
    if (compact.length > 16 && /^[A-Za-z0-9+/=_-]+$/.test(compact) && !text.includes('{')) {
      try { const dec = b64(compact); if (dec.length) return collect(dec, groups, r, depth + 1); } catch { /* not base64 */ }
    }
    parseText(text, groups, r, depth);
  }

  const unxml = (s) => (s == null ? '' : s.replace(/&quot;/g, '"').replace(/&apos;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&#10;/g, '\n').replace(/&amp;/g, '&'));
  const tryJson = (s) => { try { return { ok: true, v: JSON.parse(s) }; } catch { return { ok: false }; } };

  function parseText(text, groups, r, depth) {
    const t = text.trim();
    if (t.startsWith('{') || t.startsWith('[')) { const j = tryJson(t); if (j.ok) { walk(j.v, '', groups, r, depth); return; } }
    const flat = new Map();
    if (t.includes('<map') || t.includes('<string') || t.includes('<boolean')) {
      const re = /<(string|int|long|float|boolean)\s+name="([^"]+)"\s*(?:value="([^"]*)"\s*\/>|>([^<]*)<\/\1>)/gs;
      for (const m of t.matchAll(re)) flat.set(unxml(m[2]), unxml(m[3] != null ? m[3] : m[4]));
    }
    if (!flat.size) {
      for (const m of t.matchAll(/"([^"\n]{1,100})"\s*[:=]\s*"?([^",}\]\n]*)"?/g)) flat.set(m[1], m[2].trim());
      for (const m of t.matchAll(/^\s*([A-Za-z0-9_.\-[\]]{2,100})\s*[=:]\s*(.+?)\s*$/gm)) if (!flat.has(m[1])) flat.set(m[1], m[2]);
    }
    for (const [k, v0] of flat) {
      const v = String(v0).trim();
      if ((v.startsWith('{') || v.startsWith('[')) && v.length > 2) { const j = tryJson(v); if (j.ok) walk(j.v, k, groups, r, depth + 1); }
    }
    groupFlat(flat, groups, r);
  }

  const isObj = (o) => o && typeof o === 'object' && !Array.isArray(o);
  function walk(o, path, groups, r, depth) {
    if (depth > 8) return;
    if (isObj(o)) {
      let ctx = path;
      if (o.IsProwlarr === true || o.isProwlarr === true) ctx += ' prowlarr';
      const f = new Map();
      for (const [k, v] of Object.entries(o)) {
        const p = path ? path + '.' + k : k;
        if (v && typeof v === 'object') { walk(v, p, groups, r, depth + 1); continue; }
        const sv = v == null ? '' : String(v);
        const st = sv.trim();
        if ((st.startsWith('{') || st.startsWith('[')) && st.length > 2) { const j = tryJson(st); if (j.ok) { walk(j.v, p, groups, r, depth + 1); continue; } }
        f.set(k, sv);
        if (r.keys.length < 400) r.keys.push(p);
        ctx += ' ' + k; // key names count too, so a map holding several services only uses keys naming each one
        if (sv.length < 40) ctx += ' ' + sv;
      }
      groups.push({ context: norm(ctx), f });
      groupFlat(f, groups, null);
    } else if (Array.isArray(o)) o.forEach((v, i) => walk(v, `${path}[${i}]`, groups, r, depth + 1));
  }

  function groupFlat(flat, groups, r) {
    const byId = new Map();
    for (const [k, v] of flat) {
      if (r && r.keys.length < 400) r.keys.push(k);
      const lk = norm(k);
      for (const svc of SERVICES) {
        if (!lk.includes(svc)) continue;
        const rest = lk.split(svc).join(' ');
        const id = svc + (rest.match(/\d+/g) || []).map((d) => '#' + d).join('');
        if (!byId.has(id)) byId.set(id, { context: svc, f: new Map() });
        byId.get(id).f.set(rest, v);
      }
    }
    groups.push(...byId.values());
  }

  const tokens = (key) => new Set(key.replace(/([a-z0-9])([A-Z])/g, '$1_$2').toLowerCase().split(/[^a-z0-9]+/).filter(Boolean));
  const any = (t, ...w) => w.some((x) => t.has(x));

  function extract(svc, g, out) {
    if (!g.context.includes(svc)) return;
    const keyFilter = SERVICES.some((o) => o !== svc && g.context.includes(o));
    let url = null, localUrl = null, host = null, port = null, base = null, key = null, user = null, pass = null, ssl = null, keyScore = 0;
    for (const [k0, v0] of g.f) {
      const k = norm(k0), v = v0 == null ? '' : String(v0).trim();
      if (keyFilter && !k.includes(svc)) continue;
      if (!v) continue;
      const t = tokens(k0.replace(/nzbdrone|radarr|sonarr|prowlarr|bazarr/gi, '_'));
      const local = any(t, 'local', 'lan', 'internal');
      const apiLike = any(t, 'api', 'apikey', 'key', 'token') && !any(t, 'enabled', 'unraid');
      if (apiLike && /^[A-Za-z0-9_-]{16,}$/.test(v)) { const sc = /^[a-fA-F0-9]{32}$/.test(v) ? 3 : 1; if (sc > keyScore) { key = v; keyScore = sc; } }
      else if (/^https?:\/\/.+/i.test(v)) { if (local) { if (localUrl == null) localUrl = v; } else if (url == null || any(t, 'url', 'host', 'primary', 'connectionstring')) url = v; }
      else if (any(t, 'port') && /^\d{1,5}$/.test(v)) port = v;
      else if (any(t, 'ssl', 'https', 'secure', 'tls')) { if (/^(true|1)$/i.test(v)) ssl = true; else if (/^(false|0)$/i.test(v)) ssl = false; }
      else if (any(t, 'pass', 'password', 'pwd')) pass = v;
      else if (any(t, 'user', 'username', 'login')) user = v;
      else if (any(t, 'urlbase', 'base', 'webroot', 'subdir', 'subpath')) { if (v.startsWith('/') || /^[A-Za-z][A-Za-z0-9_-]*$/.test(v)) base = v; }
      else if (any(t, 'url', 'host', 'hostname', 'ip', 'address', 'server', 'domain', 'connectionstring') && !any(t, 'ssid', 'mac', 'broadcast')) {
        if (/^[A-Za-z0-9.\-_[\]:]+(\/.*)?$/.test(v) && (v.includes('.') || v.includes(':') || /^localhost$/i.test(v))) { if (local) { if (localUrl == null) localUrl = v; } else host = v; }
      }
    }
    if (key == null) return;
    const primary = url != null ? url : host;
    for (const u of [primary, localUrl]) {
      if (u == null) continue;
      let full = build(u, port, base, ssl);
      if (svc === 'prowlarr') full = full.replace(/\/\d+(\/api)?\/?$/, '').replace(/\/api\/?$/, '');
      out.push({ svc, url: normalizeUrl(full), key, user: user || '', pass: pass || '', score: keyScore * 2 + (url != null ? 2 : 1) + (u === primary ? 2 : 0), local: u !== primary, where: g.context });
    }
  }

  function build(u, port, base, ssl) {
    let full;
    if (/^https?:\/\/.+/i.test(u)) {
      full = u;
      if (port != null && !/^https?:\/\/[^/]+:\d+/i.test(full)) {
        const slash = full.indexOf('/', full.indexOf('//') + 2);
        full = slash < 0 ? full + ':' + port : full.slice(0, slash) + ':' + port + full.slice(slash);
      }
    } else {
      let h = u, path = '';
      const slash = h.indexOf('/');
      if (slash > 0) { path = h.slice(slash); h = h.slice(0, slash); }
      full = (ssl === true ? 'https://' : 'http://') + h + (port != null && !/:\d+$/.test(h) ? ':' + port : '') + path;
    }
    if (base != null && base.length > 1 && !/^https?:\/\/[^/]+\/.+/i.test(full)) full += base.startsWith('/') ? base : '/' + base;
    return full;
  }

  async function parse(bytes) {
    const r = { found: [], keys: [] };
    const groups = [];
    await collect(bytes, groups, r, 0);
    for (const svc of SERVICES) {
      const list = [];
      for (const g of groups) {
        const got = [];
        extract(svc, g, got);
        for (const f of got) {
          const o = list.find((x) => x.url.toLowerCase() === f.url.toLowerCase() && x.key === f.key);
          if (o) { if (f.score > o.score) { o.score = f.score; o.local = f.local; } } else list.push(f);
        }
      }
      list.sort((a, b) => b.score - a.score);
      r.found.push(...list);
    }
    return r;
  }

  window.ArrDeckImport = { parse, readJavaSer };
})();
