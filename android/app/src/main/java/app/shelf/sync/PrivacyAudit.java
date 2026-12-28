package app.shelf.sync;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;
import java.util.TreeSet;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * What Google's apps on this phone may do, and what they did: asked of Android itself, through
 * Shizuku, which may see what an app can't. Android's long answers stay on the phone. What's made of
 * them here is about Google's apps only: which there are, what each may do and who allowed it, when
 * it last used it, how much it sent, and which jobs of the phone it has (assistant, keyboard, …).
 * Names of accounts, of Wi-Fi networks and of other apps are never part of it. The hub explains it.
 */
final class PrivacyAudit {
    private PrivacyAudit() { }

    interface Line { void on(String s) throws Exception; }
    /** Runs a command with Android's shell and gives its answer line by line. */
    interface Phone { void read(String cmd, Line line) throws Exception; }
    interface Step { void at(int done, int of); }
    interface Names { String of(String pkg); }

    static final long WEEK = 7 * 86400_000L;

    static boolean google(String pkg) {
        return pkg.startsWith("com.google.") || pkg.equals("com.android.vending") || pkg.equals("com.android.chrome")
                || pkg.startsWith("com.chrome.") || pkg.equals("com.waze") || pkg.startsWith("com.fitbit.") || pkg.startsWith("com.nest.");
    }

    /** Parts of Android that Google signs under its own name. Every Android has them, GrapheneOS too, built from the source. */
    private static final Set<String> PARTS = new HashSet<>(Arrays.asList("adservices.api", "appsearch.apk", "avatarpicker", "bluetooth", "captiveportallogin",
            "cellbroadcastreceiver", "cellbroadcastservice", "connectivity.resources", "devicelockcontroller", "documentsui", "ext.services", "ext.shared", "federatedcompute",
            "health.connect.backuprestore", "healthconnect.controller", "hotspot2.osulogin", "modulemetadata", "nearby.halfsheet", "networkstack", "networkstack.tethering", "nfc",
            "ondevicepersonalization.services", "packageinstaller", "permissioncontroller", "photopicker", "printservice.recommendation", "providers.media.module", "rkpdapp",
            "safetycenter.resources", "sdksandbox", "server.deviceconfig.resources", "tag", "telecomresources", "telecomui", "trichromelibrary", "uwb.resources",
            "virtualmachine.res", "webapp.service", "webview", "wifi.dialog", "wifi.resources"));

    static boolean part(String pkg, String path) {
        if (pkg.startsWith("com.google.mainline.") || pkg.startsWith("com.google.android.") && PARTS.contains(pkg.substring(19))) return true;
        return !pkg.equals("com.google.android.gms") && (path.startsWith("/apex/") || path.startsWith("/system/"));
    }

    /** The uses worth telling. Android notes the last one of each. */
    private static final Set<String> USES = new HashSet<>(Arrays.asList("FINE_LOCATION", "COARSE_LOCATION", "MONITOR_LOCATION", "MONITOR_HIGH_POWER_LOCATION", "WIFI_SCAN",
            "NEIGHBORING_CELLS", "BLUETOOTH_SCAN", "BLUETOOTH_CONNECT", "NEARBY_WIFI_DEVICES", "READ_CONTACTS", "WRITE_CONTACTS", "GET_ACCOUNTS", "READ_CALL_LOG", "WRITE_CALL_LOG", "READ_CALENDAR",
            "WRITE_CALENDAR", "READ_SMS", "RECEIVE_SMS", "RECEIVE_MMS", "SEND_SMS", "READ_ICC_SMS", "READ_RESTRICTED_MESSAGES", "RECORD_AUDIO", "PHONE_CALL_MICROPHONE", "RECORD_AUDIO_HOTWORD",
            "RECEIVE_AMBIENT_TRIGGER_AUDIO", "RECORD_AUDIO_OUTPUT", "CAMERA", "PHONE_CALL_CAMERA", "READ_CLIPBOARD", "GET_USAGE_STATS", "LOADER_USAGE_STATS", "ACCESS_NOTIFICATIONS",
            "READ_PHONE_STATE", "READ_PHONE_NUMBERS", "READ_DEVICE_IDENTIFIERS", "USE_ICC_AUTH_WITH_DEVICE_IDENTIFIER", "READ_MEDIA_IMAGES", "READ_MEDIA_VIDEO", "READ_MEDIA_AUDIO",
            "READ_MEDIA_VISUAL_USER_SELECTED", "READ_EXTERNAL_STORAGE", "WRITE_EXTERNAL_STORAGE", "MANAGE_EXTERNAL_STORAGE", "ACCESS_MEDIA_LOCATION", "ACTIVITY_RECOGNITION", "BODY_SENSORS",
            "READ_HEART_RATE", "ASSIST_SCREENSHOT", "ASSIST_STRUCTURE", "PROJECT_MEDIA", "QUERY_ALL_PACKAGES", "UWB_RANGING"));

