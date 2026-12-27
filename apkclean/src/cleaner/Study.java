package cleaner;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.InputStream;
import java.io.RandomAccessFile;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.security.MessageDigest;
import java.security.cert.X509Certificate;
import java.util.ArrayList;
import java.util.Arrays;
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

import com.android.apksig.ApkVerifier;
import com.android.tools.smali.dexlib2.ReferenceType;
import com.android.tools.smali.dexlib2.dexbacked.DexBackedDexFile;
import com.android.tools.smali.dexlib2.iface.ClassDef;
import com.android.tools.smali.dexlib2.iface.Method;
import com.android.tools.smali.dexlib2.iface.instruction.Instruction;
import com.android.tools.smali.dexlib2.iface.instruction.ReferenceInstruction;
import com.android.tools.smali.dexlib2.iface.reference.MethodReference;
import com.android.tools.smali.dexlib2.iface.reference.Reference;
import com.android.tools.smali.dexlib2.iface.reference.StringReference;

import com.reandroid.apk.ApkModule;
import com.reandroid.app.AndroidManifest;
import com.reandroid.archive.InputSource;
import com.reandroid.arsc.chunk.xml.AndroidManifestBlock;
import com.reandroid.arsc.chunk.xml.ResXmlAttribute;
import com.reandroid.arsc.chunk.xml.ResXmlElement;
import com.reandroid.json.JSONArray;
import com.reandroid.json.JSONObject;

/**
 * Collects what an app could do to its owner, for the malware check (hub/apkmalware.go), which knows what
 * to think of it. The signs to look for come from hub/apk_malware.json, so that new ones don't need a new
 * program: a permission, what a service is for, an event it waits for, a function it calls, a text or the
 * names of other apps. A few that aren't a matter of names are here: code that's hidden in a file, an app
 * without an icon, a signature everybody can make.
 *
 * Nothing of the app is run, and nothing of it is written to the disk but the parts of a package.
 */
final class Study {
    private static final int MOST_PLACES = 3, MOST_HOSTS = 600, MOST_INNER = 40, MOST_INSIDE = 300 << 20;

    private static final class Sign {
        String id;
        final List<String> perms = new ArrayList<>(), binds = new ArrayList<>(), actions = new ArrayList<>(), calls = new ArrayList<>(), texts = new ArrayList<>(), apps = new ArrayList<>();
        /** how many of the apps have to be named */
        int count = 1;
        /** whether it counts in the well-known parts that many apps have too */
        boolean libs;
    }

    private final File rules, in, dir;
    private final List<Sign> signs = new ArrayList<>();
    private final List<String> libs = new ArrayList<>();
    private final Map<String, Set<String>> found = new TreeMap<>();
    private final Map<String, Set<String>> named = new HashMap<>(); // sign -> the apps it names
    private final Set<String> hosts = new TreeSet<>();
    private final JSONArray inner = new JSONArray();
    private final Set<String> classes = new HashSet<>();
    /** what a call's name leads to: "Lsome/Class;->name", or "*->name" for any class */
    private final Map<String, List<Sign>> calls = new HashMap<>();
    private final Map<String, List<Sign>> apps = new HashMap<>();

    Study(File rules, File in, File dir) { this.rules = rules; this.in = in; this.dir = dir; }

    JSONObject run() throws Exception {
        load();
        Main.step(2, "Reading what it is");
        JSONObject o = new JSONObject();
        sums(o, in);
        App.Opened app;
        try {
            File whole = new File(dir, "whole.apk"), base = new File(dir, "base.apk");
            app = whole.isFile() && base.isFile() ? new App.Opened(whole, 2, base, false) : App.open(in, dir);
        } catch (Main.Sorry e) {
            if (!zip()) throw e;
            // Android reads some files that every other program stumbles over. Those who want nobody to look
            // inside make them that way.
            sign(tricked() ? "tricked" : "broken", "");
            return done(o);
        }
        if (app.file() != in) packed();
        try (ApkModule m = ApkModule.loadApkFile(app.file())) {
            AndroidManifestBlock man = m.getAndroidManifest();
            if (man == null || man.getManifestElement() == null || man.getPackageName() == null) throw new Main.Sorry("There's no Android app in this file");
            o.put("package", man.getPackageName());
            code(m);
            manifest(m, man, app.parts() == 1 && App.partOnly(man));
            files(m);
        }
        Main.step(92, "Checking who signed it");
        signature(o, app.base());
        return done(o);
    }

