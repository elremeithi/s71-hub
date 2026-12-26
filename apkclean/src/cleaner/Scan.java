package cleaner;

import java.io.File;
import java.nio.file.Files;
import java.security.MessageDigest;
import java.security.cert.X509Certificate;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.Iterator;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;
import java.util.TreeSet;
import java.util.regex.Pattern;

import com.android.apksig.ApkVerifier;
import com.android.tools.smali.dexlib2.dexbacked.DexBackedDexFile;
import com.android.tools.smali.dexlib2.iface.ClassDef;
import com.android.tools.smali.dexlib2.iface.reference.StringReference;
import com.reandroid.apk.ApkModule;
import com.reandroid.app.AndroidManifest;
import com.reandroid.archive.InputSource;
import com.reandroid.arsc.chunk.TableBlock;
import com.reandroid.arsc.chunk.xml.AndroidManifestBlock;
import com.reandroid.arsc.chunk.xml.ResXmlAttribute;
import com.reandroid.arsc.chunk.xml.ResXmlDocument;
import com.reandroid.arsc.chunk.xml.ResXmlElement;
import com.reandroid.arsc.item.TableString;
import com.reandroid.arsc.model.ResourceEntry;
import com.reandroid.arsc.value.Entry;
import com.reandroid.arsc.value.ValueType;
import com.reandroid.json.JSONArray;
import com.reandroid.json.JSONObject;

/** Finds out what's in an app. */
final class Scan {
    private static final int MOST_HOSTS = 400;

    private final Trackers list;
    private final File in, dir;

    private final Map<String, Integer> classes = new HashMap<>();
    private final Map<String, Set<String>> servers = new HashMap<>();
    private final Set<String> others = new TreeSet<>();
    /** things that make a changed app stop, or lose something: hub/apkclean.go has the words for them */
    private final Set<String> signs = new LinkedHashSet<>();

    /** Programs that lock an app's code until it runs. */
    private static final Pattern LOCKED = Pattern.compile(
            "lib(jiagu|DexHelper|SecShell|secexe|secmain|baiduprotect|shella|shellx|tup|legu|nesec|AppGuard|dexprotector|ijm[a-z]*|exec|execmain|apssec|covault|x3g|tosprotection)[^/]*\\.so", Pattern.CASE_INSENSITIVE);
    private static final Pattern MONEY = Pattern.compile("(?i)(^|[^a-z])(bank|banking|banque|bankieren|wallet|pay|payment|payments|paypal|finance|broker|trading|crypto|bitcoin|insurance|tax|authenticator|2fa|otp|password|passwords|passkey|vault|keychain|government|gov|health insurance|id wallet|digital id)([^a-z]|$)|bank$|بنك|مصرف|محفظة");

    Scan(Trackers list, File in, File dir) { this.list = list; this.in = in; this.dir = dir; }

    JSONObject run() throws Exception {
        Main.step(1, "Opening it");
        App.Opened app = App.open(in, dir);
        JSONObject o = new JSONObject();
        o.put("parts", app.parts());
        if (app.obb()) signs.add("obb");
        try (ApkModule m = ApkModule.loadApkFile(app.file())) {
            AndroidManifestBlock man = m.getAndroidManifest();
            if (man == null || man.getManifestElement() == null || man.getPackageName() == null) throw new Main.Sorry("There's no Android app in this file");
            Main.step(10, "Reading what it is");
            facts(o, m, man);
            manifest(m, man);
            if (app.parts() == 1 && App.partOnly(man)) signs.add("part");
            code(m);
            files(m);
            table(m);
        }
        Main.step(92, "Checking its signature");
        signature(o, app.base());
        JSONArray found = new JSONArray();
        for (Trackers.Tracker t : list.all) {
            int n = classes.getOrDefault(t.id, 0);
            Set<String> h = servers.getOrDefault(t.id, Set.of());
            if (n == 0 && h.isEmpty()) continue;
            JSONObject x = new JSONObject();
            x.put("id", t.id);
            x.put("classes", n);
            x.put("hosts", new JSONArray(h));
            found.put(x);
        }
        o.put("trackers", found);
        o.put("signs", new JSONArray(signs));
        List<String> rest = new ArrayList<>(others);
        o.put("others", new JSONArray(rest.size() > MOST_HOSTS ? rest.subList(0, MOST_HOSTS) : rest));
        return o;
    }

