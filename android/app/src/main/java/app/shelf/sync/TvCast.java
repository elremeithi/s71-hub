package app.shelf.sync;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.security.cert.X509Certificate;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.SynchronousQueue;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.TrustManager;
import javax.net.ssl.X509TrustManager;

/**
 * Google Cast sender (Chromecast, Google TV, Android TV and TVs with
 * Chromecast built-in), speaking the Cast v2 protocol directly: protobuf
 * framed JSON messages over TLS on port 8009. It launches the Default Media
 * Receiver, which plays MP4/WebM, HLS, audio and pictures from a URL. Needs no
 * Google Play services.
 */
public class TvCast implements TvRenderer {
    static final String DEFAULT_RECEIVER = "CC1AD845";
    static final String NS_CONN = "urn:x-cast:com.google.cast.tp.connection";
    static final String NS_HEART = "urn:x-cast:com.google.cast.tp.heartbeat";
    static final String NS_RECV = "urn:x-cast:com.google.cast.receiver";
    static final String NS_MEDIA = "urn:x-cast:com.google.cast.media";
    static final String SENDER = "sender-shelf", RECEIVER = "receiver-0";

    private final String host, name, id;
    private final int port;
    private SSLSocket sock;
    private DataOutputStream out;
    private volatile boolean open;
    private final AtomicInteger reqId = new AtomicInteger(1);
    private final Map<Integer, SynchronousQueue<JSONObject>> waiting = new ConcurrentHashMap<>();
    private volatile String transportId, sessionId;
    private volatile long mediaSessionId = -1;
    private volatile JSONObject lastMedia;
    private volatile long lastDuration;
    private volatile double volumeLevel = -1;

    public TvCast(String host, int port, String name, String id) {
        this.host = host;
        this.port = port;
        this.name = name;
        this.id = id;
    }

    @Override public String name() { return name; }
    @Override public String kind() { return "Chromecast"; }
    @Override public String id() { return "cast:" + id; }
    @Override public boolean canSeek() { return true; }

    // ---- wire format: a 4-byte length, then a CastMessage protobuf ----------

    static byte[] encode(String src, String dst, String ns, String payload) {
        ByteArrayOutputStream b = new ByteArrayOutputStream();
        varintField(b, 1, 0);               // protocol_version = CASTV2_1_0
        stringField(b, 2, src);             // source_id
        stringField(b, 3, dst);             // destination_id
        stringField(b, 4, ns);              // namespace
        varintField(b, 5, 0);               // payload_type = STRING
        stringField(b, 6, payload);         // payload_utf8
        return b.toByteArray();
    }

    private static void varint(ByteArrayOutputStream b, long v) {
        while ((v & ~0x7FL) != 0) { b.write((int) ((v & 0x7F) | 0x80)); v >>>= 7; }
        b.write((int) v);
    }

    private static void varintField(ByteArrayOutputStream b, int field, long v) { varint(b, (long) field << 3); varint(b, v); }

    private static void stringField(ByteArrayOutputStream b, int field, String s) {
        byte[] d = s.getBytes(StandardCharsets.UTF_8);
        varint(b, ((long) field << 3) | 2);
        varint(b, d.length);
        b.write(d, 0, d.length);
    }

    /** Decoded message: {source, destination, namespace, payload}. */
    static String[] decode(byte[] m) throws IOException {
        String[] out = {"", "", "", ""};
        int i = 0;
        while (i < m.length) {
            long key = 0; int shift = 0;
            while (true) { int c = m[i++] & 0xFF; key |= (long) (c & 0x7F) << shift; if (c < 0x80) break; shift += 7; }
            int field = (int) (key >>> 3), wire = (int) (key & 7);
            if (wire == 0) { while ((m[i++] & 0x80) != 0) { } continue; }
            if (wire != 2) throw new IOException("unexpected protobuf wire type " + wire);
            long len = 0; shift = 0;
            while (true) { int c = m[i++] & 0xFF; len |= (long) (c & 0x7F) << shift; if (c < 0x80) break; shift += 7; }
            String s = new String(m, i, (int) len, StandardCharsets.UTF_8);
            i += (int) len;
            if (field == 2) out[0] = s;
            else if (field == 3) out[1] = s;
            else if (field == 4) out[2] = s;
            else if (field == 6) out[3] = s;
        }
        return out;
    }

    private synchronized void send(String dst, String ns, JSONObject payload) throws IOException {
        if (!open) throw new IOException("Not connected to " + name);
        byte[] m = encode(SENDER, dst, ns, payload.toString());
        out.writeInt(m.length);
        out.write(m);
        out.flush();
    }

