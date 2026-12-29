package app.shelf.sync;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;

/**
 * Files to and from RaidPilot and Shelf in small pieces, each with its checksum, in the way BitTorrent
 * (version 2) does it: in any order, several at once, and what broke off goes on where it was, also after
 * the phone was started again. The server's side, and how it works, is in s71-hub's apps/shelf/transfer.
 */
final class Transfer {
    static final int LEAF = 16 << 10, MIN = 128 << 10, SMALL = 4 << 20;
    private static final int RUN = 16 << 20, WINDOW = 96, LANES = 3; // the window is in pieces: 12 MB waiting for an earlier one
    private static final long AIM = 2000, STILL = 60_000, PATIENT = 5 * 60_000;

    /** A file, from its beginning each time: it's read from several places at once. */
    interface Source { InputStream open() throws IOException; }

    /** Opens a request to an address of the server, with the sign-in. */
    interface Http { HttpURLConnection open(String method, String path) throws IOException; }

    /** Signs in again when the sign-in has run out. */
    interface Login { void again() throws IOException; }

    interface Seen { void at(long done, long all) throws IOException; }

    /** The server is from before it knew pieces. */
    static final class Unknown extends IOException {
        Unknown() { super("the server needs an update"); }
    }

    /** It won't get better by trying again. */
    static final class Refused extends IOException {
        final int code;
        Refused(int code, String text) { super(text); this.code = code; }
    }

    /** What the address answered. */
    static final class Answer {
        final int code;
        final byte[] body;
        Answer(int code, byte[] body) { this.code = code; this.body = body; }
        JSONObject json() {
            try { return new JSONObject(new String(body, StandardCharsets.UTF_8)); } catch (JSONException e) { return new JSONObject(); }
        }
    }

    private final Http http;
    private final Login login;
    private final ShelfClient.Cancel cancel;
    private final Seen seen;
    private final List<Req> open = new ArrayList<>(); // under itself
    private volatile IOException dead;                // why all of it stops
    private volatile long last = System.currentTimeMillis();
    long patient = PATIENT;

    Transfer(Http http, Login login, ShelfClient.Cancel cancel, Seen seen) {
        this.http = http;
        this.login = login;
        this.cancel = cancel;
        this.seen = seen;
    }

    // ---------- checksums ----------

    static MessageDigest sha() {
        try { return MessageDigest.getInstance("SHA-256"); } catch (NoSuchAlgorithmException e) { throw new IllegalStateException(e); }
    }

    /** The root of a tree of checksums that is width wide; what's missing of it is pad. */
    private static byte[] tree(List<byte[]> l, long width, byte[] pad) {
        MessageDigest h = sha();
        for (; width > 1; width /= 2) {
            List<byte[]> up = new ArrayList<>((l.size() + 1) / 2);
            for (int i = 0; i < l.size(); i += 2) {
                h.update(l.get(i));
                h.update(i + 1 < l.size() ? l.get(i + 1) : pad);
                up.add(h.digest());
            }
            l = up;
            h.update(pad);
            h.update(pad);
            pad = h.digest();
        }
        return l.isEmpty() ? pad : l.get(0);
    }

    private static long pow2(long n) { long p = 1; while (p < n) p *= 2; return p; }

    static long pieceSize(long size) {
        long p = MIN;
        while ((size + p - 1) / p > 1 << 17) p *= 2;
        return p;
    }

    /** only: the file has just this piece. */
    static byte[] pieceSum(byte[] b, int len, long piece, boolean only) {
        MessageDigest h = sha();
        List<byte[]> l = new ArrayList<>();
        for (int i = 0; i < len; i += LEAF) {
            h.update(b, i, Math.min(LEAF, len - i));
            l.add(h.digest());
        }
        return tree(l, only ? pow2(l.size()) : piece / LEAF, new byte[32]);
    }

    static byte[] root(List<byte[]> sums, long piece) {
        if (sums.isEmpty()) return new byte[32];
        if (sums.size() == 1) return sums.get(0);
        return tree(sums, pow2(sums.size()), tree(new ArrayList<>(), piece / LEAF, new byte[32]));
    }