    private JSONObject done(JSONObject o) {
        for (Sign s : signs) {
            Set<String> n = named.get(s.id);
            if (n != null && n.size() >= s.count) for (String x : n) sign(s.id, x);
        }
        JSONObject f = new JSONObject();
        found.forEach((k, v) -> f.put(k, new JSONArray(v)));
        o.put("signs", f);
        List<String> h = new ArrayList<>(hosts);
        o.put("hosts", new JSONArray(h.size() > MOST_HOSTS ? h.subList(0, MOST_HOSTS) : h));
        o.put("inner", inner);
        return o;
    }

    private void load() throws Exception {
        JSONObject r = new JSONObject(Files.readString(rules.toPath()));
        strings(r, "libs", libs);
        JSONArray a = r.getJSONArray("signs");
        for (int i = 0; i < a.length(); i++) {
            JSONObject x = a.getJSONObject(i);
            Sign s = new Sign();
            s.id = x.getString("id");
            strings(x, "perms", s.perms);
            strings(x, "binds", s.binds);
            strings(x, "actions", s.actions);
            strings(x, "calls", s.calls);
            strings(x, "texts", s.texts);
            strings(x, "apps", s.apps);
            s.count = Math.max(1, x.optInt("count", 1));
            s.libs = x.optBoolean("libs", false);
            for (String c : s.calls) calls.computeIfAbsent(c, k -> new ArrayList<>()).add(s);
            for (String c : s.apps) apps.computeIfAbsent(c, k -> new ArrayList<>()).add(s);
            signs.add(s);
        }
    }

    private static void strings(JSONObject o, String key, List<String> to) {
        JSONArray a = o.optJSONArray(key);
        if (a != null) for (int i = 0; i < a.length(); i++) to.add(a.getString(i));
    }

    private void sign(String id, String where) {
        Set<String> s = found.computeIfAbsent(id, k -> new LinkedHashSet<>());
        if (!where.isEmpty() && s.size() < MOST_PLACES) s.add(where);
    }

    // ---------- the file ----------

    private static void sums(JSONObject o, File f) throws Exception {
        MessageDigest a = MessageDigest.getInstance("SHA-256"), b = MessageDigest.getInstance("MD5");
        try (InputStream s = new FileInputStream(f)) {
            byte[] p = new byte[1 << 20];
            for (int n; (n = s.read(p)) > 0; ) { a.update(p, 0, n); b.update(p, 0, n); }
        }
        o.put("sha256", hex(a.digest()));
        o.put("md5", hex(b.digest()));
    }

    private static String hex(byte[] b) {
        StringBuilder s = new StringBuilder();
        for (byte x : b) s.append(String.format("%02x", x));
        return s.toString();
    }

    private boolean zip() throws Exception {
        byte[] b = new byte[2];
        try (InputStream s = new FileInputStream(in)) { return s.read(b) == 2 && b[0] == 'P' && b[1] == 'K'; }
    }

    /** Its list of contents is whole and has an app in it, and still it can't be opened. */
    private boolean tricked() throws Exception {
        try (RandomAccessFile f = new RandomAccessFile(in, "r")) {
            int n = (int) Math.min(f.length(), 32 << 20);
            byte[] b = new byte[n];
            f.seek(f.length() - n);
            f.readFully(b);
            String s = new String(b, StandardCharsets.ISO_8859_1);
            int end = s.lastIndexOf("PK\5\6");
            return end >= 0 && n - end < 70_000 && s.lastIndexOf("AndroidManifest.xml", end) > 0 && s.contains("classes.dex") && s.contains("PK\1\2");
        }
    }