    /** One of Google's apps, for each person or profile on the phone that has it. */
    static final class App {
        final String id, path, from;
        final int uid;
        String version = "", shared = "";
        boolean system, privileged, part, old;
        final Set<String> rights = new TreeSet<>();
        final Map<Integer, Use> users = new TreeMap<>();
        App(String id, String path, String from, int uid) { this.id = id; this.path = path; this.from = from; this.uid = uid; part = part(id, path); }
        Use user(int u) { return users.computeIfAbsent(u, k -> new Use()); }
    }

    static final class Use {
        boolean there, off;
        final Map<String, String> asked = new TreeMap<>();
        final Map<String, long[]> used = new TreeMap<>(); // last time: with the app on the screen, and without
    }

    private static final Pattern PKG = Pattern.compile("^package:(.*?)=([\\w.]+)\\s+installer=(\\S+)(?:\\s+uid:([\\d,]+))?"),
            HEAD = Pattern.compile("^ {2}(Package|SharedUser) \\[([^\\]]+)\\]"),
            USER = Pattern.compile("^ {4}User (\\d+):(.*)"),
            RIGHT = Pattern.compile("^\\s+([\\w.]+): granted=(true|false)(?:, flags=\\[([^\\]]*)\\])?"),
            UID = Pattern.compile("^ {2}Uid (?:u(\\d+)a(\\d+)|(\\d+)):"),
            OP = Pattern.compile("^ {6}([A-Z][A-Z0-9_]+) \\("),
            ACCESS = Pattern.compile("Access: \\[([a-z]+)[^\\]]*\\] ?(\\d{4}-\\d\\d-\\d\\d \\d\\d:\\d\\d:\\d\\d(?:\\.\\d{3})?)"),
            NET = Pattern.compile("\\buid=(-?\\d+) set=(\\w+) tag=0x0\\b"),
            BYTES = Pattern.compile("^\\s+st=(\\d+) rb=(\\d+) rp=\\d+ tb=(\\d+)");

