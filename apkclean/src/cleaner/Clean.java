package cleaner;

import java.io.File;
import java.io.InputStream;
import java.nio.file.Files;
import java.security.PrivateKey;
import java.security.cert.X509Certificate;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.function.Predicate;

import com.android.apksig.ApkSigner;
import com.android.apksig.ApkVerifier;
import com.android.apksig.KeyConfig;
import com.android.tools.smali.dexlib2.dexbacked.DexBackedDexFile;
import com.reandroid.apk.ApkModule;
import com.reandroid.app.AndroidManifest;
import com.reandroid.archive.ByteInputSource;
import com.reandroid.archive.FileInputSource;
import com.reandroid.archive.InputSource;
import com.reandroid.arsc.chunk.TableBlock;
import com.reandroid.arsc.chunk.xml.AndroidManifestBlock;
import com.reandroid.arsc.chunk.xml.ResXmlAttribute;
import com.reandroid.arsc.chunk.xml.ResXmlElement;
import com.reandroid.arsc.item.TableString;
import com.reandroid.json.JSONArray;
import com.reandroid.json.JSONObject;

/** Cuts the trackers off, and puts the app together again. */
final class Clean {
    private final File in, dir, out;
    private final PrivateKey key;
    private final X509Certificate cert;
    private final Trackers cut;
    private final Set<String> extra = new HashSet<>();
    private final Predicate<String> which;

    private int switches, rights, addresses, files;

    Clean(Trackers list, File in, File dir, JSONObject plan, File out, PrivateKey key, X509Certificate cert) {
        this.in = in;
        this.dir = dir;
        this.out = out;
        this.key = key;
        this.cert = cert;
        Set<String> ids = new HashSet<>();
        JSONArray a = plan.optJSONArray("trackers");
        for (int i = 0; a != null && i < a.length(); i++) ids.add(a.getString(i));
        this.cut = list.only(ids);
        a = plan.optJSONArray("hosts");
        for (int i = 0; a != null && i < a.length(); i++) extra.add(a.getString(i).toLowerCase(Locale.ROOT));
        this.which = h -> cut.ofHost(h) != null || extra.contains(h.toLowerCase(Locale.ROOT));
    }

    JSONObject run() throws Exception {
        Main.step(2, "Opening it");
        File whole = new File(dir, "whole.apk"), from = whole.exists() ? whole : in, bare = new File(dir, "bare.apk");
        Dex dex = new Dex(cut, which);
        int min;
        try (ApkModule m = ApkModule.loadApkFile(from)) {
            AndroidManifestBlock man = m.getAndroidManifest();
            min = man.getMinSdkVersion() == null ? 1 : man.getMinSdkVersion();
            code(m, dex);
            files(m);
            Main.step(74, "Switching trackers off");
            table(m);
            manifest(man);
            for (InputSource s : m.getInputSources()) if (signature(s.getName())) m.removeInputSource(s.getName());
            Main.step(76, "Putting it together");
            m.writeApk(bare);
        }
        Main.step(86, "Signing it");
        sign(bare, Math.max(min, 1));
        Files.delete(bare.toPath());
        Main.step(94, "Checking the result");
        int left = check(dex);

        JSONObject o = new JSONObject();
        o.put("calls", dex.lines);
        o.put("functions", dex.stopped);
        o.put("addresses", dex.addresses + addresses);
        o.put("switches", switches);
        o.put("rights", rights);
        o.put("files", files);
        o.put("left", left);
        o.put("size", out.length());
        return o;
    }

    private void code(ApkModule m, Dex dex) throws Exception {
        List<InputSource> all = new ArrayList<>(m.listDexFiles());
        int last = all.size();
        for (InputSource s : m.getInputSources()) if (App.otherDex(s.getName())) all.add(s);
        Map<String, String> parents = new HashMap<>();
        for (int i = 0; i < all.size(); i++) {
            Main.step(4 + 16 * i / all.size(), "Reading its code");
            byte[] b = App.bytes(all.get(i));
            if (i < last || is(b)) dex.learn(Dex.read(b, all.get(i).getName()).getClasses(), parents);
        }
        dex.learned(parents);
        List<File> more = new ArrayList<>();
        for (int i = 0; i < all.size(); i++) {
            Main.step(20 + 38 * i / all.size(), "Cutting trackers off");
            InputSource s = all.get(i);
            byte[] b = App.bytes(s);
            if (i >= last && !is(b)) continue;
            List<File> f = dex.change(Dex.read(b, s.getName()), new File(dir, "code" + i + ".dex"));
            if (f.isEmpty()) continue;
            if (i >= last && f.size() > 1) throw new IllegalStateException(s.getName() + " no longer fits in one file");
            replace(m, s, f.get(0));
            more.addAll(f.subList(1, f.size()));
        }
        if (dex.used && !dex.had) {
            File f = new File(dir, "cut.dex");
            try (InputStream c = Clean.class.getResourceAsStream("/cut.dex")) { Files.copy(c, f.toPath()); }
            more.add(f);
        }
        for (File f : more) {
            FileInputSource n = new FileInputSource(f, "classes" + ++last + ".dex");
            n.setMethod(all.get(0).getMethod());
            n.setSort(all.get(0).getSort());
            m.add(n);
        }
    }

    private static boolean is(byte[] b) { return b.length > 112 && b[0] == 'd' && b[1] == 'e' && b[2] == 'x'; }

