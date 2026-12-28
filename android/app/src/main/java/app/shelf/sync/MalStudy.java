package app.shelf.sync;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.DigestInputStream;
import java.security.MessageDigest;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Base64;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;
import java.util.TreeSet;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;
import java.util.zip.ZipInputStream;

/**
 * Collects what an app could do to its owner. It looks for the same signs as RaidPilot's own malware check
 * (apkclean/src/cleaner/Study.java in the RaidPilot repository), made for a phone: nothing has to be joined
 * or unpacked first. What the signs mean is in {@link MalRules}. Nothing of the app is run.
 */
final class MalStudy {
    private static final int MOST_PLACES = 3, MOST_HOSTS = 600, MOST_INNER = 40, MOST_CODE = 48 << 20;

    interface Step { void at(int percent) throws InterruptedException; }

    /** What was found, in the form it's kept in. */
    static final class Found {
        String sha256 = "", md5 = "", pkg = "", error = "";
        final Map<String, Set<String>> signs = new TreeMap<>();
        final Set<String> hosts = new TreeSet<>();
        final List<String[]> inner = new ArrayList<>(); // name, sha256, md5

        JSONObject json() throws JSONException {
            JSONObject o = new JSONObject().put("sha256", sha256).put("md5", md5).put("pkg", pkg).put("error", error), s = new JSONObject();
            for (Map.Entry<String, Set<String>> e : signs.entrySet()) s.put(e.getKey(), new JSONArray(e.getValue()));
            JSONArray i = new JSONArray();
            for (String[] x : inner) i.put(new JSONArray(java.util.Arrays.asList(x)));
            return o.put("signs", s).put("hosts", new JSONArray(hosts)).put("inner", i);
        }

        static Found of(JSONObject o) {
            Found f = new Found();
            f.sha256 = o.optString("sha256");
            f.md5 = o.optString("md5");
            f.pkg = o.optString("pkg");
            f.error = o.optString("error");
            JSONObject s = o.optJSONObject("signs");
            if (s != null) for (java.util.Iterator<String> k = s.keys(); k.hasNext(); ) { String x = k.next(); f.signs.put(x, new LinkedHashSet<>(MalRules.strings(s, x))); }
            f.hosts.addAll(MalRules.strings(o, "hosts"));
            JSONArray i = o.optJSONArray("inner");
            for (int n = 0; i != null && n < i.length(); n++) { JSONArray x = i.optJSONArray(n); if (x != null) f.inner.add(new String[]{x.optString(0), x.optString(1), x.optString(2)}); }
            return f;
        }
    }

    private final MalRules rules;
    private final Step step;
    private final Found f = new Found();
    private final Map<String, Set<String>> named = new HashMap<>(); // sign -> the apps it names
    private final Set<String> classes = new HashSet<>();
    private boolean part;

    private MalStudy(MalRules rules, Step step) { this.rules = rules; this.step = step; }

    /** Studies one app: its files, the main one first. */
    static Found run(MalRules rules, List<File> files, Step step) throws Exception {
        MalStudy s = new MalStudy(rules, step);
        s.sums(files.get(0));
        List<ZipFile> open = new ArrayList<>();
        try {
            for (File x : files) {
                try { open.add(new ZipFile(x)); } catch (IOException | IllegalArgumentException e) {
                    if (x != files.get(0)) continue;
                    // Android reads some files that every other program stumbles over: made that way so that nobody looks inside
                    s.sign("tricked", "");
                    return s.f;
                }
            }
            s.study(open);
        } finally {
            for (ZipFile z : open) try { z.close(); } catch (IOException ignored) { }
        }
        return s.f;
    }

