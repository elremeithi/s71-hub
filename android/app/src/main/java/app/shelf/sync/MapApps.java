package app.shelf.sync;

import android.content.Context;
import android.util.Log;

import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Which map app is leading the way, so the Timeline can say it next to a trip. Waze, Google's and
 * the others don't tell. But Android's own list of who is using GPS does, which the phone's
 * shell may read, and so Shizuku; and a map app that leads the way keeps a notification up,
 * which this app sees if it has notification access (CodeListener).
 */
final class MapApps {
    private static final Map<String, String> KNOWN = new LinkedHashMap<>();
    static {
        KNOWN.put("com.waze", "Waze");
        KNOWN.put("org.ungoogled.android.apps.maps", "Ungoogled Maps");
        KNOWN.put("org.ungoogled.android.apps.maps.microg", "Ungoogled Maps");
        KNOWN.put(VelaTrips.VELA, "Vela Maps");
        KNOWN.put("com.google.android.apps.maps", "Google Maps");
        KNOWN.put("app.organicmaps", "Organic Maps");
        KNOWN.put("app.organicmaps.web", "Organic Maps");
        KNOWN.put("app.comaps", "CoMaps");
        KNOWN.put("app.comaps.google", "CoMaps");
        KNOWN.put("app.comaps.fdroid", "CoMaps");
        KNOWN.put("net.osmand", "OsmAnd");
        KNOWN.put("net.osmand.plus", "OsmAnd");
        KNOWN.put("com.here.app.maps", "HERE WeGo");
    }

    /** Map apps with a lasting notification now. */
    private static final Set<String> showing = ConcurrentHashMap.newKeySet();

    private MapApps() { }

    static boolean known(String pkg) { return KNOWN.containsKey(pkg); }

    static void notified(String pkg, boolean up) {
        if (!known(pkg)) return;
        if (up) showing.add(pkg); else showing.remove(pkg);
    }

    static void forget() { showing.clear(); }

    /** The app that leads the way now, by name, or "". Asks the shell, so not on the main thread. */
    static String now() {
        Set<String> gps = new LinkedHashSet<>();
        if (ClipWatch.shizukuAllowed()) {
            try { gps = users(VelaTrips.shell("dumpsys", "location")); } catch (Exception e) { Log.w(TimelineService.TAG, "who uses GPS: " + e); }
        }
        return pick(gps, showing);
    }

    /** One that uses GPS and has its notification up, else one that does either. */
    static String pick(Set<String> gps, Set<String> showing) {
        for (String p : KNOWN.keySet()) if (gps.contains(p) && showing.contains(p)) return KNOWN.get(p);
        for (String p : KNOWN.keySet()) if (gps.contains(p)) return KNOWN.get(p);
        for (String p : KNOWN.keySet()) if (showing.contains(p)) return KNOWN.get(p);
        return "";
    }

    // Android is stricter than Java here: a } or ] that means itself needs its backslash.
    private static final Pattern PROVIDER = Pattern.compile("^\\s*(\\w+) provider(?: \\[mock\\])?:\\s*$");
    private static final Pattern ASKS = Pattern.compile("^\\s*\\d+/([\\w.]+)(?:\\[[^\\]]*\\])?/\\S+ .*Request\\[@"); // Android 12 and later
    private static final Pattern RECORD = Pattern.compile("UpdateRecord\\[(?:gps|fused) ([\\w.]+)");         // before
    private static final Pattern FOR = Pattern.compile("ProviderRequest\\[@.*WorkSource\\{([^}]*)\\}");          // for whom GPS runs

    /** The apps that ask for GPS positions now, in what "dumpsys location" prints. */
    static Set<String> users(String dump) {
        Set<String> out = new LinkedHashSet<>();
        String in = "";
        for (String line : dump.split("\n")) {
            Matcher m = PROVIDER.matcher(line);
            if (m.find()) { in = m.group(1); continue; }
            if (line.contains("Historical") || line.contains("Event Log")) in = "";
            Matcher r = RECORD.matcher(line);
            if (r.find()) out.add(r.group(1));
            if (!in.equals("gps") && !in.equals("fused")) continue;
            Matcher a = ASKS.matcher(line);
            if (a.find() && !line.trim().endsWith("(inactive)")) out.add(a.group(1));
            Matcher w = FOR.matcher(line);
            if (w.find()) for (String s : w.group(1).split("[,\\s]+")) if (s.contains(".")) out.add(s);
        }
        return out;
    }
}
