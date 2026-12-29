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
        return s != null && s.getNotification() != null && !c.getPackageName().equals(s.getPackageName())
                && Process.myUserHandle().equals(s.getUser());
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
                if (!s.getPackageName().equals(r.getString("pkg"))) continue;
                String phrase = r.getString("phrase");
                if (!NoticeRules.matches(r.getString("pkg"), r.getString("channel"), phrase,
                        s.getPackageName(), n.getChannelId(), phrase.isEmpty() ? "" : text(n))) continue;
                if (s.isClearable()) listener.cancelNotification(s.getKey());
                // Navigation disappearance is also the end-of-trip signal.
                else if (!MapApps.known(s.getPackageName()) && !VelaTrips.VELA.equals(s.getPackageName()))
                    listener.snoozeNotification(s.getKey(), 15 * 60_000L);
                return;
            }
        } catch (RuntimeException | JSONException ignored) {
            // A malformed notification or Android refusal must not disconnect the listener.
        }
    }
}