    private void study(List<ZipFile> all) throws Exception {
        MalManifest.Tag man = null;
        List<List<ZipEntry>> in = new ArrayList<>();
        long total = 1, done = 0;
        for (ZipFile z : all) {
            List<ZipEntry> l = new ArrayList<>();
            for (ZipEntry e : Collections.list(z.entries())) if (!e.isDirectory()) { l.add(e); total += weight(e); }
            in.add(l);
        }
        ZipEntry m = all.get(0).getEntry("AndroidManifest.xml");
        if (m == null) throw new IOException("There's no Android app in this file");
        try { man = MalManifest.read(bytes(all.get(0), m, 16 << 20)); f.pkg = String.valueOf(man.values.get("package")); } catch (RuntimeException e) { f.error = "What it may do couldn't be read"; }
        for (int i = 0; i < all.size(); i++) for (ZipEntry e : in.get(i)) if (e.getName().matches("classes[0-9]*\\.dex")) {
            if (e.getSize() > MOST_CODE) sign("unreadable", e.getName());
            else try { code(bytes(all.get(i), e, MOST_CODE), ""); } catch (RuntimeException | IOException x) { sign("unreadable", e.getName()); }
            step.at((int) (100 * (done += weight(e)) / total));
        }
        if (man != null) manifest(man, all.size() == 1);
        for (int i = 0; i < all.size(); i++) for (ZipEntry e : in.get(i)) {
            if (e.getName().matches("classes[0-9]*\\.dex")) continue;
            try { file(all.get(i), e); } catch (IOException | RuntimeException ignored) { /* one that can't be read says nothing */ }
            long was = done;
            if (100 * (done += weight(e)) / total != 100 * was / total) step.at((int) Math.min(100, 100 * done / total));
        }
        for (MalRules.Sign s : rules.signs) {
            Set<String> n = named.get(s.id);
            if (n != null && n.size() >= s.count) for (String x : n) sign(s.id, x);
        }
        while (f.hosts.size() > MOST_HOSTS) f.hosts.remove(((TreeSet<String>) f.hosts).last());
    }

    /** About how long a file takes: code is read line by line, of most others only the start. */
    private static long weight(ZipEntry e) { return e.getName().endsWith(".dex") ? Math.max(1, e.getSize()) : 2000; }

    private void sign(String id, String where) {
        Set<String> s = f.signs.computeIfAbsent(id, k -> new LinkedHashSet<>());
        if (!where.isEmpty() && s.size() < MOST_PLACES) s.add(where.length() > 160 ? where.substring(0, 160) : where);
    }

    // ---------- the file ----------

    private void sums(File x) throws Exception {
        MessageDigest a = MessageDigest.getInstance("SHA-256"), b = MessageDigest.getInstance("MD5");
        try (InputStream s = new FileInputStream(x)) {
            byte[] p = new byte[1 << 18];
            for (int n, i = 0; (n = s.read(p)) > 0; ) { a.update(p, 0, n); b.update(p, 0, n); if (++i % 64 == 0) step.at(0); }
        }
        f.sha256 = PhoneApps.hex(a.digest());
        f.md5 = PhoneApps.hex(b.digest());
    }

    static byte[] bytes(InputStream s, int most) throws IOException {
        ByteArrayOutputStream o = new ByteArrayOutputStream(1 << 16);
        byte[] p = new byte[1 << 16];
        for (int n; (n = s.read(p)) > 0; ) { if (o.size() + n > most) throw new IOException("too big"); o.write(p, 0, n); }
        return o.toByteArray();
    }

    private static byte[] bytes(ZipFile z, ZipEntry e, int most) throws IOException {
        int n = (int) Math.min(Math.max(0, e.getSize()), most);
        byte[] b = new byte[n];
        try (InputStream s = z.getInputStream(e)) {
            if (s == null) throw new IOException("nothing there");
            int at = head(s, b);
            return at == n ? b : java.util.Arrays.copyOf(b, at);
        }
    }

    private static int head(InputStream s, byte[] b) throws IOException {
        int at = 0;
        for (int n; at < b.length && (n = s.read(b, at, b.length - at)) > 0; ) at += n;
        return at;
    }

    // ---------- what it may do ----------