    /** The apps in a package of several parts. */
    private void packed() throws Exception {
        try (ZipFile z = new ZipFile(in)) {
            for (ZipEntry e : Collections.list(z.entries())) {
                if (!e.getName().toLowerCase(Locale.ROOT).endsWith(".apk") || e.getSize() > MOST_INSIDE) continue;
                try (InputStream s = z.getInputStream(e)) { inside(e.getName(), s.readAllBytes(), "part"); }
            }
        }
    }

    private void inside(String name, byte[] b, String kind) throws Exception {
        if (inner.length() >= MOST_INNER) return;
        JSONObject x = new JSONObject();
        x.put("name", name);
        x.put("kind", kind);
        x.put("sha256", hex(MessageDigest.getInstance("SHA-256").digest(b)));
        x.put("md5", hex(MessageDigest.getInstance("MD5").digest(b)));
        inner.put(x);
    }

    // ---------- what it may do ----------

    private void manifest(ApkModule m, AndroidManifestBlock man, boolean part) {
        List<String> may = man.getUsesPermissions();
        for (Sign s : signs) for (String p : s.perms) if (may.contains(p)) sign(s.id, p.substring(p.lastIndexOf('.') + 1));
        ResXmlElement app = man.getApplicationElement();
        boolean icon = false;
        for (String tag : new String[]{"activity", "activity-alias", "service", "receiver", "provider"}) for (ResXmlElement e : App.children(app, tag)) {
            String n = App.name(e);
            ResXmlAttribute p = e.searchAttributeByName("permission");
            String need = p == null ? null : p.getValueAsString();
            if (need != null) for (Sign s : signs) if (s.binds.contains(need.substring(need.lastIndexOf('.') + 1))) sign(s.id, String.valueOf(n));
            for (ResXmlElement f : App.children(e, "intent-filter")) {
                for (ResXmlElement a : App.children(f, "action")) {
                    String x = App.name(a);
                    if (x != null) for (Sign s : signs) if (s.actions.contains(x)) sign(s.id, String.valueOf(n));
                }
                if (tag.startsWith("activity")) for (ResXmlElement c : App.children(f, "category")) {
                    String x = App.name(c);
                    if (x == null || !(x.equals("android.intent.category.LAUNCHER") || x.equals("android.intent.category.LEANBACK_LAUNCHER") || x.equals("android.intent.category.HOME"))) continue;
                    icon = true;
                    // the page it opens with has to be there, or it comes from somewhere else when the app runs
                    if (tag.equals("activity") && n != null && !part && !classes.isEmpty() && !classes.contains(full(man.getPackageName(), n))) sign("elsewhere", n);
                }
            }
        }
        if (!icon) sign("noicon", "");
        if (app != null) {
            String n = App.name(app);
            if (n != null && !part && !classes.isEmpty() && !classes.contains(full(man.getPackageName(), n))) sign("elsewhere", n);
            if (yes(app, "debuggable")) sign("debuggable", "");
            if (yes(app, "usesCleartextTraffic")) sign("cleartext", "");
            if (yes(app, "testOnly")) sign("testonly", "");
        }
        Integer target = man.getTargetSdkVersion(), min = man.getMinSdkVersion();
        int t = target != null ? target : min != null ? min : 1;
        if (t < 23) sign("ancient", "API " + t);
        else if (t < 29) sign("old", "API " + t);
    }

    private static boolean yes(ResXmlElement e, String name) {
        ResXmlAttribute a = e.searchAttributeByName(name);
        return a != null && a.getValueAsBoolean();
    }

    private static String full(String pkg, String n) {
        if (n.startsWith(".")) n = pkg + n;
        else if (n.indexOf('.') < 0) n = pkg + "." + n;
        return "L" + n.replace('.', '/') + ";";
    }

    // ---------- its code ----------

