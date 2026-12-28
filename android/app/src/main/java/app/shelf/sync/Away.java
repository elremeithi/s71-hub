package app.shelf.sync;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.telephony.TelephonyManager;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.util.Locale;

/**
 * Vacation mode: one question, "Where are you?" (AwayActivity), and after it no "Are you at ...?"
 * for any stay; the hub names them by itself. It's switched here or on the hub's Timeline page, and
 * each hears of the other: what's switched here is kept until the hub has it, and the hub says how
 * it stands with every batch of points.
 *
 * The country comes from the mobile network the phone is on, which needs no permission and asks
 * nobody. In another country the hub's days change to it by themselves; back in your own, vacation
 * mode goes off, with a notification that can undo it.
 */
final class Away {
    private Away() { }

    static final String CH = "away", TAG = "away";
    private static final long MIN = 60_000, DAY = 24 * 60 * MIN;
    private static final int MOST = 50;

    static boolean on(Context c) { return TimelineService.sp(c).getBoolean("away", false); }

    // ---------- which country ----------

    /** Follows the network's country, which can jump to the neighbour's for a moment near a border. */
    static final class Track {
        String now = "", next = "";
        long since, seen; // when now and next were first seen

        /** True once the phone has been in another country for half an hour. */
        boolean see(String country, long t) {
            if (country.isEmpty() || country.equals(now)) {
                if (!country.isEmpty()) next = "";
                return false;
            }
            if (now.isEmpty()) {
                now = country;
                since = t;
                return false;
            }
            if (!country.equals(next)) {
                next = country;
                seen = t;
                return false;
            }
            if (t - seen < 30 * MIN) return false;
            now = country;
            since = seen;
            next = "";
            return true;
        }

        String text() { return now + "|" + since + "|" + next + "|" + seen; }

        static Track of(String s) {
            Track k = new Track();
            String[] p = s.split("\\|", -1);
            if (p.length != 4) return k;
            try {
                k.since = Long.parseLong(p[1]);
                k.seen = Long.parseLong(p[3]);
                k.now = p[0];
                k.next = p[2];
            } catch (NumberFormatException ignored) { }
            return k;
        }
    }

    private static String code(String s) { return s != null && s.length() == 2 ? s.toUpperCase(Locale.ROOT) : ""; }

    /** The country of the network the phone is on, or "". */
    static String network(Context c) {
        try { return code(c.getSystemService(TelephonyManager.class).getNetworkCountryIso()); } catch (Exception e) { return ""; }
    }

    private static String sim(Context c) {
        try { return code(c.getSystemService(TelephonyManager.class).getSimCountryIso()); } catch (Exception e) { return ""; }
    }

    static String name(String country) { return country.isEmpty() ? "" : new Locale("", country).getDisplayCountry(); }

    /** "Kyoto, Japan", as said on this phone, or "". */
    static String where(Context c) {
        SharedPreferences sp = TimelineService.sp(c);
        String place = sp.getString("awayPlace", ""), country = name(sp.getString("awayCountry", ""));
        return place + (place.isEmpty() || country.isEmpty() ? "" : ", ") + country;
    }

    /** Once a minute, while the Timeline records. */
    static synchronized void look(Context c, long now) {
        SharedPreferences sp = TimelineService.sp(c);
        String was = sp.getString("country", ""), home = sp.getString("homeCountry", "");
        Track k = Track.of(was);
        boolean moved = k.see(network(c), now);
        if (!k.text().equals(was)) sp.edit().putString("country", k.text()).apply();
        if (k.now.isEmpty()) return;
        // Home is the SIM card's country, or where you've been for two weeks without vacation mode.
        if (home.isEmpty() || !on(c) && !home.equals(k.now) && now - k.since > 14 * DAY) {
            String s = sim(c);
            home = home.isEmpty() && !s.isEmpty() ? s : k.now;
            sp.edit().putString("homeCountry", home).apply();
        }
        if (!moved || !on(c)) return;
        if (k.now.equals(home) && !sp.getBoolean("awayStay", false)) {
            set(c, false, "", "", k.since);
            welcomeBack(c);
            return;
        }
        if (!k.now.equals(sp.getString("awayCountry", ""))) // the town was in the country before
            sp.edit().putString("awayCountry", k.now).putString("awayPlace", "").apply();
        say(c, true, k.now, "", k.since, "moved");
    }

    // ---------- on and off ----------

    /** Switched here, or said where you are. It holds at once; the hub hears it when it can. */
    static synchronized void set(Context c, boolean on, String country, String place, long at) {
        SharedPreferences.Editor e = TimelineService.sp(c).edit().putBoolean("away", on).putLong("awaySet", System.currentTimeMillis());
        if (on) e.putString("awayCountry", country).putString("awayPlace", place);
        else e.remove("awayCountry").remove("awayPlace").remove("awayStay");
        e.apply();
        c.getSystemService(NotificationManager.class).cancel(TAG, 1);
        if (on) PlaceAsk.clear(c); // a question that's still there
        say(c, on, country, place, at, "");
    }