    private void manifest(MalManifest.Tag man, boolean alone) {
        Set<String> may = new HashSet<>();
        for (String t : new String[]{"uses-permission", "uses-permission-sdk-23"}) for (MalManifest.Tag p : man.all(t)) if (p.text("name") != null) may.add(p.text("name"));
        for (MalRules.Sign s : rules.signs) for (String p : s.perms) if (may.contains(p)) sign(s.id, p.substring(p.lastIndexOf('.') + 1));
        List<MalManifest.Tag> apps = man.all("application");
        MalManifest.Tag app = apps.isEmpty() ? new MalManifest.Tag() : apps.get(0);
        if (alone) { // only a part of an app, or one that needs others
            part = man.text("split") != null || man.yes("isSplitRequired") || app.yes("isSplitRequired") || man.values.containsKey("requiredSplitTypes");
            for (MalManifest.Tag d : app.all("meta-data")) if ("com.android.vending.splits.required".equals(d.text("name")) && d.yes("value")) part = true;
        }
        boolean icon = false;
        for (String tag : new String[]{"activity", "activity-alias", "service", "receiver", "provider"}) for (MalManifest.Tag e : app.all(tag)) {
            String n = e.text("name"), need = e.text("permission");
            if (need != null) for (MalRules.Sign s : rules.signs) if (s.binds.contains(need.substring(need.lastIndexOf('.') + 1))) sign(s.id, String.valueOf(n));
            for (MalManifest.Tag i : e.all("intent-filter")) {
                for (MalManifest.Tag a : i.all("action")) for (MalRules.Sign s : rules.signs) if (s.actions.contains(a.text("name"))) sign(s.id, String.valueOf(n));
                if (tag.startsWith("activity")) for (MalManifest.Tag c : i.all("category")) {
                    String x = String.valueOf(c.text("name"));
                    if (!(x.equals("android.intent.category.LAUNCHER") || x.equals("android.intent.category.LEANBACK_LAUNCHER") || x.equals("android.intent.category.HOME"))) continue;
                    icon = true;
                    // the page it opens with has to be there, or it comes from somewhere else when the app runs
                    if (tag.equals("activity") && missing(n)) sign("elsewhere", n);
                }
            }
        }
        if (!icon) sign("noicon", "");
        if (missing(app.text("name"))) sign("elsewhere", app.text("name"));
        if (app.yes("debuggable")) sign("debuggable", "");
        if (app.yes("usesCleartextTraffic")) sign("cleartext", "");
        if (app.yes("testOnly")) sign("testonly", "");
        Integer target = null, min = null;
        for (MalManifest.Tag u : man.all("uses-sdk")) { target = u.number("targetSdkVersion"); min = u.number("minSdkVersion"); }
        int t = target != null ? target : min != null ? min : 1;
        if (t < 23) sign("ancient", "API " + t);
        else if (t < 29) sign("old", "API " + t);
    }

    private boolean missing(String n) {
        if (n == null || n.isEmpty() || part || classes.isEmpty()) return false;
        if (n.startsWith(".")) n = f.pkg + n;
        else if (n.indexOf('.') < 0) n = f.pkg + "." + n;
        return !classes.contains("L" + n.replace('.', '/') + ";");
    }

    // ---------- its code ----------

    private void code(byte[] b, String from) {
        for (MalDex d : MalDex.read(b)) code(d, from);
    }

    private void code(MalDex d, String from) {
        // the functions this file calls at all that matter
        Map<Integer, List<MalRules.Sign>> want = new HashMap<>();
        for (int i = 0; i < d.methods(); i++) {
            String name = d.name(i);
            if (!rules.callNames.contains(name)) continue;
            List<MalRules.Sign> l = new ArrayList<>(rules.calls.getOrDefault(d.owner(i) + "->" + name, Collections.emptyList()));
            l.addAll(rules.calls.getOrDefault("*->" + name, Collections.emptyList()));
            if (!l.isEmpty()) want.put(i, l);
        }
        byte[] calls = new byte[d.methods()], dull = new byte[d.strings()];
        for (int i : want.keySet()) calls[i] = 1;
        d.walk(new MalDex.Seen() {
            String type;
            boolean known;

            @Override public boolean type(String t) {
                if (from.isEmpty()) classes.add(t);
                type = t;
                known = rules.known(t);
                return true;
            }

            @Override public void call(int m) { if (calls[m] != 0) for (MalRules.Sign s : want.get(m)) if (s.libs || !known) sign(s.id, where()); }

            @Override public void text(int i) {
                if (known || dull[i] != 0) return;
                if (!MalStudy.this.text(d.string(i), where())) dull[i] = 1;
            }

            @Override public void mangled() { sign("mangled", where()); }

            private String where() { return from + (type.length() > 2 ? type.substring(1, type.length() - 1).replace('/', '.') : type); }
        });
        for (int i = 0; i < d.strings(); i++) { // lists of texts too, which no line names
            String s = d.string(i);
            if (s.length() <= 1 << 12 && s.indexOf("://") > 1) { String h = host(s); if (!h.isEmpty()) f.hosts.add(h); }
        }
    }