    static JSONObject run(Phone sh, Names names, long now, Step step) throws Exception {
        List<String> missing = new ArrayList<>();
        Map<String, App> apps = new TreeMap<>();
        int[] others = {0, 0, 0};
        Set<String> yours = new HashSet<>(); // your other apps: only counted
        Map<String, String> prop = new HashMap<>();
        Set<String> os = new HashSet<>();
        sh.read("getprop", s -> { Matcher m = Pattern.compile("^\\[([^\\]]+)\\]: \\[(.*)\\]").matcher(s); if (m.find()) prop.put(m.group(1), m.group(2)); });
        if (prop.isEmpty()) throw new Exception("Android didn't answer through Shizuku");
        sh.read("pm list packages -f -U -i", s -> {
            Matcher m = PKG.matcher(s);
            if (!m.find()) return;
            String path = m.group(1), id = m.group(2), from = m.group(3).equals("null") ? "" : m.group(3), uid = m.group(4);
            if (id.startsWith("app.grapheneos.")) os.add("grapheneos");
            if (path.contains("/overlay/")) return;
            if (!google(id)) { if (path.startsWith("/data/") && yours.add(id)) others[0]++; return; }
            apps.put(id, new App(id, path, from, uid == null ? -1 : Integer.parseInt(uid.split(",")[0]) % 100000));
        });
        int n = 0, of = apps.size() + 12;
        for (App a : apps.values()) {
            step.at(++n, of);
            // The app's own part comes near the end, after lists of its screens. Of an updated app the version from the factory follows, which doesn't count.
            Rights r = new Rights(apps);
            sh.read("dumpsys package " + a.id + " | sed -n '/^Packages:/,$p'", r::on);
            if (a.users.isEmpty()) missing.add(a.id);
        }
        for (App a : apps.values()) if (!a.shared.isEmpty()) for (App b : apps.values()) if (b != a && b.shared.equals(a.shared)) share(b, a);

        step.at(++n, of);
        Uses uses = new Uses(apps, now);
        sh.read("dumpsys appops", uses::on);
        if (!uses.any) missing.add("uses");

        step.at(++n, of);
        Net net = new Net(now);
        sh.read("dumpsys netstats --full --uid", net::on);
        if (!net.any) missing.add("traffic");

        step.at(++n, of);
        JSONArray users = new JSONArray();
        sh.read("pm list users", s -> {
            Matcher m = Pattern.compile("UserInfo\\{(\\d+):.*:([0-9a-f]+)\\}").matcher(s);
            if (!m.find()) return;
            int id = Integer.parseInt(m.group(1)), f = Integer.parseInt(m.group(2), 16);
            users.put(new JSONObject().put("id", id).put("kind", id == 0 ? "owner" : (f & 0x20) != 0 ? "work" : (f & 0x1000) != 0 ? "profile" : "user"));
        });

        step.at(++n, of);
        Map<String, String> set = new HashMap<>();
        for (String space : new String[]{"secure", "global"}) sh.read("settings list " + space, s -> { int i = s.indexOf('='); if (i > 0) set.put(space + "." + s.substring(0, i), s.substring(i + 1)); });
        if (set.isEmpty()) missing.add("settings");

        step.at(++n, of);
        JSONObject roles = new JSONObject();
        String[] role = {""};
        int[] who = {0};
        sh.read("dumpsys role", s -> {
            s = s.trim();
            if (s.startsWith("user_id=")) who[0] = Integer.parseInt(s.substring(8));
            else if (s.startsWith("name=android.app.role.")) role[0] = s.substring(22);
            else if (s.startsWith("holders=") && who[0] == 0 && !role[0].startsWith("SYSTEM_")) roles.put(role[0], owner(s.substring(8)));
        });

        step.at(++n, of);
        JSONObject finders = new JSONObject();
        String[] at = {""};
        sh.read("dumpsys location | head -n 600", s -> {
            Matcher m = Pattern.compile("^\\s+(\\w+) provider:").matcher(s);
            if (m.find()) at[0] = m.group(1);
            m = Pattern.compile("identity=\\d+/([\\w.]+)").matcher(s);
            if (m.find() && !at[0].isEmpty()) { finders.put(at[0], owner(m.group(1))); at[0] = ""; }
        });

        step.at(++n, of);
        String[] backup = {"", ""};
        sh.read("bmgr enabled; bmgr list transports", s -> {
            if (s.contains("currently enabled")) backup[0] = "on";
            else if (s.contains("currently disabled")) backup[0] = "off";
            else if (s.trim().startsWith("* ")) backup[1] = owner(s.trim().substring(2));
        });

        step.at(++n, of);
        int[] accounts = {0};
        sh.read("dumpsys account | grep -c 'Account {name=.*type=com.google}'", s -> { try { accounts[0] = Integer.parseInt(s.trim()); } catch (NumberFormatException ignored) { } });
        String[] clock = {""};
        sh.read("dumpsys network_time_update_service", s -> { Matcher m = Pattern.compile("mServerUris=\\[\\w+://([\\w.-]+)").matcher(s); if (m.find()) clock[0] = m.group(1); });

        step.at(++n, of);
        JSONArray awake = new JSONArray();
        sh.read("dumpsys deviceidle whitelist", s -> { String[] f = s.split(","); if (f.length == 3 && !f[0].contains("excidle") && apps.containsKey(f[1])) awake.put(f[1]); });

        step.at(++n, of);
        String[] on = {""};
        sh.read("dumpsys package packages | grep -E '^  Package |c2dm.permission.RECEIVE: granted=true|permission.AD_ID: granted=true'", s -> {
            Matcher m = HEAD.matcher(s);
            if (m.find()) { on[0] = m.group(2); return; }
            if (yours.contains(on[0])) others[s.contains("c2dm") ? 1 : 2]++;
        });
        step.at(of, of);

        JSONObject jobs = new JSONObject()
                .put("assistant", owner(first(set.get("secure.assistant"), set.get("secure.voice_interaction_service"), roles.optString("ASSISTANT"))))
                .put("keyboard", owner(set.get("secure.default_input_method")))
                .put("speech", owner(set.get("secure.voice_recognition_service")))
                .put("autofill", owner(set.get("secure.autofill_service")))
                .put("passwords", owners(first(set.get("secure.credential_service_primary"), set.get("secure.credential_service"))))
                .put("notifications", owners(set.get("secure.enabled_notification_listeners")))
                .put("accessibility", owners(set.get("secure.enabled_accessibility_services")))
                .put("location", finders)
                .put("backup", new JSONObject().put("on", backup[0].equals("on")).put("by", backup[1]))
                .put("clock", clock[0])
                .put("check", check(prop, set))
                .put("dns", dns(set))
                .put("roles", roles);
        JSONObject switches = new JSONObject()
                .put("location", !"0".equals(set.get("secure.location_mode")))
                .put("wifiScan", "1".equals(set.get("global.wifi_scan_always_enabled")))
                .put("bluetoothScan", "1".equals(set.get("global.ble_scan_always_enabled")))
                .put("supl", !"0".equals(set.get("global.assisted_gps_enabled")));

        JSONArray list = new JSONArray();
        for (App a : apps.values()) list.put(a(a, names, net));
        return new JSONObject().put("v", 1).put("at", now)
                .put("phone", new JSONObject().put("maker", prop.getOrDefault("ro.product.manufacturer", "")).put("model", prop.getOrDefault("ro.product.model", ""))
                        .put("android", prop.getOrDefault("ro.build.version.release", "")).put("patch", prop.getOrDefault("ro.build.version.security_patch", ""))
                        .put("os", os.contains("grapheneos") ? "grapheneos" : "android"))
                .put("users", users).put("apps", list).put("jobs", jobs).put("switches", switches).put("accounts", accounts[0]).put("awake", awake)
                .put("others", new JSONObject().put("apps", others[0]).put("push", others[1]).put("advertId", others[2]))
                .put("missing", new JSONArray(missing));
    }

