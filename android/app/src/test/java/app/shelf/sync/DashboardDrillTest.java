package app.shelf.sync;
import android.app.*;
import android.content.*;
import android.net.Uri;
import android.provider.Settings;
import android.webkit.*;
import java.util.*;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.robolectric.Shadows.shadowOf;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34})
public class DashboardDrillTest {
    Context c=RuntimeEnvironment.getApplication();
    NotificationManager nm=c.getSystemService(NotificationManager.class);
    static void press(HubWeb w,String url,boolean gesture,boolean top){
        assertTrue(w.getWebViewClient().shouldOverrideUrlLoading(w,new WebResourceRequest(){
            public Uri getUrl(){return Uri.parse(url);}
            public boolean isForMainFrame(){return top;}
            public boolean isRedirect(){return false;}
            public boolean hasGesture(){return gesture;}
            public String getMethod(){return "GET";}
            public Map<String,String> getRequestHeaders(){return Collections.emptyMap();}
        }));
    }
    @Test public void dashboardAndRealAreIndependent() throws Exception {
        String base=ActivityCopyTest.HUB;
        // Initialize Robolectric SQLite before the Dashboard starts its async scheduler.
        Db.get(c).getReadableDatabase();
        Hub.saveAddresses(c,base,"");
        var controller=Robolectric.buildActivity(BrowseActivity.class).create().start().resume().visible().windowFocusChanged(true);
        BrowseActivity a=controller.get();
        HubWeb w=ActivityCopyTest.find(a.findViewById(android.R.id.content));
        String home=base+"/#/home";
        w.loadUrl(home);w.getWebViewClient().onPageFinished(w,home);
        assertTrue(w.dashboard(home));assertFalse(w.dashboard(base+"/#/logs"));
        assertFalse(w.dashboard(base+".other/#/home"));
        assertFalse(w.dashboard(base+"/app/other/"));
        String test=w.drillAction+"test";
        shadowOf(nm).setNotificationsEnabled(true);
        press(w,test,false,true);press(w,test,true,false);press(w,"s71hub:critical-forged-test",true,true);
        assertNull(shadowOf(nm).getNotification("critical",Critical.TEST));
        shadowOf(nm).setNotificationsEnabled(false);
        press(w,test,true,true);
        assertFalse(Critical.testActive(c));
        assertTrue(shadowOf(w).getLastEvaluatedJavascript().contains("Notifications blocked"));
        shadowOf(nm).setNotificationsEnabled(true);
        w.attachDrill("");
        String ready=shadowOf(w).getLastEvaluatedJavascript();
        assertTrue(ready.contains("Notifications allowed"));
        assertTrue(ready.contains("DND bypass"));
        press(w,test,true,true);
        Notification demo=shadowOf(nm).getNotification("critical",Critical.TEST);
        assertNotNull(demo);
        assertEquals(Critical.DEMO,demo.extras.getString(Notification.EXTRA_TITLE));
        assertFalse(Alerts.sp(a).contains("pending.drive"));
        assertTrue(shadowOf(w).getLastEvaluatedJavascript().contains("Notification submitted"));
        controller.windowFocusChanged(false).pause();
        press(w,w.drillAction+"ack",true,true);
        assertTrue(Critical.testActive(c));
        var event=new JSONObject().put("at",System.currentTimeMillis()).put("level","ALERT")
            .put("critical","drive").put("severity",1).put("id","1234567890abcdef");
        Critical.receive(c,List.of(event));
        Notification real=shadowOf(nm).getNotification("critical",8100);
        assertNotNull(real);
        assertEquals(real.getChannelId(),demo.getChannelId());assertEquals(real.category,demo.category);
        assertEquals(NotificationManager.IMPORTANCE_HIGH,Critical.channel(c).getImportance());
        assertNull(demo.fullScreenIntent);
        controller.resume().windowFocusChanged(true);
        press(w,test,true,true);
        assertEquals(2,nm.getActiveNotifications().length);
        controller.windowFocusChanged(false).pause();
        controller.resume().windowFocusChanged(true);
        press(w,w.drillAction+"ack",true,true);
        assertFalse(Critical.testActive(c));assertTrue(Alerts.sp(a).contains("pending.drive"));
        assertNotNull(shadowOf(nm).getNotification("critical",8100));
        press(w,w.drillAction+"settings",true,true);
        assertEquals(AlertsActivity.class.getName(),shadowOf(a).getNextStartedActivity().getComponent().getClassName());
    }
    @Test public void passiveStatusDoesNotProvisionChannel(){
        shadowOf(nm).setNotificationPolicyAccessGranted(true);
        assertTrue(Critical.dashboardStatus(c).contains("Channel not created"));
        assertNull(nm.getNotificationChannel(Critical.CHANNEL));
        assertFalse(Critical.testActive(c));
        Critical.test(c);
        assertTrue(Critical.dashboardStatus(c).contains("Channel high"));
    }
    @Test public void deniedAndMuted(){
        var channel=new NotificationChannel(Critical.CHANNEL,"Existing",NotificationManager.IMPORTANCE_LOW);
        channel.setSound(null,null);nm.createNotificationChannel(channel);
        shadowOf(nm).setNotificationsEnabled(false);
        assertTrue(Critical.test(c).contains("Blocked"));
        assertFalse(Critical.testActive(c));
        shadowOf(nm).setNotificationsEnabled(true);
        assertTrue(Critical.test(c).contains("Sound off"));
        assertTrue(Critical.diagnostics(c).contains("reduced"));
        assertFalse(Critical.channel(c).canBypassDnd());
        var a=Robolectric.buildActivity(AlertsActivity.class).setup().get();
        Release314Test.tap(a,"Android notification settings");
        assertEquals(Settings.ACTION_APP_NOTIFICATION_SETTINGS,shadowOf(a).getNextStartedActivity().getAction());
        Release314Test.tap(a,"Acknowledge test");assertFalse(Critical.testActive(c));
    }
    @Test public void blockedChannel(){
        var ch=new NotificationChannel(Critical.CHANNEL,"Existing",NotificationManager.IMPORTANCE_NONE);
        nm.createNotificationChannel(ch);
        assertTrue(Critical.test(c).contains("Blocked"));
        assertFalse(Critical.testActive(c));
    }
    @Test public void dnd(){
        shadowOf(nm).setNotificationPolicyAccessGranted(true);
        for(int filter:new int[]{1,2,3,4}){
            nm.setInterruptionFilter(filter);
            String message=Critical.test(c);
            assertEquals(filter,nm.getCurrentInterruptionFilter());
            assertTrue(message.contains("DND "+new String[]{"","off","priority","total silence","alarms only"}[filter]));
            assertTrue(message.contains("DND bypass on"));
        }
    }
}
