package app.shelf.sync;

import android.content.Context;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStreamWriter;
import java.io.Writer;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/**
 * Points recorded for the hub's Timeline, waiting to be sent: one line of JSON each, in the app's
 * own storage (no other app can read it). Kept when the phone is offline or the hub can't be
 * reached, and removed once the hub has them. At most MAX points: past that the oldest go.
 */
final class TimelineStore {
    static final int MAX = 100_000;
    private static final Object LOCK = new Object();
    private static int count = -1;

    private TimelineStore() { }

    private static File file(Context c) { return new File(c.getFilesDir(), "timeline-queue.jsonl"); }

    /** One point as the hub's upload takes it; NaN or a negative battery leaves a field out. */
    static String line(long t, double lat, double lon, float acc, float speed, double alt, int bat) { return line(t, lat, lon, acc, speed, alt, bat, "", false); }

    /** ... with the map app that led the way, if any; fill: only for times the hub knows nothing else about. */
    static String line(long t, double lat, double lon, float acc, float speed, double alt, int bat, String via, boolean fill) {
        StringBuilder b = new StringBuilder(96);
        b.append("{\"t\":").append(t)
                .append(",\"lat\":").append(String.format(Locale.ROOT, "%.6f", lat))
                .append(",\"lon\":").append(String.format(Locale.ROOT, "%.6f", lon))
                .append(",\"acc\":").append(String.format(Locale.ROOT, "%.1f", acc));
        if (!Float.isNaN(speed)) b.append(",\"speed\":").append(String.format(Locale.ROOT, "%.1f", speed));
        if (!Double.isNaN(alt)) b.append(",\"alt\":").append(Math.round(alt));
        if (bat >= 0) b.append(",\"bat\":").append(bat);
        if (!via.isEmpty()) b.append(",\"via\":").append(org.json.JSONObject.quote(via));
        if (fill) b.append(",\"fill\":true");
        return b.append('}').toString();
    }

    // Every live provider converges here. Previously queued points and explicit
    // Vela history imports have separate semantics and are never reclassified.
    static boolean record(Context c,long fix,String line) {
        synchronized (LOCK) {
            if (!TimelineBoundary.accepts(c,fix,System.currentTimeMillis()) ||
                    !Detail.interval(c,fix) || !add(c,line)) return false;
            TimelineService.sp(c).edit().putLong("lastPoint",fix).apply();
            return true;
        }
    }

    static boolean add(Context c, String line) {
        synchronized (LOCK) {
            try (Writer w = new OutputStreamWriter(new FileOutputStream(file(c), true), StandardCharsets.UTF_8)) {
                w.write(line);
                w.write('\n');
            } catch (IOException ignored) {
                return false;
            }
            if (count >= 0) count++;
            if (size(c) > MAX) drop(c, size(c) - MAX);
            return true;
        }
    }

    /** How many points are waiting. */
    static int size(Context c) {
        synchronized (LOCK) {
            if (count < 0) count = read(c, Integer.MAX_VALUE).size();
            return count;
        }
    }

    /** The oldest n points, without removing them. */
    static List<String> peek(Context c, int n) {
        synchronized (LOCK) { return read(c, n); }
    }

    /** Removes the oldest n points (the hub has them). */
    static void drop(Context c, int n) {
        synchronized (LOCK) {
            File f = file(c), tmp = new File(f.getPath() + ".tmp");
            int left = 0;
            try (BufferedReader r = new BufferedReader(new java.io.InputStreamReader(new java.io.FileInputStream(f), StandardCharsets.UTF_8));
                 Writer w = new OutputStreamWriter(new FileOutputStream(tmp), StandardCharsets.UTF_8)) {
                String s;
                int i = 0;
                while ((s = r.readLine()) != null) {
                    if (i++ < n || s.isEmpty()) continue;
                    w.write(s);
                    w.write('\n');
                    left++;
                }
            } catch (IOException e) {
                return;
            }
            if (tmp.renameTo(f)) count = left;
        }
    }

    static void clear(Context c) {
        synchronized (LOCK) {
            //noinspection ResultOfMethodCallIgnored
            file(c).delete();
            count = 0;
        }
    }

    private static List<String> read(Context c, int n) {
        List<String> out = new ArrayList<>();
        File f = file(c);
        if (!f.exists()) return out;
        try (BufferedReader r = new BufferedReader(new java.io.InputStreamReader(new java.io.FileInputStream(f), StandardCharsets.UTF_8))) {
            String s;
            while (out.size() < n && (s = r.readLine()) != null) if (!s.isEmpty()) out.add(s);
        } catch (IOException ignored) { }
        return out;
    }
}
