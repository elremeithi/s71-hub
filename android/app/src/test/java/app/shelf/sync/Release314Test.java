package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.provider.Settings;
import android.view.*;
import android.widget.*;
import java.util.List;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34})
public class Release314Test {
    static View find(View root, String label) {
        if (label.contentEquals(String.valueOf(root.getContentDescription())) ||
                root instanceof TextView t && label.contentEquals(t.getText())) return root;
        if (root instanceof ViewGroup g) for(int i=0;i<g.getChildCount();i++) {
            View child=find(g.getChildAt(i),label);
            if(child!=null)return child;
        }
        return null;
    }
    static void tap(Activity a,String label) {
        View v=find(a.findViewById(android.R.id.content),label);
        assertNotNull(label,v);
        while (!v.isClickable() && v.getParent() instanceof View parent) v=parent;
        assertTrue(label,v.performClick());
    }
    static BrowseActivity menu(){
        Hub.saveAddresses(RuntimeEnvironment.getApplication(),"https://fixture.invalid","");
        BrowseActivity a=Robolectric.buildActivity(BrowseActivity.class).create().start().visible().get();
        tap(a,"Menu");
        tap(a,"All tools"); // legacy leaf regressions exercise the real searchable catalog
        return a;
    }
    static AlertsActivity alerts(){
        BrowseActivity a=menu();
        tap(a,"Alerts");
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(AlertsActivity.class.getName(),i.getComponent().getClassName());
        return Robolectric.buildActivity(AlertsActivity.class,i).setup().get();
    }

    @Test public void logsOpenInSignedInHub() {
        BrowseActivity a=menu();
        tap(a,"Logs");
        HubWeb w=ActivityCopyTest.find(a.findViewById(android.R.id.content));
        assertNotNull(w);
        assertEquals("https://fixture.invalid/#/logs",w.at());
        a.open("#/logs/s61",true);
        assertEquals("https://fixture.invalid/#/logs/s61",w.at());
    }

    @Test public void policyStatusTestAlertAndSettings() {
        AlertsActivity a=alerts();
        NotificationManager nm=a.getSystemService(NotificationManager.class);
        shadowOf(nm).setNotificationsEnabled(true);
        int filter=nm.getCurrentInterruptionFilter();
        tap(a,"Test critical sound and vibration");
        Notification test=shadowOf(nm).getNotification("critical",8100+Critical.KEYS.length);
        assertNotNull(test);
        assertEquals(Critical.CHANNEL,test.getChannelId());
        assertEquals("TEST · No incident",test.extras.getString(Notification.EXTRA_TITLE));
        assertFalse(Alerts.sp(a).contains("pending.drive"));
        tap(a,"Do Not Disturb access");
        assertEquals(Settings.ACTION_NOTIFICATION_POLICY_ACCESS_SETTINGS,shadowOf(a).getNextStartedActivity().getAction());
        tap(a,"Critical channel settings");
        Intent channel=shadowOf(a).getNextStartedActivity();
        assertEquals(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS,channel.getAction());
        assertEquals(Critical.CHANNEL,channel.getStringExtra(Settings.EXTRA_CHANNEL_ID));
        assertEquals(filter,nm.getCurrentInterruptionFilter());
    }

    @Test public void syntheticS61MuteAcknowledge() throws Exception {
        Context c=RuntimeEnvironment.getApplication();
        JSONObject x=new JSONObject().put("at",System.currentTimeMillis()).put("level","ALERT")
            .put("severity",1).put("critical","s61").put("id","aabbccdd11223344")
            .put("text","private/hidden.jpg token=fixture");
        Critical.receive(c,List.of(x));
        AlertsActivity a=alerts();
        assertEquals("Critical: S61 critical system event",Alerts.sp(a).getString("pending.s61",""));
        tap(a,"Mute for 1 hour");
        assertTrue(Alerts.sp(a).getLong("mute.s61",0)>System.currentTimeMillis());
        tap(a,"Acknowledge");
        assertFalse(Alerts.sp(a).contains("pending.s61"));
        Critical.receive(c,List.of(x));
        assertFalse(Alerts.sp(a).contains("pending.s61"));
    }
}