    // ---------- requests ----------

    private static boolean passing(int c) { return c == 0 || c == 408 || c == 425 || c == 429 || c >= 500 && c != 501 && c != 507; }

    private void check() throws IOException {
        if (dead != null) throw dead;
        if (cancel != null && cancel.cancelled()) throw new IOException("Cancelled");
    }

    /** One request, which is cut off when nothing moves for a minute or it isn't wanted any more. */
    private final class Req implements AutoCloseable {
        final HttpURLConnection con;
        volatile long moved = System.currentTimeMillis();
        Req(String method, String path) throws IOException {
            con = http.open(method, path);
            synchronized (open) { open.add(this); }
        }
        @Override public void close() { synchronized (open) { open.remove(this); } }
    }

    private final Object telling = new Object();
    private long told = -1;

    /** Says how far it is: one lane at a time, and never backwards. What it throws ends the transfer. */
    private void tell(long done, long all) throws Refused {
        if (seen == null) return;
        synchronized (telling) {
            if (done <= told) return;
            told = done;
            try { seen.at(done, all); } catch (IOException e) { throw new Refused(0, e.getMessage()); }
        }
    }

    /** Looks after the requests while run goes on. */
    private <T> T watched(Work<T> run) throws IOException {
        Thread t = new Thread(() -> {
            try {
                while (true) {
                    Thread.sleep(500);
                    boolean off = dead != null || cancel != null && cancel.cancelled();
                    synchronized (open) {
                        for (Req r : open) if (off || System.currentTimeMillis() - r.moved > STILL) r.con.disconnect();
                    }
                }
            } catch (InterruptedException e) { /* done */ }
        }, "transfer-watch");
        t.setDaemon(true);
        t.start();
        try { return run.go(); } finally { t.interrupt(); }
    }

    private interface Work<T> { T go() throws IOException; }
    private interface Body { void write(OutputStream o, Req r) throws IOException; }

    private static byte[] all(InputStream in, int most) throws IOException {
        if (in == null) return new byte[0];
        try (InputStream i = in) {
            ByteArrayOutputStream b = new ByteArrayOutputStream();
            byte[] buf = new byte[16 << 10];
            for (int n; b.size() < most && (n = i.read(buf)) > 0; ) b.write(buf, 0, n);
            return b.toByteArray();
        }
    }

    /** What the server says of a file: its state, or the code alone when a proxy answered instead. */
    private static final class Said {
        int code;
        JSONObject j; // null: not from the server's transfers
        String state() { return j == null ? "" : j.optString("state"); }
        String error() { return j != null && !j.optString("error").isEmpty() ? j.optString("error") : code == 0 ? "The connection kept breaking off" : "The server answered HTTP " + code; }
        Answer answer() { return new Answer(j.optInt("code"), Base64.getDecoder().decode(j.optString("body"))); }
        /** The address has answered, and it won't say anything else soon. */
        boolean over() { return "done".equals(state()) || "failed".equals(state()) && !passing(j.optInt("code")); }
    }

    private Said ask(String method, String path, Map<String, String> head, long len, Body body) throws IOException {
        Said s = once(method, path, head, len, body);
        if (s.code == 401 && login != null) {
            login.again();
            s = once(method, path, head, len, body);
        }
        if (s.code == 401) throw new Refused(401, "signed out");
        return s;
    }