    private static final Pattern BOT = Pattern.compile("(?<![0-9])[0-9]{8,10}:AA[A-Za-z0-9_-]{33}(?![A-Za-z0-9_-])");
    private static final Pattern NUMBERS = Pattern.compile("(?:https?|wss?|tcp)://((?:[0-9]{1,3}\\.){3}[0-9]{1,3})(?::[0-9]+)?(?:[/?].*)?");

    /** Whether there's anything about it. */
    private boolean text(String s, String where) {
        int n = s.length();
        if (n < 4 || n > 1 << 16) return false;
        boolean any = false;
        List<MalRules.Sign> a = rules.apps.get(s);
        if (a != null) for (MalRules.Sign x : a) named.computeIfAbsent(x.id, k -> new TreeSet<>()).add(s);
        for (String id : rules.texts.in(s)) { sign(id, where); any = true; }
        if (n >= 45 && s.contains(":AA") && BOT.matcher(s).find()) { sign("telegram", where); any = true; }
        if (n < 300 && s.indexOf("://") > 1) {
            Matcher m = NUMBERS.matcher(s);
            if (m.matches() && open(m.group(1))) { sign("bynumber", m.group(1)); f.hosts.add(m.group(1)); any = true; }
        }
        String h = hidden(s);
        if (h != null) { sign("hiddenaddress", h); f.hosts.add(h); any = true; }
        return any;
    }

    /** A web address that was written so that nobody sees it. */
    static String hidden(String s) {
        int n = s.length();
        if (n < 12 || n > 400 || !(s.startsWith("aHR0c") || s.startsWith("d3M6Ly") || s.startsWith("d3NzOi") || s.startsWith("=") || s.startsWith("68747470") || s.startsWith("ptth") || s.contains("//:ptth") || s.contains("//:sptth"))) return null;
        String t;
        try {
            if (s.contains("ptth")) t = new StringBuilder(s).reverse().toString();
            else if (s.startsWith("68747470") && n % 2 == 0) {
                byte[] b = new byte[n / 2];
                for (int i = 0; i < b.length; i++) b[i] = (byte) Integer.parseInt(s.substring(2 * i, 2 * i + 2), 16);
                t = new String(b, StandardCharsets.UTF_8);
            } else {
                String x = s.startsWith("=") ? new StringBuilder(s).reverse().toString() : s;
                t = new String(Base64.getMimeDecoder().decode(x.replace('-', '+').replace('_', '/')), StandardCharsets.UTF_8);
            }
        } catch (IllegalArgumentException e) { return null; }
        String h = host(t);
        if (!h.isEmpty()) return h;
        Matcher m = NUMBERS.matcher(t.trim());
        return m.matches() && open(m.group(1)) ? m.group(1) : null;
    }

    /** Whether it's an address out on the internet: not one at home, nor a made-up one. */
    static boolean open(String ip) {
        int[] p = new int[4];
        String[] x = ip.split("\\.");
        for (int i = 0; i < 4; i++) if ((p[i] = Integer.parseInt(x[i])) > 255) return false;
        return !(p[0] == 0 || p[0] == 10 || p[0] == 127 || p[0] >= 224 || p[0] == 172 && p[1] >= 16 && p[1] < 32 || p[0] == 192 && p[1] == 168 || p[0] == 169 && p[1] == 254
                || p[0] == 100 && p[1] >= 64 && p[1] < 128 || p[0] == 192 && p[1] == 0 || p[0] == 198 && (p[1] == 18 || p[1] == 19 || p[1] == 51) || p[0] == 203 && p[1] == 0
                || ip.equals("1.1.1.1") || ip.equals("8.8.8.8") || ip.equals("8.8.4.4") || ip.equals("1.0.0.1") || ip.equals("9.9.9.9") || ip.equals("1.2.3.4"));
    }

