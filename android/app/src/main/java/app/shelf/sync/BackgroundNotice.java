package app.shelf.sync;

import android.app.Notification;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.provider.Settings;

/** The system owns foreground notification visibility. Silencing a channel leaves the work running. */
final class BackgroundNotice extends Notification.Builder {
    BackgroundNotice(Context c, String channel) {
        super(c, channel);
        Intent settings = new Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
                .putExtra(Settings.EXTRA_APP_PACKAGE, c.getPackageName())
                .putExtra(Settings.EXTRA_CHANNEL_ID, channel);
        PendingIntent open = PendingIntent.getActivity(c, channel.hashCode(), settings,
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        setOngoing(true);
        setOnlyAlertOnce(true);
        addAction(new Notification.Action.Builder(null, ServiceNoticeSettings.known(channel) ? "Notification settings" : "Dismiss", open).build());
    }

    @Override public Notification build() {
        Notification notice = super.build();
        notice.flags |= Notification.FLAG_NO_CLEAR;
        return notice;
    }
}
