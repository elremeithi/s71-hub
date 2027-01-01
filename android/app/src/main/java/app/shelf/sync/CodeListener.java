package app.shelf.sync;

import android.app.Notification;
import android.app.PendingIntent;
import android.content.ComponentName;
import android.content.res.Resources;
import android.os.Build;
import android.os.Bundle;
import android.os.Parcelable;
import android.os.SystemClock;
import android.service.notification.NotificationListenerService;
import android.service.notification.StatusBarNotification;
import android.util.Log;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Reads new notifications (text messages, emails, bank and app sign-in alerts) for one-time codes:
 * the code goes on this phone's clipboard, and to the hub, so it pops up on the PC at once.
 * Notifications without a code never leave the phone. When Vela Maps' own one goes away, a drive
 * ended (VelaTrips). It runs only after you allow notification access for RaidPilot.
 */
public class CodeListener extends NotificationListenerService {
    private static volatile CodeListener live;

    static StatusBarNotification[] currentNotices() {
        CodeListener l = live;
        if (l != null) try {
            StatusBarNotification[] all = l.getActiveNotifications();
            if (all != null) return all;
        } catch (RuntimeException ignored) { }
        return new StatusBarNotification[0];
    }

    static void applyRules() {
        CodeListener l = live;
        if (l != null) for (StatusBarNotification s : currentNotices()) NoticeFilter.apply(l, s);
    }

    static boolean connected() { return live != null; }

    @Override
    public void onNotificationPosted(StatusBarNotification sbn, RankingMap ranks) {
        if (sbn == null) return;
        if (getPackageName().equals(sbn.getPackageName())) { NoticeFilter.apply(this, sbn); return; }
        Notification n = sbn.getNotification();
        if (n == null) return;
        if (lasting(n)) MapApps.notified(sbn.getPackageName(), true);
        look(sbn, ranks);
        NoticeFilter.apply(this, sbn);
    }

    @Override
    public void onNotificationRemoved(StatusBarNotification sbn) {
        if (sbn == null || getPackageName().equals(sbn.getPackageName()) || sbn.getNotification() == null || !lasting(sbn.getNotification())) return;
        MapApps.notified(sbn.getPackageName(), false);
        if (VelaTrips.VELA.equals(sbn.getPackageName())) VelaTrips.ended(this);
    }

    private static boolean lasting(Notification n) { return (n.flags & (Notification.FLAG_ONGOING_EVENT | Notification.FLAG_FOREGROUND_SERVICE)) != 0; }

    @Override
    public void onListenerConnected() {
        live = this;
        Log.i(ClipService.TAG, "notifications: connected");
        if (Codes.ready(this)) Codes.works(this);
        try {
            RankingMap ranks = getCurrentRanking();
            for (StatusBarNotification s : getActiveNotifications()) {
                if (s.getNotification() == null) continue;
                if (getPackageName().equals(s.getPackageName())) { NoticeFilter.apply(this, s); continue; }
                if (lasting(s.getNotification())) MapApps.notified(s.getPackageName(), true);
                // one that came while it wasn't connected
                if (System.currentTimeMillis() - s.getPostTime() < 3 * 60_000) look(s, ranks);
                NoticeFilter.apply(this, s);
            }
        } catch (Exception ignored) { } // Android can refuse while it's still connecting
    }

    @Override
    public void onListenerDisconnected() {
        live = null;
        Log.i(ClipService.TAG, "notifications: disconnected");
        MapApps.forget();
        // Android can unbind a listener (after an update, or to save memory): ask to come back.
        requestRebind(new ComponentName(this, CodeListener.class));
    }

    @Override
    public void onDestroy() {
        if (live == this) live = null;
        super.onDestroy();
    }

    // ---------- looking for a code ----------

    /** Codes already dealt with: an app can post the same message again hours later. */
    private static final Map<String, Boolean> seen = new LinkedHashMap<String, Boolean>() {
        @Override protected boolean removeEldestEntry(Map.Entry<String, Boolean> e) { return size() > 200; }
    };

    private void look(StatusBarNotification sbn, RankingMap ranks) {
        Notification n = sbn.getNotification();
        if ((n.flags & Notification.FLAG_GROUP_SUMMARY) != 0 || Notification.CATEGORY_TRANSPORT.equals(n.category) || Notification.CATEGORY_PROGRESS.equals(n.category)) return;
        String key = sbn.getKey(), pkg = sbn.getPackageName();
        boolean test = Codes.TEST_TAG.equals(sbn.getTag()) && "com.android.shell".equals(pkg);
        Message m = messageOf(n);
        List<String> hints = hints(sbn, ranks);
        if (hidden(m.text, hints) && ClipWatch.shizukuAllowed()) { // Android blacked it out: Shizuku can still read it
            Ui.URGENT.execute(() -> {
                try {
                    StringBuilder dump = new StringBuilder();
                    PrivacyActivity.ask("dumpsys notification --noredact", l -> dump.append(l).append('\n'));
                    Message full = NotificationDump.find(dump.toString(), key);
                    if (full != null) found(sbn, key, full, new ArrayList<>(), test);
                } catch (Exception e) {
                    Log.w(ClipService.TAG, "reading a hidden notification: " + e);
                }
            });
            return;
        }
        found(sbn, key, m, hints, test);
    }

