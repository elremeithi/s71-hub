package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.os.Build;
import android.util.Log;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;

/**
 * Keeps chosen apps awake: Android puts an app that isn't open to sleep, and its messages come late
 * or not at all. Through Shizuku this takes the app out of each of the things that do it: battery
 * saving while the phone lies still (Doze), limits on work in the background, the "rarely used"
 * groups, taking permissions away from unused apps, and Data Saver. It looks again every quarter of
 * an hour, since updates, "battery optimisers" and some makers' Android undo it.
 */
final class Awake {
    private Awake() {}

    /** The commands' answers: the shell of the phone, or a test's. */
    interface Shell { String run(String cmd) throws Exception; }

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("awake", Context.MODE_PRIVATE); }

    /** The apps chosen. */
    static Set<String> chosen(Context c) { return new TreeSet<>(sp(c).getStringSet("apps", new TreeSet<>())); }

    static final String GMS = "com.google.android.gms";

    /** Mail and message apps, which people miss something in when they sleep: offered first. */
    static final List<String> USUAL = List.of("com.fastmail.app", "net.thunderbird.android", "com.fsck.k9", "eu.faircode.email", "com.google.android.gm", "com.microsoft.office.outlook", "ch.protonmail.android",
            "com.whatsapp", "com.whatsapp.w4b", "org.telegram.messenger", "org.telegram.messenger.web", "org.thoughtcrime.securesms", "im.vector.app", "io.element.android.x", "ch.threema.app",
            "com.google.android.apps.messaging", "com.discord", "com.Slack", "com.microsoft.teams", "io.heckel.ntfy", "com.github.gotify", "io.homeassistant.companion.android", "app.organicmaps", "at.bitfire.davdroid", GMS);

    // ---------- what puts an app to sleep ----------

    /** What still puts an app to sleep, in words; empty when nothing does. */
    static final class State {
        final List<String> problems = new ArrayList<>();
        boolean known; // the phone answered
    }

    /** Looks at one app. exempt is the phone's list of apps that battery saving leaves alone. */
    static State look(Shell sh, String pkg, Set<String> exempt) throws Exception {
        State s = new State();
        s.known = true;
        if (!exempt.contains(pkg)) s.problems.add("battery saving puts it to sleep");
        String ops = sh.run("appops get " + pkg);
        if (denied(ops, "RUN_ANY_IN_BACKGROUND") || denied(ops, "RUN_IN_BACKGROUND")) s.problems.add("it may not work in the background");
        String bucket = sh.run("am get-standby-bucket " + pkg).trim();
        if (bucket.matches("\\d+") && Integer.parseInt(bucket) > 20) s.problems.add("Android counts it as rarely used");
        if (Build.VERSION.SDK_INT >= 31 && sh.run("cmd app_hibernation get-state " + pkg).trim().equals("true")) s.problems.add("Android paused it as unused");
        return s;
    }

    /** "RUN_IN_BACKGROUND: ignore; time=+3d…" */
    static boolean denied(String ops, String op) {
        for (String l : ops.split("\n")) {
            l = l.trim();
            if (l.startsWith("Uid mode:")) l = l.substring(9).trim();
            if (l.startsWith(op + ":")) {
                String mode = l.substring(op.length() + 1).trim();
                if (mode.startsWith("ignore") || mode.startsWith("deny") || mode.startsWith("errored")) return true;
            }
        }
        return false;
    }

    /** The apps that battery saving leaves alone: "user,com.example,10123" on each line. */
    static Set<String> exempt(String list) {
        Set<String> out = new LinkedHashSet<>();
        for (String l : list.split("\n")) {
            String[] p = l.trim().split(",");
            if (p.length >= 2 && !p[0].equals("system-excidle")) out.add(p[1]);
        }
        return out;
    }

    /** What keeps one app awake. */
    static List<String> commands(String pkg, int uid, String maker) {
        List<String> l = new ArrayList<>();
        l.add("dumpsys deviceidle whitelist +" + pkg);
        l.add("appops set " + pkg + " RUN_IN_BACKGROUND allow");
        l.add("appops set " + pkg + " RUN_ANY_IN_BACKGROUND allow");
        l.add("am set-inactive " + pkg + " false");
        l.add("am set-standby-bucket " + pkg + " active");
        l.add("appops set " + pkg + " AUTO_REVOKE_PERMISSIONS_IF_UNUSED ignore");
        l.add("cmd app_hibernation set-state " + pkg + " false");
        if (uid > 0) l.add("cmd netpolicy add restrict-background-whitelist " + uid);
        if (maker.toLowerCase(java.util.Locale.ROOT).matches("xiaomi|redmi|poco")) l.add("appops set " + pkg + " 10008 allow"); // their "Autostart"
        return l;
    }

    /** Back to how Android treats every other app. */
    static List<String> undo(String pkg, int uid) {
        List<String> l = new ArrayList<>();
        l.add("dumpsys deviceidle whitelist -" + pkg);
        l.add("appops set " + pkg + " RUN_ANY_IN_BACKGROUND default");
        l.add("appops set " + pkg + " RUN_IN_BACKGROUND default");
        l.add("appops set " + pkg + " AUTO_REVOKE_PERMISSIONS_IF_UNUSED default");
        if (uid > 0) l.add("cmd netpolicy remove restrict-background-whitelist " + uid);
        return l;
    }

    // ---------- on this phone ----------

    static String shell(String cmd) throws Exception {
        StringBuilder b = new StringBuilder();
        PrivacyActivity.ask(cmd, l -> b.append(l).append('\n'));
        return b.toString();
    }

    private static boolean fine(String pkg) { return pkg.matches("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z0-9_]+)+"); }

    private static int uid(Context c, String pkg) {
        try { return c.getPackageManager().getApplicationInfo(pkg, 0).uid; } catch (PackageManager.NameNotFoundException e) { return 0; }
    }

    static boolean installed(Context c, String pkg) {
        try {
            ApplicationInfo i = c.getPackageManager().getApplicationInfo(pkg, 0);
            return i.enabled;
        } catch (PackageManager.NameNotFoundException e) {
            return false;
        }
    }

    /** What the last look found for each chosen app. */
    static final Map<String, State> states = new LinkedHashMap<>();

    static void set(Context c, String pkg, boolean on) throws Exception {
        if (!fine(pkg)) return;
        Set<String> s = chosen(c);
        if (on) s.add(pkg); else s.remove(pkg);
        sp(c).edit().putStringSet("apps", s).apply();
        for (String cmd : on ? commands(pkg, uid(c, pkg), Build.MANUFACTURER) : undo(pkg, uid(c, pkg))) shell(cmd);
        synchronized (states) { states.remove(pkg); }
        Keeper.plan(c);
    }

    /** RaidPilot itself is out of battery saving too, or the phone would put off looking after the others. */
    static void spare(Context c) throws Exception {
        if (ClipWatch.shizukuAllowed() && !c.getSystemService(android.os.PowerManager.class).isIgnoringBatteryOptimizations(c.getPackageName()))
            shell("dumpsys deviceidle whitelist +" + c.getPackageName());
    }

    /** Looks at every chosen app and wakes the ones Android would put to sleep. Returns how many that were. */
    static int check(Context c) throws Exception {
        Set<String> s = chosen(c);
        if (s.isEmpty() || !ClipWatch.shizukuAllowed()) return 0;
        spare(c);
        Set<String> exempt = exempt(shell("dumpsys deviceidle whitelist"));
        int woke = 0;
        for (String pkg : s) {
            if (!installed(c, pkg)) { synchronized (states) { states.remove(pkg); } continue; }
            State st = look(Awake::shell, pkg, exempt);
            if (!st.problems.isEmpty()) {
                for (String cmd : commands(pkg, uid(c, pkg), Build.MANUFACTURER)) shell(cmd);
                State again = look(Awake::shell, pkg, exempt(shell("dumpsys deviceidle whitelist")));
                if (again.problems.size() < st.problems.size()) {
                    woke++;
                    sp(c).edit().putLong("wokeAt", System.currentTimeMillis()).putString("woke", pkg + "\n" + String.join(", ", st.problems)).apply();
                } else Log.w("awake", pkg + ": still " + again.problems);
                st = again;
            }
            synchronized (states) { states.put(pkg, st); }
        }
        sp(c).edit().putLong("checkedAt", System.currentTimeMillis()).apply();
        return woke;
    }
}