    private static JSONObject a(App a, Names names, Net net) throws JSONException {
        JSONObject o = new JSONObject().put("id", a.id).put("name", names.of(a.id)).put("version", a.version).put("uid", a.uid).put("system", a.system)
                .put("privileged", a.privileged).put("part", a.part).put("from", a.from).put("rights", new JSONArray(a.rights));
        JSONObject us = new JSONObject();
        for (Map.Entry<Integer, Use> e : a.users.entrySet()) {
            Use u = e.getValue();
            if (!u.there) continue;
            JSONObject used = new JSONObject();
            for (Map.Entry<String, long[]> x : u.used.entrySet()) used.put(x.getKey(), new JSONArray(Arrays.asList(x.getValue()[0], x.getValue()[1])));
            long[] b = net.sum.get(e.getKey() * 100000 + a.uid);
            JSONObject one = new JSONObject().put("off", u.off).put("asked", new JSONObject(u.asked)).put("used", used);
            if (b != null) one.put("got", b[0]).put("sent", b[1]).put("sentAlone", b[2]);
            us.put(String.valueOf(e.getKey()), one);
        }
        return o.put("users", us);
    }

    private static String first(String... s) { for (String x : s) if (x != null && !x.isEmpty() && !x.equals("null")) return x; return ""; }

