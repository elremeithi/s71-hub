package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.drawable.Drawable;
import android.os.Build;
import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Collection;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.TreeSet;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * The apps of this phone and those in RaidPilot's backup: which are there, sending them, and
 * installing them through Shizuku. Only the apps themselves; what's in them stays on the phone.
 */
final class PhoneApps {
    private PhoneApps() {}

    static final class Part {
        final String name, sha256, path; // path: the file on this phone
        final long size;
        Part(String name, long size, String sha256, String path) { this.name = name; this.size = size; this.sha256 = sha256; this.path = path; }
    }

    static final class App {
        String id = "", pkg = "", label = "", version = "", signer = "", from = "";
        long code, added;
        int minSdk;
        boolean icon, gone; // in the backup: it has a picture; its file is missing
        List<Part> parts = new ArrayList<>();

        long size() { long n = 0; for (Part p : parts) n += p.size; return n; }
    }

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("phoneapps", Context.MODE_PRIVATE); }

    /** The apps not to back up. */
    static Set<String> skipped(Context c) { return new TreeSet<>(sp(c).getStringSet("skip", new TreeSet<>())); }

    static boolean auto(Context c) { return sp(c).getBoolean("auto", false); }

    // ---------- this phone ----------

    /** The apps you installed on this phone, without the ones that came with it. */
    static List<App> mine(Context c) {
        PackageManager pm = c.getPackageManager();
        List<App> out = new ArrayList<>();
        for (PackageInfo p : pm.getInstalledPackages(certificates())) {
            ApplicationInfo i = p.applicationInfo;
            if (i == null || (i.flags & ApplicationInfo.FLAG_SYSTEM) != 0 || i.sourceDir == null || p.packageName.equals(c.getPackageName())) continue;
            App a = read(p);
            if (a.signer.isEmpty()) continue;
            a.label = String.valueOf(pm.getApplicationLabel(i));
            a.minSdk = i.minSdkVersion;
            a.parts.add(new Part("base.apk", new File(i.sourceDir).length(), "", i.sourceDir));
            if (i.splitSourceDirs != null) for (String s : i.splitSourceDirs) a.parts.add(new Part(new File(s).getName(), new File(s).length(), "", s));
            boolean whole = true;
            for (Part x : a.parts) whole = whole && x.size > 0;
            if (!whole) continue; // archived, or Android doesn't let anyone read it
            a.id = id(a);
            out.add(a);
        }
        out.sort((a, b) -> a.label.compareToIgnoreCase(b.label));
        return out;
    }

    private static int certificates() { return Build.VERSION.SDK_INT >= 28 ? PackageManager.GET_SIGNING_CERTIFICATES : PackageManager.GET_SIGNATURES; }

    private static App read(PackageInfo p) {
        App a = new App();
        a.pkg = p.packageName;
        a.version = p.versionName == null ? "" : p.versionName;
        a.code = Build.VERSION.SDK_INT >= 28 ? p.getLongVersionCode() : p.versionCode;
        a.signer = signer(p);
        return a;
    }

    /** The SHA-256 of the certificate an app is signed with. */
    static String signer(PackageInfo p) {
        Signature[] s = Build.VERSION.SDK_INT >= 28 ? p.signingInfo == null ? null : p.signingInfo.getApkContentsSigners() : p.signatures;
        String first = "";
        if (s != null) for (Signature x : s) {
            String h = hex(sha256().digest(x.toByteArray()));
            if (first.isEmpty() || h.compareTo(first) < 0) first = h;
        }
        return first;
    }

    static MessageDigest sha256() {
        try { return MessageDigest.getInstance("SHA-256"); } catch (Exception e) { throw new IllegalStateException(e); }
    }

    static String hex(byte[] b) {
        StringBuilder s = new StringBuilder(b.length * 2);
        for (byte x : b) s.append(Character.forDigit(x >> 4 & 15, 16)).append(Character.forDigit(x & 15, 16));
        return s.toString();
    }

    /** The same number as the hub's (paApp.id in phoneapps.go): the same for the same files, from whatever phone. */
    static String id(App a) {
        a.parts.sort((x, y) -> x.name.equals("base.apk") ? y.name.equals("base.apk") ? 0 : -1 : y.name.equals("base.apk") ? 1 : x.name.compareTo(y.name));
        StringBuilder s = new StringBuilder(a.pkg).append('\n').append(a.code).append('\n').append(a.signer).append('\n');
        for (Part p : a.parts) s.append(p.name).append(' ').append(p.size).append('\n');
        return hex(sha256().digest(s.toString().getBytes(StandardCharsets.UTF_8))).substring(0, 20);
    }

    static String icon(Context c, String pkg) {
        try {
            Drawable d = c.getPackageManager().getApplicationIcon(pkg);
            Bitmap b = Bitmap.createBitmap(96, 96, Bitmap.Config.ARGB_8888);
            d.setBounds(0, 0, 96, 96);
            d.draw(new Canvas(b));
            ByteArrayOutputStream o = new ByteArrayOutputStream();
            b.compress(Bitmap.CompressFormat.PNG, 100, o);
            return Base64.encodeToString(o.toByteArray(), Base64.NO_WRAP);
        } catch (Exception | OutOfMemoryError e) {
            return "";
        }
    }

    // ---------- what's said to the hub, and what it says ----------

    static JSONObject json(App a) throws JSONException {
        JSONArray parts = new JSONArray();
        for (Part p : a.parts) parts.put(new JSONObject().put("name", p.name).put("size", p.size));
        return new JSONObject().put("pkg", a.pkg).put("label", a.label).put("version", a.version).put("code", a.code).put("minSdk", a.minSdk).put("signer", a.signer).put("parts", parts);
    }

    static String phoneName() {
        String m = Build.MANUFACTURER == null ? "" : Build.MANUFACTURER, n = Build.MODEL == null ? "Phone" : Build.MODEL;
        return n.toLowerCase(Locale.ROOT).startsWith(m.toLowerCase(Locale.ROOT)) ? n : (m.isEmpty() ? "" : m.substring(0, 1).toUpperCase(Locale.ROOT) + m.substring(1) + " ") + n;
    }

    static synchronized String installId(Context c) {
        String me = sp(c).getString("phone", "");
        if (me.length() != 32) {
            byte[] b = new byte[16];
            new java.security.SecureRandom().nextBytes(b);
            sp(c).edit().putString("phone", me = hex(b)).apply();
        }
        return me;
    }

    static JSONObject report(Context c, Collection<App> apps) throws JSONException {
        String me = installId(c);
        JSONArray l = new JSONArray();
        for (App a : apps) l.put(json(a));
        return new JSONObject().put("id", me).put("name", phoneName()).put("android", Build.VERSION.RELEASE).put("sdk", Build.VERSION.SDK_INT).put("abis", new JSONArray(List.of(Build.SUPPORTED_ABIS))).put("apps", l);
    }

    static List<App> backup(JSONObject view) {
        List<App> out = new ArrayList<>();
        JSONArray l = view.optJSONArray("apps");
        for (int i = 0; l != null && i < l.length(); i++) {
            JSONObject o = l.optJSONObject(i);
            if (o == null) continue;
            App a = new App();
            a.id = o.optString("id");
            a.pkg = o.optString("pkg");
            a.label = o.optString("label");
            a.version = o.optString("version");
            a.code = o.optLong("code");
            a.minSdk = o.optInt("minSdk");
            a.signer = o.optString("signer");
            a.from = o.optString("from");
            a.icon = o.optBoolean("icon");
            a.gone = o.optBoolean("gone");
            JSONArray ps = o.optJSONArray("parts");
            for (int k = 0; ps != null && k < ps.length(); k++) {
                JSONObject p = ps.optJSONObject(k);
                if (p != null) a.parts.add(new Part(p.optString("name"), p.optLong("size"), p.optString("sha256"), ""));
            }
            if (a.id.matches("[0-9a-f]{20}") && !a.parts.isEmpty()) out.add(a);
        }
        return out;
    }

    // ---------- would it fit on this phone? ----------

    enum Fit { NEW, UPDATE, SAME, NEWER, OTHER_MAKER, NO }

    /** What installing an app would do here. here is the one on this phone, or null. */
    static Fit fit(App a, App here, int sdk, String[] abis) {
        if (a.gone || !why(a, sdk, abis).isEmpty()) return Fit.NO;
        if (here == null) return Fit.NEW;
        if (here.code == a.code) return Fit.SAME;
        if (here.code > a.code) return Fit.NEWER;
        return here.signer.equals(a.signer) ? Fit.UPDATE : Fit.OTHER_MAKER;
    }

    private static final Pattern ABI = Pattern.compile("config\\.(arm64_v8a|armeabi_v7a|armeabi|x86_64|x86)\\.apk$");

    /** Why an app can't run on this phone, or "". */
    static String why(App a, int sdk, String[] abis) {
        if (a.gone) return "its file is missing on the server";
        if (a.minSdk > sdk) return "it needs a newer Android";
        boolean any = false, fits = false;
        for (Part p : a.parts) {
            Matcher m = ABI.matcher(p.name);
            if (!m.find()) continue;
            any = true;
            for (String abi : abis) fits = fits || abi.replace('-', '_').equals(m.group(1));
        }
        return any && !fits ? "it's for another kind of processor" : "";
    }

    // ---------- installing, through Shizuku ----------

    interface Progress { void at(long done, long total) throws IOException; }

    /** Installs the files of one app. Throws with a sentence when Android refuses. */
    static void install(List<File> files, List<String> names, Progress pr) throws Exception {
        long total = 0, done = 0;
        for (File f : files) total += f.length();
        String made = run(null, 0, null, "pm", "install-create", "-r", "--user", String.valueOf(android.os.Process.myUid() / 100_000), "-S", String.valueOf(total));
        Matcher m = Pattern.compile("\\[(\\d+)]").matcher(made);
        if (!m.find()) throw new Exception(refused(made));
        String session = m.group(1);
        boolean ok = false;
        try {
            for (int i = 0; i < files.size(); i++) {
                long before = done, all = total;
                String said = run(files.get(i), files.get(i).length(), n -> pr.at(before + n, all), "pm", "install-write", "-S", String.valueOf(files.get(i).length()), session, names.get(i), "-");
                if (!said.contains("Success")) throw new Exception(refused(said));
                done += files.get(i).length();
            }
            String said = run(null, 0, null, "pm", "install-commit", session);
            if (!said.contains("Success")) throw new Exception(refused(said));
            ok = true;
        } finally {
            if (!ok) try { run(null, 0, null, "pm", "install-abandon", session); } catch (Exception ignored) { }
        }
    }

    interface Sent { void at(long n) throws IOException; }

    /** Runs a command as Android's shell, with a file as its input, and returns all it says. */
    private static String run(File in, long size, Sent sent, String... cmd) throws Exception {
        Process p = ClipWatch.newProcess(cmd);
        StringBuilder out = new StringBuilder();
        Thread reads = reader(p.getInputStream(), out), errs = reader(p.getErrorStream(), out);
        try {
            try (OutputStream o = p.getOutputStream()) {
                if (in != null) try (InputStream i = new FileInputStream(in)) {
                    byte[] buf = new byte[256 << 10];
                    long n = 0;
                    for (int k; n < size && (k = i.read(buf)) > 0; ) {
                        o.write(buf, 0, k);
                        n += k;
                        if (sent != null) sent.at(n);
                    }
                }
            } catch (IOException e) {
                reads.join(3000);
                if (out.length() == 0) throw e; // otherwise it has said why it stopped listening
            }
            p.waitFor();
            reads.join(5000);
            errs.join(5000);
        } finally {
            try { p.destroy(); } catch (RuntimeException ignored) { }
        }
        synchronized (out) { return out.toString().trim(); }
    }

    private static Thread reader(InputStream in, StringBuilder out) {
        Thread t = new Thread(() -> {
            try (BufferedReader r = new BufferedReader(new InputStreamReader(in, StandardCharsets.UTF_8))) {
                for (String l; (l = r.readLine()) != null; ) synchronized (out) { out.append(l).append('\n'); }
            } catch (IOException ignored) { }
        });
        t.start();
        return t;
    }

    /** Android's reasons, in words. */
    static String refused(String said) {
        if (said.contains("UPDATE_INCOMPATIBLE") || said.contains("SHARED_USER_INCOMPATIBLE")) return "the one on this phone was signed by somebody else. Remove that first; what's in it goes too";
        if (said.contains("VERSION_DOWNGRADE")) return "this phone has a newer version";
        if (said.contains("NO_MATCHING_ABIS")) return "it's for another kind of processor";
        if (said.contains("OLDER_SDK")) return "it needs a newer Android";
        if (said.contains("DEPRECATED_SDK_VERSION")) return "it was made for a very old Android, and this one refuses such apps";
        if (said.contains("MISSING_SPLIT")) return "parts of it for this kind of phone aren't in the backup";
        if (said.contains("INSUFFICIENT_STORAGE") || said.contains("not enough space")) return "there's no room on this phone";
        if (said.contains("USER_RESTRICTED")) return "this phone doesn't let Shizuku install apps. On a Xiaomi: Developer options, Install via USB";
        if (said.contains("VERIFICATION_FAILURE") || said.contains("BLOCKED")) return "Play Protect, or a rule on this phone, blocked it";
        if (said.contains("CONFLICTING_PROVIDER") || said.contains("DUPLICATE_PERMISSION")) return "another app on this phone is in its way";
        Matcher m = Pattern.compile("INSTALL_[A-Z_]+").matcher(said);
        return m.find() ? "Android refused it (" + m.group() + ")" : said.isEmpty() ? "Shizuku didn't answer" : "Android refused it: " + (said.length() > 160 ? said.substring(0, 160) : said);
    }

    /** Makes sure that a file is the app it's said to be. */
    static void check(Context c, File base, App a) throws Exception {
        PackageInfo p = c.getPackageManager().getPackageArchiveInfo(base.getPath(), certificates());
        String s = p == null ? "" : signer(p);
        if (p != null && s.isEmpty()) { // some versions of Android 9 only tell the old way
            PackageInfo q = c.getPackageManager().getPackageArchiveInfo(base.getPath(), PackageManager.GET_SIGNATURES);
            if (q != null && q.signatures != null && q.signatures.length > 0) s = hex(sha256().digest(q.signatures[0].toByteArray()));
        }
        if (p == null) throw new Exception("Android can't read it");
        if (!p.packageName.equals(a.pkg) || !s.equals(a.signer)) throw new Exception("it isn't the app the backup says it is");
    }
}
