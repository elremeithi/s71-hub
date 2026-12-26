package cleaner;

import java.io.File;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

import com.reandroid.json.JSONArray;
import com.reandroid.json.JSONObject;

/** The list of trackers, hub/apk_trackers.json. */
final class Trackers {
    static final class Tracker {
        String id;
        final List<String> pkgs = new ArrayList<>();
        /** parts of a tracker that carry the app's own traffic, and so keep their network */
        final List<String> keep = new ArrayList<>();
        final List<String> hosts = new ArrayList<>();
        /** names in the manifest that give it away when the rest of its code was renamed */
        final List<String> seen = new ArrayList<>();
        /** the maker's own switches, in the app's manifest */
        final Map<String, String> meta = new LinkedHashMap<>();
        /** class -> names of functions that do nothing any more */
        final Map<String, Set<String>> stop = new HashMap<>();
    }

    final List<Tracker> all = new ArrayList<>();
    private final Map<String, Tracker> byHost = new HashMap<>();
    /** first two parts of the name -> its trackers, so that a class is compared with a few and not with all */
    private final Map<String, List<Tracker>> byStart = new HashMap<>();

    static Trackers load(File f) throws Exception {
        Trackers t = new Trackers();
        String text = Files.readString(f.toPath());
        JSONArray a = text.startsWith("{") ? new JSONObject(text).getJSONArray("trackers") : new JSONArray(text);
        for (int i = 0; i < a.length(); i++) {
            JSONObject o = a.getJSONObject(i);
            Tracker x = new Tracker();
            x.id = o.getString("id");
            strings(o, "pkgs", x.pkgs);
            strings(o, "keep", x.keep);
            strings(o, "hosts", x.hosts);
            strings(o, "seen", x.seen);
            JSONObject m = o.optJSONObject("meta");
            if (m != null) for (String k : m.keySet()) x.meta.put(k, m.getString(k));
            List<String> stop = new ArrayList<>();
            strings(o, "stop", stop);
            for (String s : stop) {
                int dot = s.lastIndexOf('.');
                x.stop.computeIfAbsent("L" + s.substring(0, dot) + ";", k -> new HashSet<>()).add(s.substring(dot + 1));
            }
            t.add(x);
        }
        return t;
    }

    private static void strings(JSONObject o, String key, List<String> to) {
        JSONArray a = o.optJSONArray(key);
        if (a != null) for (int i = 0; i < a.length(); i++) to.add(a.getString(i));
    }

    void add(Tracker x) {
        all.add(x);
        for (String h : x.hosts) byHost.put(h, x);
        for (String p : x.pkgs) {
            List<Tracker> l = byStart.computeIfAbsent(start(p), k -> new ArrayList<>());
            if (!l.contains(x)) l.add(x);
        }
    }

    /** The trackers with these ids. */
    Trackers only(Set<String> ids) {
        Trackers t = new Trackers();
        for (Tracker x : all) if (ids.contains(x.id)) t.add(x);
        return t;
    }

    private static String start(String path) {
        int a = path.indexOf('/'), b = a < 0 ? -1 : path.indexOf('/', a + 1);
        return b < 0 ? path : path.substring(0, b);
    }

    /** Whose class this is, such as Lcom/adjust/sdk/Adjust; or null. The longest name counts. */
    Tracker ofClass(String type) {
        if (type.length() < 4 || type.charAt(0) != 'L') return null;
        String path = type.substring(1, type.length() - 1);
        List<Tracker> l = byStart.get(start(path));
        if (l == null) return null;
        Tracker best = null;
        int len = 0;
        for (Tracker x : l) for (String p : x.pkgs) if (p.length() > len && in(path, p)) { best = x; len = p.length(); }
        return best;
    }

    /** A name that ends in / is a folder of classes. Another one is a class, with the classes inside it. */
    static boolean in(String path, String p) {
        if (!path.startsWith(p)) return false;
        return p.endsWith("/") || path.length() == p.length() || path.charAt(p.length()) == '$';
    }

    static boolean kept(Tracker x, String type) {
        String path = type.substring(1, type.length() - 1);
        for (String k : x.keep) if (in(path, k)) return true;
        return false;
    }

    /** Whose server this is: a name of the list, or anything under one. */
    Tracker ofHost(String host) {
        String h = host.toLowerCase(Locale.ROOT);
        while (true) {
            Tracker x = byHost.get(h);
            if (x != null) return x;
            int dot = h.indexOf('.');
            if (dot < 0) return null;
            h = h.substring(dot + 1);
        }
    }

    boolean hasHosts() { return !byHost.isEmpty(); }
}