    private void facts(JSONObject o, ApkModule m, AndroidManifestBlock man) {
        o.put("package", man.getPackageName());
        String v = man.getVersionName();
        if (v != null && v.startsWith("@")) v = null;
        TableBlock table = m.hasTableBlock() ? m.getTableBlock() : null;
        String label = null;
        try { label = label(man, table); } catch (RuntimeException ignored) { }
        o.put("name", label == null || label.isBlank() ? man.getPackageName() : label.strip());
        o.put("version", v == null ? "" : v);
        o.put("code", man.getVersionCode() == null ? 0 : man.getVersionCode());
        o.put("minSdk", man.getMinSdkVersion() == null ? 1 : man.getMinSdkVersion());
        o.put("targetSdk", man.getTargetSdkVersion() == null ? 0 : man.getTargetSdkVersion());
        Set<String> abis = new TreeSet<>();
        for (InputSource s : m.listNativeLibraryFiles()) {
            String[] p = s.getName().split("/");
            if (p.length > 2) abis.add(p[1]);
        }
        o.put("abis", new JSONArray(abis));
        if (table != null) try {
            String ext = icon(m, man, table);
            if (ext != null) o.put("icon", "icon." + ext);
        } catch (Exception ignored) { } // only a picture
        if (MONEY.matcher(o.getString("name") + " " + man.getPackageName().replace('.', ' ')).find()) signs.add("secure");
    }

    private static String label(AndroidManifestBlock man, TableBlock table) {
        String s = man.getApplicationLabelString();
        if (s != null && !s.startsWith("@")) return s;
        Integer ref = man.getApplicationLabelReference();
        if (ref == null || ref == 0 || table == null) return null;
        String any = null;
        for (Entry e : table.resolveReference(ref)) {
            String t = e.getValueAsString();
            if (t == null) continue;
            if (e.getResConfig().isDefault()) return t;
            if (any == null) any = t;
        }
        return any;
    }

    /** Takes the picture that suits a list, for its page. */
    private String icon(ApkModule m, AndroidManifestBlock man, TableBlock table) throws Exception {
        int id = man.getIconResourceId();
        for (int round = 0; id != 0 && round < 3; round++) {
            String best = null, drawn = null;
            int size = -1;
            for (Entry e : table.resolveReference(id)) {
                String path = e.getValueAsString();
                if (path == null || !m.containsFile(path)) continue;
                String p = path.toLowerCase(Locale.ROOT);
                if (p.endsWith(".xml")) { drawn = path; continue; }
                if (!(p.endsWith(".png") || p.endsWith(".webp") || p.endsWith(".jpg"))) continue;
                int d = e.getResConfig().getDensityValue();
                if (d > size && d <= 640 || best == null) { best = path; size = d; }
            }
            if (best != null) {
                byte[] b = App.bytes(m.getInputSource(best));
                String ext = best.substring(best.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT);
                if (b.length > 2 << 20) return null;
                Files.write(new File(dir, "icon." + ext).toPath(), b);
                return ext;
            }
            id = 0;
            if (drawn != null) { // a picture made of layers: the one in front
                ResXmlDocument x = m.getResXmlDocument(drawn);
                for (Iterator<?> i = x.recursiveElements(); i.hasNext(); ) {
                    ResXmlElement e = (ResXmlElement) i.next();
                    ResXmlAttribute a = e.searchAttributeByName("drawable");
                    if (a == null || a.getValueType() != ValueType.REFERENCE) continue;
                    if (id == 0 || "foreground".equals(e.getName())) id = a.getData();
                }
            }
        }
        return null;
    }

    private void manifest(ApkModule m, AndroidManifestBlock man) {
        List<String> may = man.getUsesPermissions();
        if (may.contains("com.android.vending.BILLING")) signs.add("purchases");
        if (may.contains("com.android.vending.CHECK_LICENSE")) signs.add("licence");
        if (man.getManifestElement().searchAttributeByName("sharedUserId") != null) signs.add("shared");
        ResXmlElement app = man.getApplicationElement();
        for (ResXmlElement e : App.children(app, "meta-data")) {
            String n = App.name(e);
            if (n == null) continue;
            if (n.equals("com.google.android.geo.API_KEY") || n.equals("com.google.android.maps.v2.API_KEY")) signs.add("maps");
            ResXmlAttribute v = e.searchAttributeByResourceId(AndroidManifest.ID_value);
            if (v != null && v.getValueType() == ValueType.STRING) text(v.getValueAsString());
        }
        for (String tag : new String[]{"service", "receiver"}) for (ResXmlElement e : App.children(app, tag)) {
            ResXmlAttribute p = e.searchAttributeByName("permission");
            String need = p == null ? null : p.getValueAsString();
            if (need == null) continue;
            switch (need) {
                case "android.permission.BIND_NFC_SERVICE", "android.permission.BIND_AUTOFILL_SERVICE", "android.permission.BIND_CREDENTIAL_PROVIDER_SERVICE", "android.permission.BIND_DEVICE_ADMIN" -> signs.add("secure");
                default -> { }
            }
        }
        for (String tag : new String[]{"activity", "service", "receiver", "provider"}) for (ResXmlElement e : App.children(app, tag)) {
            String n = App.name(e);
            if (n != null) for (Trackers.Tracker t : list.all) if (t.seen.contains(n.replace('.', '/'))) classes.merge(t.id, 1, Integer::sum);
        }
        for (InputSource s : m.getInputSources()) {
            String n = s.getName();
            if (!n.startsWith("lib/")) { if (n.startsWith("assets/") && LOCKED.matcher(n).find()) signs.add("locked"); continue; }
            if (n.endsWith("/libpairipcore.so")) signs.add("pairip");
            else if (LOCKED.matcher(n.substring(n.lastIndexOf('/') + 1)).matches()) signs.add("locked");
            else if (n.endsWith("/libflutter.so")) signs.add("flutter");
        }
    }

