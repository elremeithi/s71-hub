package app.shelf.sync;
import android.app.*;
import android.content.*;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import java.util.List;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk=34)
public class CriticalTest {
    Context c=RuntimeEnvironment.getApplication();
    NotificationManager nm=c.getSystemService(NotificationManager.class);
    @Test public void allowed() {
        shadowOf(nm).setNotificationPolicyAccessGranted(true);
        NotificationChannel ch=Critical.channel(c);
        assertTrue(ch.canBypassDnd());
        assertEquals(NotificationManager.IMPORTANCE_HIGH,ch.getImportance());
        assertTrue(ch.shouldVibrate());
        assertTrue(ch.getSound().toString().contains("alarm_pulse"));
        Alerts.channels(c);
        assertFalse(nm.getNotificationChannel(Alerts.CH_LOUD).canBypassDnd());
    }
    @Test public void deniedAndDedup() throws Exception {
        shadowOf(nm).setNotificationPolicyAccessGranted(false);
        assertFalse(Critical.channel(c).canBypassDnd());
        JSONObject x=new JSONObject().put("at",System.currentTimeMillis()).put("level","ALERT")
            .put("id","1122334455667788").put("severity",1).put("critical","drive");
        Critical.receive(c,List.of(x));
        assertTrue(Alerts.sp(c).contains("pending.drive"));
        nm.cancelAll();
        Critical.receive(c,List.of(x));
        assertEquals(0,nm.getActiveNotifications().length);
        x.put("id","2222334455667788").put("severity",2);
        Critical.receive(c,List.of(x));
        assertTrue(Alerts.sp(c).getString("pending.drive","").startsWith("Escalated"));
        nm.cancelAll();
        Alerts.sp(c).edit().putLong("mute.drive",System.currentTimeMillis()+50000).apply();
        Critical.receive(c,List.of(x.put("id","3333334455667788")));
        assertEquals(0,nm.getActiveNotifications().length);
        assertFalse(Critical.valid(x.put("critical","unknown")));
        var a=Robolectric.buildActivity(AlertsActivity.class).setup().get();
        assertEquals("Alerts",a.getTitle());
    }
}
