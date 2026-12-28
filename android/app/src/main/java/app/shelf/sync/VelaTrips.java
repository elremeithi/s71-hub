package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.util.Log;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * The drives Vela Maps recorded, brought over through Shizuku: where each went by name, so the
 * hub can name that stay, and the way there if it's wanted.
 *
 * Vela keeps its drives to itself, but has commands for its developers that only the phone's
 * shell may send, which Shizuku is. One of them copies a drive to a folder only Vela and the
 * shell can read. They answer only while a switch in the phone's memory is on: it is put on for
 * this and back to what it was, and each copy is removed once read.
 */
final class VelaTrips {
    static final String VELA = "app.vela";
    private static final String TAG = "VelaTrips", SWITCH = "debug.vela.tune.devCommands";
    private static final int MOST = 50; // drives in one go
    private static final Pattern PATH = Pattern.compile("(/storage/emulated/\\d+/Android/data/app\\.vela/files/dev/trip-trip_(\\d{1,15})\\.csv)");
    private static final AtomicBoolean busy = new AtomicBoolean();

    /** A drive: where to, when, and the points on the way as the hub takes them. */
    static final class Trip {
        String name = "";
        long start;
        double lat = Double.NaN, lon = Double.NaN;
        final List<String> points = new ArrayList<>();
    }

    /** What runs a command as the shell and gives back what it printed. */
    interface Shell { String run(String... cmd) throws Exception; }

    /** The map isn't open in Vela, so it can't answer. */
    static final class NotOpen extends Exception { NotOpen() { super("Vela Maps isn't open"); } }

    private VelaTrips() { }

    static SharedPreferences sp(Context c) { return TimelineService.sp(c); }
    static boolean on(Context c) { return sp(c).getBoolean("velaTrips", false); }
    static boolean route(Context c) { return sp(c).getBoolean("velaRoute", false); }
    static boolean installed(Context c) { return c.getPackageManager().getLaunchIntentForPackage(VELA) != null; }

    static String shell(String... cmd) throws Exception {
        Process p = ClipWatch.newProcess(cmd);
        Thread kill = new Thread(() -> {
            try { TimeUnit.SECONDS.sleep(30); p.destroy(); } catch (InterruptedException ignored) { }
        });
        kill.start();
        try (InputStream in = p.getInputStream()) {
            ByteArrayOutputStream b = new ByteArrayOutputStream();
            byte[] buf = new byte[64 << 10];
            int n;
            while ((n = in.read(buf)) > 0 && b.size() < 64 << 20) b.write(buf, 0, n);
            p.waitFor();
            return b.toString("UTF-8");
        } finally {
            kill.interrupt();
        }
    }

    private static String command(Shell sh, String cmd, String arg) throws Exception {
        return arg == null ? sh.run("am", "broadcast", "-a", "app.vela.DEV", "-p", VELA, "--es", "cmd", cmd)
                : sh.run("am", "broadcast", "-a", "app.vela.DEV", "-p", VELA, "--es", "cmd", cmd, "--es", "arg", arg);
    }

    /** The drives newer than since, oldest first. */
    static List<Trip> fetch(Shell sh, long since) throws Exception {
        List<Trip> out = new ArrayList<>();
        String was = sh.run("getprop", SWITCH).trim();
        sh.run("setprop", SWITCH, "1");
        try {
            // A drive that's still going is left for the next time, to have it whole.
            int first = command(sh, "state", null).contains("mode=drive") ? 2 : 1;
            for (int n = first; n <= MOST; n++) {
                String said = command(sh, "trip", String.valueOf(n));
                Matcher m = PATH.matcher(said);
                if (!m.find()) {
                    if (said.contains("not open")) throw new NotOpen();
                    if (n == first && !said.contains("no recorded trips") && !said.contains("trip(s) recorded")) throw new Exception(said.contains("data=") ? "Vela Maps couldn't copy its drives" : "This Vela Maps doesn't answer. It may be too old for this");
                    break;
                }
                String csv;
                try {
                    if (Long.parseLong(m.group(2)) <= since) break;
                    csv = sh.run("cat", m.group(1));
                } finally {
                    sh.run("rm", "-f", m.group(1));
                }
                Trip t = parse(csv);
                if (t != null) out.add(t);
            }
        } finally {
            sh.run("setprop", SWITCH, was.isEmpty() ? "0" : was);
        }
        Collections.reverse(out);
        return out;
    }