    private static boolean letter(int c) { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'; }
    private static boolean piece(int c) { return letter(c) || c >= '0' && c <= '9' || c == '-' || c == '.'; }

    /** The server of a web address, or "". */
    static String host(String s) {
        int i = s.indexOf("://");
        if (i < 2 || i > 6) return "";
        String scheme = s.substring(0, i);
        if (!(scheme.equals("https") || scheme.equals("http") || scheme.equals("wss") || scheme.equals("ws"))) return "";
        int j = i += 3;
        while (j < s.length() && piece(s.charAt(j))) j++;
        if (j < s.length() && s.charAt(j) == '@') { i = ++j; while (j < s.length() && piece(s.charAt(j))) j++; }
        String h = s.substring(i, j);
        int dot = h.lastIndexOf('.');
        if (dot <= 0 || dot == h.length() - 1 || h.length() > 253 || !letter(h.charAt(dot + 1))) return "";
        return h.toLowerCase(Locale.ROOT);
    }

    // ---------- its files ----------

    private void file(ZipFile z, ZipEntry e) throws Exception {
        String n = e.getName();
        if (n.startsWith("META-INF/") || n.equals("resources.arsc") || n.equals("AndroidManifest.xml") || n.startsWith("lib/") && n.endsWith(".so") || e.getSize() < 100) return;
        byte[] head = new byte[64];
        try (InputStream s = z.getInputStream(e)) { if (s == null || head(s, head) < 8) return; }
        if (is(head, "dex\n")) {
            sign("hiddencode", n);
            byte[] b = bytes(z, e, MOST_CODE);
            if (f.inner.size() < MOST_INNER) f.inner.add(new String[]{n, sum("SHA-256", b), sum("MD5", b)});
            code(b, n + ": ");
        } else if (is(head, "PK\3\4")) zipped(z, e);
        else if (is(head, "\177ELF")) { if (!n.startsWith("lib/")) sign("program", n); }
        else if (e.getSize() > 60_000 && (n.startsWith("assets/") || n.startsWith("res/raw/") || n.indexOf('/') < 0) && !plain(head) && even(bytes(z, e, 1 << 18))) sign("sealed", n);
        else if (e.getSize() < 6 << 20 && (n.startsWith("assets/") || n.startsWith("res/raw/")) && n.toLowerCase(Locale.ROOT).matches(".*\\.(js|mjs|bundle|html?)")) // apps made of web pages have their code there
            for (String id : rules.texts.in(new String(bytes(z, e, 6 << 20), StandardCharsets.ISO_8859_1))) sign(id, n);
    }

    static String sum(String how, byte[] b) throws Exception { return PhoneApps.hex(MessageDigest.getInstance(how).digest(b)); }

    private static boolean is(byte[] b, String s) {
        for (int i = 0; i < s.length(); i++) if (b[i] != (byte) s.charAt(i)) return false;
        return true;
    }

    /** A packed file in the app: another app, or code? */
    private void zipped(ZipFile z, ZipEntry e) throws Exception {
        String n = e.getName();
        boolean man = false, code = false;
        MessageDigest a = MessageDigest.getInstance("SHA-256"), b = MessageDigest.getInstance("MD5");
        try (InputStream all = new DigestInputStream(new DigestInputStream(new BufferedInputStream(z.getInputStream(e), 1 << 16), a), b)) {
            ZipInputStream in = new ZipInputStream(all);
            try {
                int left = 40;
                for (ZipEntry x; (x = in.getNextEntry()) != null; ) {
                    if (x.getName().equals("AndroidManifest.xml")) man = true;
                    if (!x.getName().endsWith(".dex")) continue;
                    code = true;
                    if (left-- <= 0) continue;
                    try { code(bytes(in, MOST_CODE), n + ": "); } catch (RuntimeException | IOException ignored) { /* the file itself is said below */ }
                }
            } catch (IOException | IllegalArgumentException x) { if (!code) return; }
            if (!code) return; // Android's own parts, which some tools bring along, have no code
            byte[] p = new byte[1 << 16];
            while (all.read(p) > 0) { /* the rest counts for its sum too */ }
        }
        if (f.inner.size() < MOST_INNER) f.inner.add(new String[]{n, PhoneApps.hex(a.digest()), PhoneApps.hex(b.digest())});
        sign(man ? "hiddenapp" : "hiddencode", n);
    }

    /** What pictures, sounds, films, fonts and packed files start with. */
    private static final String[] PLAIN = {"\211PNG", "\377\330", "GIF8", "RIFF", "OggS", "ID3", "\377\373", "\377\363", "\377\372", "\377\361", "\377\371", "fLaC", "\37\213", "BZh", "7z\274\257", "\3757zXZ", "(\265/\375", "wOF2", "wOFF", "\0\1\0\0", "OTTO", "true",
            "%PDF", "Rar!", "\4\"M\30", "SQLite", "UnityFS", "UnityWeb", "MThd", "KTX", "DDS ", "\253KTX", "PVR", "FWS", "CWS", "MSCF", "\037\235", "glTF", "BLENDER", "TFL3", "\032E\337\243"};

    private static boolean plain(byte[] b) {
        String s = new String(b, 0, 12, StandardCharsets.ISO_8859_1);
        for (String x : PLAIN) if (s.startsWith(x)) return true;
        return s.startsWith("ftyp", 4) || s.startsWith("TFL3", 4) || s.startsWith("moov", 4) || s.startsWith("ORTM", 4);
    }

    /** As even as noise: encrypted, since packed files of the usual kinds were sorted out. */
    private static boolean even(byte[] b) {
        int[] n = new int[256];
        for (byte x : b) n[x & 255]++;
        double e = 0;
        for (int x : n) if (x > 0) { double p = (double) x / b.length; e -= p * Math.log(p) / Math.log(2); }
        return e > 7.985;
    }

    // ---------- many texts at once ----------

    /** Finds which of many texts are in a longer one, going over it once: small letters and big ones count the same. */
    static final class Finder {
        private final Map<Character, Integer> kinds = new HashMap<>();
        private final int[] plain = new int[128];
        private final List<int[]> next = new ArrayList<>();
        private final List<List<String>> ends = new ArrayList<>();
        private int width = 1;

        /** texts: what to find -> the names of the signs */
        Finder(Map<String, List<String>> texts) {
            for (String t : texts.keySet()) for (char c : t.toCharArray()) if (!kinds.containsKey(c)) kinds.put(c, width++);
            for (int c = 0; c < 128; c++) plain[c] = kinds.getOrDefault(Character.toLowerCase((char) c), 0);
            grow();
            for (Map.Entry<String, List<String>> e : texts.entrySet()) {
                int at = 0;
                for (char c : e.getKey().toCharArray()) {
                    int k = kinds.get(c);
                    if (next.get(at)[k] == 0) next.get(at)[k] = grow();
                    at = next.get(at)[k];
                }
                ends.set(at, new ArrayList<>(e.getValue()));
            }
            int[] back = new int[next.size()];
            ArrayDeque<Integer> q = new ArrayDeque<>();
            for (int x : next.get(0)) if (x != 0) q.add(x);
            while (!q.isEmpty()) {
                int at = q.poll();
                if (ends.get(back[at]) != null) { if (ends.get(at) == null) ends.set(at, new ArrayList<>()); ends.get(at).addAll(ends.get(back[at])); }
                for (int k = 1; k < width; k++) {
                    int to = next.get(at)[k], fall = next.get(back[at])[k];
                    if (to == 0) next.get(at)[k] = fall;
                    else { back[to] = fall; q.add(to); }
                }
            }
            steps = next.toArray(new int[0][]);
        }

        private final int[][] steps;

        private int grow() { next.add(new int[width]); ends.add(null); return next.size() - 1; }

        Set<String> in(String s) {
            Set<String> out = null;
            int at = 0;
            for (int i = 0, n = s.length(); i < n; i++) {
                char c = s.charAt(i);
                int k = c < 128 ? plain[c] : kinds.getOrDefault(Character.toLowerCase(c), 0);
                at = k == 0 ? 0 : steps[at][k];
                if (at != 0 && ends.get(at) != null) { if (out == null) out = new LinkedHashSet<>(); out.addAll(ends.get(at)); }
            }
            return out == null ? Collections.emptySet() : out;
        }
    }
}
