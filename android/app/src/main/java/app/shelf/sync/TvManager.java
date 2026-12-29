package app.shelf.sync;

import android.os.Handler;
import android.os.Looper;

import org.json.JSONObject;

import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** The TV this app is casting to, what is playing, and its controls. */
public final class TvManager {
    public interface Listener { void onTvChanged(); }

    private static TvManager instance;

    public static synchronized TvManager get() {
        if (instance == null) instance = new TvManager();
        return instance;
    }

    private final ExecutorService cmd = Executors.newSingleThreadExecutor(); // commands run in order
    private final Handler main = new Handler(Looper.getMainLooper());
    private final CopyOnWriteArrayList<Listener> listeners = new CopyOnWriteArrayList<>();

    public volatile TvRenderer tv;
    public volatile String title = "", note = "", busy = "";
    public volatile boolean converted;
    public volatile TvRenderer.Status status = new TvRenderer.Status();
    private volatile String lastPath = "";
    private volatile boolean polling;

    private TvManager() { }

    public void addListener(Listener l) { listeners.add(l); }

    public void removeListener(Listener l) { listeners.remove(l); }

    private void changed() { main.post(() -> { for (Listener l : listeners) l.onTvChanged(); }); }

    public boolean active() { return tv != null; }

    /** State for the web page: {"active":true,"device":"Living Room TV"}. */
    public String stateJson() {
        try {
            TvRenderer t = tv;
            return new JSONObject().put("active", t != null).put("device", t == null ? "" : t.name()).toString();
        } catch (Exception e) {
            return "{\"active\":false}";
        }
    }

    /** Connects to a TV, then plays the item if one is given. */
    public void connect(TvRenderer t, ShelfClient from, String path, String name, boolean convert) {
        TvRenderer old = tv;
        busy = "Connecting to " + t.name();
        note = "";
        changed();
        cmd.execute(() -> {
            try {
                if (old != null && old != t) old.close();
                t.connect();
                tv = t;
                busy = "";
                changed();
                startPolling();
                if (path != null) castNow(from, path, name, convert);
            } catch (Exception e) {
                busy = "";
                note = "Could not connect: " + e.getMessage();
                changed();
            }
        });
    }

    public void cast(ShelfClient from, String path, String name, boolean convert) {
        if (tv == null) return;
        if (path.equals(lastPath) && !convert && !converted && "PLAYING".equals(status.state)) return; // already on screen
        cmd.execute(() -> castNow(from, path, name, convert));
    }

    private void castNow(ShelfClient from, String path, String name, boolean convert) {
        TvRenderer t = tv;
        if (t == null) return;
        busy = "Sending " + name + " to " + t.name();
        note = "";
        changed();
        try {
            JSONObject link = from.castLink(path);
            TvPlayer.Played p = TvPlayer.play(t, from.baseUrl(), link, name, convert, Thread::sleep);
            title = name;
            lastPath = path;
            converted = p.converted;
            note = p.note;
        } catch (Exception e) {
            note = "Could not play " + name + ": " + e.getMessage();
        }
        busy = "";
        changed();
    }

    private void run(String what, Op op) {
        TvRenderer t = tv;
        if (t == null) return;
        cmd.execute(() -> {
            try { op.run(t); } catch (Exception e) { note = what + " failed: " + e.getMessage(); changed(); }
        });
    }

    private interface Op { void run(TvRenderer t) throws Exception; }

    public void playPause() { run("Play/pause", t -> { if ("PLAYING".equals(status.state)) t.pause(); else t.play(); }); }

    public void seek(long ms) { run("Seeking", t -> t.seek(ms)); }

    public void volume(int step) { run("Volume", t -> t.volume(step)); }

    /** Stops playback on the TV and disconnects. */
    public void stop() {
        TvRenderer t = tv;
        tv = null;
        title = "";
        lastPath = "";
        status = new TvRenderer.Status();
        changed();
        if (t != null) cmd.execute(() -> { try { t.stop(); } catch (Exception ignored) {} t.close(); });
    }

    private void startPolling() {
        if (polling) return;
        polling = true;
        Thread th = new Thread(() -> {
            while (tv != null) {
                TvRenderer t = tv;
                try {
                    TvRenderer.Status s = t.status();
                    if (tv != t) continue;
                    if ("ERROR".equals(s.state) && s.error.startsWith("Connection")) {
                        note = s.error;
                        tv = null;
                    }
                    status = s;
                } catch (Exception e) {
                    // a missed status is fine; the next one comes in a second
                }
                changed();
                try { Thread.sleep(listeners.isEmpty() ? 10000 : 1000); } catch (InterruptedException e) { break; }
            }
            polling = false;
            changed();
        }, "tv-status");
        th.setDaemon(true);
        th.start();
    }
}
