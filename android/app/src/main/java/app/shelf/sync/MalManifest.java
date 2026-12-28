package app.shelf.sync;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/** Reads an app's AndroidManifest.xml, which Android keeps in a form of its own. For the malware check. */
final class MalManifest {
    /** One line of it, with those inside. */
    static final class Tag {
        String name = "";
        final Map<String, Object> values = new HashMap<>(); // String, or Integer, or Boolean
        final List<Tag> in = new ArrayList<>();

        List<Tag> all(String n) {
            List<Tag> l = new ArrayList<>();
            for (Tag t : in) if (t.name.equals(n)) l.add(t);
            return l;
        }

        String text(String k) { Object v = values.get(k); return v instanceof String ? (String) v : null; }
        boolean yes(String k) { return Boolean.TRUE.equals(values.get(k)); }
        Integer number(String k) { Object v = values.get(k); return v instanceof Integer ? (Integer) v : null; }
    }

    private MalManifest() {}

    // Android goes by these numbers: an app can call the values whatever it likes
    private static final Map<Integer, String> IDS = new HashMap<>();
    static {
        IDS.put(0x01010003, "name");
        IDS.put(0x01010006, "permission");
        IDS.put(0x0101000f, "debuggable");
        IDS.put(0x010104ec, "usesCleartextTraffic");
        IDS.put(0x01010272, "testOnly");
        IDS.put(0x0101020c, "minSdkVersion");
        IDS.put(0x01010270, "targetSdkVersion");
        IDS.put(0x01010024, "value");
        IDS.put(0x01010591, "isSplitRequired");
        IDS.put(0x0101064e, "requiredSplitTypes");
    }

    private static int int2(byte[] b, int at) { return b[at] & 255 | (b[at + 1] & 255) << 8; }
    private static int int4(byte[] b, int at) { return b[at] & 255 | (b[at + 1] & 255) << 8 | (b[at + 2] & 255) << 16 | b[at + 3] << 24; }

    static Tag read(byte[] b) {
        String[] texts = {};
        int[] ids = {};
        Tag top = new Tag();
        List<Tag> open = new ArrayList<>();
        open.add(top);
        for (int at = int2(b, 2); at + 8 <= b.length; ) {
            int kind = int2(b, at), head = int2(b, at + 2), size = int4(b, at + 4);
            if (size < 8 || size > b.length - at) break;
            if (kind == 1 && texts.length == 0) texts = texts(b, at);
            else if (kind == 0x180) {
                ids = new int[(size - head) / 4];
                for (int i = 0; i < ids.length; i++) ids[i] = int4(b, at + head + 4 * i);
            } else if (kind == 0x102) {
                int x = at + head;
                Tag t = new Tag();
                t.name = text(texts, int4(b, x + 4));
                int first = int2(b, x + 8), each = int2(b, x + 10), n = int2(b, x + 12);
                for (int i = 0; i < n; i++) {
                    int a = x + first + i * each;
                    int name = int4(b, a + 4), raw = int4(b, a + 8), type = b[a + 15] & 255, v = int4(b, a + 16);
                    String k = name >= 0 && name < ids.length ? IDS.get(ids[name]) : null;
                    if (k == null) k = (name >= 0 && name < ids.length && ids[name] != 0 ? "?" : "") + text(texts, name); // one that only calls itself so
                    Object o = type == 3 ? text(texts, v) : type == 0x12 ? (Object) (v != 0) : type == 0x10 || type == 0x11 ? (Object) v : raw >= 0 ? text(texts, raw) : null;
                    if (o != null) t.values.put(k, o);
                }
                open.get(open.size() - 1).in.add(t);
                open.add(t);
                if (open.size() > 200) throw new IllegalArgumentException("too deep");
            } else if (kind == 0x103 && open.size() > 1) open.remove(open.size() - 1);
            at += size;
        }
        for (Tag t : top.in) if (t.name.equals("manifest")) return t;
        throw new IllegalArgumentException("not a manifest");
    }

    private static String text(String[] t, int i) { return i >= 0 && i < t.length ? t[i] : ""; }

    private static String[] texts(byte[] b, int at) {
        int head = int2(b, at + 2), n = int4(b, at + 8), from = at + int4(b, at + 20);
        boolean utf8 = (int4(b, at + 16) & 256) != 0;
        if (n < 0 || n > b.length / 4) throw new IllegalArgumentException("not a list of texts");
        String[] out = new String[n];
        for (int i = 0; i < n; i++) {
            out[i] = "";
            try {
                int p = from + int4(b, at + head + 4 * i);
                if (utf8) {
                    p += b[p] < 0 ? 2 : 1;
                    int len = b[p] < 0 ? (b[p] & 127) << 8 | b[p + 1] & 255 : b[p];
                    p += b[p] < 0 ? 2 : 1;
                    out[i] = new String(b, p, len, StandardCharsets.UTF_8);
                } else {
                    int len = int2(b, p);
                    p += 2;
                    if ((len & 0x8000) != 0) { len = (len & 0x7fff) << 16 | int2(b, p); p += 2; }
                    out[i] = new String(b, p, 2 * len, StandardCharsets.UTF_16LE);
                }
            } catch (IndexOutOfBoundsException ignored) { }
        }
        return out;
    }
}
