package app.shelf.sync;

import android.app.Notification;
import android.app.NotificationChannel;
import android.os.Process;
import android.service.notification.StatusBarNotification;
import android.app.NotificationManager;
import android.content.Context;
import android.content.Intent;
import android.provider.Settings;

/** User-controlled settings for only the three service-status notification channels. */
final class ServiceNoticeSettings {
    private ServiceNoticeSettings() {}
    static final String[] CHANNELS = {TimelineService.CH, WireguardService.CH, ClipService.CH_SERVICE};
    static final String[] NAMES = {"Timeline recording", "Keeping WireGuard on", "Clipboard sync is on"};

    static boolean known(String channel) {
        for (String id : CHANNELS) if (id.equals(channel)) return true;
        return false;
    }

    static int serviceIndex(Context c, StatusBarNotification s) {
        if (s == null || !c.getPackageName().equals(s.getPackageName()) || !Process.myUserHandle().equals(s.getUser())
                || s.getTag() != null || s.getNotification() == null) return -1;
        Notification n = s.getNotification();
        if ((n.flags & (Notification.FLAG_ONGOING_EVENT | Notification.FLAG_FOREGROUND_SERVICE)) == 0) return -1;
        int[] ids = {TimelineService.ID, WireguardService.ID, ClipService.ID_SERVICE};
        for (int i = 0; i < CHANNELS.length; i++)
            if (ids[i] == s.getId() && CHANNELS[i].equals(n.getChannelId())) return i;
        return -1;
    }

    static Intent intent(Context c, String channel) {
        if (!known(channel)) throw new IllegalArgumentException("Not a background service status channel");
        return new Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
                .putExtra(Settings.EXTRA_APP_PACKAGE, c.getPackageName())
                .putExtra(Settings.EXTRA_CHANNEL_ID, channel);
    }

    static NotificationChannel channel(Context c, String id) {
        if (!known(id)) return null;
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        return nm == null ? null : nm.getNotificationChannel(id);
    }

    static String status(Context c, String id) {
        NotificationChannel ch = channel(c, id);
        if (ch == null) return "Not created yet";
        if (ch.getImportance() == NotificationManager.IMPORTANCE_NONE) return "Channel off";
        if (ch.getImportance() <= NotificationManager.IMPORTANCE_LOW) return "Quiet channel";
        return "Channel on";
    }
}