    /** Sends a request and waits for the reply with the same requestId. */
    private JSONObject request(String dst, String ns, JSONObject payload) throws IOException {
        int id = reqId.getAndIncrement();
        SynchronousQueue<JSONObject> q = new SynchronousQueue<>();
        waiting.put(id, q);
        try {
            payload.put("requestId", id);
            send(dst, ns, payload);
            JSONObject r = q.poll(15, TimeUnit.SECONDS);
            if (r == null) throw new IOException(name + " did not answer");
            return r;
        } catch (InterruptedException e) {
            throw new IOException("Interrupted");
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        } finally {
            waiting.remove(id);
        }
    }

    private static JSONObject msg(String type) {
        JSONObject j = new JSONObject();
        try { j.put("type", type); } catch (Exception ignored) {}
        return j;
    }

    // ---- connection ------------------------------------------------------------

    @Override
    public void connect() throws IOException {
        if (open) return;
        try {
            SSLContext ctx = SSLContext.getInstance("TLS");
            // Cast devices use certificates signed by Google's device CA, not a public one.
            ctx.init(null, new TrustManager[]{new X509TrustManager() {
                public void checkClientTrusted(X509Certificate[] c, String a) {}
                public void checkServerTrusted(X509Certificate[] c, String a) {}
                public X509Certificate[] getAcceptedIssuers() { return new X509Certificate[0]; }
            }}, null);
            sock = (SSLSocket) ctx.getSocketFactory().createSocket();
            sock.connect(new InetSocketAddress(host, port), 5000);
            sock.setSoTimeout(0);
            sock.startHandshake();
        } catch (IOException e) {
            throw new IOException("Cannot connect to " + name + ": " + e.getMessage(), e);
        } catch (Exception e) {
            throw new IOException(e);
        }
        out = new DataOutputStream(sock.getOutputStream());
        open = true;
        DataInputStream in = new DataInputStream(sock.getInputStream());
        Thread reader = new Thread(() -> readLoop(in), "cast-read");
        reader.setDaemon(true);
        reader.start();
        Thread beat = new Thread(this::heartbeat, "cast-beat");
        beat.setDaemon(true);
        beat.start();
        send(RECEIVER, NS_CONN, msg("CONNECT"));
    }

    private void readLoop(DataInputStream in) {
        try {
            while (open) {
                int len = in.readInt();
                if (len < 0 || len > 1 << 20) throw new IOException("bad frame");
                byte[] b = new byte[len];
                in.readFully(b);
                String[] m = decode(b);
                JSONObject p;
                try { p = new JSONObject(m[3]); } catch (Exception e) { continue; }
                String type = p.optString("type");
                if (NS_HEART.equals(m[2]) && "PING".equals(type)) { send(m[0], NS_HEART, msg("PONG")); continue; }
                if (NS_CONN.equals(m[2]) && "CLOSE".equals(type)) {
                    if (m[0].equals(transportId)) { transportId = null; mediaSessionId = -1; }
                    continue;
                }
                if ("RECEIVER_STATUS".equals(type)) noteReceiver(p);
                if ("MEDIA_STATUS".equals(type)) noteMedia(p);
                int rid = p.optInt("requestId", 0);
                SynchronousQueue<JSONObject> q = rid == 0 ? null : waiting.get(rid);
                if (q != null) q.offer(p, 1, TimeUnit.SECONDS);
            }
        } catch (Exception e) {
            // connection gone
        } finally {
            open = false;
        }
    }

    private void heartbeat() {
        while (open) {
            try { Thread.sleep(5000); send(RECEIVER, NS_HEART, msg("PING")); } catch (Exception e) { return; }
        }
    }

    private void noteReceiver(JSONObject p) {
        JSONObject st = p.optJSONObject("status");
        if (st == null) return;
        JSONObject vol = st.optJSONObject("volume");
        if (vol != null && vol.has("level")) volumeLevel = vol.optDouble("level");
        JSONArray apps = st.optJSONArray("applications");
        String t = null, s = null;
        if (apps != null) for (int i = 0; i < apps.length(); i++) {
            JSONObject a = apps.optJSONObject(i);
            if (DEFAULT_RECEIVER.equals(a.optString("appId"))) { t = a.optString("transportId"); s = a.optString("sessionId"); }
        }
        if (t == null) mediaSessionId = -1;
        transportId = t;
        sessionId = s;
    }

    private void noteMedia(JSONObject p) {
        JSONArray st = p.optJSONArray("status");
        if (st == null || st.length() == 0) return;
        JSONObject m = st.optJSONObject(0);
        mediaSessionId = m.optLong("mediaSessionId", mediaSessionId);
        JSONObject media = m.optJSONObject("media");
        if (media != null && media.optDouble("duration", 0) > 0) lastDuration = (long) (media.optDouble("duration") * 1000);
        lastMedia = m;
    }