    /**
     * Reads a drive: a line META,name,start,latitude,longitude,version, then for each fix a line
     * latitude,longitude,time,bearing,speed,off the route,accuracy; lines that begin with letters
     * are notes. At most one point in ten seconds is kept.
     */
    static Trip parse(String csv) {
        String[] lines = csv.split("\n");
        String[] head = lines[0].trim().split(",", -1);
        if (head.length < 5 || !head[0].equals("META")) return null;
        Trip t = new Trip();
        try {
            t.start = Long.parseLong(head[2]);
            if (!head[3].isEmpty() && !head[4].isEmpty()) { t.lat = Double.parseDouble(head[3]); t.lon = Double.parseDouble(head[4]); }
        } catch (NumberFormatException e) { return null; }
        t.name = MapPlaces.clean(head[1]);
        if (t.name.equals("Trip") || t.name.matches("[-\\d., °'\"NSEW]*")) t.name = ""; // no name, or a bare point
        long last = 0;
        for (String l : lines) {
            if (l.isEmpty() || !(l.charAt(0) == '-' || Character.isDigit(l.charAt(0)))) continue;
            String[] f = l.trim().split(",", -1);
            try {
                long at = Long.parseLong(f[2]);
                if (at < 1_000_000_000_000L || at - last < 10_000) continue;
                float acc = f.length > 6 && !f[6].isEmpty() ? Float.parseFloat(f[6]) : 20, speed = f.length > 4 && !f[4].isEmpty() ? Float.parseFloat(f[4]) : Float.NaN;
                t.points.add(TimelineStore.line(at, Double.parseDouble(f[0]), Double.parseDouble(f[1]), Float.isNaN(acc) ? 20 : acc, speed, Double.NaN, -1, "Vela Maps", true));
                last = at;
            } catch (NumberFormatException | ArrayIndexOutOfBoundsException ignored) { }
        }
        return t;
    }

    /** Brings over what's new and sends it; returns what to tell the person. */
    static String sync(Context c) throws Exception {
        if (!busy.compareAndSet(false, true)) return "Already looking";
        try {
            List<Trip> trips = fetch(VelaTrips::shell, sp(c).getLong("velaSince", 0));
            if (trips.isEmpty()) return "No new drives in Vela Maps";
            List<MapPlaces.Place> names = new ArrayList<>();
            int points = 0;
            for (Trip t : trips) if (!t.name.isEmpty() && !Double.isNaN(t.lat)) names.add(new MapPlaces.Place(t.name, t.lat, t.lon));
            if (!names.isEmpty()) ClipClient.of(c).timelinePlaces(names, "Vela Maps");
            if (route(c)) for (Trip t : trips) for (String p : t.points) { TimelineStore.add(c, p); points++; }
            sp(c).edit().putLong("velaSince", trips.get(trips.size() - 1).start).apply();
            if (points > 0) TimelineService.uploadNow(c);
            return trips.size() + (trips.size() == 1 ? " drive" : " drives") + " from Vela Maps, " + names.size() + (names.size() == 1 ? " name" : " names") + (points > 0 ? ", " + points + " points" : "");
        } finally {
            busy.set(false);
        }
    }

    /** A drive in Vela ended (its notification went away): fetch it while Vela is still there to answer. */
    static void ended(Context ctx) {
        Context c = ctx.getApplicationContext();
        if (!on(c) || !ClipClient.signedIn(c) || !ClipWatch.shizukuAllowed()) return;
        Ui.IO.execute(() -> {
            try {
                Thread.sleep(4000); // Vela finishes writing the drive
                sync(c);
            } catch (Exception e) {
                Log.w(TAG, String.valueOf(e.getMessage())); // the next time the Timeline screen is open
            }
        });
    }
}
