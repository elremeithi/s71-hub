package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.os.Process;
import android.provider.Settings;
import android.service.notification.StatusBarNotification;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;
import static app.shelf.sync.Release314Test.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class SameHiderServiceRowsTest {
    Context c;
    NotificationManager nm;
    final int[] ids={TimelineService.ID,WireguardService.ID,ClipService.ID_SERVICE};
    @Before public void setup(){
        c=RuntimeEnvironment.getApplication();
        shadowOf((Application)c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        nm=c.getSystemService(NotificationManager.class);
        shadowOf(nm).setNotificationsEnabled(true);
    }
    Notification status(String ch){return new BackgroundNotice(c,ch).setSmallIcon(R.drawable.ic_bell).setContentTitle("Fixture service").build();}
    void configure(){for(String ch:ServiceNoticeSettings.CHANNELS) nm.createNotificationChannel(new NotificationChannel(ch,ch,NotificationManager.IMPORTANCE_LOW));}
    @Test public void currentOwnServicesShowExactAndroidCategoryActionsAndNoRule(){
        configure();
        for(int j=0;j<ids.length;j++)nm.notify(ids[j],status(ServiceNoticeSettings.CHANNELS[j]));
        var controller=Robolectric.buildActivity(NoticeActivity.class).setup();
        NoticeActivity a=controller.get();
        for(int j=0;j<ids.length;j++){
            String ch=ServiceNoticeSettings.CHANNELS[j];
            String label=(j==0?"Keep visible to record · ":"Use Android category settings · ")+ServiceNoticeSettings.NAMES[j];
            assertNotNull(find(a.findViewById(android.R.id.content),ServiceNoticeSettings.NAMES[j]+"\n"+c.getPackageName()+" · "+ch+"\nQuiet channel"));
            tap(a,label);
            Intent i=shadowOf(a).getNextStartedActivity();
            assertEquals(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS,i.getAction());
            assertEquals(ch,i.getStringExtra(Settings.EXTRA_CHANNEL_ID));
            assertEquals(c.getPackageName(),i.getStringExtra(Settings.EXTRA_APP_PACKAGE));
        }
        assertFalse(NoticeFilter.prefs(c).contains("rules"));
        // Simulate a user changing a status channel in Android Settings and returning.
        NotificationChannel changed=nm.getNotificationChannel(WireguardService.CH);
        changed.setImportance(NotificationManager.IMPORTANCE_NONE);
        nm.createNotificationChannel(changed);
        controller.pause().resume();
        assertNotNull(find(a.findViewById(android.R.id.content),"Keeping WireGuard on · Channel off"));
        assertEquals(NotificationManager.IMPORTANCE_LOW,nm.getNotificationChannel(TimelineService.CH).getImportance());
    }
    @Test public void ordinaryOwnCurrentNotificationOpensSameRuleEditorWithoutListener(){
        nm.createNotificationChannel(new NotificationChannel(PhoneRoutines.CHANNEL,"Routines",NotificationManager.IMPORTANCE_DEFAULT));
        nm.createNotificationChannel(new NotificationChannel(Critical.CHANNEL,"Critical",NotificationManager.IMPORTANCE_HIGH));
        Notification ordinary=new Notification.Builder(c,PhoneRoutines.CHANNEL).setSmallIcon(R.drawable.ic_bell).setContentTitle("Phone routine").setContentText("fixture reminder").setAutoCancel(true).build();
        nm.notify(234,ordinary);
        nm.notify(235,new Notification.Builder(c,Critical.CHANNEL).setSmallIcon(R.drawable.ic_bell).setContentTitle("Protected fixture 1234").setAutoCancel(true).build());
        NoticeActivity a=Robolectric.buildActivity(NoticeActivity.class).setup().get();
        String appName=c.getPackageManager().getApplicationLabel(c.getApplicationInfo()).toString();
        assertNull(find(a.findViewById(android.R.id.content),appName+"\nProtected fixture 1234"));
        tap(a,appName+"\nPhone routine\nfixture reminder");
        AlertDialog dialog=ShadowAlertDialog.getLatestAlertDialog();
        assertNotNull(dialog);
        assertEquals("Save rule",dialog.getButton(AlertDialog.BUTTON_POSITIVE).getText());
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        JSONObject rule=NoticeFilter.read(c,"rules").optJSONObject(0);
        assertNotNull(rule);assertEquals(c.getPackageName(),rule.optString("pkg"));
        assertEquals(PhoneRoutines.CHANNEL,rule.optString("channel"));
        assertTrue(rule.optBoolean("ownSafeOptIn"));
        // No listener connected: do not claim or perform a hide.
        assertNotNull(shadowOf(nm).getNotification(234));
        assertNotNull(shadowOf(nm).getNotification(235));
    }
    @Test public void exactOwnPackageChannelIdAndFlagsRequired(){
        Notification n=status(WireguardService.CH);
        assertEquals(1,ServiceNoticeSettings.serviceIndex(c,s(c.getPackageName(),WireguardService.ID,n)));
        assertEquals(-1,ServiceNoticeSettings.serviceIndex(c,s("fixture.other",WireguardService.ID,n)));
        assertEquals(-1,ServiceNoticeSettings.serviceIndex(c,s(c.getPackageName(),999,n)));
        assertEquals(-1,ServiceNoticeSettings.serviceIndex(c,s(c.getPackageName(),TimelineService.ID,n)));
        Notification reminder=new Notification.Builder(c,TimelineService.CH).setSmallIcon(R.drawable.ic_bell).setAutoCancel(true).build();
        assertEquals(-1,ServiceNoticeSettings.serviceIndex(c,s(c.getPackageName(),TimelineService.ID,reminder)));
        assertFalse(NoticeFilter.eligible(c,s(c.getPackageName(),WireguardService.ID,n)));
    }
    StatusBarNotification s(String pkg,int id,Notification n){return new StatusBarNotification(pkg,pkg,id,null,1000,0,0,n,Process.myUserHandle(),System.currentTimeMillis());}
}