    /** The app of "app/its part": Google's by name, any other just as "other". */
    static String owner(String component) {
        String p = component == null ? "" : component.trim().split("/")[0];
        return p.isEmpty() || p.equals("null") ? "" : google(p) ? p : p.equals("android") || p.startsWith("com.android.") || p.startsWith("app.grapheneos.") || p.equals("com.stevesoltys.seedvault") ? "system" : "other";
    }

    static JSONArray owners(String components) {
        Set<String> out = new TreeSet<>();
        for (String c : components == null ? new String[0] : components.split(":")) if (!owner(c).isEmpty()) out.add(owner(c));
        return new JSONArray(out);
    }

    /** Whom the phone asks whether a network leads to the internet. */
    private static String check(Map<String, String> prop, Map<String, String> set) {
        String own = prop.get("persist.sys.connectivity_checks");
        if ("0".equals(set.get("global.captive_portal_mode")) || "2".equals(own)) return "off";
        String url = first(set.get("global.captive_portal_https_url"), set.get("global.captive_portal_http_url"));
        if (!url.isEmpty()) return url.contains("google") || url.contains("gstatic") ? "google" : "other";
        return "1".equals(own) ? "google" : ""; // the Android's own default
    }

    private static String dns(Map<String, String> set) {
        String mode = first(set.get("global.private_dns_mode")), host = first(set.get("global.private_dns_specifier"));
        return mode.equals("hostname") ? host.equals("dns.google") || host.endsWith(".dns.google") ? "google" : "other" : mode;
    }

    /** Who allowed it, from Android's own marks. */
    static String by(boolean granted, String flags) {
        Set<String> f = new HashSet<>(Arrays.asList((flags == null ? "" : flags).trim().split("\\s*\\|\\s*")));
        boolean you = f.contains("USER_SET") || f.contains("USER_FIXED");
        if (!granted) return f.contains("POLICY_FIXED") || f.contains("SYSTEM_FIXED") ? "blocked" : you ? "refused" : "no";
        if (f.contains("SYSTEM_FIXED")) return "fixed";
        if (f.contains("POLICY_FIXED")) return "policy";
        if (f.contains("ONE_TIME")) return "once";
        return you ? "you" : f.contains("GRANTED_BY_ROLE") ? "role" : f.contains("GRANTED_BY_DEFAULT") ? "default" : "given";
    }

    static String bare(String right) { return right.startsWith("android.permission.") ? right.substring(19) : right; }

    /** Reads what one app may do, from "dumpsys package". */
    private static final class Rights {
        private final Map<String, App> apps;
        private App app;
        private boolean over, install, runtime, sharedPart;
        private int user = -1;
        private String shared = "";
        Rights(Map<String, App> apps) { this.apps = apps; }

        void on(String s) {
            if (s.startsWith("Shared users:")) { sharedPart = true; over = false; app = null; }
            else if (!s.isEmpty() && s.charAt(0) != ' ') { over = !s.startsWith("Packages:"); app = null; sharedPart = false; }
            if (over) return;
            Matcher m = HEAD.matcher(s);
            if (m.find()) {
                install = runtime = false;
                user = -1;
                app = null;
                shared = "";
                if (!sharedPart) { app = apps.get(m.group(2)); if (app != null && app.old) app = null; if (app != null) app.old = true; }
                else shared = m.group(2);
                return;
            }
            String t = s.trim();
            if (app != null) {
                if (t.startsWith("sharedUser=")) { Matcher u = Pattern.compile(" ([\\w.]+)/\\d+\\}").matcher(t); if (u.find()) app.shared = u.group(1); }
                else if (t.startsWith("versionName=")) app.version = t.substring(12).split(" ")[0];
                else if (t.startsWith("flags=[") && user < 0) app.system = t.contains(" SYSTEM ");
                else if (t.startsWith("privateFlags=[") || t.startsWith("pkgPrivateFlags=[") || t.startsWith("privatePkgFlags=[")) app.privileged |= t.contains(" PRIVILEGED ");
            }
            if (app == null && shared.isEmpty()) return;
            m = USER.matcher(s);
            if (m.find()) {
                user = Integer.parseInt(m.group(1));
                install = runtime = false;
                if (app != null) { Use u = app.user(user); u.there = !m.group(2).contains("installed=false"); u.off = Pattern.compile("enabled=[234]\\b").matcher(m.group(2)).find(); }
                return;
            }
            if (t.equals("install permissions:")) { install = true; runtime = false; return; }
            if (t.equals("runtime permissions:")) { runtime = true; install = false; return; }
            if (!install && !runtime) return;
            m = RIGHT.matcher(s);
            if (!m.find()) { if (!t.isEmpty()) install = runtime = false; return; }
            boolean yes = m.group(2).equals("true");
            for (App a : app != null ? Collections.singletonList(app) : apps.values()) {
                if (app == null && !a.shared.equals(shared)) continue;
                if (install) { if (yes && m.group(1).startsWith("android.permission.")) a.rights.add(bare(m.group(1))); }
                else if (m.group(1).startsWith("android.permission.")) a.user(user).asked.put(bare(m.group(1)), by(yes, m.group(3)));
            }
        }
    }

