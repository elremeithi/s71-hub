package app.shelf.sync;

import android.Manifest;
import android.app.AppOpsManager;
import android.app.Notification;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.service.notification.NotificationListenerService;
import android.util.Log;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/**
 * One-time codes on this phone: what to do with one, whose messages to leave alone, the last few,
 * and keeping Android from quietly switching it off. Finding the code itself is Otp's work.
 */
final class Codes {
    private Codes() {}

    static final String CH_HERE = "codes_here", TEST_TAG = "raidpilot-code-test";
    static final int ID_CODE = 7111, ID_BROKEN = 7112;
    /** A code is of no use for longer: after this only its last two signs stay in the list. */
    private static final long USEFUL = 15 * 60_000;
    private static final int KEPT = 30;

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("codes", Context.MODE_PRIVATE); }

    // ---------- choices ----------

    static boolean say(Context c) { return sp(c).getBoolean("say", Build.VERSION.SDK_INT < 33); } // Android 13 and later show by themselves that something was copied
    static boolean show(Context c) { return sp(c).getBoolean("show", false); }
    static boolean dismiss(Context c) { return sp(c).getBoolean("dismiss", false); }
    static boolean read(Context c) { return sp(c).getBoolean("read", false); }

    /** Whether anything is done with codes at all. */
    static boolean wanted(Context c) { return ClipClient.copyCodesHere(c) || ClipClient.signedIn(c) && ClipClient.on(c) && ClipClient.sendCodes(c); }

    /** The user's own words: "words" mean a code, messages with one of "skip" are left alone, "cut" is taken out of a message first. */
    static List<String> words(Context c, String which) {
        List<String> out = new ArrayList<>();
        for (String w : sp(c).getString(which, "").split("\n")) if (!w.trim().isEmpty()) out.add(w.trim());
        return out;
    }

    /** What's left of a message for looking for a code; "" when it's one to leave alone. */
    static String prepared(String text, List<String> skip, List<String> cut) {
        String low = text.toLowerCase(Locale.ROOT);
        for (String s : skip) if (low.contains(s.toLowerCase(Locale.ROOT))) return "";
        for (String s : cut) {
            for (int i; !s.isEmpty() && (i = text.toLowerCase(Locale.ROOT).indexOf(s.toLowerCase(Locale.ROOT))) >= 0 && i + s.length() <= text.length(); ) text = text.substring(0, i) + " " + text.substring(i + s.length());
        }
        return text;
    }

    // ---------- whose messages to leave alone ----------

    /** An app, or one sender in it: "pkg" or "pkg\nsender". For text messages the app is "sms". */
    static JSONArray ignored(Context c) {
        try { return new JSONArray(sp(c).getString("ignored", "[]")); } catch (Exception e) { return new JSONArray(); }
    }

    static boolean isIgnored(JSONArray list, String pkg, String sender) {
        return isIgnored(list,pkg,sender,"");
    }

    static boolean isIgnored(JSONArray list, String pkg, String sender, String legacySender) {
        for (int i = 0; i < list.length(); i++) {
            JSONObject o = list.optJSONObject(i);
            if (o != null && (CodeSources.matches(o, pkg, sender) ||
                    o.optString("mode").isEmpty() && !legacySender.isEmpty() && CodeSources.matches(o,pkg,legacySender))) return true;
        }
        return false;
    }

    static synchronized boolean ignoreSource(Context c, String pkg, String app, String sender) {
        try {
            JSONObject r = CodeSources.lookupRule(pkg, app, sender);
            if (r == null) return false;
            JSONArray a = ignored(c);
            if (isIgnored(a, pkg, sender)) return true;
            if (a.length() >= CodeSources.MAX_RULES) return false;
            a.put(r);
            return sp(c).edit().putString("ignored", a.toString()).commit();
        } catch (Exception bad) { return false; }
    }

    static synchronized void ignore(Context c, String pkg, String app, String sender) {
        JSONArray a = ignored(c);
        if (isIgnored(a, pkg, sender)) return;
        try { a.put(new JSONObject().put("pkg", pkg).put("app", app).put("sender", sender)); } catch (Exception ignored) { }
        if (a.length() <= CodeSources.MAX_RULES) sp(c).edit().putString("ignored", a.toString()).commit();
    }

    static synchronized void listenAgain(Context c, int i) {
        JSONArray a = ignored(c);
        a.remove(i);
        sp(c).edit().putString("ignored", a.toString()).commit();
    }

    static synchronized void restoreIgnored(Context c, JSONArray imported, boolean replace) throws org.json.JSONException {
        JSONArray valid=CodeSources.parse(CodeSources.backup(imported).toString());
        JSONArray finalRules=replace ? valid : CodeSources.merged(ignored(c), valid);
        if (!sp(c).edit().putString("ignored", finalRules.toString()).commit())
            throw new org.json.JSONException("Could not save exclusions");
    }

    // ---------- the last ones ----------

    static synchronized JSONArray recent(Context c) {
        JSONArray a;
        try { a = new JSONArray(sp(c).getString("recent", "[]")); } catch (Exception e) { a = new JSONArray(); }
        boolean changed = false;
        for (int i = 0; i < a.length(); i++) {
            JSONObject o = a.optJSONObject(i);
            String code = o == null ? "" : o.optString("code");
            if (code.isEmpty() || System.currentTimeMillis() - o.optLong("at") < USEFUL) continue;
            try { o.put("code", "").put("end", code.length() > 4 ? code.substring(code.length() - 2) : ""); changed = true; } catch (Exception ignored) { }
        }
        if (changed) sp(c).edit().putString("recent", a.toString()).apply();
        return a;
    }

    private static synchronized void remember(Context c, String code, String pkg, String app, String sender) {
        JSONArray a = recent(c), b = new JSONArray();
        try {
            b.put(new JSONObject().put("code", code).put("pkg", pkg).put("app", app).put("sender", sender).put("at", System.currentTimeMillis()));
            for (int i = 0; i < a.length() && b.length() < KEPT; i++) b.put(a.get(i));
        } catch (Exception ignored) { }
        sp(c).edit().putString("recent", b.toString()).apply();
    }

    static void forgetAll(Context c) { sp(c).edit().remove("recent").apply(); }

    // ---------- a code arrived ----------

    /** Puts it on the clipboard, and says so the way that was chosen. */
    static void here(Context app, String code, String pkg, String name, String sender) {
        new Handler(Looper.getMainLooper()).post(() -> {
            try {
                if (isIgnored(ignored(app),pkg,sender)) return;
                remember(app, code, pkg, name, sender);
                ClipService.setClip(app, code, true);
                if (say(app)) Toast.makeText(app, "Code " + ClipService.spaced(code) + " copied", Toast.LENGTH_SHORT).show();
                if (show(app)) notifyCode(app, code, name, sender);
                String source = CodeSources.identity(sender, name);
                if (!code.isEmpty() && CodeSources.normalized(sender).contains(CodeSources.normalized(code))) source="";
                final String identified=source;
                CodePop.show(app, code, sender.isEmpty() ? name : sender, "", true, show(app) ? ID_CODE : 0, identified,
                        identified.isEmpty() ? null : () -> Toast.makeText(app,
                            ignoreSource(app,pkg,name,sender) ? "Future OTPs from this source ignored" : "Exclusion could not be saved",
                            Toast.LENGTH_SHORT).show());
            } catch (Exception e) {
                Log.w(ClipService.TAG, "copying a code: " + e);
            }
        });
    }

    private static void notifyCode(Context c, String code, String name, String sender) {
        channels(c);
        Notification.Builder b = new Notification.Builder(c, CH_HERE)
                .setSmallIcon(R.drawable.ic_key)
                .setContentTitle(ClipService.spaced(code))
                .setContentText("Copied" + (sender.isEmpty() && name.isEmpty() ? "" : " · from " + (sender.isEmpty() ? name : sender)))
                .setTimeoutAfter(5 * 60_000)
                .setAutoCancel(true)
                .setContentIntent(PendingIntent.getActivity(c, 71, new Intent(c, CodesActivity.class), PendingIntent.FLAG_IMMUTABLE))
                .addAction(new Notification.Action.Builder(null, "Copy again", ClipActions.copy(c, "code-here", code, true)).build());
        try { c.getSystemService(NotificationManager.class).notify(ID_CODE, b.build()); } catch (SecurityException ignored) { } // notifications not allowed
    }

    static void channels(Context c) {
        c.getSystemService(NotificationManager.class).createNotificationChannel(
                new android.app.NotificationChannel(CH_HERE, "One-time codes on this phone", NotificationManager.IMPORTANCE_LOW));
    }

    // ---------- what it needs, and keeping it ----------

    /** Since Android 15, codes in notifications are blacked out for apps that aren't trusted with them. */
    static boolean seesHidden(Context c) {
        if (Build.VERSION.SDK_INT < 35) return true;
        try {
            return c.getSystemService(AppOpsManager.class).unsafeCheckOpNoThrow("android:receive_sensitive_notifications", android.os.Process.myUid(), c.getPackageName()) == AppOpsManager.MODE_ALLOWED;
        } catch (Exception e) {
            return true; // this Android doesn't know the setting: nothing to ask for
        }
    }

    static boolean seesTexts(Context c) {
        return !c.getPackageManager().hasSystemFeature(PackageManager.FEATURE_TELEPHONY)
                || c.checkSelfPermission(Manifest.permission.RECEIVE_SMS) == PackageManager.PERMISSION_GRANTED;
    }

    static boolean seesNotifications(Context c) { return ClipActivity.listenerAllowed(c); }

    static boolean ready(Context c) { return seesHidden(c) && seesTexts(c) && seesNotifications(c); }

    /** What's missing, in words. */
    static String missing(Context c) {
        List<String> l = new ArrayList<>();
        if (!seesTexts(c)) l.add("incoming text messages");
        if (!seesNotifications(c)) l.add("notifications");
        if (!seesHidden(c)) l.add("codes that Android hides in notifications");
        return String.join(", ", l);
    }

    private static String listener(Context c) { return new ComponentName(c, CodeListener.class).flattenToString(); }

    /** Lets this app see texts, notifications and the codes in them, through Shizuku. */
    static void allow(Context c) throws Exception {
        String me = c.getPackageName();
        if (!seesHidden(c)) {
            ClipWatch.shell("appops", "set", me, "RECEIVE_SENSITIVE_NOTIFICATIONS", "allow");
            // Android looks at it when the listener connects
            if (seesNotifications(c)) ClipWatch.shell("cmd", "notification", "disallow_listener", listener(c));
        }
        if (!seesNotifications(c)) ClipWatch.shell("cmd", "notification", "allow_listener", listener(c));
        if (!seesTexts(c)) ClipWatch.shell("pm", "grant", me, Manifest.permission.RECEIVE_SMS);
        if (CodePop.on(c)) ClipWatch.grantOverlay(c);
        for (int i = 0; i < 20 && !ready(c); i++) Thread.sleep(150); // Android writes it down a moment later
        if (ready(c)) works(c);
    }

    /** All of it is there: from now on it's put back when Android takes it away. */
    static void works(Context c) { if (!sp(c).getBoolean("worked", false)) sp(c).edit().putBoolean("worked", true).apply(); }

    /** When Android last had to be asked for the connection, so it isn't asked all the time. */
    private static long asked;

    /**
     * Android drops a notification listener now and then (an update, low memory, some makers' battery
     * savers) and tells nobody. Looks whether everything is still there, and puts it back; without
     * Shizuku it can only say so. Called when the phone is unlocked and every quarter of an hour.
     */
    static void check(Context ctx) { check(ctx, null); }

    /** changed runs when something was put back. */
    static void check(Context ctx, Runnable changed) {
        Context c = ctx.getApplicationContext();
        if (!wanted(c)) return;
        Ui.URGENT.execute(() -> {
            try {
                boolean shizuku = ClipWatch.shizukuAllowed(), was = sp(c).getBoolean("worked", false);
                if (ready(c)) {
                    works(c);
                } else if (was && shizuku) {
                    allow(c);
                    if (ready(c)) mended(c, "Android had taken a permission away");
                    if (changed != null) changed.run();
                } else if (was) {
                    broken(c);
                    return;
                }
                if (ready(c)) c.getSystemService(NotificationManager.class).cancel(ID_BROKEN);
                if (!seesNotifications(c) || CodeListener.connected()) return;
                synchronized (Codes.class) {
                    if (asked != 0 && SystemClock.elapsedRealtime() - asked < 60_000) return;
                    asked = SystemClock.elapsedRealtime();
                }
                NotificationListenerService.requestRebind(new ComponentName(c, CodeListener.class));
                for (int i = 0; i < 10 && !CodeListener.connected(); i++) Thread.sleep(1000);
                if (CodeListener.connected() || !shizuku) return;
                ClipWatch.shell("cmd", "notification", "disallow_listener", listener(c));
                ClipWatch.shell("cmd", "notification", "allow_listener", listener(c));
                for (int i = 0; i < 10 && !CodeListener.connected(); i++) Thread.sleep(1000);
                if (CodeListener.connected()) mended(c, "Android had stopped passing notifications on");
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            } catch (Exception e) {
                Log.w(ClipService.TAG, "checking codes: " + e);
            }
        });
    }

    private static void mended(Context c, String why) {
        sp(c).edit().putLong("mendedAt", System.currentTimeMillis()).putString("mendedWhy", why).putInt("mended", sp(c).getInt("mended", 0) + 1).apply();
    }

    private static void broken(Context c) {
        channels(c);
        try {
            c.getSystemService(NotificationManager.class).notify(ID_BROKEN, new Notification.Builder(c, ClipService.CH_ITEMS).setSmallIcon(R.drawable.ic_key)
                    .setContentTitle("Codes aren't copied any more").setContentText("Android took away: " + missing(c) + ". Tap to put it back.")
                    .setContentIntent(PendingIntent.getActivity(c, 72, new Intent(c, CodesActivity.class), PendingIntent.FLAG_IMMUTABLE)).setAutoCancel(true).build());
        } catch (Exception ignored) { } // no notifications, or no channel yet
    }

    // ---------- does it work? ----------

    /** Set by CodeListener when the test's own notification came through: how long it took. */
    static volatile long testCame;

    /**
     * A real notification with a code, posted by Android's own shell, so it takes the same way as any
     * other app's, hiding of codes included. Returns how many milliseconds it took, or -1.
     */
    static long test(Context c, String code) throws Exception {
        testCame = 0;
        long t0 = SystemClock.elapsedRealtime();
        if (Build.VERSION.SDK_INT >= 29) {
            int left = ClipWatch.shell("cmd", "notification", "post", "-t", "RaidPilot test", TEST_TAG, "Your verification code is " + code);
            if (left != 0) throw new Exception("Android didn't take the test notification");
        } else throw new Exception("the test needs Android 10 or later");
        while (testCame == 0 && SystemClock.elapsedRealtime() - t0 < 8000) Thread.sleep(50);
        return testCame == 0 ? -1 : testCame - t0;
    }
}