    /** What the hub says, in answer to something sent at a moment. What was switched here since goes first. */
    static synchronized void fromHub(Context c, boolean on, long asked) {
        SharedPreferences sp = TimelineService.sp(c);
        if (waiting(c) > 0 || asked <= sp.getLong("awaySet", 0) || on == on(c)) return;
        SharedPreferences.Editor e = sp.edit().putBoolean("away", on).remove("awayCountry").remove("awayPlace").remove("awayStay");
        e.apply();
        c.getSystemService(NotificationManager.class).cancel(TAG, 1);
        if (!on) return;
        PlaceAsk.clear(c);
        String here = Track.of(sp.getString("country", "")).now;
        if (!here.isEmpty()) say(c, true, here, "", System.currentTimeMillis(), "fill"); // for when the page didn't say where
    }

    // ---------- telling the hub ----------

    private static JSONArray list(Context c) {
        try { return new JSONArray(TimelineService.sp(c).getString("awaySay", "[]")); } catch (JSONException e) { return new JSONArray(); }
    }

    static int waiting(Context c) { return list(c).length(); }

    private static synchronized void say(Context c, boolean on, String country, String place, long at, String why) {
        try {
            JSONObject s = new JSONObject().put("on", on).put("country", country).put("place", place).put("at", at);
            if (!why.isEmpty()) s.put(why, true);
            JSONArray old = list(c), out = new JSONArray();
            for (int i = Math.max(0, old.length() - MOST + 1); i < old.length(); i++) out.put(old.opt(i));
            TimelineService.sp(c).edit().putString("awaySay", out.put(s).toString()).apply();
        } catch (JSONException ignored) { }
    }

    static void send(Context c) {
        Context app = c.getApplicationContext();
        Ui.IO.execute(() -> sendNow(app));
    }

    private static final Object SENDING = new Object();

    /** Sends what the hub hasn't heard, in order; what can't be sent now goes with the next points. */
    static boolean sendNow(Context c) {
        synchronized (SENDING) {
            while (true) {
                JSONObject s = list(c).optJSONObject(0);
                if (s == null) return true;
                try {
                    ClipClient.of(c).away(s);
                    TimelineService.sp(c).edit().remove("awayOldHub").apply();
                } catch (ClipClient.Refused e) {
                    if (e.status == 429 || e.status >= 500) return false;
                    if (e.status == 403 || e.status == 404) TimelineService.sp(c).edit().putBoolean("awayOldHub", true).apply(); // a hub from before this
                } catch (IOException e) {
                    return false;
                }
                drop(c, s);
            }
        }
    }

    private static synchronized void drop(Context c, JSONObject s) {
        JSONArray old = list(c), out = new JSONArray();
        boolean gone = false;
        for (int i = 0; i < old.length(); i++) {
            if (!gone && String.valueOf(old.opt(i)).equals(s.toString())) gone = true;
            else out.put(old.opt(i));
        }
        TimelineService.sp(c).edit().putString("awaySay", out.toString()).apply();
    }

    // ---------- back home ----------

    private static void welcomeBack(Context c) {
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        NotificationChannel ch = new NotificationChannel(CH, "Vacation mode", NotificationManager.IMPORTANCE_LOW);
        ch.setDescription("Says when vacation mode went off because you're back in your own country.");
        ch.setShowBadge(false);
        nm.createNotificationChannel(ch);
        PendingIntent open = PendingIntent.getActivity(c, 0, new Intent(c, TimelineActivity.class), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent keep = PendingIntent.getBroadcast(c, 0, new Intent(c, Keep.class), PendingIntent.FLAG_IMMUTABLE);
        nm.notify(TAG, 1, new Notification.Builder(c, CH)
                .setSmallIcon(R.drawable.ic_place)
                .setContentTitle("Welcome back")
                .setContentText("Vacation mode is off: you're asked about places again.")
                .setAutoCancel(true)
                .setContentIntent(open)
                .addAction(new Notification.Action.Builder(null, "Keep it on", keep).build())
                .build());
    }

    /** "Keep it on": a vacation in your own country, or near its border. */
    public static class Keep extends BroadcastReceiver {
        @Override
        public void onReceive(Context c, Intent i) {
            set(c, true, Track.of(TimelineService.sp(c).getString("country", "")).now, "", System.currentTimeMillis());
            TimelineService.sp(c).edit().putBoolean("awayStay", true).apply();
            PendingResult pr = goAsync();
            Context app = c.getApplicationContext();
            Ui.IO.execute(() -> {
                sendNow(app);
                if (pr != null) pr.finish();
            });
        }
    }
}
