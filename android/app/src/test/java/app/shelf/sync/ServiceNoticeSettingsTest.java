package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.provider.Settings;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;
import static app.shelf.sync.Release314Test.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class ServiceNoticeSettingsTest {
    Context c;
    NotificationManager nm;
    @Before public void setup(){
        c=RuntimeEnvironment.getApplication();
        nm=c.getSystemService(NotificationManager.class);
        shadowOf(nm).setNotificationsEnabled(true);
    }
    @Test public void actualMenuAndThreeSettingsIntentsDoNotChangeChannels(){
        for(String ch:ServiceNoticeSettings.CHANNELS) nm.createNotificationChannel(new NotificationChannel(ch,ch,NotificationManager.IMPORTANCE_LOW));
        nm.createNotificationChannel(new NotificationChannel(Critical.CHANNEL,"Critical",NotificationManager.IMPORTANCE_HIGH));
        nm.createNotificationChannel(new NotificationChannel(ClipService.CH_CODES,"Codes",NotificationManager.IMPORTANCE_HIGH));
        BrowseActivity b=menu();
        tap(b,"Notifications & toasts");
        Intent entry=shadowOf(b).getNextStartedActivity();
        assertEquals(NoticeActivity.class.getName(),entry.getComponent().getClassName());
        NoticeActivity a=Robolectric.buildActivity(NoticeActivity.class,entry).setup().get();
        for(int i=0;i<ServiceNoticeSettings.CHANNELS.length;i++){
            String ch=ServiceNoticeSettings.CHANNELS[i];
            tap(a,ServiceNoticeSettings.NAMES[i]+" · Quiet channel");
            Intent intent=shadowOf(a).getNextStartedActivity();
            assertEquals(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS,intent.getAction());
            assertEquals(c.getPackageName(),intent.getStringExtra(Settings.EXTRA_APP_PACKAGE));
            assertEquals(ch,intent.getStringExtra(Settings.EXTRA_CHANNEL_ID));
            assertEquals(NotificationManager.IMPORTANCE_LOW,nm.getNotificationChannel(ch).getImportance());
        }
        assertEquals(NotificationManager.IMPORTANCE_HIGH,nm.getNotificationChannel(Critical.CHANNEL).getImportance());
        assertEquals(NotificationManager.IMPORTANCE_HIGH,nm.getNotificationChannel(ClipService.CH_CODES).getImportance());
        assertFalse(NoticeFilter.prefs(c).contains("rules"));
    }
    @Test public void missingChannelNoBroadSettingsOrCreation(){
        NoticeActivity a=Robolectric.buildActivity(NoticeActivity.class).setup().get();
        tap(a,"Keeping WireGuard on · Not created yet");
        assertNull(shadowOf(a).getNextStartedActivity());
        assertNull(nm.getNotificationChannel(WireguardService.CH));
        for(String id:new String[]{Critical.CHANNEL,ClipService.CH_CODES,ClipService.CH_ITEMS,Alerts.CH_LOUD,Alerts.CH_QUIET,"unknown"}){
            assertFalse(ServiceNoticeSettings.known(id));
            try{ServiceNoticeSettings.intent(c,id);fail("Protected channel");}catch(IllegalArgumentException expected){}
        }
    }
    @Test public void timelineOffRemainsBlockedAndServiceActionsGoOnlyToChannel(){
        nm.createNotificationChannel(new NotificationChannel(TimelineService.CH,"Timeline",NotificationManager.IMPORTANCE_NONE));
        assertFalse(TimelineBoundary.visible(c));
        assertEquals("Channel off",ServiceNoticeSettings.status(c,TimelineService.CH));
        for(String ch:ServiceNoticeSettings.CHANNELS){
            Notification n=new BackgroundNotice(c,ch).setSmallIcon(R.drawable.ic_bell).build();
            assertTrue((n.flags & Notification.FLAG_ONGOING_EVENT)!=0);
            assertTrue((n.flags & Notification.FLAG_NO_CLEAR)!=0);
            assertEquals("Notification settings",n.actions[0].title);
            Intent i=shadowOf(n.actions[0].actionIntent).getSavedIntent();
            assertEquals(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS,i.getAction());
            assertEquals(ch,i.getStringExtra(Settings.EXTRA_CHANNEL_ID));
        }
    }
}