    private void found(StatusBarNotification sbn, String key, Message m, List<String> hints, boolean test) {
        if (m.text.isEmpty()) return;
        String code = CodeSender.find(this, m.text, hints);
        if (code.isEmpty()) return;
        if (test) { Codes.testCame = SystemClock.elapsedRealtime(); cancel(key); return; }
        long at = m.at > 0 ? m.at : sbn.getNotification().when;
        if (at > 0 && System.currentTimeMillis() - at > 15 * 60_000 && System.currentTimeMillis() - at < 365L * 24 * 3600_000) return; // an old message shown again
        synchronized (seen) { if (seen.put((key + '\n' + code + '\n' + at).hashCode() + ":" + code.length(), true) != null) return; }
        if (!CodeSender.arrived(this, code, m.text, sbn.getPackageName(), name(sbn.getPackageName()), m.sender, m.legacySender)) return;
        if (Codes.read(this)) markRead(sbn.getNotification());
        if (Codes.dismiss(this)) cancel(key);
    }

    private void cancel(String key) { try { cancelNotification(key); } catch (Exception ignored) { } }

    private String name(String pkg) {
        try { return getPackageManager().getApplicationLabel(getPackageManager().getApplicationInfo(pkg, 0)).toString(); } catch (Exception e) { return pkg; }
    }

    /** Messaging and mail apps give Android a "Mark as read" button: presses it. */
    private static void markRead(Notification n) {
        if (n.actions == null || Build.VERSION.SDK_INT < 28) return;
        for (Notification.Action a : n.actions) {
            if (a == null || a.actionIntent == null || a.getSemanticAction() != Notification.Action.SEMANTIC_ACTION_MARK_AS_READ) continue;
            try { a.actionIntent.send(); } catch (PendingIntent.CanceledException ignored) { }
            return;
        }
    }

    /** What the notification's own buttons, and the ones Android adds, offer to copy: "Copy 482913". */
    private static List<String> hints(StatusBarNotification sbn, RankingMap ranks) {
        List<String> out = new ArrayList<>();
        Notification.Action[] own = sbn.getNotification().actions;
        if (own != null) for (Notification.Action a : own) if (a != null && a.title != null) out.add(a.title.toString());
        if (Build.VERSION.SDK_INT >= 29 && ranks != null) {
            Ranking r = new Ranking();
            if (ranks.getRanking(sbn.getKey(), r)) for (Notification.Action a : r.getSmartActions()) if (a != null && a.title != null) out.add(a.title.toString());
        }
        return out;
    }

    private static String hiddenText;

    /** Android 15 and later write "Sensitive notification content hidden" in place of the message. */
    private static boolean hidden(String text, List<String> hints) {
        if (Build.VERSION.SDK_INT < 35) return false;
        if (hiddenText == null) {
            Resources r = Resources.getSystem();
            int id = r.getIdentifier("redacted_notification_message", "string", "android");
            hiddenText = id == 0 ? "" : r.getString(id);
        }
        return !hiddenText.isEmpty() && text.contains(hiddenText);
    }

    // ---------- its text ----------

    static final class Message {
        String text = "", sender = "", legacySender = "";
        long at; // when it was written, 0 if that isn't said
    }

    static String textOf(Notification n) { return messageOf(n).text; }

    /** The notification's title and text, as one message; of a conversation only the newest message. */
    static Message messageOf(Notification n) {
        Message m = new Message();
        Bundle x = n.extras;
        if (x == null) return m;
        StringBuilder b = new StringBuilder();
        CharSequence title = x.getCharSequence(Notification.EXTRA_TITLE);
        m.sender = title == null ? "" : title.toString().trim();
        m.legacySender = m.sender;
        String newest = null;
        try {
            Parcelable[] all = x.getParcelableArray(Notification.EXTRA_MESSAGES);
            if (all != null && all.length > 0 && all[all.length - 1] instanceof Bundle) {
                Bundle last = (Bundle) all[all.length - 1];
                CharSequence t = last.getCharSequence("text");
                if (t != null && !t.toString().trim().isEmpty()) {
                    newest = t.toString().trim();
                    m.at = last.getLong("time");
                    // A conversation title may be a group name rather than the actual sender.
                    if (Build.VERSION.SDK_INT >= 28) {
                        android.app.Person person = last.getParcelable("sender_person");
                        if (person != null && person.getName() != null)
                            m.sender = person.getName().toString().trim();
                        else if (last.getCharSequence("sender") != null)
                            m.sender = last.getCharSequence("sender").toString().trim();
                    }

                }
            }
        } catch (RuntimeException ignored) { } // an app's own idea of a message
        CharSequence[] lines = x.getCharSequenceArray(Notification.EXTRA_TEXT_LINES); // an inbox-style message list: the newest line
        if (words(m.sender)) add(b, m.sender); // a number as the sender says nothing about the code
        if (newest != null) add(b, newest);
        else {
            add(b, x.getCharSequence(Notification.EXTRA_BIG_TEXT));
            add(b, x.getCharSequence(Notification.EXTRA_TEXT));
            if (lines != null && lines.length > 0) add(b, lines[lines.length - 1]);
        }
        String s = b.toString();
        m.text = s.length() > 4000 ? s.substring(0, 4000) : s;
        return m;
    }

    /** Whether a sender is a name rather than a number: "AD-BANK", not "8829" or "+971 50 123 4567". */
    static boolean words(String s) {
        int letters = 0;
        for (int i = 0; i < s.length(); i++) if (Character.isLetter(s.charAt(i))) letters++;
        return letters > 1;
    }

    private static void add(StringBuilder b, CharSequence v) {
        String s = v == null ? "" : v.toString().trim();
        if (s.isEmpty() || b.indexOf(s) >= 0) return;
        if (b.length() > 0) b.append('\n');
        b.append(s);
    }
}