    /** One try; code 0 is a connection that broke. */
    private Said once(String method, String path, Map<String, String> head, long len, Body body) throws IOException {
        check();
        Said s = new Said();
        try (Req r = new Req(method, "/api/pieces" + path)) {
            try {
                r.con.setReadTimeout((int) STILL);
                if (head != null) for (Map.Entry<String, String> e : head.entrySet()) r.con.setRequestProperty(e.getKey(), e.getValue());
                if (body != null) {
                    r.con.setDoOutput(true);
                    r.con.setFixedLengthStreamingMode(len);
                    try (OutputStream o = r.con.getOutputStream()) {
                        body.write(o, r);
                    } catch (Refused e) {
                        throw e;
                    } catch (IOException e) { // perhaps it said why before all of it was sent
                        check();
                    }
                }
                s.code = r.con.getResponseCode();
                byte[] b = all(s.code >= 400 ? r.con.getErrorStream() : r.con.getInputStream(), 8 << 20);
                try { s.j = new JSONObject(new String(b, StandardCharsets.UTF_8)); } catch (JSONException e) { /* a proxy's page */ }
                if (s.j != null && !s.j.has("state")) s.j = null;
                if (s.j == null && s.code < 400) s.code = 0;
            } catch (Refused e) {
                r.con.disconnect();
                throw e;
            } catch (IOException e) {
                r.con.disconnect();
                check();
                s.code = 0;
                s.j = null;
            }
        }
        return s;
    }

    /** Waits before another try, longer each time, and gives up when nothing got through for too long. */
    private void again(int tries, String why) throws IOException {
        if (System.currentTimeMillis() - last > patient) throw new IOException(why);
        long d = Math.min(20_000, 300L << Math.min(tries, 7));
        d = d / 2 + (long) (Math.random() * d / 2);
        for (long end = System.currentTimeMillis() + d, left; (left = end - System.currentTimeMillis()) > 0; ) {
            check();
            try { Thread.sleep(Math.min(left, 200)); } catch (InterruptedException e) { Thread.currentThread().interrupt(); throw new IOException("Cancelled"); }
        }
    }

    // ---------- sending ----------

    /** Sends a file to an address of the server and returns what it says. key is what the server finds a file by that was cut off. */
    Answer send(String method, String to, String type, long size, String key, Source src) throws IOException {
        return watched(() -> new Sending(method, to, type, size, key, src).go());
    }

    private final class Sending {
        final long size, piece;
        final Source src;
        final int count;
        final byte[][] sums;
        final boolean[] got, on;
        final JSONObject start = new JSONObject();
        final long[] flying = new long[LANES];
        String id = "";
        int n, most;
        boolean old;

        Sending(String method, String to, String type, long size, String key, Source src) throws IOException {
            this.size = size;
            this.src = src;
            piece = pieceSize(size);
            count = (int) ((size + piece - 1) / piece);
            sums = new byte[count][];
            got = new boolean[count];
            on = new boolean[count];
            most = Math.max(1, (int) (RUN / piece));
            try {
                start.put("key", ShelfClient.sha256Hex(key.getBytes(StandardCharsets.UTF_8))).put("run", UUID.randomUUID().toString()).put("to", to).put("method", method).put("type", type == null ? "" : type).put("size", size);
            } catch (JSONException e) { throw new IOException(e); }
        }

        int length(int i) { return (int) Math.min(piece, size - i * piece); }

        String root() { return ShelfClient.hex(Transfer.root(Arrays.asList(sums), piece)); }

        void show() throws Refused {
            long d;
            synchronized (this) { d = n * piece; for (long f : flying) d += f; }
            tell(Math.min(size, d), size);
        }

        /** Reads the next piece of in, and its checksum. */
        void read(InputStream in, int i, byte[] b) throws IOException {
            int k = length(i);
            for (int at = 0, r; at < k; at += r) {
                try { r = in.read(b, at, k - at); } catch (IOException e) { throw new Refused(0, "The file can't be read: " + e.getMessage()); }
                if (r < 0) throw new Refused(0, "The file got shorter while it was being sent");
            }
            if (i == count - 1) {
                int more;
                try { more = in.read(); } catch (IOException e) { more = -1; }
                if (more >= 0) throw new Refused(0, "The file got longer while it was being sent");
            }
            byte[] h = pieceSum(b, k, piece, count == 1);
            synchronized (this) {
                if (sums[i] != null && !Arrays.equals(sums[i], h)) throw new Refused(409, "The file changed while it was being sent");
                sums[i] = h;
            }
        }

