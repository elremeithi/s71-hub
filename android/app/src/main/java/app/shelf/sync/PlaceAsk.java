package app.shelf.sync;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Handler;
import android.os.Looper;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.util.Calendar;
import java.util.TimeZone;

/**
 * "Are you at The Bean?": after ten minutes at one spot (TimelineService notices them), the hub is
 * asked which places are there, and a notification asks about the likeliest. Yes and Somewhere else
 * go to the hub's Timeline. No answer sends nothing: the hub then picks a name by itself.
 *
 * The hub tells the phone only public names near the point it sends, and nothing about places you
 * have saved or answers you gave, so a lost phone gives none of that away. That's why the phone
 * keeps its own short list of spots it asked about, to leave you alone there.
 */
final class PlaceAsk {
    private PlaceAsk() { }

    static final String CH = "places", TAG = "place"; // with a tag, its number can't meet another notification's
    static final int ID = 1;
    static final float REACH = 100;   // metres: a stay, as on the hub
    static final float SAME = 60;     // metres: the same spot as before
    private static final long HOUR = 60 * 60_000L, DAY = 24 * HOUR;
    private static final int MOST_SPOTS = 500, MOST_ANSWERS = 200;

    // what happened at a spot
    static final String ASKED = "asked", SAID = "said", GONE = "gone", NONE = "none", NEVER = "never";

    static boolean on(Context c) { return TimelineService.sp(c).getBoolean("askPlace", true); }

    /** How long a stay is before it's worth a question. The test on a phone makes it shorter. */
    static long after(Context c) { return Math.max(1, TimelineService.sp(c).getInt("askAfter", 10)) * 60_000L; }

    /** Nobody wants to be asked at this hour. */
    static boolean night(long now, TimeZone tz) {
        Calendar k = Calendar.getInstance(tz);
        k.setTimeInMillis(now);
        return k.get(Calendar.HOUR_OF_DAY) < 7;
    }

    static boolean allowed(Context c) {
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        if (!nm.areNotificationsEnabled()) return false;
        NotificationChannel ch = nm.getNotificationChannel(CH);
        return ch == null || ch.getImportance() != NotificationManager.IMPORTANCE_NONE;
    }

    // ---------- a stay that's going on ----------

    static final class Stay {
        final long from;
        long to;                 // its last point
        double lat, lon;         // where: the exact points count more
        private double sum;
        private int n;
        boolean done;            // asked, or not worth asking
        int looks, tries;
        long next;               // not before

        Stay(long t, double lat, double lon, float acc) {
            from = t;
            take(t, lat, lon, acc);
        }

        /** Counts a point in; false when it's somewhere else, which ends the stay. */
        boolean take(long t, double la, double lo, float acc) {
            if (acc > 200) return true; // says nothing either way
            if (n > 0 && metres(lat, lon, la, lo) > Math.max(REACH, acc)) return false;
            double w = 1 / Math.pow(Math.max(5, acc), 2);
            sum += w;
            lat += (la - lat) * w / sum;
            lon += (lo - lon) * w / sum;
            n++;
            to = Math.max(to, t);
            return true;
        }

        float acc() { return n == 0 ? 200 : (float) Math.sqrt(n / sum); }

        /** The middle of what's known of it, which is inside the stay whatever the hub makes of its ends. */
        long at() { return from + (to - from) / 2; }
    }

    static double metres(double la1, double lo1, double la2, double lo2) {
        double x = Math.toRadians(lo2 - lo1) * Math.cos(Math.toRadians((la1 + la2) / 2)), y = Math.toRadians(la2 - la1);
        return Math.sqrt(x * x + y * y) * 6_371_000;
    }

    // ---------- where it asked before ----------

    private static JSONArray list(SharedPreferences sp, String key) {
        try { return new JSONArray(sp.getString(key, "[]")); } catch (JSONException e) { return new JSONArray(); }
    }

    /** Whether to leave you alone at this spot, from what happened there before. */
    static boolean quiet(JSONArray spots, double lat, double lon, long now) {
        for (int i = 0; i < spots.length(); i++) {
            JSONObject s = spots.optJSONObject(i);
            if (s == null) continue;
            double d = metres(lat, lon, s.optDouble("lat"), s.optDouble("lon"));
            long age = now - s.optLong("t");
            String k = s.optString("k");
            if (d <= REACH && (k.equals(NEVER) || k.equals(NONE) && age < 180 * DAY)) return true;
            if (d > SAME) continue;
            if (k.equals(SAID) && age < 30 * DAY) return true;                            // the hub goes by that answer
            if (k.equals(GONE) && age < (s.optInt("n") >= 2 ? 90 * DAY : DAY)) return true; // cleared twice is an answer too
            if (k.equals(ASKED) && age < 3 * HOUR) return true;
        }
        return false;
    }