    private void code(ApkModule m) throws Exception {
        List<InputSource> all = new ArrayList<>(m.listDexFiles());
        int i = 0;
        for (InputSource s : all) {
            Main.step(5 + 50 * i++ / Math.max(1, all.size()), "Studying its code");
            DexBackedDexFile dex;
            try { dex = Dex.read(App.bytes(s), s.getName()); } catch (Main.Sorry e) { sign("unreadable", s.getName()); continue; }
            code(dex, "");
        }
    }

    private boolean known(String type) {
        for (String l : libs) if (type.startsWith(l, 1)) return true;
        return false;
    }

    private void code(DexBackedDexFile dex, String from) {
        // the functions this file calls at all: only when one of them matters is every line looked at
        Map<Reference, List<Sign>> want = new HashMap<>();
        for (Reference r : dex.getReferences(ReferenceType.METHOD)) {
            MethodReference m = (MethodReference) r;
            List<Sign> l = new ArrayList<>(calls.getOrDefault(m.getDefiningClass() + "->" + m.getName(), List.of()));
            l.addAll(calls.getOrDefault("*->" + m.getName(), List.of()));
            if (!l.isEmpty()) want.put(m, l);
        }
        for (ClassDef c : dex.getClasses()) {
            String type = c.getType();
            if (from.isEmpty()) classes.add(type);
            boolean known = known(type);
            for (Method m : c.getMethods()) {
                if (m.getImplementation() == null) continue;
                try {
                    for (Instruction x : m.getImplementation().getInstructions()) {
                        if (!(x instanceof ReferenceInstruction r)) continue;
                        if (r.getReferenceType() == ReferenceType.METHOD) {
                            if (!want.isEmpty()) for (Sign s : want.getOrDefault(r.getReference(), List.of())) if (s.libs || !known) sign(s.id, from + dotted(type));
                        } else if (r.getReferenceType() == ReferenceType.STRING && !known) {
                            text(((StringReference) r.getReference()).getString(), from + dotted(type));
                        }
                    }
                } catch (RuntimeException e) { // code that's broken on purpose
                    sign("mangled", from + dotted(type));
                }
            }
        }
        for (StringReference s : dex.getStringReferences()) host(s.getString()); // lists of texts too, which no line names
    }

    private static String dotted(String type) { return type.substring(1, type.length() - 1).replace('/', '.'); }

    private static final Pattern BOT = Pattern.compile("(?<![0-9])[0-9]{8,10}:AA[A-Za-z0-9_-]{33}(?![A-Za-z0-9_-])");
    private static final Pattern NUMBERS = Pattern.compile("(?:https?|wss?|tcp)://((?:[0-9]{1,3}\\.){3}[0-9]{1,3})(?::[0-9]+)?(?:[/?].*)?");

    private final Map<String, Boolean> seen = new HashMap<>();

    private void text(String s, String where) {
        int n = s.length();
        if (n < 4 || n > 1 << 16) return;
        List<Sign> a = apps.get(s);
        if (a != null) for (Sign x : a) named.computeIfAbsent(x.id, k -> new TreeSet<>()).add(s);
        if (Boolean.FALSE.equals(seen.get(s))) return;
        boolean any = false;
        String low = s.toLowerCase(Locale.ROOT);
        for (Sign x : signs) for (String t : x.texts) if (low.contains(t)) { sign(x.id, where); any = true; }
        if (n >= 45 && BOT.matcher(s).find()) { sign("telegram", where); any = true; }
        if (n < 300 && s.indexOf("://") > 1) {
            Matcher m = NUMBERS.matcher(s);
            if (m.matches() && open(m.group(1))) { sign("bynumber", m.group(1)); hosts.add(m.group(1)); any = true; }
        }
        String hidden = hidden(s);
        if (hidden != null) {
            sign("hiddenaddress", hidden);
            any = true;
        }
        seen.put(s, any);
    }