        InputStream at(int i) throws IOException {
            InputStream in;
            try { in = src.open(); } catch (IOException e) { throw new Refused(0, "The file can't be read: " + e.getMessage()); }
            if (in == null) throw new Refused(0, "The file can't be read");
            try { ShelfClient.skipFully(in, i * piece); } catch (IOException e) { in.close(); throw new Refused(0, "The file got shorter while it was being sent"); }
            return in;
        }

        void parts(OutputStream o, Req r, int from, int k, int lane) throws IOException {
            byte[] b = new byte[(int) Math.min(piece, size)];
            long sent = 0;
            try (InputStream in = at(from)) {
                for (int i = from; i < from + k; i++) {
                    check();
                    read(in, i, b);
                    o.write(sums[i]);
                    for (int at = 0, len = length(i), w; at < len; at += w) {
                        w = Math.min(32 << 10, len - at);
                        o.write(b, at, w);
                        r.moved = System.currentTimeMillis();
                        sent += w;
                        synchronized (this) { flying[lane] = sent; }
                        show();
                    }
                }
            }
        }

        long bytes(int from, int k) { long l = 0; for (int i = from; i < from + k; i++) l += 32 + length(i); return l; }

        void bye(Answer a) {
            if (id.isEmpty() || a != null && (a.code >= 500 || a.code == 401 || a.code == 403 || a.code == 409 || a.code == 423)) return; // no for now: the file stays there
            try (Req r = new Req("DELETE", "/api/pieces/" + id)) {
                r.con.setReadTimeout(10_000);
                r.con.getResponseCode();
            } catch (IOException e) { /* it's forgotten by itself */ }
        }

        Answer end(Said s) throws IOException {
            Answer a = s.answer();
            bye(a);
            tell(size, size);
            return a;
        }

        Said settle(Said s) throws IOException { // the address takes its time
            while ("working".equals(s.state())) {
                last = System.currentTimeMillis();
                s = ask("GET", "/" + id + "?wait=1", null, 0, null);
            }
            return s;
        }

        Answer go() throws IOException {
            if (size <= SMALL) { // all of it in one request
                byte[][] b = new byte[count][];
                try (InputStream in = at(0)) {
                    for (int i = 0; i < count; i++) read(in, i, b[i] = new byte[length(i)]);
                }
                Map<String, String> head = new HashMap<>();
                try { head.put("X-Transfer", Base64.getEncoder().encodeToString(new JSONObject(start.toString()).put("root", root()).toString().getBytes(StandardCharsets.UTF_8))); } catch (JSONException e) { throw new IOException(e); }
                head.put("Content-Type", "application/octet-stream");
                Said s = ask("PUT", "/one", head, bytes(0, count), (o, r) -> {
                    long sent = 0;
                    for (int i = 0; i < count; i++) {
                        o.write(sums[i]);
                        for (int at = 0, w; at < b[i].length; at += w) {
                            w = Math.min(32 << 10, b[i].length - at);
                            o.write(b[i], at, w);
                            r.moved = System.currentTimeMillis();
                            tell(sent += w, size);
                        }
                    }
                });
                known(s);
                if (s.j != null) id = s.j.optString("id");
                s = settle(s);
                if (s.over()) return end(s);
                if ("refused".equals(s.state()) && !passing(s.code) && s.code != 404 && s.code != 409) throw new Refused(s.code, s.error());
            }
            for (int tries = 0; ; tries++) {
                try {
                    return whole();
                } catch (Refused e) {
                    if (e.code == 409) bye(null);
                    if (e.code != 404 || tries > 20 || id.isEmpty()) throw e; // forgotten by the server: from the start
                    Arrays.fill(got, false);
                    Arrays.fill(on, false);
                    n = 0;
                }
            }
        }

        void known(Said s) throws Unknown {
            if (s.j == null && (s.code == 403 || s.code == 404 || s.code == 405 || s.code == 501)) throw new Unknown();
        }