    static boolean quiet(Context c, double lat, double lon, long now) { return quiet(list(TimelineService.sp(c), "askSpots"), lat, lon, now); }

    static synchronized void remember(Context c, double lat, double lon, String what, long now) {
        JSONArray old = list(TimelineService.sp(c), "askSpots"), out = new JSONArray();
        int cleared = 0;
        for (int i = Math.max(0, old.length() - MOST_SPOTS + 1); i < old.length(); i++) {
            JSONObject s = old.optJSONObject(i);
            if (s == null) continue;
            if (metres(lat, lon, s.optDouble("lat"), s.optDouble("lon")) <= SAME) cleared = Math.max(cleared, s.optInt("n"));
            else out.put(s);
        }
        try {
            out.put(new JSONObject().put("lat", lat).put("lon", lon).put("k", what).put("t", now)
                    .put("n", what.equals(GONE) ? cleared + 1 : what.equals(ASKED) ? cleared : 0));
        } catch (JSONException ignored) { }
        TimelineService.sp(c).edit().putString("askSpots", out.toString()).apply();
    }

    static int spots(Context c) { return list(TimelineService.sp(c), "askSpots").length(); }

    static synchronized void forget(Context c) { TimelineService.sp(c).edit().remove("askSpots").apply(); }

    // ---------- the question ----------

    /**
     * Asks the hub what's there, and then you. True when that's settled: asked, or nothing there is
     * likely enough. Throws when the hub can't be reached.
     */
    static boolean ask(Context c, Stay s, long now) throws IOException {
        JSONObject r;
        long asked = System.currentTimeMillis();
        try {
            r = ClipClient.of(c).near(s.lat, s.lon, s.acc(), s.from, now);
        } catch (ClipClient.Refused e) {
            if (e.status == 403 || e.status == 404) { // a hub from before this
                TimelineService.sp(c).edit().putBoolean("askOldHub", true).apply();
                return true;
            }
            throw e;
        }
        TimelineService.sp(c).edit().remove("askOldHub").apply();
        if (r.has("away")) Away.fromHub(c, r.optBoolean("away"), asked);
        if (Away.on(c)) return true;
        JSONArray names = r.optJSONArray("names");
        if (!r.optBoolean("likely") || names == null || names.length() == 0) return true;
        try {
            show(c, new JSONObject().put("at", s.at()).put("lat", s.lat).put("lon", s.lon).put("names", names));
        } catch (JSONException e) {
            return true;
        }
        remember(c, s.lat, s.lon, ASKED, now);
        return true;
    }

    static void channel(Context c) {
        NotificationChannel ch = new NotificationChannel(CH, "Which place am I at?", NotificationManager.IMPORTANCE_HIGH);
        ch.setDescription("Asks about the place you're at, for your Timeline. It pops up without a sound.");
        ch.setSound(null, null);
        ch.enableVibration(false);
        ch.setShowBadge(false);
        c.getSystemService(NotificationManager.class).createNotificationChannel(ch);
    }

    static String capital(String s) { return s.isEmpty() ? s : s.substring(0, 1).toUpperCase() + s.substring(1); }

    /** With shops side by side the first is only a little likelier than the next two. */
    private static String others(JSONArray names) {
        String a = names.length() > 1 ? names.optJSONObject(1).optString("name") : "", b = names.length() > 2 ? names.optJSONObject(2).optString("name") : "";
        return a.isEmpty() ? "" : "Could also be " + a + (b.isEmpty() ? "" : " or " + b) + ". ";
    }