    /** A web address that was written so that nobody sees it. */
    private String hidden(String s) {
        int n = s.length();
        if (n < 12 || n > 400 || !(s.startsWith("aHR0c") || s.startsWith("d3M6Ly") || s.startsWith("d3NzOi") || s.startsWith("=") || s.startsWith("68747470") || s.startsWith("ptth") || s.contains("//:ptth") || s.contains("//:sptth"))) return null;
        String t = null;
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
        String h = Hosts.ofAddress(t);
        if (h.isEmpty()) {
            Matcher m = NUMBERS.matcher(t.strip());
            if (!m.matches() || !open(m.group(1))) return null;
            h = m.group(1);
        }
        hosts.add(h);
        return h;
    }

    /** Whether it's an address out on the internet: not one at home, nor a made-up one. */
    private static boolean open(String ip) {
        int[] p = Arrays.stream(ip.split("\\.")).mapToInt(Integer::parseInt).toArray();
        for (int x : p) if (x > 255) return false;
        return !(p[0] == 0 || p[0] == 10 || p[0] == 127 || p[0] >= 224 || p[0] == 172 && p[1] >= 16 && p[1] < 32 || p[0] == 192 && p[1] == 168 || p[0] == 169 && p[1] == 254
                || p[0] == 100 && p[1] >= 64 && p[1] < 128 || p[0] == 192 && p[1] == 0 || p[0] == 198 && (p[1] == 18 || p[1] == 19 || p[1] == 51) || p[0] == 203 && p[1] == 0
                || ip.equals("1.1.1.1") || ip.equals("8.8.8.8") || ip.equals("8.8.4.4") || ip.equals("1.0.0.1") || ip.equals("9.9.9.9") || ip.equals("1.2.3.4"));
    }

    private void host(String s) {
        if (s.length() > 1 << 12 || s.indexOf("://") < 0) return;
        String h = Hosts.ofAddress(s);
        if (!h.isEmpty()) hosts.add(h);
    }

    // ---------- its files ----------

    private void files(ApkModule m) throws Exception {
        InputSource[] all = m.getInputSources();
        int i = 0;
        for (InputSource s : all) {
            if (++i % 200 == 0) Main.step(55 + 36 * i / all.length, "Studying its files");
            String n = s.getName();
            if (n.matches("classes[0-9]*\\.dex") || n.startsWith("META-INF/") || n.equals("resources.arsc") || n.equals("AndroidManifest.xml") || n.startsWith("lib/") && n.endsWith(".so")) continue;
            if (s.getLength() < 100 || s.getLength() > MOST_INSIDE) continue;
            byte[] head = new byte[64];
            int got;
            try (InputStream x = s.openStream()) { got = x.readNBytes(head, 0, 64); }
            if (got < 8) continue;
            if (is(head, "dex\n")) hidden(n, App.bytes(s));
            else if (is(head, "PK\3\4")) zipped(n, App.bytes(s));
            else if (is(head, "\177ELF")) { if (!n.startsWith("lib/")) sign("program", n); }
            else if (s.getLength() > 60_000 && (n.startsWith("assets/") || n.startsWith("res/raw/") || n.indexOf('/') < 0) && !plain(head) && random(s)) sign("sealed", n);
            else if (n.matches(".*\\.(js|mjs|bundle|html?)") && App.text(n) && s.getLength() < 6 << 20) { // apps made of web pages have their code there
                String low = new String(App.bytes(s), StandardCharsets.ISO_8859_1).toLowerCase(Locale.ROOT);
                for (Sign x : signs) for (String t : x.texts) if (low.contains(t)) sign(x.id, n);
            }
        }
    }

    private static boolean is(byte[] b, String s) {
        for (int i = 0; i < s.length(); i++) if (b[i] != (byte) s.charAt(i)) return false;
        return true;
    }

    /** Code that isn't where an app's code belongs. */
    private void hidden(String name, byte[] b) throws Exception {
        inside(name, b, "code");
        sign("hiddencode", name);
        try { code(Dex.read(b, name), name + ": "); } catch (Main.Sorry | RuntimeException ignored) { } // it has been said
    }

