package app.shelf.sync;

import java.nio.charset.StandardCharsets;

/**
 * Reads an app's code file (.dex) for the malware check: its classes, the functions they call and the
 * texts they use. It only reads, straight from the bytes, so that a phone gets through all its apps
 * quickly. Broken code ends in an exception, never in anything being run.
 */
final class MalDex {
    interface Seen {
        /** The next class. False: its code isn't needed. */
        boolean type(String type);
        /** It calls this function: "Lsome/Class;" and "name" by their numbers, see {@link #owner} and {@link #name}. */
        void call(int method);
        void text(int string);
        void mangled();
    }

    private final byte[] b;
    private final int base; // where this one starts: from Android 16 on, a file can hold several
    private int strings, stringsAt, typesAt, methods, methodsAt, types, classes, classesAt;
    private final String[] texts;

    private MalDex(byte[] b, int base) {
        this.b = b;
        this.base = base;
        if (b.length - base < 0x70 || b[base] != 'd' || b[base + 1] != 'e' || b[base + 2] != 'x' || b[base + 3] != '\n') throw new IllegalArgumentException("not code");
        strings = count(base + 56, 4);
        stringsAt = int4(base + 60);
        types = count(base + 64, 4);
        typesAt = int4(base + 68);
        methods = count(base + 88, 8);
        methodsAt = int4(base + 92);
        classes = count(base + 96, 32);
        classesAt = int4(base + 100);
        texts = new String[strings];
    }

    static MalDex[] read(byte[] b) {
        java.util.List<MalDex> l = new java.util.ArrayList<>();
        for (int at = 0; at < b.length && l.size() < 100; ) {
            MalDex d = new MalDex(b, at);
            l.add(d);
            int version = (b[at + 4] - '0') * 100 + (b[at + 5] - '0') * 10 + b[at + 6] - '0', size = d.int4(at + 32);
            if (version < 41 || size < 0x70) break;
            at += size;
        }
        return l.toArray(new MalDex[0]);
    }

    private int int2(int at) { return b[at] & 255 | (b[at + 1] & 255) << 8; }
    private int int4(int at) { return b[at] & 255 | (b[at + 1] & 255) << 8 | (b[at + 2] & 255) << 16 | b[at + 3] << 24; }

    private int count(int at, int each) {
        int n = int4(at);
        if (n < 0 || (long) n * each > b.length) throw new IllegalArgumentException("not code");
        return n;
    }

    // numbers of one to five bytes, one after another
    private int at;

    private int next() {
        int v = 0;
        for (int s = 0; s < 35; s += 7) {
            int x = b[at++];
            v |= (x & 127) << s;
            if (x >= 0) return v;
        }
        throw new IllegalArgumentException("not a number");
    }

    int strings() { return strings; }
    int methods() { return methods; }

    String string(int i) {
        String s = texts[i];
        if (s != null) return s;
        at = int4(stringsAt + 4 * i);
        int chars = next(), from = at, end = from;
        while (b[end] != 0) end++;
        if (chars == end - from) s = new String(b, from, chars, StandardCharsets.ISO_8859_1); // one byte each: plain letters
        else {
            StringBuilder t = new StringBuilder(Math.min(chars, end - from) & 0xffffff);
            for (int p = from; p < end; ) {
                int x = b[p++] & 255;
                if (x < 0x80) t.append((char) x);
                else if (x < 0xe0) t.append((char) ((x & 31) << 6 | b[p++] & 63));
                else { t.append((char) ((x & 15) << 12 | (b[p] & 63) << 6 | b[p + 1] & 63)); p += 2; }
            }
            s = t.toString();
        }
        return texts[i] = s;
    }

    private String type(int i) {
        if (i < 0 || i >= types) throw new IllegalArgumentException("no such type");
        return string(int4(typesAt + 4 * i));
    }

    String owner(int method) { return type(int2(methodsAt + 8 * method)); }
    String name(int method) { return string(int4(methodsAt + 8 * method + 4)); }

    /** How many units of two bytes each kind of line takes. */
    private static final byte[] WIDE = new byte[256];
    static {
        java.util.Arrays.fill(WIDE, (byte) 1);
        int[][] w = {{0x02, 0x02, 2}, {0x03, 0x03, 3}, {0x05, 0x05, 2}, {0x06, 0x06, 3}, {0x08, 0x08, 2}, {0x09, 0x09, 3}, {0x13, 0x13, 2}, {0x14, 0x14, 3}, {0x15, 0x16, 2}, {0x17, 0x17, 3}, {0x18, 0x18, 5}, {0x19, 0x1a, 2},
                {0x1b, 0x1b, 3}, {0x1c, 0x1c, 2}, {0x1f, 0x20, 2}, {0x22, 0x23, 2}, {0x24, 0x26, 3}, {0x29, 0x29, 2}, {0x2a, 0x2c, 3}, {0x2d, 0x3d, 2}, {0x44, 0x6d, 2}, {0x6e, 0x72, 3}, {0x74, 0x78, 3}, {0x90, 0xaf, 2}, {0xd0, 0xe2, 2},
                {0xfa, 0xfb, 4}, {0xfc, 0xfd, 3}, {0xfe, 0xff, 2}};
        for (int[] x : w) for (int i = x[0]; i <= x[1]; i++) WIDE[i] = (byte) x[2];
    }

    void walk(Seen to) {
        for (int c = 0; c < classes; c++) {
            int def = classesAt + 32 * c;
            if (!to.type(type(int4(def)))) continue;
            int data = int4(def + 24);
            if (data == 0) continue;
            try {
                at = data;
                int fields = next() + next(), n = next() + next(); // plain and static ones look the same
                if (fields < 0 || n < 0) throw new IllegalArgumentException("not a class");
                for (int i = 0; i < fields; i++) { next(); next(); }
                for (int i = 0; i < n; i++) {
                    next();
                    next();
                    int code = next();
                    if (code != 0) lines(code, to);
                }
            } catch (RuntimeException e) { // broken on purpose
                to.mangled();
            }
        }
    }

    private void lines(int code, Seen to) {
        int size = int4(code + 12), from = code + 16;
        if (size < 0 || from + 2L * size > b.length) throw new IllegalArgumentException("not a function");
        for (int i = 0; i < size; ) {
            int p = from + 2 * i, op = b[p] & 255;
            if (op == 0 && b[p + 1] != 0) { // tables between the lines
                switch (b[p + 1]) {
                    case 1: i += int2(p + 2) * 2 + 4; continue;
                    case 2: i += int2(p + 2) * 4 + 2; continue;
                    case 3: i += (int) (((long) int2(p + 2) * int4(p + 4) + 1) / 2 + 4); if (i < 0) throw new IllegalArgumentException("not a table"); continue;
                    default: i++; continue;
                }
            }
            if (op == 0x1a) string(int2(p + 2), to);
            else if (op == 0x1b) string(int4(p + 2), to);
            else if (op >= 0x6e && op <= 0x78 && op != 0x73 || op == 0xfa || op == 0xfb) {
                int m = int2(p + 2);
                if (m >= methods) throw new IllegalArgumentException("no such function");
                to.call(m);
            }
            i += WIDE[op];
        }
    }

    private void string(int i, Seen to) {
        if (i < 0 || i >= strings) throw new IllegalArgumentException("no such text");
        int keep = at;
        to.text(i);
        at = keep;
    }
}
