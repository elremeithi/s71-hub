package app.shelf.sync;

import org.json.JSONObject;

import java.io.IOException;
import java.util.Locale;
import java.util.Set;

/**
 * Picks what to send a TV for one file, from the cast links the server gave:
 * the original when that kind of TV can play it, otherwise a conversion (HLS
 * for Google Cast and Roku, a continuous MPEG-TS or MP3 stream for DLNA). If
 * the TV refuses the original or does not start it, the conversion is tried.
 */
public final class TvPlayer {
    private TvPlayer() {}

    static final Set<String> CAST_VIDEO = Set.of("mp4", "m4v", "webm", "mov");
    static final Set<String> CAST_AUDIO = Set.of("mp3", "m4a", "aac", "flac", "ogg", "opus", "wav");
    static final Set<String> CAST_IMAGE = Set.of("jpg", "jpeg", "png", "gif", "webp", "bmp");
    static final Set<String> ROKU_VIDEO = Set.of("mp4", "m4v", "mov", "mkv");
    static final Set<String> ROKU_AUDIO = Set.of("mp3", "m4a", "aac", "flac", "wav");
    static final Set<String> BASIC_IMAGE = Set.of("jpg", "jpeg", "png");

    /** What happened, for the status line. */
    public static final class Played {
        public boolean converted;
        public String note = "";
    }

    static String ext(String name) {
        int i = name.lastIndexOf('.');
        return i < 0 ? "" : name.substring(i + 1).toLowerCase(Locale.ROOT);
    }

    static TvRenderer.Media media(String base, JSONObject link, String title, char kind, String url, String mime) {
        TvRenderer.Media m = new TvRenderer.Media();
        m.url = base + url;
        m.mime = mime;
        m.title = title;
        m.kind = kind;
        String thumb = link.optString("thumb", "");
        if (!thumb.isEmpty() && kind != 'i') m.thumb = base + thumb;
        return m;
    }

    /** The original file, if this kind of TV is expected to play it. */
    static TvRenderer.Media original(String tv, String base, JSONObject link, String title) {
        char kind = link.optString("kind", "v").charAt(0);
        String e = ext(link.optString("name", title));
        boolean ok;
        switch (tv) {
            case "Chromecast": ok = kind == 'i' ? CAST_IMAGE.contains(e) : kind == 'a' ? CAST_AUDIO.contains(e) : CAST_VIDEO.contains(e); break;
            case "Roku": ok = kind == 'i' ? BASIC_IMAGE.contains(e) : kind == 'a' ? ROKU_AUDIO.contains(e) : ROKU_VIDEO.contains(e); break;
            default: ok = kind != 'i' || BASIC_IMAGE.contains(e); // DLNA TVs play most containers; try first
        }
        return ok ? media(base, link, title, kind, link.optString("file"), link.optString("mime")) : null;
    }

    /** A form every TV of this kind plays: a JPEG for pictures, a conversion for video and audio. */
    static TvRenderer.Media converted(String tv, String base, JSONObject link, String title) {
        char kind = link.optString("kind", "v").charAt(0);
        if (kind == 'i') return link.has("thumb") ? media(base, link, title, kind, link.optString("thumb"), "image/jpeg") : null;
        if (tv.equals("DLNA TV")) {
            String s = link.optString("stream");
            return media(base, link, title, kind, s, s.contains(".mp3") ? "audio/mpeg" : "video/mp2t");
        }
        if (tv.equals("Roku") && kind == 'a') return media(base, link, title, kind, link.optString("stream"), "audio/mpeg");
        return media(base, link, title, kind, link.optString("hls"), "application/x-mpegURL");
    }

    public interface Wait { void sleep(long ms) throws InterruptedException; }

    /** Plays the item, preferring the original unless convert is set. */
    public static Played play(TvRenderer tv, String base, JSONObject link, String title, boolean convert, Wait wait) throws IOException {
        Played p = new Played();
        TvRenderer.Media first = convert ? null : original(tv.kind(), base, link, title);
        TvRenderer.Media fallback = converted(tv.kind(), base, link, title);
        if (first == null) {
            if (fallback == null) throw new IOException(tv.name() + " cannot show this kind of file");
            tv.load(fallback);
            p.converted = true;
            return p;
        }
        String why = null;
        try {
            tv.load(first);
            if (first.kind != 'i' && !started(tv, wait)) why = "did not start the original";
        } catch (IOException e) {
            why = e.getMessage();
        }
        if (why == null) return p;
        if (fallback == null) throw new IOException(tv.name() + ": " + why);
        tv.load(fallback);
        p.converted = true;
        p.note = tv.name() + " " + why + ", so a converted version is playing";
        return p;
    }

    /** Waits up to 10 seconds for playback to begin. */
    static boolean started(TvRenderer tv, Wait wait) throws IOException {
        for (int i = 0; i < 20; i++) {
            TvRenderer.Status s = tv.status();
            if ("ERROR".equals(s.state)) return false;
            if ("PLAYING".equals(s.state) || "PAUSED".equals(s.state) || s.positionMs > 0) return true;
            try { wait.sleep(500); } catch (InterruptedException e) { throw new IOException("Interrupted"); }
        }
        return false;
    }
}