        synchronized void learn(JSONObject j) {
            if (!j.has("have")) return;
            byte[] b = Base64.getDecoder().decode(j.optString("have"));
            if (b.length == 0) return;
            int k = 0;
            for (int i = 0; i < count; i++) if (got[i] = i >> 3 < b.length && (b[i >> 3] & 128 >> (i & 7)) != 0) k++;
            if (k > n) last = System.currentTimeMillis();
            n = k;
        }

        Answer whole() throws IOException {
            byte[] in = start.toString().getBytes(StandardCharsets.UTF_8);
            Map<String, String> head = java.util.Collections.singletonMap("Content-Type", "application/json");
            Said s;
            for (int tries = 0; ; tries++) {
                s = ask("POST", "/start", head, in.length, (o, r) -> o.write(in));
                known(s);
                if (s.code == 200) break;
                if (!passing(s.code)) { id = ""; throw new Refused(s.code, s.error()); }
                again(tries, s.error());
            }
            id = s.j.optString("id");
            if ("done".equals(s.state())) return end(s);
            if (s.j.optLong("piece") != piece) throw new Unknown();
            learn(s.j);
            for (int tries = 0; ; tries++) {
                show();
                lanes(this::lane);
                // Pieces that were there from before: are they this file's? Reading them here costs next to nothing.
                byte[] b = null;
                for (int i = 0; i < count; i++) if (sums[i] == null) {
                    old = true;
                    if (b == null) b = new byte[(int) Math.min(piece, size)];
                    try (InputStream f = at(i)) { for (; i < count && sums[i] == null; i++) { check(); read(f, i, b); } }
                }
                byte[] fin = ("{\"root\":\"" + root() + "\"}").getBytes(StandardCharsets.UTF_8);
                s = settle(ask("POST", "/" + id + "/finish", head, fin.length, (o, r) -> o.write(fin)));
                if (s.over()) return end(s);
                if ("refused".equals(s.state()) && s.code == 409 && old) { // they're another file's: all of it is sent again
                    old = false;
                    throw new Refused(404, s.error());
                }
                if (s.code == 404 || "refused".equals(s.state())) throw new Refused(s.code, s.error());
                if ("failed".equals(s.state())) {
                    if (tries > 5) return s.answer();
                } else if (s.j != null) {
                    last = System.currentTimeMillis();
                    learn(s.j);
                } else if (!passing(s.code)) throw new Refused(s.code, s.error());
                again(tries, s.error());
            }
        }

        /** Takes up to k pieces in a row that aren't there and aren't on their way: from, how many. */
        synchronized int[] next(int k) {
            int from = 0, c = 0;
            while (from < count && (got[from] || on[from])) from++;
            for (int i = from; i < count && c < Math.min(k, most) && !got[i] && !on[i]; i++, c++) on[i] = true;
            return new int[]{from, c};
        }

        void lane(int me) throws IOException {
            int run = 2, tries = 0;
            while (true) {
                check();
                int[] x = next(Math.max(1, run));
                int from = x[0], k = x[1];
                if (k == 0) return;
                long t = System.currentTimeMillis();
                Said s = null;
                try {
                    s = ask("PUT", "/" + id + "?from=" + from, java.util.Collections.singletonMap("Content-Type", "application/octet-stream"), bytes(from, k), (o, r) -> parts(o, r, from, k, me));
                } finally {
                    synchronized (this) {
                        flying[me] = 0;
                        for (int i = from; i < from + k; i++) {
                            on[i] = false;
                            if (s != null && s.code == 200 && !got[i]) { got[i] = true; n++; }
                        }
                    }
                }
                if (s.code == 200) {
                    last = System.currentTimeMillis();
                    tries = 0;
                    run = (int) Math.max(1, Math.min(k * 2L, k * AIM / Math.max(5, last - t)));
                    show();
                    continue;
                }
                if (s.code == 413) {
                    if (k == 1) throw new Refused(413, "A proxy in front of the server lets nothing through, not even small pieces");
                    synchronized (this) { most = Math.max(1, k / 2); }
                    continue;
                }
                if (s.code != 422 && !passing(s.code)) throw new Refused(s.code, s.error());
                run = Math.max(1, k / 2);
                again(tries++, s.error());
                Said now = ask("GET", "/" + id, null, 0, null); // what arrived before it broke counts
                if (now.code == 200) learn(now.j);
                else if (now.code == 404) throw new Refused(404, now.error());
            }
        }
    }

