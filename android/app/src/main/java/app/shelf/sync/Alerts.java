package app.shelf.sync;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.SharedPreferences;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * What RaidPilot tells Unraid (the power went, a backup failed, a new device at home), on this phone as
 * well. RaidPilot says over the clipboard's connection that there is one; without that connection the
 * Keeper requests a periodic refresh. Android may defer it. The hub retains a bounded history.
 */
final class Alerts {
    private Alerts() {}

    static final String CH_LOUD = "alerts_loud", CH_QUIET = "alerts_quiet";
    private static final int MOST = 5; // at once, after a time away

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("alerts", Context.MODE_PRIVATE); }
    static boolean on(Context c) { return sp(c).getBoolean("on", true); }
    static boolean wanted(Context c) { return on(c) && ClipClient.allows(c, "clipboard"); }
    /** Why there are none, or empty. */
    static String trouble(Context c) { return sp(c).getString("trouble", ""); }

    /** The last ones, the newest first. */
    static List<JSONObject> list(Context c) {
        List<JSONObject> out = new ArrayList<>();
        try {
            JSONArray a = new JSONArray(sp(c).getString("list", "[]"));
            for (int i = 0; i < a.length(); i++) if (a.optJSONObject(i) != null) out.add(a.optJSONObject(i));
        } catch (Exception ignored) { }
        return out;
    }

    /** The ones to show now, the oldest first. The first time none is: they are from before. */
    static List<JSONObject> fresh(List<JSONObject> list, long seen, boolean small, boolean prompts) {
        List<JSONObject> out = new ArrayList<>();
        if (seen == 0) return out;
        for (JSONObject x : list) {
            if (x.optLong("at") <= seen) continue;
            if (!small && x.optString("level").equals("INFO")) continue;
            if (prompts && x.optBoolean("prompted")) continue; // this phone gets that one with buttons
            out.add(x);
        }
        Collections.reverse(out);
        return out;
    }

    /** Fetches them and shows the new ones. Not on the main thread. */
    interface Fetch { JSONObject get() throws Exception; }
    static void check(Context ctx) {
        check(ctx, () -> ClipClient.of(ctx.getApplicationContext()).notices());
    }
    static synchronized void check(Context ctx, Fetch fetch) {
        Context c = ctx.getApplicationContext();
        if (!wanted(c)) return;
        SharedPreferences sp = sp(c);
        List<JSONObject> all = new ArrayList<>();
        try {
            String hub=ClipClient.hub(c), token=ClipClient.token(c);
            JSONObject response = fetch.get();
            if(!wanted(c) || !hub.equals(ClipClient.hub(c)) || !token.equals(ClipClient.token(c))) return;
            JSONArray a = response.getJSONArray("notices");
            sp.edit().putString("coverage", response.optString("coverage", "{}")).apply();
            for (int i = 0; i < a.length(); i++) if (a.optJSONObject(i) != null) all.add(a.optJSONObject(i));
        } catch (Exception e) {
            Log.w("alerts", "check: " + e);
            sp.edit().putString("trouble", String.valueOf(e.getMessage())).apply();
            return;
        }
        long seen = sp.getLong("seen", 0), last = Math.max(seen, 1);
        for (JSONObject x : all) last = Math.max(last, x.optLong("at"));
        List<JSONObject> now = fresh(all, seen, sp.getBoolean("small", true), Unlocker.setUp(c));
        sp.edit().putString("trouble", "").putLong("seen", last).putString("list", new JSONArray(all).toString()).commit();
        channels(c);
        Critical.receive(c, all);
        sp.edit().putLong("noticesCheckedAt",System.currentTimeMillis()).apply();
        now.removeIf(x -> Critical.valid(x));
        int skip = Math.max(0, now.size() - MOST);
        for (int i = skip; i < now.size(); i++) show(c, now.get(i));
        if (skip > 0) post(c, 7399, new Notification.Builder(c, CH_QUIET).setSmallIcon(R.drawable.ic_bell).setContentTitle(skip == 1 ? "1 more alert from RaidPilot" : skip + " more alerts from RaidPilot")
                .setContentText("From while this phone was away").setAutoCancel(true)
                .setContentIntent(PendingIntent.getActivity(c, 7399, new android.content.Intent(c, AlertsActivity.class), PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT)).build());
    }

    private static void show(Context c, JSONObject x) {
        String text = x.optString("text");
        int id = 7400 + (x.optString("id").hashCode() & 0x1ff);
        post(c, id, new Notification.Builder(c, x.optString("level").equals("INFO") ? CH_QUIET : CH_LOUD).setSmallIcon(R.drawable.ic_bell)
                .setContentTitle(x.optString("title")).setContentText(text).setStyle(new Notification.BigTextStyle().bigText(text))
                .setWhen(x.optLong("at")).setShowWhen(true).setAutoCancel(true)
                .setContentIntent(PendingIntent.getActivity(c, id, BrowseActivity.at(c, page(x)), PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT)).build());
    }

    /** The page it's about. */
    static String page(JSONObject x) {
        String p = "#/" + x.optString("page");
        return p.matches(BrowseActivity.PAGE) ? p : "#/home";
    }

    private static void post(Context c, int id, Notification n) {
        try { c.getSystemService(NotificationManager.class).notify("alert", id, n); } catch (SecurityException ignored) { /* notifications not allowed */ }
    }

    static void channels(Context c) {
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        NotificationChannel loud = new NotificationChannel(CH_LOUD, "Alerts from RaidPilot", NotificationManager.IMPORTANCE_HIGH);
        loud.setDescription("The power went, a backup failed, something needs you");
        nm.createNotificationChannel(loud);
        NotificationChannel quiet = new NotificationChannel(CH_QUIET, "Small notices from RaidPilot", NotificationManager.IMPORTANCE_DEFAULT);
        quiet.setDescription("The power is back, a new device at home");
        nm.createNotificationChannel(quiet);
    }
}
