package app.shelf.sync;

import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.provider.Settings;
import android.util.Log;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.lang.reflect.Method;

import rikka.shizuku.Shizuku;

/**
 * Sends what you copy on this phone to your other devices straight away, with Shizuku's help.
 *
 * Android lets only the app in front read the clipboard. When something is copied, Android tells
 * every app that listens, and for each one not in front it writes "Denying clipboard access to
 * &lt;app&gt;" in the system log. Shizuku runs logcat for us (as the shell, so Android doesn't ask
 * about log access each time); when that line names this app, a see-through screen opens for a
 * moment, reads the clipboard and sends it, like the Quick Settings tile does. Opening a screen
 * from the background needs "Display over other apps", which Shizuku also turns on.
 */
final class ClipWatch {
    private static final String TAG = "ClipWatch";
    static final int REQUEST = 7101;

    private static Thread thread;
    private static volatile Process proc;
    private static ClipboardManager.OnPrimaryClipChangedListener listener;
    /** When this app last put something on the clipboard: that copy isn't sent back. */
    static volatile long appliedAt;
    private static long lastOpen;

    private ClipWatch() { }

    static boolean wanted(Context c) { return ClipClient.sp(c).getBoolean("instant", false); }

    static boolean shizukuRunning() {
        try { return Shizuku.pingBinder(); } catch (Throwable t) { return false; }
    }

    static boolean shizukuAllowed() {
        try { return Shizuku.pingBinder() && !Shizuku.isPreV11() && Shizuku.checkSelfPermission() == PackageManager.PERMISSION_GRANTED; } catch (Throwable t) { return false; }
    }

    static boolean overlayAllowed(Context c) { return Settings.canDrawOverlays(c); }

    /** What the settings screen shows. */
    static String state(Context c) {
        if (!wanted(c)) return "Off";
        if (Power.level(c) == Power.SUPER) return "Paused by Super saving: use the tile or Share";
        if (!shizukuRunning()) return "Waiting for Shizuku: open Shizuku and start it";
        if (!shizukuAllowed()) return "Shizuku hasn't allowed RaidPilot yet";
        if (!overlayAllowed(c)) return "Waiting for \"Display over other apps\"";
        return thread != null && thread.isAlive() ? "On: copies go to your other devices at once" : "Starting…";
    }

    /** Runs a command as the shell through Shizuku and waits for it. */
    /** Runs one command and says how it ended. One that doesn't come back is stopped, so nothing waits for it forever. */
    static int shell(String... cmd) throws Exception {
        long t = android.os.SystemClock.elapsedRealtime();
        Process p = newProcess(cmd);
        boolean over = ((rikka.shizuku.ShizukuRemoteProcess) p).waitForTimeout(15, java.util.concurrent.TimeUnit.SECONDS);
        int left = over ? p.exitValue() : -1;
        Log.i(TAG, "shell " + String.join(" ", cmd) + ": " + (over ? "" + left : "no answer") + " (" + (android.os.SystemClock.elapsedRealtime() - t) + " ms)");
        if (!over) try { p.destroy(); } catch (RuntimeException ignored) { }
        return left;
    }

    // Shizuku 13 keeps newProcess private (it prefers a bound service), but it's still there and
    // is the simplest way to run one command.
    static Process newProcess(String[] cmd) throws Exception {
        Method m = Shizuku.class.getDeclaredMethod("newProcess", String[].class, String[].class, String.class);
        m.setAccessible(true);
        return (Process) m.invoke(null, cmd, null, null);
    }

    /** Turns on "Display over other apps" for this app through Shizuku. */
    static boolean grantOverlay(Context c) {
        if (overlayAllowed(c)) return true;
        try {
            shell("appops", "set", c.getPackageName(), "SYSTEM_ALERT_WINDOW", "allow");
        } catch (Exception e) {
            Log.w(TAG, "overlay: " + e);
        }
        return overlayAllowed(c);
    }

    /** Starts watching, if it's on and allowed; called by the clipboard service. */
    static synchronized void start(Context ctx) {
        Context c = ctx.getApplicationContext();
        if (Power.level(c) == Power.SUPER) { stop(c); return; }
        if (!wanted(c) || (thread != null && thread.isAlive())) return;
        thread = new Thread(() -> loop(c), "clip-watch");
        thread.start();
        new Handler(Looper.getMainLooper()).post(() -> {
            if (listener != null) return;
            // Listening is what makes Android write the log line when something is copied.
            listener = () -> { };
            c.getSystemService(ClipboardManager.class).addPrimaryClipChangedListener(listener);
        });
    }

    static synchronized void stop(Context ctx) {
        Context c = ctx.getApplicationContext();
        if (thread != null) thread.interrupt();
        thread = null;
        Process p = proc;
        if (p != null) p.destroy();
        new Handler(Looper.getMainLooper()).post(() -> {
            if (listener == null) return;
            c.getSystemService(ClipboardManager.class).removePrimaryClipChangedListener(listener);
            listener = null;
        });
    }

    private static void loop(Context c) {
        String needle = "Denying clipboard access to " + c.getPackageName();
        long wait = 5000;
        while (!Thread.currentThread().isInterrupted() && wanted(c)) {
            if (!shizukuAllowed() || !grantOverlay(c)) {
                sleep(10_000); // Shizuku stopped (it does after a restart unless it's rooted or on wireless debugging)
                continue;
            }
            try {
                // -T 1: from now on; only the clipboard service's errors.
                Process p = newProcess(new String[]{"logcat", "-T", "1", "-v", "brief", "-s", "ClipboardService:E"});
                proc = p;
                long started = SystemClock.elapsedRealtime();
                try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream()))) {
                    String line;
                    while ((line = r.readLine()) != null && !Thread.currentThread().isInterrupted()) {
                        if (line.contains(needle)) copied(c);
                    }
                }
                p.destroy();
                if (SystemClock.elapsedRealtime() - started > 60_000) wait = 5000;
            } catch (Exception e) {
                Log.w(TAG, "logcat: " + e);
            }
            proc = null;
            sleep(wait);
            wait = Math.min(wait * 2, 120_000);
        }
    }

    /** Something was copied on this phone. */
    private static void copied(Context c) {
        long now = SystemClock.elapsedRealtime();
        // Our own copy of something received, or the same copy reported twice.
        if (now - appliedAt < 2000 || now - lastOpen < 800) return;
        if (!ClipClient.on(c) || !ClipClient.signedIn(c)) return;
        lastOpen = now;
        Intent i = new Intent(c, ClipSendActivity.class)
                .putExtra(ClipSendActivity.EXTRA_QUIET, true)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_NO_ANIMATION | Intent.FLAG_ACTIVITY_EXCLUDE_FROM_RECENTS | Intent.FLAG_ACTIVITY_NO_HISTORY);
        try {
            c.startActivity(i);
        } catch (Exception e) {
            Log.w(TAG, "open: " + e);
        }
    }

    private static void sleep(long ms) {
        try { Thread.sleep(ms); } catch (InterruptedException e) { Thread.currentThread().interrupt(); }
    }
}