    private void zipped(String name, byte[] b) throws Exception {
        boolean man = false, code = false;
        List<byte[]> dex = new ArrayList<>();
        long all = 0;
        try (ZipInputStream z = new ZipInputStream(new ByteArrayInputStream(b))) {
            for (ZipEntry e; (e = z.getNextEntry()) != null && all < MOST_INSIDE; ) {
                if (e.getName().equals("AndroidManifest.xml")) man = true;
                if (!e.getName().endsWith(".dex")) continue;
                code = true;
                byte[] d = z.readNBytes(64 << 20);
                all += d.length;
                if (d.length > 112 && is(d, "dex\n")) dex.add(d);
            }
        } catch (java.io.IOException | IllegalArgumentException e) { return; }
        if (!code) return; // Android's own parts, which some tools bring along, have no code
        inside(name, b, man ? "app" : "code");
        sign(man ? "hiddenapp" : "hiddencode", name);
        for (byte[] d : dex) try { code(Dex.read(d, name), name + ": "); } catch (Main.Sorry | RuntimeException ignored) { }
    }

    /** What pictures, sounds, films, fonts and packed files start with. */
    private static boolean plain(byte[] b) {
        String s = new String(b, 0, 12, StandardCharsets.ISO_8859_1);
        for (String x : new String[]{"\211PNG", "\377\330", "GIF8", "RIFF", "OggS", "ID3", "\377\373", "\377\363", "\377\372", "\377\361", "\377\371", "fLaC", "\37\213", "BZh", "7z\274\257", "\3757zXZ", "(\265/\375", "wOF2", "wOFF", "\0\1\0\0", "OTTO", "true",
                "%PDF", "Rar!", "\4\"M\30", "SQLite", "UnityFS", "UnityWeb", "MThd", "KTX", "DDS ", "\253KTX", "PVR", "FWS", "CWS", "MSCF", "\037\235", "glTF", "BLENDER", "TFL3", "\032E\337\243"}) if (s.startsWith(x)) return true;
        return s.startsWith("ftyp", 4) || s.startsWith("TFL3", 4) || s.startsWith("moov", 4) || s.startsWith("ORTM", 4);
    }

    /** As even as noise: encrypted, since packed files of the usual kinds were sorted out. */
    private static boolean random(InputSource s) throws Exception {
        byte[] b;
        try (InputStream in = s.openStream()) { b = in.readNBytes(1 << 18); }
        int[] n = new int[256];
        for (byte x : b) n[x & 255]++;
        double e = 0;
        for (int x : n) if (x > 0) { double p = (double) x / b.length; e -= p * Math.log(p) / Math.log(2); }
        return e > 7.985;
    }

    // ---------- who signed it ----------

    /** Keys that come with Android's own tools and source: anybody can sign with them. */
    private static final Set<String> SHARED = Set.of("61ed377e85d386a8dfee6b864bd85b0bfaa5af81", "27196e386b875e76adf700e7ea84e4c6eee33dfa", "b79df4a82e90b57ea76525ab7037ab238a42f5d3", "5b368cff2da2686996bc95eac190eaa4f5630fe5");

    private void signature(JSONObject o, File f) {
        try {
            ApkVerifier.Result r = new ApkVerifier.Builder(f).build().verify();
            List<X509Certificate> c = r.getSignerCertificates();
            if (!r.isVerified()) sign("notsigned", "");
            if (c.isEmpty()) return;
            byte[] der = c.get(0).getEncoded();
            String one = hex(MessageDigest.getInstance("SHA-1").digest(der));
            o.put("cert1", one);
            o.put("cert", hex(MessageDigest.getInstance("SHA-256").digest(der)));
            if (SHARED.contains(one) || c.get(0).getSubjectX500Principal().getName().contains("CN=Android Debug")) sign("sharedkey", "");
        } catch (Exception e) {
            sign("notsigned", "");
        }
    }
}