    private static void replace(ApkModule m, InputSource was, File f) {
        FileInputSource n = new FileInputSource(f, was.getAlias());
        n.copyAttributes(was);
        n.setMethod(was.getMethod());
        m.add(n);
    }

    private void files(ApkModule m) throws Exception {
        if (!cut.hasHosts() && extra.isEmpty()) return;
        List<String> hosts = new ArrayList<>(extra);
        for (Trackers.Tracker t : cut.all) hosts.addAll(t.hosts);
        List<InputSource> all = new ArrayList<>();
        long sum = 0, done = 0;
        for (InputSource s : m.getInputSources()) if (App.text(s.getName()) && s.getLength() < 512 << 20) { all.add(s); sum += s.getLength(); }
        int i = 0;
        for (InputSource s : all) {
            Main.step((int) Math.min(73, 58 + 16 * done / Math.max(1, sum)), "Going through its files");
            byte[] b = App.bytes(s);
            done += b.length;
            int n = Hermes.is(b) ? Hermes.findHosts(b, hosts, which::test) : Hosts.inFile(b, which::test);
            if (n == 0) continue;
            addresses += n;
            files++;
            File f = new File(dir, "file" + i++);
            Files.write(f.toPath(), b);
            replace(m, s, f);
        }
    }

    /** Addresses among the app's texts. The table is only written again when there are some. */
    private void table(ApkModule m) {
        if (!m.hasTableBlock()) return;
        TableBlock t = m.getTableBlock();
        List<TableString> l = new ArrayList<>();
        for (Iterator<TableString> i = t.getStringPool().iterator(); i.hasNext(); ) {
            TableString s = i.next();
            if (!s.hasStyle() && s.get() != null && !Hosts.cut(s.get(), which).equals(s.get())) l.add(s);
        }
        for (TableString s : l) s.set(Hosts.cut(s.get(), which));
        addresses += l.size();
        if (!l.isEmpty()) m.refreshTable(); else m.discardTableBlockChanges();
    }

    private void manifest(AndroidManifestBlock man) {
        ResXmlElement app = man.getOrCreateApplicationElement();
        for (Trackers.Tracker t : cut.all) for (Map.Entry<String, String> s : t.meta.entrySet()) {
            ResXmlElement at = null;
            for (ResXmlElement e : App.children(app, "meta-data")) if (s.getKey().equals(App.name(e))) at = e;
            if (at == null) {
                at = app.newElement("meta-data");
                at.getOrCreateAndroidAttribute("name", AndroidManifest.ID_name).setValueAsString(s.getKey());
            }
            at.removeAttributesWithId(AndroidManifest.ID_resource);
            at.getOrCreateAndroidAttribute("value", AndroidManifest.ID_value).setValueAsBoolean(s.getValue().equals("true"));
            switches++;
        }
        if (!cut.all.isEmpty()) {
            ResXmlElement root = man.getManifestElement();
            Predicate<Object> tracking = o -> {
                ResXmlElement e = (ResXmlElement) o;
                String n = App.name(e);
                boolean is = e.getName() != null && e.getName().startsWith("uses-permission") && n != null
                        && (n.equals("com.google.android.gms.permission.AD_ID") || n.startsWith("android.permission.ACCESS_ADSERVICES_"));
                if (is) rights++;
                return is;
            };
            root.removeElementsIf(tracking);
        }
        for (ResXmlElement e : App.children(app, "meta-data")) { // the servers' names in the settings, such as Sentry's
            ResXmlAttribute v = e.searchAttributeByResourceId(AndroidManifest.ID_value);
            if (v == null || v.getValueType() != com.reandroid.arsc.value.ValueType.STRING || v.getValueAsString() == null) continue;
            String n = Hosts.cut(v.getValueAsString(), which);
            if (!n.equals(v.getValueAsString())) { v.setValueAsString(n); addresses++; }
        }
        man.refresh();
    }

    private static boolean signature(String n) {
        String u = n.toUpperCase(Locale.ROOT);
        return u.equals("META-INF/MANIFEST.MF") || u.matches("META-INF/[^/]*\\.(SF|RSA|DSA|EC)") || u.equals("STAMP-CERT-SHA256");
    }

    private void sign(File bare, int min) throws Exception {
        ApkSigner.SignerConfig who = new ApkSigner.SignerConfig.Builder("RAIDPILOT", new KeyConfig.Jca(key), List.of(cert)).build();
        new ApkSigner.Builder(List.of(who)).setInputApk(bare).setOutputApk(out).setMinSdkVersion(min).setCreatedBy("RaidPilot")
                .setV1SigningEnabled(min < 24).setV2SigningEnabled(true).setV3SigningEnabled(true).setV4SigningEnabled(false)
                .setDebuggableApkPermitted(true).build().sign();
    }

    /** Opens the result as Android would, and counts what's left. */
    private int check(Dex dex) throws Exception {
        ApkVerifier.Result r = new ApkVerifier.Builder(out).build().verify();
        if (!r.isVerified()) throw new IllegalStateException("the signature isn't right: " + r.getAllErrors());
        int left = 0;
        try (ApkModule m = ApkModule.loadApkFile(out)) {
            if (m.getAndroidManifest().getPackageName() == null) throw new IllegalStateException("the manifest can't be read");
            for (InputSource s : m.listDexFiles()) left += dex.remaining(new DexBackedDexFile(null, App.bytes(s)));
        }
        return left;
    }
}