    /** Two apps that Android treats as one have each other's rights. */
    private static void share(App from, App to) {
        to.rights.addAll(from.rights);
        for (Map.Entry<Integer, Use> e : from.users.entrySet()) for (Map.Entry<String, String> x : e.getValue().asked.entrySet()) if (to.users.containsKey(e.getKey())) to.user(e.getKey()).asked.putIfAbsent(x.getKey(), x.getValue());
    }

    /** Reads when each right was last used, from "dumpsys appops". */
    private static final class Uses {
        private final Map<String, App> apps;
        private final SimpleDateFormat date = new SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.ROOT);
        private final long now;
        private int user;
        private App app;
        private String op = "";
        boolean any;
        Uses(Map<String, App> apps, long now) { this.apps = apps; this.now = now; }

        void on(String s) throws Exception {
            Matcher m = UID.matcher(s);
            if (m.find()) { user = m.group(1) != null ? Integer.parseInt(m.group(1)) : Integer.parseInt(m.group(3)) / 100000; app = null; any = true; return; }
            if (s.startsWith("    Package ")) { app = apps.get(s.trim().replaceAll("^Package |:.*$", "")); op = ""; return; }
            if (app == null) return;
            m = OP.matcher(s);
            if (m.find()) { op = m.group(1); return; }
            if (op.isEmpty() || !USES.contains(op)) return;
            m = ACCESS.matcher(s);
            if (!m.find()) return;
            long at = date.parse(m.group(2)).getTime();
            if (at > now + 86400_000L) return;
            long[] last = app.user(user).used.computeIfAbsent(op, k -> new long[2]);
            int i = m.group(1).equals("top") ? 0 : 1;
            last[i] = Math.max(last[i], at);
        }
    }

    /** Adds up each app's traffic of the last seven days, from "dumpsys netstats". */
    private static final class Net {
        final Map<Integer, long[]> sum = new LinkedHashMap<>(); // received, sent, and sent while not on the screen
        private final long since;
        private boolean in, front;
        private int uid = -1;
        boolean any;
        Net(long now) { since = (now - WEEK) / 1000; }

        void on(String s) {
            if (!s.isEmpty() && s.charAt(0) != ' ') { in = s.startsWith("UID stats:"); any |= in; uid = -1; return; }
            if (!in) return;
            if (s.contains("ident=")) {
                Matcher m = NET.matcher(s);
                uid = m.find() ? Integer.parseInt(m.group(1)) : -1;
                front = uid >= 0 && m.group(2).equals("FOREGROUND");
                return;
            }
            if (uid < 0) return;
            Matcher m = BYTES.matcher(s);
            if (!m.find() || Long.parseLong(m.group(1)) < since) return;
            long[] b = sum.computeIfAbsent(uid, k -> new long[3]);
            long tx = Long.parseLong(m.group(3));
            b[0] += Long.parseLong(m.group(2));
            b[1] += tx;
            if (!front) b[2] += tx;
        }
    }
}