    private void code(ApkModule m) throws Exception {
        List<InputSource> all = new ArrayList<>(m.listDexFiles());
        for (InputSource s : m.getInputSources()) if (App.otherDex(s.getName())) all.add(s);
        if (all.isEmpty()) throw new Main.Sorry("There's no code in this file, so it's only a part of an app");
        int i = 0;
        for (InputSource s : all) {
            Main.step(12 + 50 * i++ / all.size(), "Looking through its code");
            byte[] b = App.bytes(s);
            if (App.otherDex(s.getName()) && (b.length < 4 || b[0] != 'd' || b[1] != 'e' || b[2] != 'x')) continue; // locked, or something else
            DexBackedDexFile dex = Dex.read(b, s.getName());
            for (ClassDef c : dex.getClasses()) {
                String type = c.getType();
                Trackers.Tracker t = list.ofClass(type);
                if (t != null && !Trackers.kept(t, type)) classes.merge(t.id, 1, Integer::sum);
                else sign(type);
            }
            for (StringReference x : dex.getStringReferences()) text(x.getString());
        }
    }

    private static final String[][] SIGNS = {
            {"Lcom/pairip/", "pairip"}, {"Lcom/google/android/play/core/integrity/", "integrity"}, {"Lcom/google/android/vending/licensing/", "licence"},
            {"Lcom/google/android/gms/auth/api/signin/", "google"}, {"Lcom/google/android/libraries/identity/googleid/", "google"},
            {"Lcom/google/firebase/messaging/", "push"}, {"Lcom/google/firebase/appcheck/", "integrity"}, {"Lcom/google/android/gms/safetynet/", "integrity"},
            {"Lcom/stub/StubApp;", "locked"}, {"Lcom/secneo/", "locked"}, {"Lcom/qihoo/util/", "locked"}, {"Lcom/tencent/StubShell/", "locked"}, {Dex.CUT, "cleaned"},
    };

    private void sign(String type) {
        if (type.startsWith("Lcom/") || type.equals(Dex.CUT)) for (String[] s : SIGNS) if (type.startsWith(s[0])) signs.add(s[1]);
    }

    private void text(String s) {
        if (s == null || s.length() > 1 << 16) return;
        Hosts.each(s, h -> {
            Trackers.Tracker t = list.ofHost(h);
            if (t != null) servers.computeIfAbsent(t.id, k -> new TreeSet<>()).add(h.toLowerCase(Locale.ROOT));
        });
        String h = Hosts.ofAddress(s);
        if (!h.isEmpty() && list.ofHost(h) == null && !dull(h)) others.add(h);
    }

    /** Names in every app that nobody connects to. */
    private static boolean dull(String h) {
        return h.endsWith(".invalid") || h.equals("schemas.android.com") || h.equals("www.w3.org") || h.equals("xml.org") || h.equals("xmlpull.org") || h.equals("ns.adobe.com") || h.endsWith("example.com") || h.equals("goo.gle") || h.equals("issuetracker.google.com") || h.equals("developer.android.com");
    }

    private void files(ApkModule m) throws Exception {
        List<InputSource> all = new ArrayList<>();
        long sum = 0, done = 0;
        for (InputSource s : m.getInputSources()) if (App.text(s.getName()) && s.getLength() < 512 << 20) { all.add(s); sum += s.getLength(); }
        for (InputSource s : all) {
            Main.step((int) Math.min(90, 62 + 26 * done / Math.max(1, sum)), "Looking through its files");
            byte[] b = App.bytes(s);
            done += b.length;
            Hosts.Found see = h -> {
                Trackers.Tracker t = list.ofHost(h);
                if (t != null) servers.computeIfAbsent(t.id, k -> new TreeSet<>()).add(h.toLowerCase(Locale.ROOT));
                return false;
            };
            if (Hermes.is(b)) Hermes.find(b, list.all, see); else Hosts.inFile(b, see);
        }
    }

    private void table(ApkModule m) {
        if (!m.hasTableBlock()) return;
        for (Iterator<TableString> i = m.getTableBlock().getStringPool().iterator(); i.hasNext(); ) text(i.next().get());
    }

    /** Who signed it. When the signature is fine, nobody changed the file after that. */
    private void signature(JSONObject o, File f) {
        try {
            ApkVerifier.Result r = new ApkVerifier.Builder(f).build().verify();
            o.put("intact", r.isVerified());
            List<X509Certificate> c = r.getSignerCertificates();
            if (!c.isEmpty()) {
                StringBuilder b = new StringBuilder();
                for (byte x : MessageDigest.getInstance("SHA-256").digest(c.get(0).getEncoded())) b.append(String.format("%02x", x));
                o.put("signer", b.toString());
            }
        } catch (Exception e) {
            o.put("intact", false);
        }
    }
}
