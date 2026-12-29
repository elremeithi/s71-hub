package app.shelf.sync;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Talks to a Shelf server over its HTTP API. Uploads are sent in chunks that
 * the server appends to a hidden part file, so an interrupted transfer resumes
 * where it stopped; the server checks size and SHA-256 before the file appears.
 */
public class ShelfClient {
    public static final int CHUNK = 8 * 1024 * 1024;

    public interface TokenListener { void onToken(String token); }

    public interface Progress {
        /** Bytes of the current file transferred so far. */
        void onBytes(long done, long total);
    }

    public interface Cancel { boolean cancelled(); }

    public static class ApiException extends IOException {
        public final int status;
        public ApiException(int status, String msg) { super(msg); this.status = status; }
    }

    public static class Entry {
        public final String name;
        public final boolean dir;
        public final long size, mtime;
        Entry(String name, boolean dir, long size, long mtime) { this.name = name; this.dir = dir; this.size = size; this.mtime = mtime; }
    }

    public static class Tree {
        public boolean exists, writable;
        /** Nothing in it was unreadable; deletions go to a trash; the pictures of notes are in it. Servers before 26 December 2026 say none of them. */
        public boolean whole, trash, pictures;
        public final Map<String, long[]> files = new LinkedHashMap<>(); // path -> {size, mtime}
        public final java.util.Set<String> dirs = new java.util.HashSet<>();
    }

    public static class UploadResult {
        public String path, sha256;
        public long size;
        public boolean duplicate;
    }

    private final String base;
    private final String user, password;
    private volatile String token;
    private TokenListener tokenListener;
    /** The web view's sign-in at the hub, for a Shelf shown inside it (casting asks for a TV link). */
    String cookie;

    public ShelfClient(String baseUrl, String user, String password, String token) {
        String b = baseUrl.trim();
        if (!b.matches("(?i)^https?://.*")) b = "http://" + b;
        while (b.endsWith("/")) b = b.substring(0, b.length() - 1);
        this.base = b;
        this.user = user;
        this.password = password;
        this.token = token;
    }

    public String baseUrl() { return base; }
    public String token() { return token; }
    public void setTokenListener(TokenListener l) { tokenListener = l; }

    static String enc(String s) {
        try { return URLEncoder.encode(s, "UTF-8").replace("+", "%20"); } catch (Exception e) { throw new RuntimeException(e); }
    }

    /** URL path for a server file, each segment encoded. */
    public String fileUrl(String path) {
        StringBuilder sb = new StringBuilder(base).append("/files");
        for (String seg : path.split("/")) if (!seg.isEmpty()) sb.append('/').append(enc(seg));
        return sb.toString();
    }

    // ---- low level -----------------------------------------------------------

    private HttpURLConnection open(String method, String url) throws IOException {
        HttpURLConnection c = (HttpURLConnection) new URL(url).openConnection();
        c.setRequestMethod(method);
        c.setConnectTimeout(15000);
        c.setReadTimeout(120000);
        c.setRequestProperty("X-Shelf", "1");
        if (token != null && !token.isEmpty()) {
            if (token.startsWith("rpf.")) {
                if (!url.startsWith("https://") || !HubUrl.inside(base, url)) throw new IOException("Use the paired HTTPS server");
                c.setInstanceFollowRedirects(false);
            }
            c.setRequestProperty("Authorization", "Bearer " + token);
        }
        if (cookie != null) { c.setRequestProperty("Cookie", cookie); c.setInstanceFollowRedirects(false); }
        return c;
    }

    static String readAll(InputStream in) throws IOException {
        if (in == null) return "";
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[16384];
        int n;
        while ((n = in.read(buf)) > 0) out.write(buf, 0, n);
        in.close();
        return out.toString("UTF-8");
    }

