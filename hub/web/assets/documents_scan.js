'use strict';
// The scanner of Documents: photos of papers, made flat and clean, and one PDF made of the pages. All of it
// happens in the browser: only the finished PDF is sent. Opened by documents.js.
//
// Its engine (scanner/, run away from the page by dcEngine) finds the page in the camera's picture, makes a
// bent or creased one flat and turns it upright. Where that can't run, or finds no page, the rules in this
// file do it: the corners are found, can be corrected by hand, and are pulled straight.

/** Finds the paper in a photo: its corners from the top left, clockwise, as parts of the width and height. Null without one. */
function dcCorners(img) { // ImageData, small: about 320 across
  const { width: w, height: h, data } = img, n = w * h, g = new Float32Array(n);
  for (let i = 0; i < n; i++) g[i] = 0.3 * data[i * 4] + 0.59 * data[i * 4 + 1] + 0.11 * data[i * 4 + 2];
  const blur = (a) => {
    const t = new Float32Array(n), o = new Float32Array(n);
    for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) t[y * w + x] = (a[y * w + Math.max(0, x - 1)] + 2 * a[y * w + x] + a[y * w + Math.min(w - 1, x + 1)]) / 4;
    for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) o[y * w + x] = (t[Math.max(0, y - 1) * w + x] + 2 * t[y * w + x] + t[Math.min(h - 1, y + 1) * w + x]) / 4;
    return o;
  };
  const b = blur(blur(g)), gx = new Float32Array(n), gy = new Float32Array(n);
  let sum = 0;
  for (let y = 1; y < h - 1; y++) for (let x = 1; x < w - 1; x++) { const i = y * w + x; gx[i] = b[i + 1] - b[i - 1]; gy[i] = b[i + w] - b[i - w]; sum += Math.hypot(gx[i], gy[i]); }
  const edge = Math.max(3, (sum / n) * 1.5);

  // How well a quad fits: how much of its rim lies on an edge that runs the same way.
  const fit = (q) => {
    let on = 0, all = 0, worst = 1;
    for (let k = 0; k < 4; k++) {
      const [ax, ay] = q[k], [bx, by] = q[(k + 1) % 4], len = Math.hypot(bx - ax, by - ay), nx = -(by - ay) / len, ny = (bx - ax) / len;
      if (len < Math.min(w, h) * 0.2) return 0;
      let hit = 0, m = 0;
      for (let t = 0.04; t < 0.96; t += 2 / len) {
        const x = ax + (bx - ax) * t, y = ay + (by - ay) * t;
        let best = 0;
        for (let o = -2; o <= 2; o++) {
          const px = Math.round(x + nx * o), py = Math.round(y + ny * o);
          if (px < 1 || py < 1 || px >= w - 1 || py >= h - 1) continue;
          best = Math.max(best, Math.abs(gx[py * w + px] * nx + gy[py * w + px] * ny));
        }
        m++; if (best > edge) hit++;
      }
      on += hit; all += m; worst = Math.min(worst, hit / m);
    }
    return on / all * 0.6 + worst * 0.4;
  };
  const area = (q) => Math.abs(q.reduce((s, [x, y], i) => { const [u, v] = q[(i + 1) % 4]; return s + x * v - u * y; }, 0)) / 2;
  const convex = (q) => q.every(([x, y], i) => { const [a, c] = q[(i + 1) % 4], [d, e] = q[(i + 2) % 4]; return (a - x) * (e - c) - (c - y) * (d - a) > 0; });
  const found = [];
  const offer = (q) => { if (convex(q) && area(q) > n * 0.12) found.push([fit(q) + 0.15 * area(q) / n, q]); };

  // One way: the paper is lighter than what it lies on. At a few brightnesses, the biggest light patch.
  const hist = new Array(256).fill(0);
  for (let i = 0; i < n; i++) hist[b[i] | 0]++;
  let all = 0, low = 0, nl = 0, top = 0, otsu = 128;
  hist.forEach((c, i) => { all += c * i; });
  for (let i = 0; i < 256; i++) {
    nl += hist[i]; low += hist[i] * i;
    if (!nl || nl === n) continue;
    const d = low / nl - (all - low) / (n - nl), v = nl * (n - nl) * d * d;
    if (v > top) { top = v; otsu = i; }
  }
  const seen = new Int32Array(n), stack = new Int32Array(n);
  let mark = 0;
  for (const cut of [otsu, otsu + 15, otsu - 15, otsu + 30, otsu - 30]) {
    const from = mark;
    let big = null;
    for (let s = 0; s < n; s++) {
      if (b[s] <= cut || seen[s] > from) continue;
      mark++;
      let sp = 0, c = 0, tl = s, tr = s, bl = s, br = s;
      const sm = (i) => (i % w) + ((i / w) | 0), df = (i) => (i % w) - ((i / w) | 0);
      stack[sp++] = s; seen[s] = mark;
      while (sp) {
        const i = stack[--sp], x = i % w;
        c++;
        if (sm(i) < sm(tl)) tl = i; if (sm(i) > sm(br)) br = i; if (df(i) > df(tr)) tr = i; if (df(i) < df(bl)) bl = i;
        for (const j of [x ? i - 1 : -1, x < w - 1 ? i + 1 : -1, i - w, i + w]) if (j >= 0 && j < n && b[j] > cut && !(seen[j] > from)) { seen[j] = mark; stack[sp++] = j; }
      }
      if (!big || c > big.c) big = { c, q: [tl, tr, br, bl] };
    }
    if (big && big.c > n * 0.1) offer(big.q.map((i) => [i % w, (i / w) | 0]));
  }

  // The other way, for paper on a light table: the longest straight edges, two across and two down.
  const lines = (down) => {
    const steps = 41, span = 0.5, far = down ? w : h, mid = (down ? h : w) / 2, acc = new Float32Array(steps * far), out = [];
    for (let y = 1; y < h - 1; y++) for (let x = 1; x < w - 1; x++) {
      const i = y * w + x, a = Math.abs(gx[i]), c = Math.abs(gy[i]);
      if ((down ? a : c) <= edge || (down ? a < c * 1.5 : c < a * 1.5)) continue;
      for (let s = 0; s < steps; s++) {
        const p = Math.round((down ? x : y) - (s / (steps - 1) - 0.5) * 2 * span * ((down ? y : x) - mid));
        if (p >= 0 && p < far) acc[s * far + p]++;
      }
    }
    for (let k = 0; k < 6; k++) {
      let bi = 0;
      for (let i = 1; i < acc.length; i++) if (acc[i] > acc[bi]) bi = i;
      if (acc[bi] < (down ? h : w) * 0.2) break;
      const s = (bi / far) | 0, p = bi % far;
      out.push([p, (s / (steps - 1) - 0.5) * 2 * span]);
      for (let ss = 0; ss < steps; ss++) for (let pp = Math.max(0, p - 7); pp <= Math.min(far - 1, p + 7); pp++) acc[ss * far + pp] = 0;
    }
    return out;
  };
  const cross = ([p, m], [q, k]) => { // a line down, x = p + m(y - h/2), and one across, y = q + k(x - w/2)
    const x = (p + m * (q - k * w / 2 - h / 2)) / (1 - m * k);
    return [x, q + k * (x - w / 2)];
  };
  const down = lines(true), over = lines(false);
  for (const l of down) for (const r of down) if (r[0] - l[0] > w * 0.25) for (const t of over) for (const u of over) if (u[0] - t[0] > h * 0.25) {
    const q = [cross(l, t), cross(r, t), cross(r, u), cross(l, u)];
    if (q.every(([x, y]) => x > -w * 0.03 && x < w * 1.03 && y > -h * 0.03 && y < h * 1.03)) offer(q);
  }
  found.sort((x, y) => y[0] - x[0]);
  if (!found.length || found[0][0] < 0.6) return null;
  return found[0][1].map(([x, y]) => [Math.min(1, Math.max(0, (x + 0.5) / w)), Math.min(1, Math.max(0, (y + 0.5) / h))]);
}

