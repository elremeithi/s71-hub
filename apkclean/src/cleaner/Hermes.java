package cleaner;

import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.ArrayList;

/** The compiled scripts of React Native apps. Their texts stand one behind the other with nothing between them. */
final class Hermes {
    private Hermes() {}

    private static final int[] MAGIC = {0xC6, 0x1F, 0xBC, 0x03, 0xC1, 0x03, 0x19, 0x1F};

    static boolean is(byte[] b) {
        if (b.length < 128) return false;
        for (int i = 0; i < 8; i++) if ((b[i] & 255) != MAGIC[i]) return false;
        return true;
    }

    static int find(byte[] b, List<Trackers.Tracker> of, Hosts.Found f) {
        List<String> hosts = new ArrayList<>();
        for (Trackers.Tracker t : of) hosts.addAll(t.hosts);
        return findHosts(b, hosts, f);
    }

    /** Where f says so, the name's last letter becomes a 0, as in Hosts.inFile. */
    static int findHosts(byte[] b, List<String> hosts, Hosts.Found f) {
        Map<Integer, List<String>> by = new HashMap<>(); // the two letters around the last dot
        for (String h : hosts) {
            int dot = h.lastIndexOf('.');
            by.computeIfAbsent(h.charAt(dot - 1) << 8 | h.charAt(dot + 1), k -> new ArrayList<>()).add(h);
        }
        int n = 0;
        for (int i = 1; i < b.length - 1; i++) {
            if (b[i] != '.') continue;
            List<String> l = by.get((b[i - 1] & 255) << 8 | b[i + 1] & 255);
            if (l == null) continue;
            for (String h : l) {
                int s = i - h.lastIndexOf('.'), e = s + h.length();
                if (s < 1 || e > b.length || !same(b, s, h)) continue;
                int c = b[s - 1]; // it has to start here: a name of its own, or behind a dot, a slash or an @
                if (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') continue;
                if (f.at(h)) { b[e - 1] = '0'; n++; }
                break;
            }
        }
        return n;
    }

    private static boolean same(byte[] b, int at, String s) {
        for (int i = 0; i < s.length(); i++) if (b[at + i] != s.charAt(i)) return false;
        return true;
    }
}
