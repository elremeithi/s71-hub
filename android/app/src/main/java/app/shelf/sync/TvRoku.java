package app.shelf.sync;

import org.w3c.dom.Element;

import java.io.IOException;

/**
 * Roku players and Roku TVs (TCL, Hisense and others), through Roku's
 * External Control Protocol on port 8060. Media opens in the built-in
 * "Play on Roku" player, which has no absolute seek, only the remote's keys.
 */
public class TvRoku implements TvRenderer {
    private final String base; // http://ip:8060
    private String name = "Roku", serial = "";

    public TvRoku(String location) {
        String b = location.trim();
        while (b.endsWith("/")) b = b.substring(0, b.length() - 1);
        base = b;
    }

    @Override public String name() { return name; }
    @Override public String kind() { return "Roku"; }
    @Override public String id() { return "roku:" + (serial.isEmpty() ? base : serial); }
    @Override public boolean canSeek() { return false; }

    @Override
    public void connect() throws IOException {
        Element d = TvDlna.xml(TvDlna.http("GET", base + "/query/device-info", null, null, null)).getDocumentElement();
        String n = TvDlna.text(d, "user-device-name", "");
        if (n.isEmpty()) n = TvDlna.text(d, "friendly-device-name", "");
        if (n.isEmpty()) n = TvDlna.text(d, "model-name", "Roku");
        name = n;
        serial = TvDlna.text(d, "serial-number", "");
    }

    private void post(String path) throws IOException { TvDlna.http("POST", base + path, "", "text/plain", null); }

    static String format(Media m) {
        String u = m.url.toLowerCase(java.util.Locale.ROOT);
        if (m.mime.contains("mpegurl")) return "hls";
        if (u.contains("/api/stream.ts")) return "ts";
        if (u.contains("/api/stream.mp3")) return "mp3";
        String path = u.contains("?") ? u.substring(0, u.indexOf('?')) : u;
        String ext = path.substring(path.lastIndexOf('.') + 1);
        return ext.length() <= 4 ? ext : "mp4";
    }

    @Override
    public void load(Media m) throws IOException {
        String t = m.kind == 'i' ? "p" : m.kind == 'a' ? "a" : "v";
        StringBuilder q = new StringBuilder("/input/15985?t=").append(t)
                .append("&u=").append(ShelfClient.enc(m.url))
                .append("&videoName=").append(ShelfClient.enc(m.title))
                .append("&videoFormat=").append(format(m));
        if (!m.thumb.isEmpty()) q.append("&k=").append(ShelfClient.enc(m.thumb));
        post(q.toString());
    }

    private String player() throws IOException {
        return TvDlna.http("GET", base + "/query/media-player", null, null, null);
    }

    @Override
    public void play() throws IOException { if (!"PLAYING".equals(status().state)) post("/keypress/Play"); }

    @Override
    public void pause() throws IOException { if ("PLAYING".equals(status().state)) post("/keypress/Play"); }

    @Override public void stop() throws IOException { post("/keypress/Back"); }

    @Override public void seek(long ms) throws IOException { throw new IOException("Roku players cannot jump to a position from an app"); }

    @Override public void volume(int step) throws IOException { post(step > 0 ? "/keypress/VolumeUp" : "/keypress/VolumeDown"); }

    static long ms(String v) {
        if (v == null) return 0;
        String d = v.replaceAll("[^0-9]", "");
        return d.isEmpty() ? 0 : Long.parseLong(d);
    }

    @Override
    public Status status() throws IOException {
        Status s = new Status();
        Element p = TvDlna.xml(player()).getDocumentElement();
        String st = p.getAttribute("state");
        s.state = "play".equals(st) ? "PLAYING" : "pause".equals(st) ? "PAUSED" : ("buffer".equals(st) || "startup".equals(st)) ? "BUFFERING" : "IDLE";
        if ("true".equals(p.getAttribute("error"))) { s.state = "ERROR"; s.error = name + " could not play this file"; }
        s.positionMs = ms(TvDlna.text(p, "position", ""));
        s.durationMs = ms(TvDlna.text(p, "duration", ""));
        return s;
    }

    @Override public void close() {}
}
