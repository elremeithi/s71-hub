package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

/**
 * The phone's side of the hub's clipboard sync: its own sign-in to the hub (a token the
 * hub lists under Settings → Signed-in devices), sending, and the hub's live stream.
 */
final class ClipClient {
    static final int MAX_IMAGE = 25 << 20;

    /** Two-step sign-in is on: the code from the authenticator app is needed. */
    static final class NeedCode extends IOException { NeedCode(String m) { super(m); } }

    /** The hub no longer knows this phone's sign-in (signed out under the hub's Settings). */
    static final class SignedOut extends IOException { SignedOut() { super("This phone was signed out of the hub"); } }

    /** The hub answered, and said no. */
    static final class Refused extends IOException {
        final int status;
        Refused(int status, String m) { super(m); this.status = status; }
    }

    // ---------- settings ----------

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("clip", Context.MODE_PRIVATE); }

    static String hub(Context c) { return sp(c).getString("hub", ""); }
    static String token(Context c) { return sp(c).getString("token", ""); }
    static boolean signedIn(Context c) { return !token(c).isEmpty() && !hub(c).isEmpty(); }
    static boolean allows(Context c, String key) {
        java.util.Set<String> grants = sp(c).getStringSet("grants", null);
        return signedIn(c) && (grants == null || grants.contains(key));
    }
    static boolean on(Context c) { return sp(c).getBoolean("on", true) && allows(c, "clipboard"); }
    /** Put what other devices copy on this phone's clipboard. */
    static boolean receive(Context c) { return sp(c).getBoolean("receive", true); }
    /** Send codes found in this phone's notifications. */
    static boolean sendCodes(Context c) { return sp(c).getBoolean("sendCodes", true); }
    /** Put those codes on this phone's own clipboard as well. */
    static boolean copyCodesHere(Context c) { return sp(c).getBoolean("copyCodesHere", true); }
    static boolean notifyAll(Context c) { return sp(c).getBoolean("notifyAll", false); }
    static boolean autoCopyCodes(Context c) { return sp(c).getBoolean("autoCopyCodes", false); }

    /** The hub's rules, as last received: [keywords, block, imagesOff]. */
    static List<String> keywords(Context c) { return list(sp(c).getString("keywords", "[]")); }
    static List<String> block(Context c) { return list(sp(c).getString("block", "[]")); }
    static boolean imagesOff(Context c) { return sp(c).getBoolean("imagesOff", false); }

    static void saveRules(Context c, JSONObject r) {
        if (r == null) return;
        sp(c).edit()
                .putString("keywords", String.valueOf(r.optJSONArray("keywords") == null ? new JSONArray() : r.optJSONArray("keywords")))
                .putString("block", String.valueOf(r.optJSONArray("block") == null ? new JSONArray() : r.optJSONArray("block")))
                .putBoolean("hubOff", r.optBoolean("off"))
                .putBoolean("imagesOff", r.optBoolean("imagesOff"))
                .apply();
    }

    private static List<String> list(String json) {
        List<String> out = new ArrayList<>();
        try {
            JSONArray a = new JSONArray(json);
            for (int i = 0; i < a.length(); i++) out.add(a.optString(i));
        } catch (Exception ignored) { }
        return out;
    }

    /** The hub's address for a Shelf server reached through the hub: https://hub/app/shelf → https://hub. */
    static String hubFromShelf(String url) {
        if (url == null) return "";
        String u = url.trim().replaceAll("/+$", "");
        int i = u.indexOf("/app/");
        return i > 0 ? u.substring(0, i) : u;
    }

    static String normalize(String hub) throws IOException {
        String h = hub.trim().replaceAll("/+$", "");
        if (h.isEmpty()) throw new IOException("Enter the hub's address");
        if (!h.startsWith("http://") && !h.startsWith("https://")) h = "https://" + h;
        return h;
    }

    // ---------- requests ----------

    private final String hub, token;

    ClipClient(String hub, String token) { this.hub = hub; this.token = token; }

    static ClipClient of(Context c) { return new ClipClient(hub(c), token(c)); }

    /** Signs this phone in to the hub and returns its token. */
    static String login(String hub, String user, String pass, String code, String device) throws IOException {
        HttpURLConnection con = open(hub + "/api/app/login", "POST", null);
        try {
            JSONObject in = new JSONObject().put("user", user).put("password", pass).put("code", code).put("device", device).put("kind", "android");
            write(con, in.toString().getBytes(StandardCharsets.UTF_8), "application/json");
            int st = con.getResponseCode();
            JSONObject out = json(con, st);
            if (st != 200) {
                if (out.optBoolean("needCode")) throw new NeedCode("Enter the code from your authenticator app");
                if (st == 404) throw new IOException("This address is not a RaidPilot hub, or the hub is too old for clipboard sync");
                throw new IOException(out.optString("error", "The hub answered HTTP " + st));
            }
            String tok = out.optString("token");
            if (tok.length() != 64) throw new IOException("This address is not a RaidPilot hub");
            return tok;
        } catch (IOException e) {
            throw e;
        } catch (Exception e) {
            throw new IOException("Cannot reach the hub at " + hub);
        } finally {
            con.disconnect();
        }
    }

    JSONObject phoneSettings(JSONObject request) throws IOException {
        return call("POST", "/api/phone-sync", request.toString().getBytes(StandardCharsets.UTF_8), "application/json");
    }

    JSONObject send(String text, String source, String kind) throws IOException {
        try {
            JSONObject in = new JSONObject().put("text", text).put("source", source);
            if (kind != null) in.put("kind", kind);
            return call("POST", "/api/clip", in.toString().getBytes(StandardCharsets.UTF_8), "application/json");
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        }
    }

    /** A message with a code, and the code the phone found in it. */
    JSONObject sendCode(String text, String code) throws IOException {
        try {
            return call("POST", "/api/clip", new JSONObject().put("text", text).put("source", "notification").put("kind", "otp").put("code", code).toString().getBytes(StandardCharsets.UTF_8), "application/json");
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        }
    }

    JSONObject sendImage(byte[] data, String source) throws IOException {
        if (data.length > MAX_IMAGE) throw new Refused(413, "The picture is too big (over 25 MB)");
        return upload("/api/clip/image?source=" + URLEncoder.encode(source, "UTF-8"),
                Transfer.of(data), data.length, "application/octet-stream");
    }

    JSONObject list() throws IOException { return call("GET", "/api/clip", null, null); }

    /**
     * Sends points recorded for the hub's Timeline (lines from TimelineStore). The hub keeps each
     * point once, by its time, so sending a batch again after a lost answer adds nothing.
     */
    JSONObject timelinePoints(List<String> lines) throws IOException {
        StringBuilder b = new StringBuilder(lines.size() * 96 + 16).append("{\"points\":[");
        for (int i = 0; i < lines.size(); i++) {
            if (i > 0) b.append(',');
            b.append(lines.get(i));
        }
        b.append("]}");
        return call("POST", "/api/timeline/points", b.toString().getBytes(StandardCharsets.UTF_8), "application/json");
    }

    /** Names of places from a map app, for the hub to name stays with. It keeps each once. */
    void timelinePlaces(List<MapPlaces.Place> ps, String from) throws IOException {
        for (int i = 0; i < ps.size(); i += MapPlaces.MOST) {
            String body;
            try { body = MapPlaces.body(ps.subList(i, Math.min(ps.size(), i + MapPlaces.MOST)), from); } catch (org.json.JSONException e) { throw new IOException(e); }
            try {
                call("POST", "/api/timeline/suggestions", body.getBytes(StandardCharsets.UTF_8), "application/json");
            } catch (SignedOut e) {
                throw e;
            } catch (IOException e) { // a hub from before this has no such call
                String m = String.valueOf(e.getMessage());
                throw m.contains("404") || m.contains("an app can't do this") ? new IOException("RaidPilot on the server needs an update for this") : e;
            }
        }
    }

    /** Sends what the privacy check found, and gets the short version of the report. */
    JSONObject smsPush(JSONObject batch) throws IOException {
        return call("POST", "/api/sms/sync", batch.toString().getBytes(StandardCharsets.UTF_8), "application/json");
    }

    JSONObject privacy(JSONObject facts) throws IOException { return call("POST", "/api/phoneprivacy", facts.toString().getBytes(StandardCharsets.UTF_8), "application/json"); }

    /** What may be at a point: public names, the likeliest first ("names"), and whether the first is worth a question ("likely"). */
    JSONObject near(double lat, double lon, float acc, long from, long to) throws IOException {
        try {
            JSONObject in = new JSONObject().put("lat", lat).put("lon", lon).put("acc", Math.round(acc)).put("from", from).put("to", to).put("tz", java.util.TimeZone.getDefault().getID());
            return call("POST", "/api/timeline/near", in.toString().getBytes(StandardCharsets.UTF_8), "application/json");
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        }
    }

    /** Which place a stay was at, as you said (PlaceAsk). */
    void placeAnswer(JSONObject a) throws IOException { call("POST", "/api/timeline/answers", a.toString().getBytes(StandardCharsets.UTF_8), "application/json"); }

    /** Vacation mode, switched on this phone (Away). */
    void away(JSONObject a) throws IOException { call("POST", "/api/timeline/away", a.toString().getBytes(StandardCharsets.UTF_8), "application/json"); }

    // ---------- the list of places (PlaceList) ----------

    /** The list, or {"same": true} when the phone has this one already. */
    JSONObject places(long rev) throws IOException { return newer(() -> call("GET", "/api/places" + (rev > 0 ? "?rev=" + rev : ""), null, null)); }

    /** What a link from a map app says: name, lat, lon. */
    JSONObject placeRead(String text) throws IOException {
        return newer(() -> call("POST", "/api/places/read", bytes("text", text), "application/json"));
    }

    void placeAdd(JSONObject p) throws IOException { newer(() -> call("POST", "/api/places", p.toString().getBytes(StandardCharsets.UTF_8), "application/json")); }

    // ---------- alerts, waking a computer, papers and notes ----------

    JSONArray notices() throws IOException { return newer(() -> call("GET", "/api/notices", null, null)).optJSONArray("notices"); }

    /** The computers with a Wake button: id, name, here. */
    JSONArray wakeable() throws IOException {
        JSONArray a = newer(() -> call("GET", "/api/wake", null, null)).optJSONArray("computers");
        return a == null ? new JSONArray() : a;
    }

    String wake(String id) throws IOException {
        return newer(() -> call("POST", "/api/wake/" + URLEncoder.encode(id, "UTF-8"), "{}".getBytes(StandardCharsets.UTF_8), "application/json")).optString("text", "The signal is on its way.");
    }

    /** Adds a paper to Documents; false when it was there already. */
    boolean addDocument(String name, Transfer.Source in, long size, String type) throws IOException {
        return !newer(() -> upload("/api/documents?name=" + URLEncoder.encode(name, "UTF-8"), in, size, type)).optBoolean("had");
    }

    /** A note of its own, or more in the one named Shared. */
    void shareNote(String title, String text, boolean add) throws IOException {
        byte[] b;
        try { b = new JSONObject().put("title", title == null ? "" : title).put("text", text).put("add", add).toString().getBytes(StandardCharsets.UTF_8); }
        catch (org.json.JSONException e) { throw new IOException(e); }
        newer(() -> call("POST", "/api/share/notes", b, "application/json"));
    }

    private static byte[] bytes(String key, String value) {
        try { return new JSONObject().put(key, value).toString().getBytes(StandardCharsets.UTF_8); } catch (org.json.JSONException e) { throw new IllegalStateException(e); }
    }

    void placeFile(String place, String id, File to) throws IOException {
        cachedFile("/api/places/" + URLEncoder.encode(place, "UTF-8") + "/files/" + URLEncoder.encode(id, "UTF-8"), to, PlaceList.MOST);
    }

    void image(String id, File to) throws IOException {
        cachedFile("/api/clip/image/" + URLEncoder.encode(id, "UTF-8"), to, MAX_IMAGE);
    }

    // Only for immutable IDs. Never publish a partial download or append to an
    // unchecked legacy stream. Re-read the trailing piece after a process death.
    private static final Object[] locks = {new Object(), new Object(), new Object(), new Object()};
    private void cachedFile(String path, File to, long limit) throws IOException {
        synchronized (locks[to.hashCode() & 3]) {
            if (to.isFile() && to.length() > 0) return;
            File part = new File(to.getPath() + ".part");
            long length = part.length();
            long have = length > limit ? 0 : Math.max(0, length - 1) / Transfer.MIN * Transfer.MIN;
            try {
                try (FileOutputStream out = new FileOutputStream(part, have > 0)) {
                    out.getChannel().truncate(have);
                    pieces(null, null).fetch(path, have, -1, out, limit);
                }
            } catch (Transfer.Unknown legacy) {
                part.delete();
                part = new File(to.getPath() + ".legacy");
                try (FileOutputStream out = new FileOutputStream(part)) {
                    directDownload(path, out, limit);
                } catch (IOException e) { part.delete(); throw e; }
            } catch (Transfer.Refused e) {
                if (e.code == 409 || e.code == 416 || e.code == 413) part.delete();
                throw refused(e);
            }
            if (!part.renameTo(to)) throw new IOException("Could not save the download");
        }
    }

    private void directDownload(String path, OutputStream out, long limit) throws IOException {
        HttpURLConnection con = open(hub + path, "GET", token);
        try {
            int st = con.getResponseCode();
            if (st == 401) throw new SignedOut();
            if (st != 200) throw new Refused(st, json(con, st).optString("error", "The hub answered HTTP " + st));
            try (InputStream in = con.getInputStream()) {
                byte[] buf = new byte[64 << 10];
                for (int n; (n = in.read(buf)) > 0; ) {
                    if ((limit -= n) < 0) throw new Refused(413, "This file is too large");
                    out.write(buf, 0, n);
                }
            }
        } finally { con.disconnect(); }
    }

    // ---------- the apps of your phones (PhoneApps) ----------

    /** The apps in the backup, and the phones they're from. */
    JSONObject phoneApps() throws IOException { return newer(() -> call("GET", "/api/phoneapps", null, null)); }

    /** What's on this phone; the answer says which of it the hub doesn't have. */
    JSONObject phoneAppsReport(JSONObject r) throws IOException { return newer(() -> call("POST", "/api/phoneapps/phones", r.toString().getBytes(StandardCharsets.UTF_8), "application/json")); }

    JSONObject phoneAppsBegin(JSONObject a) throws IOException { return call("POST", "/api/phoneapps/uploads", a.toString().getBytes(StandardCharsets.UTF_8), "application/json"); }

    void phoneAppsDone(String id) throws IOException { call("POST", "/api/phoneapps/uploads/" + id + "/done", new byte[0], "application/json"); }

    /** Sends a piece of a file, and returns how much of it the hub has now: the next one starts there. */
    long phoneAppsPiece(String id, String part, long at, byte[] data, int len) throws IOException {
        HttpURLConnection con = open(hub + "/api/phoneapps/uploads/" + id + "?part=" + URLEncoder.encode(part, "UTF-8") + "&at=" + at, "PUT", token);
        try {
            con.setDoOutput(true);
            con.setRequestProperty("Content-Type", "application/octet-stream");
            con.setFixedLengthStreamingMode(len);
            try (OutputStream o = con.getOutputStream()) { o.write(data, 0, len); }
            int st = con.getResponseCode();
            if (st == 401) throw new SignedOut();
            JSONObject out = json(con, st);
            if ((st == 200 || st == 409) && out.has("at")) return out.optLong("at");
            throw new Refused(st, out.optString("error", "The hub answered HTTP " + st));
        } finally {
            con.disconnect();
        }
    }

    /** Even an existing legacy prefix can finish with a checked, resumable suffix. */
    boolean phoneAppsFile(String id, PhoneApps.Part p, long at, PhoneApps.Sent sent, ShelfClient.Cancel cancel) throws IOException {
        if (at < 0 || at > p.size) throw new IOException("Invalid app backup offset");
        if (at == p.size) return true;
        String path = "/api/phoneapps/uploads/" + id + "?part=" + URLEncoder.encode(p.name, "UTF-8") + "&at=" + at;
        Transfer.Source src = () -> {
            java.io.FileInputStream in = new java.io.FileInputStream(p.path);
            try { in.getChannel().position(at); return in; }
            catch (IOException e) { in.close(); throw e; }
        };
        try {
            JSONObject reply = said(pieces((done, all) -> sent.at(at + done), cancel).send("PUT", path,
                    "application/octet-stream", p.size - at, "app|" + p.sha256, src));
            if (reply.optLong("at", -1) != p.size) throw new IOException("Incomplete app backup");
            return true;
        } catch (Transfer.Unknown legacy) { return false; }
        catch (Transfer.Refused e) { throw refused(e); }
    }

    /** Fetches one file of an app; returns its SHA-256. What's there of it from before is kept. */
    String phoneAppsFetch(String id, int part, java.io.File to, long size, PhoneApps.Sent sent) throws IOException {
        try {
            long have = to.length() > size ? 0 : to.length();
            try (OutputStream o = new java.io.FileOutputStream(to, have > 0)) {
                if (have < size) pieces((done, all) -> sent.at(done), null).fetch("/api/phoneapps/apps/" + id + "/parts/" + part, have, size, o);
            }
            return ShelfClient.sha256(new java.io.FileInputStream(to), null);
        } catch (Transfer.Unknown e) {
            // Only this request falls back. Other endpoints and hubs may support pieces.
        } catch (Transfer.Refused e) {
            throw refused(e);
        }
        HttpURLConnection con = open(hub + "/api/phoneapps/apps/" + id + "/parts/" + part, "GET", token);
        try {
            int st = con.getResponseCode();
            if (st == 401) throw new SignedOut();
            if (st != 200) throw new Refused(st, json(con, st).optString("error", "The hub answered HTTP " + st));
            java.security.MessageDigest h = PhoneApps.sha256();
            long n = 0;
            try (InputStream in = con.getInputStream(); OutputStream o = new java.io.FileOutputStream(to)) {
                byte[] buf = new byte[256 << 10];
                for (int k; (k = in.read(buf)) > 0; ) {
                    if ((n += k) > size) throw new IOException("more arrived than was sent");
                    o.write(buf, 0, k);
                    h.update(buf, 0, k);
                    sent.at(n);
                }
            }
            return PhoneApps.hex(h.digest());
        } finally {
            con.disconnect();
        }
    }

    byte[] phoneAppsIcon(String pkg) throws IOException {
        String path = "/api/phoneapps/icons/" + URLEncoder.encode(pkg, "UTF-8");
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        try {
            pieces(null, null).fetch(path, 0, -1, out, 1 << 20);
        } catch (Transfer.Unknown legacy) {
            out.reset();
            directDownload(path, out, 1 << 20);
        } catch (Transfer.Refused e) { throw refused(e); }
        return out.toByteArray();
    }

    private interface Ask { JSONObject go() throws IOException; }

    /** For calls that a hub from before this app's version doesn't have. */
    private static JSONObject newer(Ask a) throws IOException {
        try {
            return a.go();
        } catch (Refused e) {
            String m = String.valueOf(e.getMessage());
            if (e.status == 404 && !m.contains("switched off") || m.contains("an app can't do this")) throw new Refused(e.status, "RaidPilot on the server needs an update for this");
            throw e;
        }
    }

    // ---------- sharing into the hub's apps ----------

    /** Which share choices the hub offers: {"shelf": bool, "flowchat": bool}. */
    JSONObject shareTargets() throws IOException { return call("GET", "/api/share/targets", null, null); }

    /** The folders inside a Shelf folder ("" is the top). */
    List<String> shelfFolders(String path) throws IOException {
        JSONArray a = call("GET", "/api/share/shelf/folders?path=" + URLEncoder.encode(path, "UTF-8"), null, null).optJSONArray("folders");
        List<String> out = new java.util.ArrayList<>();
        for (int i = 0; a != null && i < a.length(); i++) out.add(a.optString(i));
        return out;
    }

    /** Saves a file into a Shelf folder; returns the name it was saved as. */
    String saveToShelf(String dir, String name, Transfer.Source in, long size, String type) throws IOException {
        return upload("/api/share/shelf?dir=" + URLEncoder.encode(dir, "UTF-8") + "&name=" + URLEncoder.encode(name, "UTF-8"), in, size, type).optString("name", name);
    }

    void flowchatText(String text) throws IOException {
        try {
            call("POST", "/api/share/flowchat", new JSONObject().put("text", text).toString().getBytes(StandardCharsets.UTF_8), "application/json");
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        }
    }

    void flowchatFile(String name, Transfer.Source in, long size, String type) throws IOException {
        upload("/api/share/flowchat?name=" + URLEncoder.encode(name, "UTF-8"), in, size, type);
    }

    /** Sends and fetches files in small checked pieces, several at once, that go on where they broke off (Transfer). */
    private Transfer pieces(Transfer.Seen seen, ShelfClient.Cancel cancel) {
        return new Transfer((method, path) -> open(hub + path, method, token), null, cancel, seen);
    }

    private static IOException refused(Transfer.Refused e) {
        return e.code == 401 ? new SignedOut() : e.code == 0 ? new IOException(e.getMessage()) : new Refused(e.code, e.getMessage());
    }

    private static JSONObject said(Transfer.Answer a) throws IOException {
        if (a.code == 401) throw new SignedOut();
        if (a.code < 200 || a.code > 299) throw new Refused(a.code, a.json().optString("error", "The hub answered HTTP " + a.code));
        return a.json();
    }

    /** Sends a (possibly big) file, which never has to fit in memory. */
    private JSONObject upload(String path, Transfer.Source src, long size, String type) throws IOException {
        if (size < 0) throw new IOException("Unknown file size. Prepare the file before sending.");
        try {
            return said(pieces(null, null).send("POST", path, type == null || type.isEmpty() ? "application/octet-stream" : type, size, print(path, size, src), src));
        } catch (Transfer.Unknown e) {
            // Only this request falls back. Other endpoints and hubs may support pieces.
        } catch (Transfer.Refused e) {
            throw refused(e);
        }
        try (InputStream in = src.open()) {
            if (in == null) throw new IOException("can't open the file");
            return upload(path, in, size, type);
        }
    }

    /** What tells a file from another with the same name and size: its beginning. */
    private static String print(String path, long size, Transfer.Source src) throws IOException {
        java.security.MessageDigest h = Transfer.sha();
        try (InputStream in = src.open()) {
            if (in == null) throw new IOException("can't open the file");
            byte[] b = new byte[64 << 10];
            for (int k, n = 0; n < 1 << 20 && (k = in.read(b)) > 0; n += k) h.update(b, 0, k);
        }
        return path + "|" + size + "|" + ShelfClient.hex(h.digest());
    }

    private JSONObject upload(String path, InputStream in, long size, String type) throws IOException {
        HttpURLConnection con = open(hub + path, "POST", token);
        con.setReadTimeout(30 * 60_000);
        try {
            con.setDoOutput(true);
            con.setRequestProperty("Content-Type", type == null || type.isEmpty() ? "application/octet-stream" : type);
            if (size >= 0) con.setFixedLengthStreamingMode(size); else con.setChunkedStreamingMode(256 << 10);
            try (OutputStream o = con.getOutputStream()) {
                byte[] buf = new byte[256 << 10];
                for (int n; (n = in.read(buf)) > 0; ) o.write(buf, 0, n);
            }
            int st = con.getResponseCode();
            if (st == 401) throw new SignedOut();
            JSONObject out = json(con, st);
            if (st < 200 || st > 299) throw new Refused(st, out.optString("error", "The hub answered HTTP " + st));
            return out;
        } finally {
            con.disconnect();
        }
    }

    void logout() throws IOException { call("POST", "/api/app/logout", new byte[0], "application/json"); }

    private JSONObject call(String method, String path, byte[] body, String type) throws IOException {
        HttpURLConnection con = open(hub + path, method, token);
        try {
            if (body != null) write(con, body, type);
            int st = con.getResponseCode();
            if (st == 401) throw new SignedOut();
            JSONObject out = json(con, st);
            if (st != 200 && st != 201) throw new Refused(st, out.optString("error", "The hub answered HTTP " + st));
            return out;
        } finally {
            con.disconnect();
        }
    }

    /** One event from the live stream. */
    interface Events { void on(String name, JSONObject data, JSONArray list); }

    private volatile HttpURLConnection live;
    private volatile boolean hungUp; // also while it's still connecting

    /** Ends the live stream from another thread, for good. Not on the main one. */
    void hangUp() {
        hungUp = true;
        HttpURLConnection con = live;
        if (con != null) con.disconnect();
    }

    /**
     * Listens until the connection drops or the thread is interrupted. The hub sends a ping every
     * 25 seconds, or every 50 when `slow` asks for it, so 70 silent seconds mean the connection is gone.
     */
    void stream(boolean slow, Events ev) throws IOException {
        HttpURLConnection con = open(hub + "/api/clip/stream" + (slow ? "?slow=1" : ""), "GET", token);
        live = con;
        con.setReadTimeout(70_000);
        con.setRequestProperty("Accept", "text/event-stream");
        try {
            int st = con.getResponseCode();
            if (st == 401 || con.getHeaderField("X-S71-Locked") != null) throw new SignedOut(); // signed out, or the panic button
            if (st != 200) throw new IOException(json(con, st).optString("error", "The hub answered HTTP " + st));
            if (hungUp) return;
            BufferedReader r = new BufferedReader(new InputStreamReader(con.getInputStream(), StandardCharsets.UTF_8));
            String name = "", line;
            StringBuilder data = new StringBuilder();
            while ((line = r.readLine()) != null) {
                if (Thread.currentThread().isInterrupted()) return;
                if (line.isEmpty()) {
                    if (!name.isEmpty() && data.length() > 0) {
                        String d = data.toString().trim();
                        try {
                            if (d.startsWith("[")) ev.on(name, null, new JSONArray(d));
                            else ev.on(name, new JSONObject(d), null);
                        } catch (Exception ignored) { }
                    }
                    name = "";
                    data.setLength(0);
                } else if (line.startsWith("event:")) {
                    name = line.substring(6).trim();
                } else if (line.startsWith("data:")) {
                    data.append(line.substring(5));
                }
            }
        } finally {
            con.disconnect();
        }
    }

    // ---------- plumbing ----------

    private static HttpURLConnection open(String url, String method, String token) throws IOException {
        HttpURLConnection con = (HttpURLConnection) new URL(url).openConnection();
        con.setRequestMethod(method);
        con.setConnectTimeout(15_000);
        con.setReadTimeout(120_000);
        con.setRequestProperty("X-S71", "1");
        if (token != null && !token.isEmpty()) {
            con.setInstanceFollowRedirects(false);
            con.setRequestProperty("Authorization", "Bearer " + token);
        }
        return con;
    }

    private static void write(HttpURLConnection con, byte[] body, String type) throws IOException {
        con.setDoOutput(true);
        con.setRequestProperty("Content-Type", type);
        con.setFixedLengthStreamingMode(body.length);
        try (OutputStream o = con.getOutputStream()) { o.write(body); }
    }

    private static JSONObject json(HttpURLConnection con, int st) {
        try {
            InputStream in = st >= 400 ? con.getErrorStream() : con.getInputStream();
            if (in == null) return new JSONObject();
            return new JSONObject(new String(readAll(in, 16 << 20), StandardCharsets.UTF_8));
        } catch (Exception e) {
            return new JSONObject();
        }
    }

    static byte[] readAll(InputStream in, int max) throws IOException {
        try (InputStream i = in) {
            ByteArrayOutputStream b = new ByteArrayOutputStream();
            byte[] buf = new byte[64 << 10];
            int n;
            while ((n = i.read(buf)) > 0) {
                b.write(buf, 0, n);
                if (b.size() > max) throw new IOException("The picture is too big (over 25 MB)");
            }
            return b.toByteArray();
        }
    }
}