    /** Starts the Default Media Receiver on the TV (or joins it) and connects to it. */
    private void ensureApp() throws IOException {
        if (transportId != null) return;
        JSONObject launch = msg("LAUNCH");
        try { launch.put("appId", DEFAULT_RECEIVER); } catch (Exception ignored) {}
        JSONObject r = request(RECEIVER, NS_RECV, launch);
        if ("LAUNCH_ERROR".equals(r.optString("type"))) throw new IOException(name + " refused to start its media player: " + r.optString("reason"));
        long until = System.currentTimeMillis() + 10000;
        while (transportId == null && System.currentTimeMillis() < until) {
            try { Thread.sleep(200); } catch (InterruptedException e) { throw new IOException("Interrupted"); }
            if (transportId == null) noteReceiver(request(RECEIVER, NS_RECV, msg("GET_STATUS")));
        }
        if (transportId == null) throw new IOException(name + " did not start its media player");
        send(transportId, NS_CONN, msg("CONNECT"));
    }

    // ---- playback --------------------------------------------------------------

    @Override
    public void load(Media m) throws IOException {
        connect();
        ensureApp();
        try {
            JSONObject meta = new JSONObject();
            meta.put("metadataType", m.kind == 'i' ? 4 : m.kind == 'a' ? 3 : 0);
            meta.put("title", m.title);
            if (!m.thumb.isEmpty()) meta.put("images", new JSONArray().put(new JSONObject().put("url", m.thumb)));
            JSONObject media = new JSONObject()
                    .put("contentId", m.url)
                    .put("contentUrl", m.url)
                    .put("streamType", "BUFFERED")
                    .put("contentType", m.mime)
                    .put("metadata", meta);
            if (m.mime.contains("mpegurl")) media.put("hlsSegmentFormat", "ts");
            JSONObject load = msg("LOAD").put("sessionId", sessionId).put("media", media).put("autoplay", true).put("currentTime", 0);
            lastDuration = 0;
            JSONObject r = request(transportId, NS_MEDIA, load);
            String type = r.optString("type");
            if (!"MEDIA_STATUS".equals(type)) throw new IOException(name + " could not play this file (" + type.toLowerCase().replace('_', ' ') + ")");
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        }
    }

    private void mediaCommand(String type, double seekTo) throws IOException {
        if (transportId == null || mediaSessionId < 0) return;
        try {
            JSONObject j = msg(type).put("mediaSessionId", mediaSessionId);
            if (seekTo >= 0) j.put("currentTime", seekTo);
            request(transportId, NS_MEDIA, j);
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        }
    }

    @Override public void play() throws IOException { mediaCommand("PLAY", -1); }
    @Override public void pause() throws IOException { mediaCommand("PAUSE", -1); }
    @Override public void seek(long ms) throws IOException { mediaCommand("SEEK", ms / 1000.0); }

    @Override
    public void stop() throws IOException {
        if (!open) return;
        if (sessionId != null) {
            try { request(RECEIVER, NS_RECV, msg("STOP").put("sessionId", sessionId)); } catch (org.json.JSONException ignored) {}
        }
        transportId = null;
        sessionId = null;
        mediaSessionId = -1;
    }

    @Override
    public void volume(int step) throws IOException {
        connect();
        if (volumeLevel < 0) noteReceiver(request(RECEIVER, NS_RECV, msg("GET_STATUS")));
        double level = Math.max(0, Math.min(1, (volumeLevel < 0 ? 0.5 : volumeLevel) + step * 0.05));
        try { request(RECEIVER, NS_RECV, msg("SET_VOLUME").put("volume", new JSONObject().put("level", level))); }
        catch (org.json.JSONException e) { throw new IOException(e); }
        volumeLevel = level;
    }

    @Override
    public Status status() throws IOException {
        Status s = new Status();
        if (!open) { s.state = "ERROR"; s.error = "Connection to " + name + " was lost"; return s; }
        if (transportId == null) return s; // app closed on the TV: idle
        if (mediaSessionId >= 0) {
            try { request(transportId, NS_MEDIA, msg("GET_STATUS").put("mediaSessionId", mediaSessionId)); }
            catch (org.json.JSONException ignored) {}
        }
        JSONObject m = lastMedia;
        if (m == null) return s;
        String ps = m.optString("playerState", "IDLE");
        s.state = ps.equals("PLAYING") || ps.equals("PAUSED") || ps.equals("BUFFERING") ? ps : "IDLE";
        if ("ERROR".equals(m.optString("idleReason"))) { s.state = "ERROR"; s.error = name + " could not play this file"; }
        s.positionMs = (long) (m.optDouble("currentTime", 0) * 1000);
        s.durationMs = lastDuration;
        return s;
    }

    @Override
    public void close() {
        open = false;
        try { if (sock != null) sock.close(); } catch (IOException ignored) {}
    }
}
