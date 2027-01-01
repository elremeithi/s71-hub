package app.shelf.sync;

import android.app.Notification;
import android.content.Context;
import android.content.Intent;
import android.provider.Settings;

import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = {26, 34})
public class BackgroundNoticeTest {
    @Test public void ongoingUsesChannelSettingsWithoutStoppingTheService() {
        Context c = RuntimeEnvironment.getApplication();
        Notification progress = new BackgroundNotice(c, SyncWorker.CH_PROGRESS).setSmallIcon(R.drawable.ic_notify).build();
        Notification location = new BackgroundNotice(c, TimelineService.CH).setSmallIcon(R.drawable.ic_place).build();
        for (Notification n : new Notification[] {progress, location}) {
            assertTrue((n.flags & Notification.FLAG_ONGOING_EVENT) != 0);
            assertTrue((n.flags & Notification.FLAG_NO_CLEAR) != 0);
            assertTrue((n.flags & Notification.FLAG_ONLY_ALERT_ONCE) != 0);
            assertEquals(ServiceNoticeSettings.known(n.getChannelId()) ? "Notification settings" : "Dismiss", n.actions[0].title);
            Intent settings = shadowOf(n.actions[0].actionIntent).getSavedIntent();
            assertEquals(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS, settings.getAction());
            assertEquals(c.getPackageName(), settings.getStringExtra(Settings.EXTRA_APP_PACKAGE));
            assertEquals(n.getChannelId(), settings.getStringExtra(Settings.EXTRA_CHANNEL_ID));
        }
    }
}