/** Puts the corners exactly onto the edges, on a larger copy of the photo (about 1000 across): along each
 *  side it looks where the picture changes most, and lays a line through those spots. */
function dcExact(img, c) {
  const { width: w, height: h, data } = img, at = (x, y) => { const i = ((y | 0) * w + (x | 0)) * 4; return data[i] * 0.3 + data[i + 1] * 0.59 + data[i + 2] * 0.11; };
  const q = c.map(([x, y]) => [x * w, y * h]), reach = Math.round(Math.max(w, h) / 70);
  const sides = q.map(([ax, ay], k) => {
    const [bx, by] = q[(k + 1) % 4], len = Math.hypot(bx - ax, by - ay), dx = (bx - ax) / len, dy = (by - ay) / len, nx = -dy, ny = dx, spots = [];
    for (let t = 0.05; t < 0.95; t += 0.015) {
      const x = ax + (bx - ax) * t, y = ay + (by - ay) * t;
      let best = 0, where = 0;
      for (let o = -reach; o <= reach; o++) {
        let g = 0;
        for (let e = -2; e <= 2; e++) for (let r = 1; r <= 3; r++) { // a few dots along the side, so that grain doesn't count
          const px = x + nx * o + dx * e * 2, py = y + ny * o + dy * e * 2, ix = px + nx * r, iy = py + ny * r, ox = px - nx * r, oy = py - ny * r;
          if (Math.min(ix, iy, ox, oy) < 0 || Math.max(ix, ox) >= w || Math.max(iy, oy) >= h) { g = 0; break; }
          g += at(ix, iy) - at(ox, oy);
        }
        g = Math.abs(g) * (1 - Math.abs(o) / reach / 3);
        if (g > best) { best = g; where = o; }
      }
      if (best > 60) spots.push([t * len, where]);
    }
    let a = 0, m = 0, use = spots;
    for (let round = 0; round < 4 && use.length >= 8; round++) { // a line, then again without what's far from it
      const n = use.length, sx = use.reduce((s, p) => s + p[0], 0) / n, sy = use.reduce((s, p) => s + p[1], 0) / n;
      m = use.reduce((s, p) => s + (p[0] - sx) * (p[1] - sy), 0) / (use.reduce((s, p) => s + (p[0] - sx) ** 2, 0) || 1); a = sy - m * sx;
      const off = (p) => Math.abs(p[1] - a - m * p[0]), mid = use.map(off).sort((u, v) => u - v)[n >> 1];
      use = use.filter((p) => off(p) <= Math.max(1, mid * 2));
    }
    if (use.length < 8) a = m = 0;
    return [ax + nx * a, ay + ny * a, dx + nx * m, dy + ny * m];
  });
  return c.map((old, k) => {
    const [ax, ay, ux, uy] = sides[(k + 3) % 4], [bx, by, vx, vy] = sides[k], det = ux * vy - uy * vx;
    if (Math.abs(det) < 0.3) return old;
    const t = ((bx - ax) * vy - (by - ay) * vx) / det, x = (ax + ux * t) / w, y = (ay + uy * t) / h;
    return Math.hypot(x - old[0], y - old[1]) > 0.03 ? old : [Math.min(1, Math.max(0, x)), Math.min(1, Math.max(0, y))];
  });
}

/** A paper's real width against its height, from how the lens sees its corners (Zhang and He, "Whiteboard
 *  scanning"). Photographed at a slant, its sides alone would make it too short. Null if it can't be told. */
function dcShape(c, w, h) {
  const [a, b, d, e] = c.map(([x, y]) => [x * w - w / 2, y * h - h / 2, 1]), long = Math.max(w, h); // from the top left, clockwise
  const cross = (p, q) => [p[1] * q[2] - p[2] * q[1], p[2] * q[0] - p[0] * q[2], p[0] * q[1] - p[1] * q[0]], dot = (p, q) => p[0] * q[0] + p[1] * q[1] + p[2] * q[2];
  const ad = cross(a, d), k2 = dot(ad, e) / dot(cross(b, d), e), k3 = dot(ad, b) / dot(cross(e, d), b);
  const n = b.map((v, i) => k2 * v - a[i]), m = e.map((v, i) => k3 * v - a[i]);
  let f = Math.sqrt(-(n[0] * m[0] + n[1] * m[1]) / (n[2] * m[2])); // how far the lens is, in dots
  if (!(f > long * 0.55 && f < long * 1.6)) f = long * 0.78; // an ordinary phone's
  const size = (v) => Math.sqrt((v[0] * v[0] + v[1] * v[1]) / (f * f) + v[2] * v[2]), r = size(n) / size(m);
  return r > 0.1 && r < 10 ? r : null;
}