    static void show(Context c, JSONObject ask) {
        channel(c);
        JSONObject best = ask.optJSONArray("names").optJSONObject(0);
        String kind = capital(best.optString("kind")), or = best.optInt("sure") >= 50 ? "" : others(ask.optJSONArray("names"));
        String text = (kind.isEmpty() ? "" : kind + ". ") + or + "Without an answer, RaidPilot picks the likeliest name by itself.";
        Intent open = new Intent(c, PlaceActivity.class).putExtra("ask", ask.toString()).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TOP);
        PendingIntent more = PendingIntent.getActivity(c, 0, open, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        Notification locked = new Notification.Builder(c, CH).setSmallIcon(R.drawable.ic_place).setContentTitle("Which place are you at?").build();
        Notification n = new Notification.Builder(c, CH)
                .setSmallIcon(R.drawable.ic_place)
                .setContentTitle("Are you at " + best.optString("name") + "?")
                .setContentText(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setCategory(Notification.CATEGORY_RECOMMENDATION)
                .setVisibility(Notification.VISIBILITY_PRIVATE).setPublicVersion(locked) // not on a locked screen
                .setAutoCancel(true).setTimeoutAfter(6 * HOUR)
                .setContentIntent(more).setDeleteIntent(tapped(c, ask, GONE, 1))
                .addAction(new Notification.Action.Builder(null, "Yes", tapped(c, ask, SAID, 2)).build())
                .addAction(new Notification.Action.Builder(null, "Somewhere else", more).build())
                .addAction(new Notification.Action.Builder(null, "Don't ask here", tapped(c, ask, NEVER, 3)).build())
                .build();
        c.getSystemService(NotificationManager.class).notify(TAG, ID, n);
    }

    static void clear(Context c) { c.getSystemService(NotificationManager.class).cancel(TAG, ID); }

    private static PendingIntent tapped(Context c, JSONObject ask, String what, int n) {
        return PendingIntent.getBroadcast(c, n, new Intent(c, Tapped.class).putExtra("ask", ask.toString()).putExtra("what", what),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    /** Yes and Don't ask here on the notification, and clearing it. */
    public static class Tapped extends BroadcastReceiver {
        @Override
        public void onReceive(Context c, Intent i) {
            JSONObject ask;
            try { ask = new JSONObject(i.getStringExtra("ask")); } catch (Exception e) { return; }
            String what = String.valueOf(i.getStringExtra("what"));
            if (!what.equals(SAID)) {
                remember(c, ask.optDouble("lat"), ask.optDouble("lon"), what.equals(NEVER) ? NEVER : GONE, System.currentTimeMillis());
                if (what.equals(NEVER)) clear(c);
                return;
            }
            JSONArray names = ask.optJSONArray("names");
            if (names == null || names.length() == 0) return;
            say(c, ask, names.optJSONObject(0));
            PendingResult pr = goAsync();
            send(c, pr::finish);
        }
    }

    // ---------- the answer ----------

    /** Keeps an answer, to be sent: one of the names, one of your own, or null for not a place. */
    static synchronized void say(Context c, JSONObject ask, JSONObject name) {
        clear(c);
        double lat = ask.optDouble("lat"), lon = ask.optDouble("lon");
        remember(c, lat, lon, name == null ? NONE : SAID, System.currentTimeMillis());
        try {
            JSONObject a = new JSONObject().put("at", ask.optLong("at")).put("lat", lat).put("lon", lon);
            if (name == null) {
                a.put("none", true);
            } else {
                a.put("name", name.optString("name"));
                if (name.has("kind")) a.put("kind", name.optString("kind"));
                if (name.has("lat")) a.put("plat", name.optDouble("lat")).put("plon", name.optDouble("lon"));
            }
            SharedPreferences sp = TimelineService.sp(c);
            JSONArray old = list(sp, "askAnswers"), out = new JSONArray();
            for (int i = Math.max(0, old.length() - MOST_ANSWERS + 1); i < old.length(); i++) out.put(old.opt(i));
            sp.edit().putString("askAnswers", out.put(a).toString()).apply();
        } catch (JSONException ignored) { }
    }

    static int waiting(Context c) { return list(TimelineService.sp(c), "askAnswers").length(); }

    /** Sends the answers that wait; what can't be sent now goes with the next points. */
    static void send(Context c, Runnable then) {
        Context app = c.getApplicationContext();
        Ui.IO.execute(() -> {
            String err = sendNow(app);
            if (then == null) return;
            if (err != null) new Handler(Looper.getMainLooper()).post(() -> Toast.makeText(app, err, Toast.LENGTH_LONG).show());
            then.run();
        });
    }

    private static final Object SENDING = new Object();

    /** What to say if it didn't work, or null. */
    static String sendNow(Context c) {
        synchronized (SENDING) {
            while (true) {
                JSONObject a = list(TimelineService.sp(c), "askAnswers").optJSONObject(0);
                if (a == null) return null;
                String err = null;
                try {
                    ClipClient.of(c).placeAnswer(a);
                } catch (ClipClient.Refused e) {
                    if (e.status == 429 || e.status >= 500) return "Your answer is sent later: " + e.getMessage();
                    err = "The hub didn't take that answer: " + e.getMessage(); // and never will
                } catch (IOException e) {
                    return "No connection to the hub: your answer is sent later";
                }
                drop(c, a);
                if (err != null) return err;
            }
        }
    }

    private static synchronized void drop(Context c, JSONObject a) {
        SharedPreferences sp = TimelineService.sp(c);
        JSONArray old = list(sp, "askAnswers"), out = new JSONArray();
        boolean gone = false;
        for (int i = 0; i < old.length(); i++) {
            if (!gone && String.valueOf(old.opt(i)).equals(a.toString())) gone = true;
            else out.put(old.opt(i));
        }
        sp.edit().putString("askAnswers", out.toString()).apply();
    }
}