    private interface Lane { void go(int me) throws IOException; }

    /** Runs lanes at once until all are done; the first that fails stops the others. */
    private void lanes(Lane l) throws IOException {
        Thread[] t = new Thread[LANES];
        for (int i = 0; i < LANES; i++) {
            final int me = i;
            t[i] = new Thread(() -> {
                try { l.go(me); } catch (IOException e) { stop(e); } catch (RuntimeException e) { stop(new IOException(e)); }
            }, "transfer-" + i);
            t[i].start();
        }
        boolean cut = false;
        for (Thread x : t) while (x.isAlive()) {
            try { x.join(); } catch (InterruptedException e) { cut = true; stop(new IOException("Cancelled")); }
        }
        if (cut) Thread.currentThread().interrupt();
        IOException e = dead;
        dead = null; // the caller may go on, from the start
        if (e != null) throw e;
        check();
    }

    private synchronized void stop(IOException e) {
        if (dead == null) dead = e;
        synchronized (open) { for (Req r : open) r.con.disconnect(); }
    }

    // ---------- fetching ----------

    /**
     * Fetches what's at an address and writes it to out in order, from the byte have on. size is what it
     * should be (-1: whatever it is). Pieces that come early wait in memory for the ones before them.
     */
    long fetch(String of, long have, long size, OutputStream out) throws IOException {
        return fetch(of, have, size, out, Long.MAX_VALUE);
    }

    long fetch(String of, long have, long size, OutputStream out, long limit) throws IOException {
        return watched(() -> new Fetching(of, have, size, out, limit).go());
    }

    private final class Fetching {
        final String of;
        final long have, limit;
        final OutputStream out;
        long size;
        String tag = "";
        int next, written;
        final ArrayDeque<Integer> back = new ArrayDeque<>(); // to be fetched again
        final Map<Integer, byte[]> early = new HashMap<>();

        Fetching(String of, long have, long size, OutputStream out, long limit) {
            this.limit = limit;
            this.of = of;
            this.have = have;
            this.size = size;
            this.out = out;
            next = written = (int) (have / MIN);
        }

        int count() { return (int) ((size + MIN - 1) / MIN); }

        /** Fetches k pieces, and returns how many came. */
        int part(int from, int k, String[] why) throws IOException {
            for (int go = 0; ; go++) {
                check();
                int came = 0;
                try (Req r = new Req("GET", "/api/pieces/read?of=" + ShelfClient.enc(of) + "&from=" + from + "&count=" + k + (tag.isEmpty() ? "" : "&tag=" + ShelfClient.enc(tag)))) {
                    try {
                        r.con.setReadTimeout((int) STILL);
                        int c = r.con.getResponseCode();
                        if (c != 200) {
                            JSONObject j = new JSONObject();
                            try { j = new JSONObject(new String(all(r.con.getErrorStream(), 1 << 16), StandardCharsets.UTF_8)); } catch (JSONException e) { /* a proxy's page */ }
                            if (c == 401 && login != null && go == 0) { login.again(); continue; }
                            if (c == 401) throw new Refused(401, "signed out");
                            if (tag.isEmpty() && (c == 501 || r.con.getHeaderField("X-Transfer") == null && (c == 403 || c == 404 || c == 405))) throw new Unknown();
                            why[0] = j.optString("error", "The server answered HTTP " + c);
                            if (passing(c)) return 0;
                            throw new Refused(c == 412 ? 409 : c, c == 412 ? "The file changed on the server during the download" : why[0]);
                        }
                        String s = r.con.getHeaderField("X-Transfer-Size");
                        if (s == null) { why[0] = "A proxy answered instead of the server"; r.con.disconnect(); return 0; }
                        long all;
                        try { all = Long.parseLong(s); }
                        catch (NumberFormatException bad) { throw new Refused(0, "Invalid transfer size"); }
                        if (all < have || all < 0) throw new Refused(409, "The file changed during download");
                        if (all > limit) throw new Refused(413, "This file is too large");
                        synchronized (this) {
                            if (size >= 0 && all != size) throw new Refused(409, "The file changed on the server during the download");
                            size = all;
                            String t = r.con.getHeaderField("X-Transfer-Tag");
                            if (t != null) tag = t;
                        }
                        try (InputStream in = r.con.getInputStream()) {
                            byte[] sum = new byte[32];
                            for (int i = from; i < from + k && i < count(); i++) {
                                full(in, sum, r);
                                byte[] b = new byte[(int) Math.min(MIN, size - (long) i * MIN)];
                                full(in, b, r);
                                if (!Arrays.equals(sum, pieceSum(b, b.length, MIN, size <= MIN))) throw new IOException("A piece arrived damaged");
                                came++;
                                last = System.currentTimeMillis();
                                put(i, b);
                            }
                        }
                        return k;
                    } catch (Refused | Unknown e) {
                        r.con.disconnect();
                        throw e;
                    } catch (IOException e) {
                        r.con.disconnect();
                        check();
                        why[0] = String.valueOf(e.getMessage());
                        return came;
                    }
                }
            }
        }