/** How big the straightened page is, at most 2400 the long way. Close to A4 is A4. */
function dcSizeOf(c, w, h) {
  const p = c.map(([x, y]) => [x * w, y * h]), len = (i, k) => Math.hypot(p[i][0] - p[k][0], p[i][1] - p[k][1]);
  let ow = Math.max(len(0, 1), len(3, 2), 8), oh = Math.max(len(0, 3), len(1, 2), 8);
  const real = dcShape(c, w, h);
  if (real && real * oh > ow) ow = real * oh; else if (real) oh = ow / real;
  const r = Math.max(ow, oh) / Math.min(ow, oh);
  if (r > 1.33 && r < 1.5) { if (oh > ow) oh = ow * Math.SQRT2; else ow = oh * Math.SQRT2; }
  const k = Math.min(1, 2400 / Math.max(ow, oh));
  return [Math.round(ow * k), Math.round(oh * k)];
}

/** How big a flat page of iw × ih is in truth: the engine doesn't see that a photo was taken at a slant, which
 *  makes a paper look shorter. Close to A4 is A4. c: its corners in a photo of w × h. */
function dcTrue(c, w, h, iw, ih) {
  const len = (i, k) => Math.hypot((c[i][0] - c[k][0]) * w, (c[i][1] - c[k][1]) * h), real = dcShape(c, w, h);
  const f = real ? real * (len(1, 2) + len(3, 0)) / (len(0, 1) + len(2, 3)) : 1;
  let r = iw / ih * (f > 0.75 && f < 1.33 ? f : 1);
  for (const a of [Math.SQRT2, Math.SQRT1_2]) if (Math.abs(r / a - 1) < 0.025) r = a;
  return r > iw / ih ? [Math.round(ih * r), ih] : [iw, Math.round(iw / r)];
}

/** Did the engine (c) miss a part of the paper that these rules (own) see, such as its end in deep shadow? */
function dcMissed(c, own) {
  const area = (q) => Math.abs(q.reduce((s, [x, y], i) => s + x * q[(i + 1) % 4][1] - y * q[(i + 1) % 4][0], 0)) / 2, k = area(own) / area(c);
  return k > 1.06 && k < 1.7 && c.every(([x, y]) => own.every(([a, b], i) => { const [d, e] = own[(i + 1) % 4]; return ((d - a) * (y - b) - (e - b) * (x - a)) / Math.hypot(d - a, e - b) > -0.02; }));
}

/** The line around these points with no dents: pictures on a page make the engine unsure there, and paper has none. */
function dcAround(points) {
  const p = [...points].sort((a, b) => a[0] - b[0] || a[1] - b[1]), half = (l) => {
    const o = [];
    for (const q of l) { while (o.length > 1 && (o.at(-1)[0] - o.at(-2)[0]) * (q[1] - o.at(-2)[1]) - (o.at(-1)[1] - o.at(-2)[1]) * (q[0] - o.at(-2)[0]) <= 0) o.pop(); o.push(q); }
    return o.slice(0, -1);
  };
  return p.length < 3 ? p : [...half(p), ...half(p.reverse())];
}

/** Pulls the four corners straight. src and the answer are ImageData. */
function dcStraight(src, c) {
  const { width: w, height: h, data: s } = src, [ow, oh] = dcSizeOf(c, w, h), out = new ImageData(ow, oh), o = out.data;
  const [[x0, y0], [x1, y1], [x2, y2], [x3, y3]] = c.map(([x, y]) => [x * w - 0.5, y * h - 0.5]);
  // the square onto four corners (Heckbert)
  const dx1 = x1 - x2, dx2 = x3 - x2, sx = x0 - x1 + x2 - x3, dy1 = y1 - y2, dy2 = y3 - y2, sy = y0 - y1 + y2 - y3, det = dx1 * dy2 - dx2 * dy1 || 1e-9;
  const g = (sx * dy2 - dx2 * sy) / det, hh = (dx1 * sy - sx * dy1) / det, a = x1 - x0 + g * x1, b = x3 - x0 + hh * x3, d = y1 - y0 + g * y1, e = y3 - y0 + hh * y3;
  for (let y = 0, i = 0; y < oh; y++) {
    const v = (y + 0.5) / oh;
    for (let x = 0; x < ow; x++, i += 4) {
      const u = (x + 0.5) / ow, z = g * u + hh * v + 1;
      const px = Math.min(w - 1.001, Math.max(0, (a * u + b * v + x0) / z)), py = Math.min(h - 1.001, Math.max(0, (d * u + e * v + y0) / z));
      const ix = px | 0, iy = py | 0, fx = px - ix, fy = py - iy, j = (iy * w + ix) * 4, k = j + w * 4;
      const p = (1 - fx) * (1 - fy), q = fx * (1 - fy), r = (1 - fx) * fy, t = fx * fy;
      o[i] = s[j] * p + s[j + 4] * q + s[k] * r + s[k + 4] * t;
      o[i + 1] = s[j + 1] * p + s[j + 5] * q + s[k + 1] * r + s[k + 5] * t;
      o[i + 2] = s[j + 2] * p + s[j + 6] * q + s[k + 2] * r + s[k + 6] * t;
      o[i + 3] = 255;
    }
  }
  return out;
}

/** Takes shadows and the colour of the light off: how bright the paper is around each dot becomes white.
 *  how: clean (in colour), grey, bw. */
function dcClean(img, how) {
  const { width: w, height: h, data: s } = img, B = Math.max(16, Math.round(Math.max(w, h) / 40)), bw = Math.ceil(w / B), bh = Math.ceil(h / B);
  const paper = [0, 1, 2].map((ch) => {
    const m = new Float32Array(bw * bh);
    for (let by = 0; by < bh; by++) for (let bx = 0; bx < bw; bx++) {
      const hist = new Uint16Array(64);
      let c = 0;
      for (let y = by * B; y < Math.min(h, by * B + B); y += 2) for (let x = bx * B; x < Math.min(w, bx * B + B); x += 2) { hist[s[(y * w + x) * 4 + ch] >> 2]++; c++; }
      let v = 63, left = c * 0.15;
      while (v > 0 && (left -= hist[v]) > 0) v--;
      m[by * bw + bx] = v * 4 + 2;
    }
    const near = (a, f) => a.map((_, i) => { const x = i % bw, y = (i / bw) | 0, l = []; for (let yy = Math.max(0, y - 1); yy <= Math.min(bh - 1, y + 1); yy++) for (let xx = Math.max(0, x - 1); xx <= Math.min(bw - 1, x + 1); xx++) l.push(a[yy * bw + xx]); return f(l); });
    const mean = (l) => l.reduce((p, q) => p + q, 0) / l.length;
    return near(near(near(m, (l) => Math.max(...l)), mean), mean);
  });
  const out = new ImageData(w, h), o = out.data;
  for (let y = 0, i = 0; y < h; y++) {
    const fy = Math.min(bh - 1, Math.max(0, (y + 0.5) / B - 0.5)), y0 = fy | 0, y1 = Math.min(bh - 1, y0 + 1), ty = fy - y0;
    for (let x = 0; x < w; x++, i += 4) {
      const fx = Math.min(bw - 1, Math.max(0, (x + 0.5) / B - 0.5)), x0 = fx | 0, x1 = Math.min(bw - 1, x0 + 1), tx = fx - x0;
      for (let ch = 0; ch < 3; ch++) {
        const m = paper[ch], p = (m[y0 * bw + x0] * (1 - tx) + m[y0 * bw + x1] * tx) * (1 - ty) + (m[y1 * bw + x0] * (1 - tx) + m[y1 * bw + x1] * tx) * ty;
        const v = s[i + ch] / Math.max(40, p); // 1 is paper
        o[i + ch] = 255 * Math.min(1, Math.max(0, (v - 0.12) / 0.8));
      }
      o[i + 3] = 255;
      if (how === 'clean') continue;
      let v = 0.3 * o[i] + 0.59 * o[i + 1] + 0.11 * o[i + 2];
      if (how === 'bw') { const t = Math.min(1, Math.max(0, (v - 120) / 70)); v = 255 * t * t * (3 - 2 * t); }
      o[i] = o[i + 1] = o[i + 2] = v;
    }
  }
  return out;
}

