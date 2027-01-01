package app.shelf.sync;

import android.app.Notification;
import android.content.Context;
import android.content.SharedPreferences;
import android.os.Process;
import android.service.notification.StatusBarNotification;
import android.text.TextUtils;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

final class NoticeFilter {
    static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences("local_notice_filters", Context.MODE_PRIVATE);
    }

    static JSONArray read(Context c, String key) {
        try { return new JSONArray(prefs(c).getString(key, "[]")); }
        catch (JSONException e) { return new JSONArray(); }
    }

    static boolean eligible(Context c, StatusBarNotification s) {
        return s != null && s.getNotification() != null && Process.myUserHandle().equals(s.getUser())
                && (!c.getPackageName().equals(s.getPackageName()) || ownSafe(s));
    }

    // Positive allowlist: these are local, noncritical UI notices. Mixed server alerts and all
    // other channels remain protected, even when the user selects all channels.
    static boolean ownSafe(StatusBarNotification s) {
        Notification n = s.getNotification();
        if (n == null || !s.isClearable() || (n.flags & (Notification.FLAG_ONGOING_EVENT |
                Notification.FLAG_FOREGROUND_SERVICE | Notification.FLAG_NO_CLEAR | Notification.FLAG_GROUP_SUMMARY)) != 0
                || (n.flags & Notification.FLAG_AUTO_CANCEL) == 0 || n.fullScreenIntent != null
                || n.category != null || n.extras == null) return false;
        String title = String.valueOf(n.extras.getCharSequence(Notification.EXTRA_TITLE));
        return (PhoneRoutines.CHANNEL.equals(n.getChannelId()) && "Phone routine".equals(title)
                    && (n.actions == null || n.actions.length == 0))
                || (Away.CH.equals(n.getChannelId()) && Away.TAG.equals(s.getTag()) && s.getId() == 1
                    && "Welcome back".equals(title));
    }

    static boolean matchesRule(Context c, StatusBarNotification s, JSONObject r) throws JSONException {
        if (!eligible(c, s)) return false;
        if (c.getPackageName().equals(s.getPackageName()) && !r.optBoolean("ownSafeOptIn", false)) return false;
        Notification n = s.getNotification();
        String phrase = r.getString("phrase");
        return NoticeRules.matches(r.getString("pkg"), r.getString("channel"), phrase,
                s.getPackageName(), n.getChannelId(), phrase.isEmpty() ? "" : text(n));
    }

    static String text(Notification n) {
        if (n.extras == null) return "";
        StringBuilder out = new StringBuilder();
        for (String key : new String[]{Notification.EXTRA_TITLE, Notification.EXTRA_TEXT,
                Notification.EXTRA_BIG_TEXT, Notification.EXTRA_SUB_TEXT}) {
            CharSequence part = n.extras.getCharSequence(key);
            if (!TextUtils.isEmpty(part)) out.append(part).append('\n');
        }
        CharSequence[] lines = n.extras.getCharSequenceArray(Notification.EXTRA_TEXT_LINES);
        if (lines != null) out.append(TextUtils.join("\n", lines));
        return out.toString().trim();
    }

    static void apply(CodeListener listener, StatusBarNotification s) {
        if (!eligible(listener, s) || !prefs(listener).contains("rules")) return;
        try {
            JSONArray rules = read(listener, "rules");
            Notification n = s.getNotification();
            for (int i = 0; i < rules.length(); i++) {
                JSONObject r = rules.getJSONObject(i);
                if (!matchesRule(listener, s, r)) continue;
                if (s.isClearable()) listener.cancelNotification(s.getKey());
                // Navigation disappearance is also the end-of-trip signal.
                else if (!listener.getPackageName().equals(s.getPackageName()) && !MapApps.known(s.getPackageName()) && !VelaTrips.VELA.equals(s.getPackageName()))
                    listener.snoozeNotification(s.getKey(), 15 * 60_000L);
                return;
            }
        } catch (RuntimeException | JSONException ignored) {
            // A malformed notification or Android refusal must not disconnect the listener.
        }
    }
}
