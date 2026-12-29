package app.shelf.sync;

import android.accessibilityservice.AccessibilityService;
import android.text.TextUtils;
import android.view.accessibility.AccessibilityEvent;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** Notification events only. No window access, gestures, polling or network. */
public final class ToastHistory extends AccessibilityService {
    static volatile boolean connected;

    @Override protected void onServiceConnected() { connected = true; }
    @Override public void onDestroy() { connected = false; super.onDestroy(); }
    @Override public void onInterrupt() { }

    @Override public void onAccessibilityEvent(AccessibilityEvent event) {
        if (event.getEventType() != AccessibilityEvent.TYPE_NOTIFICATION_STATE_CHANGED
                || !TextUtils.equals(event.getClassName(), "android.widget.Toast")
                || event.getPackageName() == null || event.isPassword()) return;
        String pkg = event.getPackageName().toString();
        if (pkg.equals(getPackageName()) || pkg.isEmpty()) return;
        String text = TextUtils.join(" ", event.getText()).trim();
        if (text.isEmpty()) return;
        if (text.length() > 512) text = text.substring(0, 512);
        try {
            JSONArray old = NoticeFilter.read(this, "history");
            JSONArray next = new JSONArray().put(new JSONObject().put("pkg", pkg)
                    .put("text", text).put("time", System.currentTimeMillis()));
            for (int i = 0; i < old.length() && next.length() < 40; i++) {
                JSONObject entry = old.optJSONObject(i);
                if (entry != null && !(pkg.equals(entry.optString("pkg")) && text.equals(entry.optString("text"))))
                    next.put(entry);
            }
            NoticeFilter.prefs(this).edit().putString("history", next.toString()).apply();
        } catch (JSONException ignored) { }
    }
}