/** One PDF of pictures: [{jpeg: Uint8Array, w, h}]. */
function dcPDF(pages) {
  const enc = new TextEncoder(), parts = [], at = [];
  let size = 0;
  const put = (x) => { const b = typeof x === 'string' ? enc.encode(x) : x; parts.push(b); size += b.length; };
  const obj = (n, head, body) => { at[n] = size; put(`${n} 0 obj\n${head}`); if (body) { put('\nstream\n'); put(body); put('\nendstream'); } put('\nendobj\n'); };
  put(new Uint8Array([37, 80, 68, 70, 45, 49, 46, 52, 10, 37, 226, 227, 207, 211, 10])); // %PDF-1.4, and a line that says it's not text
  obj(1, '<< /Type /Catalog /Pages 2 0 R >>');
  obj(2, `<< /Type /Pages /Count ${pages.length} /Kids [${pages.map((_, i) => `${3 + i * 3} 0 R`).join(' ')}] >>`);
  pages.forEach((p, i) => {
    const n = 3 + i * 3, long = 842, k = long / Math.max(p.w, p.h), W = (p.w * k).toFixed(2), H = (p.h * k).toFixed(2), draw = enc.encode(`q ${W} 0 0 ${H} 0 0 cm /I Do Q`);
    obj(n, `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${W} ${H}] /Resources << /XObject << /I ${n + 1} 0 R >> >> /Contents ${n + 2} 0 R >>`);
    obj(n + 1, `<< /Type /XObject /Subtype /Image /Width ${p.w} /Height ${p.h} /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length ${p.jpeg.length} >>`, p.jpeg);
    obj(n + 2, `<< /Length ${draw.length} >>`, draw);
  });
  const start = size, count = 3 + pages.length * 3;
  put(`xref\n0 ${count}\n0000000000 65535 f \n${Array.from({ length: count - 1 }, (_, i) => String(at[i + 1]).padStart(10, '0') + ' 00000 n \n').join('')}trailer\n<< /Size ${count} /Root 1 0 R >>\nstartxref\n${start}\n%%EOF\n`);
  return new Blob(parts, { type: 'application/pdf' });
}

/** The engine: ask('flatten', {…}) answers when it's done. Null where it can't run at all. */
function dcEngine(says) {
  let w;
  try { w = new Worker('/assets/scanner/scanner.js', { type: 'module' }); } catch { return null; }
  const open = new Map();
  let n = 0;
  const e = {
    ready: false, off: false,
    ask: (what, more = {}, give = []) => new Promise((ok, no) => { if (e.off) return void no(new Error('off')); open.set(++n, { ok, no }); w.postMessage({ id: n, do: what, ...more }, give); }),
    stop: () => { if (e.off) return; e.off = true; w.terminate(); for (const q of open.values()) q.no(new Error('off')); open.clear(); },
  };
  w.onmessage = ({ data }) => {
    if (data.part) return void says(data.part);
    const q = open.get(data.id); open.delete(data.id);
    if (q) { if ('error' in data) q.no(new Error(data.error)); else q.ok(data.ok); }
  };
  w.onerror = () => e.stop();
  e.loaded = e.ask('load').then(() => { e.ready = true; return true; }, () => { e.stop(); return false; });
  return e;
}