    private JSONObject result(HttpURLConnection c) throws IOException {
        int code = c.getResponseCode();
        if (code >= 200 && code < 300 && paired() && !folderChecked) {
            noPieces = !"1".equals(c.getHeaderField("X-RaidPilot-Folder-Pieces"));
            folderChecked = true;
        }
        String body = readAll(code >= 400 ? c.getErrorStream() : c.getInputStream());
        JSONObject j;
        try { j = body.isEmpty() ? new JSONObject() : new JSONObject(body); }
        catch (Exception e) {
            if (code >= 400) throw new ApiException(code, "HTTP " + code + " from the server");
            throw new IOException("The server sent an unexpected answer. Is this the address of a Shelf server?");
        }
        if (code >= 400) {
            ApiException ex = new ApiException(code, j.optString("error", "HTTP " + code));
            if (code == 409 && j.has("offset")) throw new OffsetException(j.optLong("offset"));
            throw ex;
        }
        return j;
    }

    static class OffsetException extends ApiException {
        final long offset;
        OffsetException(long offset) { super(409, "offset mismatch"); this.offset = offset; }
    }

    private interface Call { JSONObject run() throws IOException; }

    /** Runs a request, logging in again once if the token has expired. */
    private JSONObject authed(Call call) throws IOException {
        try {
            return call.run();
        } catch (ApiException e) {
            if (e.status != 401 || user == null || user.isEmpty()) throw e;
            login();
            return call.run();
        }
    }

    private JSONObject get(String pathAndQuery) throws IOException {
        return authed(() -> result(open("GET", base + pathAndQuery)));
    }

    private JSONObject postJson(String path, JSONObject body) throws IOException {
        return authed(() -> {
            HttpURLConnection c = open("POST", base + path);
            c.setDoOutput(true);
            c.setRequestProperty("Content-Type", "application/json");
            byte[] b = body.toString().getBytes(StandardCharsets.UTF_8);
            c.setFixedLengthStreamingMode(b.length);
            try (OutputStream o = c.getOutputStream()) { o.write(b); }
            return result(c);
        });
    }

    // ---- API -----------------------------------------------------------------

    /** Checks the address and logs in. Returns whether the server is read-only. */
    public boolean connect() throws IOException {
        JSONObject me;
        try { me = result(open("GET", base + "/api/me")); }
        catch (java.net.UnknownHostException e) { throw new IOException("Cannot find the server " + e.getMessage()); }
        if (!"shelf".equals(me.optString("app")) || me.optInt("sync") < 1)
            throw new IOException("This server does not support sync. Update Shelf on the server to the latest version.");
        if (!me.optBoolean("authed")) login();
        return me.optBoolean("readonly");
    }

    /** Links a TV can open for one file without logging in (valid for a day). */
    public JSONObject castLink(String path) throws IOException {
        JSONObject j = get("/api/cast/link?p=" + enc(path));
        if (!j.has("file")) throw new IOException("Update Shelf on the server to cast to TVs");
        return j;
    }

    /** The server's version and build, like "1.3 · build 4f2c…", or "" for servers too old to say. */
    public String serverVersion() throws IOException {
        JSONObject me = result(open("GET", base + "/api/me"));
        String v = me.optString("version");
        String b = me.optString("build");
        if (v.isEmpty()) return "";
        return v + (b.isEmpty() ? "" : " · build " + b);
    }

    public void login() throws IOException {
        JSONObject in = new JSONObject();
        try { in.put("user", user); in.put("password", password); } catch (Exception ignored) {}
        HttpURLConnection c = open("POST", base + "/api/login");
        c.setRequestProperty("Authorization", "");
        c.setDoOutput(true);
        c.setRequestProperty("Content-Type", "application/json");
        byte[] b = in.toString().getBytes(StandardCharsets.UTF_8);
        try (OutputStream o = c.getOutputStream()) { o.write(b); }
        JSONObject j = result(c);
        token = j.optString("token", null);
        if (tokenListener != null) tokenListener.onToken(token);
    }