        void full(InputStream in, byte[] b, Req r) throws IOException {
            for (int at = 0, k; at < b.length; at += k) {
                if ((k = in.read(b, at, b.length - at)) < 0) throw new EOFException("The connection broke off");
                r.moved = System.currentTimeMillis();
            }
        }

        synchronized void put(int i, byte[] b) throws IOException {
            if (i < written || early.containsKey(i)) return;
            early.put(i, b);
            for (byte[] x; (x = early.remove(written)) != null; written++) {
                int skip = (int) Math.max(0, Math.min(x.length, have - (long) written * MIN));
                try { out.write(x, skip, x.length - skip); } catch (IOException e) { throw new Refused(0, "It can't be written on this phone: " + e.getMessage()); }
                notifyAll();
            }
            tell(Math.min(size, Math.max(have, (long) written * MIN)), size);
        }

        /** The next run of pieces, not too far ahead of what's written; null when there's nothing left to start. */
        synchronized int[] take(int run) throws IOException {
            while (true) {
                check();
                Integer b = back.poll();
                if (b != null) return new int[]{b, 1};
                if (next >= count()) return null;
                if (next - written < WINDOW) {
                    int k = Math.min(run, Math.min(count() - next, WINDOW - (next - written)));
                    next += k;
                    return new int[]{next - k, k};
                }
                try { wait(200); } catch (InterruptedException e) { Thread.currentThread().interrupt(); throw new IOException("Cancelled"); }
            }
        }

        void lane(int me) throws IOException {
            int run = 2, tries = 0;
            String[] why = {""};
            for (int[] x; (x = take(run)) != null; ) {
                long t = System.currentTimeMillis();
                int came = part(x[0], x[1], why);
                if (came == x[1]) {
                    run = (int) Math.max(1, Math.min(Math.min(WINDOW / 2, x[1] * 2L), x[1] * AIM / Math.max(5, System.currentTimeMillis() - t)));
                    tries = 0;
                    continue;
                }
                synchronized (this) { for (int i = x[0] + came; i < x[0] + x[1]; i++) back.add(i); }
                run = Math.max(1, x[1] / 2);
                again(came > 0 ? 0 : tries++, why[0]);
            }
        }

        long go() throws IOException {
            // the first pieces alone: they tell the size and the version
            String[] why = {""};
            for (int tries = 0; size < 0 || tag.isEmpty(); tries++) {
                int came = part(next, 2, why);
                next += came;
                if (came == 2) break;
                again(tries, why[0]);
            }
            do lanes(this::lane); while (!back.isEmpty()); // one that failed after the others were done
            if (written < count()) throw new IOException("The download isn't whole");
            return size;
        }
    }

    // ---------- small helpers ----------

    static Source of(byte[] b) { return () -> new ByteArrayInputStream(b); }
}