/** The scanner's screens. done(file) takes the PDF and says whether it arrived. */
function dcScan(done) {
  const LOOKS = { clean: 'Colour', grey: 'Grey', bw: 'Black and white', '': 'As in the photo' };
  const HINTS = { none: 'Point the camera at the paper', shape: 'Only one page at a time', clipped: 'Move back: the whole page has to show', close: 'Move back a little', small: 'Move closer', tilted: 'Hold the phone straight above it' };
  const box = document.createElement('div'), pages = [], app = / S71HubApp\//.test(navigator.userAgent), phone = /Android|iPhone|iPad/.test(navigator.userAgent);
  let stream = null, look = 'clean', closed = false, again = -1; // the page that a new photo takes the place of
  let inCamera = false, loaded = 0;
  const live = !!navigator.mediaDevices?.getUserMedia;
  const eng = dcEngine((part) => { loaded = part; const t = $('#dcPart', box); if (t) t.textContent = `${Math.round(part * 100)} %`; });
  box.className = 'dc-scan';
  document.body.appendChild(box);
  const off = () => { inCamera = false; stream?.getTracks().forEach((t) => t.stop()); stream = null; };
  const urls = [];
  const close = () => { closed = true; off(); eng?.stop(); urls.forEach((u) => URL.revokeObjectURL(u)); box.remove(); removeEventListener('hashchange', close); removeEventListener('keydown', key); };
  const leave = async () => { if (!pages.length || await confirmBox('Throw the scan away?', `${pages.length === 1 ? 'The page' : `The ${pages.length} pages`} you scanned ${pages.length === 1 ? 'isn\'t' : 'aren\'t'} saved yet.`, 'Throw away', true)) close(); };
  const key = (e) => { if (e.key === 'Escape' && !$('#dlg .backdrop')) leave(); };
  addEventListener('hashchange', close); addEventListener('keydown', key);
  const screen = (title, body, foot) => {
    off();
    box.innerHTML = `<div class="dc-sh"><b>${title}</b><button class="btn" data-x>${pages.length ? 'Cancel' : 'Close'}</button></div><div class="dc-sb">${body}</div><div class="dc-sf">${foot}</div>`;
    $('[data-x]', box).onclick = leave;
  };
  const soon = () => new Promise((r) => { setTimeout(r, 30); }); // lets the screen draw first

  // Pictures are kept as JPEGs: as plain dots, twenty pages would be more than a phone's browser may hold.
  const sheet = (w, h) => { const c = document.createElement('canvas'); c.width = w; c.height = h; return c; };
  const jpeg = (c, q) => new Promise((ok, no) => { c.toBlob((b) => (b ? ok(b) : no(new Error('The picture is too big for this browser'))), 'image/jpeg', q); });
  const drawn = async (pic, long = 3200) => { // a photo, at most this long
    const b = await createImageBitmap(pic), k = Math.min(1, long / Math.max(b.width, b.height)), c = sheet(Math.max(8, Math.round(b.width * k)), Math.max(8, Math.round(b.height * k)));
    const x = c.getContext('2d', { willReadFrequently: true });
    x.imageSmoothingQuality = 'high'; x.drawImage(b, 0, 0, c.width, c.height);
    b.close();
    return c;
  };
  const dots = (c) => c.getContext('2d').getImageData(0, 0, c.width, c.height);
  const inked = (img) => { const c = sheet(img.width, img.height); c.getContext('2d').putImageData(img, 0, 0); return c; };

  // ---------- 1: photos ----------
  const first = (say = '') => {
    const n = again >= 0 ? again + 1 : pages.length + 1, native = phone;
    screen(n > 1 || again >= 0 ? `Page ${n}` : 'Scan a paper', `${say ? `<div class="err">${esc(say)}</div>` : ''}<div class="dc-ask">${icon('documents', 64)}<p class="muted">Get the whole paper into the picture, in good light. It may be bent or creased.</p>
      ${live ? '<button class="btn primary" id="dcLive">Use the camera</button>' : ''}
      ${native ? `<label class="btn ${live ? '' : 'primary'}">Take a photo<input type="file" accept="image/*" capture="environment" id="dcCam" hidden></label>` : ''}
      <label class="btn">Pick photos<input type="file" accept="image/*" id="dcPics" multiple hidden></label></div>`, pages.length ? `<button class="btn" id="dcBack">Back to the ${pages.length === 1 ? 'page' : 'pages'}</button>` : '');
    const took = async (e) => { const l = [...e.target.files]; if (l.length) await photos(l); };
    if ($('#dcCam', box)) $('#dcCam', box).onchange = took;
    $('#dcPics', box).onchange = took;
    if ($('#dcLive', box)) $('#dcLive', box).onclick = camera;
    if ($('#dcBack', box)) $('#dcBack', box).onclick = () => { again = -1; review(pages.length - 1); };
  };
  let usedCamera = false;
  const auto = () => { try { return localStorage.getItem('dc-auto') !== 'off'; } catch { return true; } };
  const camera = async () => {
    let s;
    try { s = await navigator.mediaDevices.getUserMedia({ audio: false, video: { facingMode: 'environment', width: { ideal: 4096 }, height: { ideal: 3072 } } }); } catch (e) { return void first(e.name === 'NotAllowedError' ? 'The camera isn\'t allowed for this page. Allow it, or pick a photo.' : 'No camera could be opened. Pick a photo instead.'); }
    if (closed) return void s.getTracks().forEach((t) => t.stop());
    usedCamera = true;
    screen(`Page ${again >= 0 ? again + 1 : pages.length + 1}`, '<div class="dc-film"><video id="dcV" playsinline muted autoplay></video><svg id="dcOver" preserveAspectRatio="none"><path/></svg><span class="dc-hint" id="dcHint" role="status"></span></div>',
      `<button class="btn" id="dcAuto" aria-pressed="${auto()}"></button><button class="dc-shut" id="dcShut" aria-label="Take the photo"></button><button class="btn" id="dcLight">Light</button><button class="btn primary" id="dcDone"></button>`);
    stream = s; inCamera = true;
    const v = $('#dcV', box), t = s.getVideoTracks()[0], hint = $('#dcHint', box), over = $('#dcOver', box), done2 = $('#dcDone', box), title = $('.dc-sh b', box);
    v.srcObject = s;
    const here = () => inCamera && stream === s && !closed;
    const count = () => { done2.hidden = !pages.length || again >= 0; done2.textContent = `Done · ${pages.length}`; title.textContent = `Page ${again >= 0 ? again + 1 : pages.length + 1}`; };
    count();
    done2.onclick = () => review(pages.length - 1);
    const autoText = () => { $('#dcAuto', box).textContent = auto() ? 'By itself' : 'By hand'; $('#dcAuto', box).title = auto() ? 'It takes the photo when the page is still' : 'You press the button'; };
    if (!eng || eng.off) $('#dcAuto', box).hidden = true; else autoText();
    $('#dcAuto', box).onclick = (e) => { try { localStorage.setItem('dc-auto', auto() ? 'off' : 'on'); } catch { /* only for now */ } e.target.setAttribute('aria-pressed', auto()); autoText(); };
    let lit = false;
    const light = $('#dcLight', box);
    if (!t.getCapabilities?.().torch) light.hidden = true;
    light.onclick = () => { lit = !lit; t.applyConstraints({ advanced: [{ torch: lit }] }).catch(() => { light.hidden = true; }); };

    let busy = false, still = null, taken = null; // still: since when the page hasn't moved; taken: where the last photo's page was
    const shut = $('#dcShut', box);
    const same = async (pic, film) => { // do the photo and the film show the same?
      try {
        const b = await createImageBitmap(pic), few = (s, w, h) => { const c = sheet(12, 16), x = c.getContext('2d', { willReadFrequently: true }), k = Math.min(w / 12, h / 16); x.imageSmoothingQuality = 'high'; x.drawImage(s, (w - k * 12) / 2, (h - k * 16) / 2, k * 12, k * 16, 0, 0, 12, 16); const d = x.getImageData(0, 0, 12, 16).data, g = []; for (let i = 0; i < d.length; i += 4) g.push(d[i] + d[i + 1] + d[i + 2]); return g; };
        if ((b.width > b.height) !== (film.width > film.height)) { b.close(); return true; }
        const p = few(b, b.width, b.height), q = few(film, film.width, film.height), mean = (l) => l.reduce((s, n) => s + n, 0) / l.length, mp = mean(p), mq = mean(q);
        b.close();
        let pq = 0, pp = 1, qq = 1; // how alike, whatever the brightness: a photo is lit differently
        p.forEach((n, i) => { pq += (n - mp) * (q[i] - mq); pp += (n - mp) ** 2; qq += (q[i] - mq) ** 2; });
        return pq / Math.sqrt(pp * qq) > 0.6;
      } catch { return true; }
    };
    const shoot = async () => {
      if (busy) return;
      busy = true; shut.disabled = true; box.classList.add('dc-flash'); setTimeout(() => box.classList.remove('dc-flash'), 250);
      let pic = null;
      const film = sheet(v.videoWidth, v.videoHeight); film.getContext('2d').drawImage(v, 0, 0);
      if (window.ImageCapture && v.videoWidth < 3000) pic = await Promise.race([new ImageCapture(t).takePhoto().catch(() => null), new Promise((r) => { setTimeout(r, 4000, null); })]); // a real photo is sharper than the film
      if (!here()) return;
      if (pic && !await same(pic, film)) pic = null; // it came late, and the paper was already on its way
      if (!here()) return;
      const more = again < 0 && eng && !eng.off;
      if (!more) return void await photos([pic || film]);
      const p = { look, turn: 0, src: null };
      pages.push(p);
      p.work = (async () => { p.src = pic || await jpeg(film, 0.95); await work(p); })();
      p.work.then(() => { if (p.lost && !closed && pages.includes(p)) toast(`Page ${pages.indexOf(p) + 1}: have a look whether the whole paper is there`); }, () => {});
      count(); hint.textContent = `Page ${pages.length} is in. Next page, or Done.`;
      still = null; busy = false; shut.disabled = false;
    };
    shut.onclick = shoot;
    if (!eng) return;
    // The film goes to the engine a few times a second, small. Its line is drawn over the page.
    const small = sheet(8, 8);
    const spot = (o) => { const x = o.points.map((q) => q[0]), y = o.points.map((q) => q[1]); return [Math.min(...x), Math.min(...y), Math.max(...x), Math.max(...y)]; };
    const far = (a, b) => (a && b ? Math.max(...a.map((n, i) => Math.abs(n - b[i]))) : 1);
    let was = null;
    if (!eng.ready) hint.innerHTML = `Getting ready, only this first time: <span id="dcPart">${Math.round(loaded * 100)} %</span>`;
    if (!await eng.loaded) { if (here()) { hint.textContent = ''; $('#dcAuto', box).hidden = true; } return; }
    await eng.ask('forget').catch(() => {});
    if (here()) hint.textContent = HINTS.none;
    while (here() && !eng.off) {
      if (busy || v.readyState < 2 || !v.videoWidth) { await new Promise((r) => { setTimeout(r, 120); }); continue; }
      const k = Math.min(1, 480 / Math.max(v.videoWidth, v.videoHeight));
      small.width = Math.round(v.videoWidth * k); small.height = Math.round(v.videoHeight * k);
      const x = small.getContext('2d', { willReadFrequently: true }); x.drawImage(v, 0, 0, small.width, small.height);
      const img = x.getImageData(0, 0, small.width, small.height);
      let r;
      try { r = await eng.ask('see', { image: { width: img.width, height: img.height, data: img.data } }, [img.data.buffer]); } catch { if (eng.off) break; r = { outline: null, hint: 'none' }; }
      if (!here()) return;
      if (busy) continue;
      const at = r.outline && spot(r.outline), good = r.hint === 'ok', moved = far(at, was), now = performance.now();
      over.setAttribute('viewBox', '0 0 1 1');
      $('path', over).setAttribute('d', r.outline ? `M${dcAround(r.outline.points).map((q) => q.join(' ')).join('L')}Z` : '');
      over.classList.toggle('good', good);
      if (taken && (!at || far(at, taken) > 0.12)) taken = null; // the paper was changed for the next
      if (!good || moved > 0.02) still = null; else still ??= now;
      was = at;
      if (!taken || !pages.length) hint.textContent = good ? auto() ? 'Hold still…' : 'Ready' : HINTS[r.hint] || HINTS.none;
      if (auto() && good && !taken && still && now - still > 900) { taken = at; await shoot(); if (!here()) return; }
      await new Promise((r2) => { setTimeout(r2, 110); });
    }
  };
  const photos = async (list) => {
    screen('One moment', '<p class="muted"><span class="spin"></span> Looking for the paper…</p>', '');
    await soon();
    const got = [];
    for (const f of list) {
      try { const c = await drawn(f); got.push({ src: await jpeg(c, 0.95), look, turn: 0 }); } catch { toast(`${f.name || 'The photo'} can't be opened here`, 'bad'); }
    }
    if (closed) return;
    if (!got.length) return void first();
    const slow = eng && !eng.ready && !eng.off;
    if (slow) { // the engine is still on its way: only the first time on this phone or computer
      screen('One moment', `<div class="dc-ask"><p class="muted"><span class="spin"></span> The scanner is getting ready, only this first time: <span id="dcPart">${Math.round(loaded * 100)} %</span></p><button class="btn" id="dcSkip">Go on without it</button></div>`, '');
      await Promise.race([eng.loaded, new Promise((r) => { $('#dcSkip', box).onclick = () => { got.forEach((p) => { p.plain = true; }); r(); }; })]);
      if (closed) return;
    }
    if (got.length === 1 && (!eng || eng.off || got[0].plain)) { await corner(got[0]); return void corners(got[0]); }
    for (const p of got) { p.work = work(p); p.work.catch(() => {}); }
    let at = again;
    if (again >= 0) pages.splice(again, 1, ...got); else { at = pages.length; pages.push(...got); }
    again = -1;
    review(at);
  };

  // ---------- 2: its corners, by hand ----------
  /** Finds the corners by this file's own rules. */
  const corner = async (p) => {
    const c = await drawn(p.src), part = (long) => { const k = Math.min(1, long / Math.max(c.width, c.height)), s = sheet(Math.max(8, Math.round(c.width * k)), Math.max(8, Math.round(c.height * k))), x = s.getContext('2d', { willReadFrequently: true }); x.imageSmoothingQuality = 'high'; x.drawImage(c, 0, 0, s.width, s.height); return dots(s); };
    const at = dcCorners(part(320));
    p.sure = !!at; p.at = at ? dcExact(part(1000), at) : [[0.03, 0.03], [0.97, 0.03], [0.97, 0.97], [0.03, 0.97]];
    return c;
  };
  const corners = async (p) => {
    if (!p.at) await corner(p);
    const pic = await drawn(p.src);
    if (closed) return;
    const was = p.at.map((q) => [...q]);
    screen('Is this the paper?', `<div class="dc-cut"><canvas id="dcP"></canvas><svg viewBox="0 0 1 1" preserveAspectRatio="none"><path id="dcL"/></svg>${[0, 1, 2, 3].map((i) => `<button class="dc-dot" data-i="${i}" aria-label="${['Top left', 'Top right', 'Bottom right', 'Bottom left'][i]} corner"></button>`).join('')}<canvas id="dcZoom" width="120" height="120" class="hidden"></canvas></div>`,
      `<button class="btn" id="dcRe">Another photo</button><button class="btn" id="dcAll">Whole photo</button><button class="btn primary" id="dcOK">Use this</button>`);
    const cut = $('.dc-cut', box), c = $('#dcP', box), k = Math.min(1, 1400 / Math.max(pic.width, pic.height)), zoom = $('#dcZoom', box), zx = zoom.getContext('2d');
    c.width = pic.width * k; c.height = pic.height * k;
    c.getContext('2d').drawImage(pic, 0, 0, c.width, c.height);
    cut.style.aspectRatio = `${c.width} / ${c.height}`; cut.style.setProperty('--r', c.width / c.height);
    const place = () => {
      $('#dcL', box).setAttribute('d', `M0 0H1V1H0Z M${p.at.map((q) => q.join(' ')).join('L')}Z`);
      $$('.dc-dot', box).forEach((d, i) => { d.style.left = p.at[i][0] * 100 + '%'; d.style.top = p.at[i][1] * 100 + '%'; });
    };
    place();
    const move = (i, x, y) => { p.at[i] = [Math.min(1, Math.max(0, x)), Math.min(1, Math.max(0, y))]; place(); };
    $$('.dc-dot', box).forEach((d, i) => {
      let from = null;
      const look2 = () => { // what's under the finger, enlarged
        const [x, y] = p.at[i], r = pic.width / 14;
        zx.fillStyle = '#000'; zx.fillRect(0, 0, 120, 120);
        zx.drawImage(pic, x * pic.width - r / 2, y * pic.height - r / 2, r, r, 0, 0, 120, 120);
        zx.strokeStyle = '#ff8c2f'; zx.lineWidth = 1.5; zx.beginPath(); zx.moveTo(60, 40); zx.lineTo(60, 80); zx.moveTo(40, 60); zx.lineTo(80, 60); zx.stroke();
        zoom.classList.remove('hidden'); zoom.classList.toggle('right', x < 0.5 && y < 0.5);
      };
      d.onpointerdown = (e) => { const r = cut.getBoundingClientRect(); d.setPointerCapture(e.pointerId); from = [e.clientX - r.left - p.at[i][0] * r.width, e.clientY - r.top - p.at[i][1] * r.height]; look2(); e.preventDefault(); d.focus(); };
      d.onpointermove = (e) => { if (!from) return; const r = cut.getBoundingClientRect(); move(i, (e.clientX - r.left - from[0]) / r.width, (e.clientY - r.top - from[1]) / r.height); look2(); };
      d.onpointerup = d.onpointercancel = () => { from = null; zoom.classList.add('hidden'); };
      d.onkeydown = (e) => { const s = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key]; if (s) { e.preventDefault(); move(i, p.at[i][0] + s[0] * 0.004, p.at[i][1] + s[1] * 0.004); } };
    });
    let whole = false;
    $('#dcAll', box).onclick = (e) => { whole = !whole; p.at = whole ? [[0, 0], [1, 0], [1, 1], [0, 1]] : was.map((q) => [...q]); e.target.textContent = whole ? 'Back to the edges' : 'Whole photo'; place(); };
    $('#dcRe', box).onclick = () => first();
    $('#dcOK', box).onclick = async (e) => {
      const q = p.at, ok = q.every(([x, y], i) => { const [a, b] = q[(i + 1) % 4], [c2, d] = q[(i + 2) % 4]; return (a - x) * (d - b) - (b - y) * (c2 - a) > 0.001; });
      if (!ok) return void toast('The corners are crossed: put each one on its own corner of the paper', 'bad');
      e.target.disabled = true; e.target.innerHTML = '<span class="spin"></span>';
      p.mine = true; p.lost = false; if (whole) p.plain = true; // the whole photo is wanted as it is
      p.work = work(p); p.work.catch(() => {});
      if (again >= 0) pages[again] = p; else pages.push(p);
      const at = again >= 0 ? again : pages.length - 1;
      again = -1; review(at);
    };
    if (p.sure === false) toast('The edges weren\'t found. Drag the corners onto the paper.');
  };

  // ---------- 3: the pages ----------
  /** Makes the finished page: flat, clean, the right way up. straight: false when only its look or turn changed. */
  const work = async (p, straight = true) => {
    if (straight || !p.flat) {
      let img = null;
      p.lost = p.bent = false;
      if (eng && !eng.off && !p.plain && await eng.loaded) {
        try {
          const flat = (from, straight) => eng.ask('flatten', { image: { width: from.width, height: from.height, data: from.data }, straight }, [from.data.buffer]);
          const cut = async () => { // the photo is cut at the corners first, with a little around them
            const mid = [0, 1].map((k) => p.at.reduce((s, q) => s + q[k], 0) / 4);
            return flat(dcStraight(dots(await drawn(p.src)), p.at.map((q) => q.map((n, k) => Math.min(1, Math.max(0, n + (n - mid[k]) * 0.04))))), true);
          };
          let r, size = null;
          if (p.mine) r = await cut();
          else {
            const from = dots(await drawn(p.src)), { width: w, height: h } = from;
            r = await flat(from, false);
            await corner(p);
            if (p.sure && dcMissed(r.corners, p.at)) r = await cut();
            else { p.at = r.corners; size = dcTrue(p.at, w, h, r.image.width, r.image.height); }
          }
          img = new ImageData(r.image.data, r.image.width, r.image.height);
          p.bent = r.bent;
          if (size) { const c = sheet(...size), x = c.getContext('2d'); x.imageSmoothingQuality = 'high'; x.drawImage(inked(img), 0, 0, ...size); img = dots(c); }
        } catch { p.lost = !p.mine; } // no page found, or too much for this browser: by the rules, then
      }
      if (!img) { const c = p.at && !p.lost ? await drawn(p.src) : await corner(p); img = dcStraight(dots(c), p.at); }
      if (closed) return;
      p.flat = await jpeg(inked(img), 0.95);
    }
    let img = dots(await drawn(p.flat));
    if ((p.look === 'clean' || p.look === 'grey') && eng && !eng.off && eng.ready) {
      try { const r = await eng.ask('clean', { image: { width: img.width, height: img.height, data: img.data } }); img = new ImageData(r.data, r.width, r.height); } catch { img = dcClean(img, 'clean'); }
      if (p.look === 'grey') for (let i = 0, d = img.data; i < d.length; i += 4) d[i] = d[i + 1] = d[i + 2] = 0.3 * d[i] + 0.59 * d[i + 1] + 0.11 * d[i + 2];
    } else if (p.look) img = dcClean(img, p.look);
    const a = inked(img), side = p.turn % 2, o = sheet(side ? a.height : a.width, side ? a.width : a.height), x = o.getContext('2d');
    x.translate(o.width / 2, o.height / 2); x.rotate(p.turn * Math.PI / 2); x.drawImage(a, -a.width / 2, -a.height / 2);
    p.out = await jpeg(o, 0.85); p.w = o.width; p.h = o.height;
    if (p.url) URL.revokeObjectURL(p.url);
    p.url = URL.createObjectURL(p.out); urls.push(p.url);
  };
  let shown = 0;
  const review = async (i) => {
    const p = pages[i], me = ++shown;
    if (!p) return void first();
    screen(pages.length > 1 ? `Page ${i + 1} of ${pages.length}` : 'The page', `<div class="dc-out">${p.out ? '' : '<p class="muted"><span class="spin"></span> Making it flat…</p>'}</div>${pages.length > 1 ? `<div class="dc-strip">${pages.map((_, k) => `<button class="${k === i ? 'on' : ''}" data-p="${k}" aria-label="Page ${k + 1}"></button>`).join('')}</div>` : ''}
      <div class="chips dc-looks">${Object.entries(LOOKS).map(([k, t]) => `<button class="chip ${k === p.look ? 'on' : ''}" data-look="${k}">${t}</button>`).join('')}<button class="chip" id="dcTurn">Turn</button><button class="chip" id="dcEdge">Corners</button>${eng && !eng.off ? `<button class="chip ${p.plain ? '' : 'on'}" id="dcFlat" title="Takes bends and creases out of the page">Flatten</button>` : ''}<button class="chip" id="dcAgain">Retake</button>${i ? '<button class="chip" id="dcUpper">Move forward</button>' : ''}<button class="chip" id="dcRm">Remove</button></div>`,
      '<button class="btn" id="dcAdd">Another page</button><button class="btn primary" id="dcFin">Finish</button>');
    const here = () => me === shown && !closed && $('#dcFin', box);
    const fill = (k) => { const b = $(`[data-p="${k}"]`, box), q = pages[k]; if (b && q.url) b.innerHTML = `<img src="${q.url}" alt="" height="64">`; };
    pages.forEach((q, k) => { const b = $(`[data-p="${k}"]`, box); if (b) b.onclick = () => review(k); fill(k); if (!q.out) q.work?.then(() => { if (here()) fill(k); }, () => {}); });
    $('#dcAdd', box).onclick = () => { if (live && usedCamera) camera(); else first(); };
    $('#dcFin', box).onclick = finish;
    const set = $$('.dc-looks button', box), change = async (b, straight) => { set.forEach((s) => { s.disabled = true; }); b.innerHTML = '<span class="spin"></span>'; await soon(); p.work = work(p, straight); try { await p.work; } catch (e) { toast(e.message, 'bad'); } if (here()) review(i); };
    $$('[data-look]', box).forEach((b) => { b.onclick = () => { look = p.look = b.dataset.look; change(b, false); }; });
    $('#dcTurn', box).onclick = (e) => { p.turn = (p.turn + 1) % 4; change(e.target, false); };
    $('#dcEdge', box).onclick = () => { again = i; corners(p); };
    $('#dcAgain', box).onclick = () => { again = i; if (live && usedCamera) camera(); else first(); };
    if ($('#dcFlat', box)) $('#dcFlat', box).onclick = (e) => { p.plain = !p.plain; if (p.plain && !p.mine) p.at = null; change(e.target, true); };
    if ($('#dcUpper', box)) $('#dcUpper', box).onclick = () => { [pages[i - 1], pages[i]] = [pages[i], pages[i - 1]]; review(i - 1); };
    $('#dcRm', box).onclick = () => { pages.splice(i, 1); review(Math.min(i, pages.length - 1)); };
    if (!p.out) {
      set.forEach((s) => { if (s.id !== 'dcRm' && s.id !== 'dcAgain') s.disabled = true; });
      try { await p.work; } catch (e) { if (here()) { $('.dc-out', box).innerHTML = `<div class="err">${esc(e.message)}</div>`; } return; }
      if (!here()) return;
      set.forEach((s) => { s.disabled = false; });
    }
    $('.dc-out', box).innerHTML = `<img src="${p.url}" alt="Page ${i + 1}">`;
    if ((p.lost || p.bent) && !p.told) { p.told = true; toast(p.lost ? 'Is the whole page there? If not, press Corners.' : 'The page may still be a little bent at an edge. If the text looks odd, press Retake.'); }
  };
  const start = () => { first(); if (app && live) camera(); };

  // ---------- 4: one file ----------
  const finish = () => {
    const now = new Date(), pad = (n) => String(n).padStart(2, '0'), name = `Scan ${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())} ${pad(now.getHours())}.${pad(now.getMinutes())}.${pad(now.getSeconds())}`;
    screen('Save it', `<div class="dc-ask"><label class="f"><span>Name of the file</span><input class="inp" id="dcNm" dir="auto" maxlength="120" value="${name}"></label><p class="small muted">What it is, from whom and until when it's good, RaidPilot reads from the paper itself. You can change all of it afterwards.</p></div>`,
      '<button class="btn" id="dcBk">Back</button><button class="btn primary" id="dcSv">Save</button>');
    $('#dcBk', box).onclick = () => review(pages.length - 1);
    $('#dcSv', box).onclick = async (e) => {
      const nm = ($('#dcNm', box).value.trim() || name).replace(/\.pdf$/i, '');
      e.target.disabled = true; e.target.innerHTML = '<span class="spin"></span>';
      try {
        const list = [];
        for (const p of pages) { await p.work; list.push({ jpeg: new Uint8Array(await p.out.arrayBuffer()), w: p.w, h: p.h }); }
        if (await done(new File([dcPDF(list)], nm + '.pdf', { type: 'application/pdf', lastModified: Date.now() }))) return void close();
      } catch (x) { toast(x.message, 'bad'); }
      if (!closed) { e.target.disabled = false; e.target.textContent = 'Save'; }
    };
  };
  start();
}