    /** One folder level, for the folder picker. */
    public List<Entry> list(String path) throws IOException {
        JSONObject j = get("/api/ls?p=" + enc(path));
        JSONArray a = j.optJSONArray("entries");
        List<Entry> out = new ArrayList<>();
        if (a != null) for (int i = 0; i < a.length(); i++) {
            JSONObject e = a.optJSONObject(i);
            out.add(new Entry(e.optString("n"), e.optBoolean("d"), e.optLong("s"), e.optLong("m")));
        }
        return out;
    }

    public Tree tree(String path) throws IOException {
        JSONObject j = get("/api/sync/tree?pictures=1&p=" + enc(path));
        Tree t = new Tree();
        t.whole = j.optBoolean("whole");
        t.trash = j.optBoolean("trash");
        t.pictures = j.optBoolean("pictures");
        t.exists = j.optBoolean("exists");
        t.writable = j.optBoolean("writable", true);
        JSONArray f = j.optJSONArray("files");
        if (f != null) for (int i = 0; i < f.length(); i++) {
            JSONObject e = f.optJSONObject(i);
            t.files.put(e.optString("p"), new long[]{e.optLong("s"), e.optLong("m")});
        }
        JSONArray d = j.optJSONArray("dirs");
        if (d != null) for (int i = 0; i < d.length(); i++) t.dirs.add(d.optString(i));
        return t;
    }

    public String hash(String path) throws IOException {
        return get("/api/sync/hash?p=" + enc(path)).optString("sha256");
    }

    /**
     * Moves a file to the server's trash, if it is still the one with this size and time. The folders
     * around it that are gone on the phone go too, once nothing is left in them.
     */
    public boolean trash(String path, long size, long mtime, int folders) throws IOException {
        JSONObject in = new JSONObject();
        try { in.put("path", path).put("size", size).put("mtime", mtime).put("folders", folders); } catch (Exception ignored) {}
        try {
            postJson("/api/sync/delete", in);
            return true;
        } catch (ApiException e) {
            if (e.status == 409) return false; // it changed there meanwhile: the next sync brings it
            throw e;
        }
    }

    public void mkdirs(String path) throws IOException {
        JSONObject in = new JSONObject();
        try { in.put("path", path); } catch (Exception ignored) {}
        postJson("/api/sync/mkdir", in);
    }

    public interface Source { InputStream open() throws IOException; }

    /**
     * Uploads one file into dir/name (name may contain sub-folders). In "keep"
     * mode a different file already at that name is kept and the upload gets a
     * free name; in "backup" mode the old file is moved to .shelf-versions.
     */
    public UploadResult upload(String dir, String name, long size, long mtime, String sha256, String mode,
                               Source src, Progress progress, Cancel cancel) throws IOException {
        String id = uploadId(dir + "/" + name, size, mtime, sha256);
        String q = "/api/sync/upload?p=" + enc(dir) + "&name=" + enc(name) + "&id=" + id;
        if (usePieces()) try {
            // A legacy upload may already have a partial file under id.
            String checked = paired() ? q.substring(0, q.length() - id.length())
                    + uploadId("pieces:" + dir + "/" + name, size, mtime, sha256) : q;
            Transfer.Answer a = pieces(progress, cancel).send("PUT", checked + "&offset=0&final=1&size=" + size + "&mtime=" + mtime + "&sha256=" + sha256 + "&mode=" + mode,
                    "application/octet-stream", size, id, src::open);
            JSONObject j = a.json();
            if (a.code >= 400) throw new ApiException(a.code, j.optString("error", "HTTP " + a.code));
            return stored(j, sha256);
        } catch (Transfer.Unknown e) {
            noPieces = true; // a Shelf from before 1.7
        } catch (Transfer.Refused e) {
            throw refused(e);
        }
        long offset = get(q).optLong("offset");
        if (offset > size) offset = 0;
        int failures = 0;
        while (true) {
            if (cancel != null && cancel.cancelled()) throw new IOException("Cancelled");
            long len = Math.min(CHUNK, size - offset);
            boolean last = offset + len >= size;
            String url = base + q + "&offset=" + offset + (last
                    ? "&final=1&size=" + size + "&mtime=" + mtime + "&sha256=" + sha256 + "&mode=" + mode : "");
            try {
                final long start = offset;
                JSONObject j = authed(() -> sendChunk(url, src, start, len, size, progress));
                if (last) {
                    return stored(j, sha256);
                }
                offset = j.optLong("offset", offset + len);
                failures = 0;
            } catch (OffsetException e) {
                offset = e.offset; // the server tells us where to continue
            } catch (ApiException e) {
                if (e.status < 500) throw e;
                if (++failures > 5) throw e;
                sleep(failures);
                offset = get(q).optLong("offset");
            } catch (IOException e) {
                if (cancel != null && cancel.cancelled()) throw e;
                if (++failures > 5) throw e;
                sleep(failures);
                offset = get(q).optLong("offset");
            }
        }
    }

    private static UploadResult stored(JSONObject j, String sha256) throws IOException {
        UploadResult r = new UploadResult();
        r.path = j.optString("path");
        r.sha256 = j.optString("sha256");
        r.size = j.optLong("size");
        r.duplicate = j.optBoolean("duplicate");
        if (!sha256.equalsIgnoreCase(r.sha256)) throw new IOException("Server stored different content than was sent");
        return r;
    }

    private volatile boolean folderChecked;
    private boolean paired() { return token != null && token.startsWith("rpf."); }
    private boolean usePieces() throws IOException {
        if (paired() && !folderChecked) get("/api/me");
        return !noPieces;
    }

    private volatile boolean noPieces; // the server is from before it took files in pieces

    /** Sends and fetches files in small checked pieces (Transfer). */
    private Transfer pieces(Progress progress, Cancel cancel) {
        return new Transfer((method, path) -> open(method, base + path), user == null || user.isEmpty() ? null : this::login, cancel,
                progress == null ? null : progress::onBytes);
    }

    private static IOException refused(Transfer.Refused e) {
        return e.code == 0 ? new IOException(e.getMessage()) : new ApiException(e.code, e.getMessage());
    }

    private JSONObject sendChunk(String url, Source src, long offset, long len, long total, Progress progress) throws IOException {
        HttpURLConnection c = open("PUT", url);
        c.setDoOutput(true);
        c.setRequestProperty("Content-Type", "application/octet-stream");
        c.setFixedLengthStreamingMode(len);
        try (InputStream in = src.open(); OutputStream out = c.getOutputStream()) {
            skipFully(in, offset);
            byte[] buf = new byte[65536];
            long left = len, done = offset;
            while (left > 0) {
                int n = in.read(buf, 0, (int) Math.min(buf.length, left));
                if (n < 0) throw new IOException("The file got shorter while it was being uploaded");
                out.write(buf, 0, n);
                left -= n;
                done += n;
                if (progress != null) progress.onBytes(done, total);
            }
        }
        return result(c);
    }

    static void skipFully(InputStream in, long n) throws IOException {
        byte[] buf = null;
        while (n > 0) {
            long s = in.skip(n);
            if (s <= 0) {
                if (buf == null) buf = new byte[65536];
                int r = in.read(buf, 0, (int) Math.min(buf.length, n));
                if (r < 0) throw new IOException("Unexpected end of file");
                s = r;
            }
            n -= s;
        }
    }

    public static final int DOWNLOAD_CHUNK = 16 * 1024 * 1024;

    /**
     * Downloads a server file into out, starting at offset, as a series of
     * small checked pieces, or from an older server as a series of 16 MB range requests. No request runs long enough to be cut by a proxy
     * such as Cloudflare, and a dropped connection only repeats the missing
     * bytes. Stops if the file changes on the server meanwhile.
     */
    public void download(String path, long offset, long size, OutputStream out, Progress progress, Cancel cancel) throws IOException {
        if (offset >= size) return;
        if (usePieces()) try {
            pieces(progress, cancel).fetch(fileUrl(path).substring(base.length()), offset, size, out);
            return;
        } catch (Transfer.Unknown e) {
            noPieces = true;
        } catch (Transfer.Refused e) {
            throw refused(e);
        }
        long done = offset;
        String validator = null;
        int failures = 0;
        byte[] buf = new byte[65536];
        while (done < size) {
            if (cancel != null && cancel.cancelled()) throw new IOException("Cancelled");
            long end = Math.min(size, done + DOWNLOAD_CHUNK) - 1;
            long before = done;
            try {
                HttpURLConnection c = open("GET", fileUrl(path));
                c.setRequestProperty("Range", "bytes=" + done + "-" + end);
                if (validator != null) c.setRequestProperty("If-Range", validator);
                int code = c.getResponseCode();
                if (code == 401 && user != null && !user.isEmpty()) { login(); continue; }
                if (code >= 400) {
                    String msg = "HTTP " + code;
                    try { msg = new JSONObject(readAll(c.getErrorStream())).optString("error", msg); } catch (Exception ignored) {}
                    if (code >= 500 || code == 408 || code == 429) throw new IOException("download failed: " + msg);
                    throw new ApiException(code, "download failed: " + msg);
                }
                if (code != 206) {
                    c.disconnect();
                    if (validator != null) throw new ApiException(409, "The file changed on the server during the download");
                    throw new ApiException(code, "The server did not send the requested part of the file");
                }
                String range = c.getHeaderField("Content-Range");
                if (range == null || !range.startsWith("bytes " + done + "-")) throw new IOException("The server sent the wrong part of the file");
                if (validator == null) validator = c.getHeaderField("Last-Modified");
                try (InputStream in = c.getInputStream()) {
                    int n;
                    while ((n = in.read(buf)) > 0) {
                        if (cancel != null && cancel.cancelled()) throw new IOException("Cancelled");
                        out.write(buf, 0, n);
                        done += n;
                        if (progress != null) progress.onBytes(done, size);
                    }
                }
                failures = 0;
            } catch (ApiException e) {
                throw e;
            } catch (IOException e) {
                // Whatever arrived before the drop is kept; the next request starts after it.
                if (cancel != null && cancel.cancelled()) throw e;
                if (done > before) { failures = 0; continue; } // data came through: carry on at once
                if (++failures > 10) throw e;
                sleep(failures);
            }
        }
    }

    private static void sleep(int attempt) {
        try { Thread.sleep(Math.min(30000, 1000L << attempt)); } catch (InterruptedException ignored) {}
    }

    /** A stable id, so an upload resumes after the app or phone restarts. */
    static String uploadId(String path, long size, long mtime, String sha) {
        return sha256Hex((path + "|" + size + "|" + mtime + "|" + sha).getBytes(StandardCharsets.UTF_8)).substring(0, 32);
    }

    public static String sha256Hex(byte[] b) {
        try { return hex(MessageDigest.getInstance("SHA-256").digest(b)); } catch (Exception e) { throw new RuntimeException(e); }
    }

    public static String sha256(InputStream in, Cancel cancel) throws IOException {
        try (InputStream is = in) {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            byte[] buf = new byte[1 << 16];
            int n;
            while ((n = is.read(buf)) > 0) {
                if (cancel != null && cancel.cancelled()) throw new IOException("Cancelled");
                md.update(buf, 0, n);
            }
            return hex(md.digest());
        } catch (java.security.NoSuchAlgorithmException e) {
            throw new IOException(e);
        }
    }

    static String hex(byte[] d) {
        StringBuilder sb = new StringBuilder();
        for (byte x : d) sb.append(String.format("%02x", x));
        return sb.toString();
    }
}
