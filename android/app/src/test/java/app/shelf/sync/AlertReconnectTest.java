package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.os.PowerManager;
import java.util.*;
import org.json.*;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk=35)
public class AlertReconnectTest {
    Context c=RuntimeEnvironment.getApplication();
    NotificationManager nm=c.getSystemService(NotificationManager.class);
    SharedPreferences p=Alerts.sp(c);
    JSONObject event(String id,long age) throws Exception {
        return new JSONObject().put("critical","drive").put("level","ALERT").put("severity",1)
            .put("at",System.currentTimeMillis()-age).put("id",id);
    }
    @Test public void delayedNeedsReviewWithoutSound() throws Exception {
        Critical.receive(c,List.of(event("abcdef0123456789",7200000)));
        assertEquals(0,nm.getActiveNotifications().length);
        assertTrue("Older incident missing from pending review",p.contains("pending.drive"));
    }
    @Test public void olderMustNotReplaceNewer() throws Exception {
        JSONObject fresh=event("aaaaaaaaaaaaaaaa",500);
        Critical.receive(c,List.of(fresh));
        Critical.receive(c,List.of(event("bbbbbbbbbbbbbbbb",600000)));
        assertEquals("aaaaaaaaaaaaaaaa",p.getString("last.drive",""));
    }
    @Test public void grantsAreDistinctFromTransfers(){
        ClipClient.sp(c).edit().putString("hub","https://fixture.invalid").putString("token","dummy")
            .putStringSet("grants",Collections.singleton("clipboard")).putBoolean("on",false)
            .putBoolean("receive",false).putBoolean("sendCodes",false).apply();
        assertFalse(ClipClient.on(c));assertTrue(Alerts.wanted(c));
        ClipClient.sp(c).edit().putStringSet("grants",Collections.emptySet()).apply();
        assertFalse(Alerts.wanted(c));
    }
    public static class FixtureStream extends ClipService {
        Alerts.Fetch fetch;
        @Override void checkNotices(){ Alerts.check(this,fetch); }
    }
    void setupTransferBlock(boolean stream){
        ClipClient.sp(c).edit().putString("hub","https://fixture.invalid").putString("token","dummy")
            .putStringSet("grants",Collections.singleton("clipboard")).putBoolean("on",stream)
            .putBoolean("receive",false).putBoolean("sendCodes",false).putBoolean("copyCodesHere",false)
            .putBoolean("autoCopyCodes",false).putBoolean("hubOff",true).apply();
        shadowOf(nm).setNotificationsEnabled(true);
    }
    JSONObject result(JSONObject... items)throws Exception{
        return new JSONObject().put("notices",new JSONArray(Arrays.asList(items)));
    }
    @org.junit.After public void resetStream(){ClipService.state="Not connected";}
    @Test public void fastNoticeAndReconnect() throws Exception {
        setupTransferBlock(true);
        FixtureStream s=Robolectric.buildService(FixtureStream.class).create().get();
        JSONObject fresh=event("1234000012340000",1000);
        JSONObject older=event("1234000012340001",7200000).put("critical","parity");
        s.fetch=()->result(fresh);
        s.onEvent("notice",new JSONObject(),null);
        assertEquals(1,Alerts.list(c).size());
        Notification posted=shadowOf(nm).getNotification("critical",8100);
        assertNotNull(posted);
        assertEquals(Critical.CHANNEL,posted.getChannelId());
        assertTrue(Critical.channel(c).getSound().toString().contains("alarm_pulse"));
        nm.cancelAll();
        s.fetch=()->result(older,fresh);
        s.onEvent("hello",new JSONObject().put("items",new JSONArray()),null);
        assertTrue(p.contains("pending.parity"));
        assertEquals(0,nm.getActiveNotifications().length);
        assertFalse(ClipClient.receive(c));assertFalse(ClipClient.sendCodes(c));
        assertTrue(ClipClient.sp(c).getBoolean("hubOff",false));
        Keeper.checkAlerts(c,()->fail("Healthy stream already refreshed"));
        s.fetch=()->{throw new java.io.IOException("synthetic failure");};
        s.onEvent("notice",new JSONObject(),null);
        assertFalse(Alerts.trouble(c).isEmpty());
        Keeper.checkAlerts(c,()->Alerts.check(c,()->result(fresh,older)));
        assertTrue(Alerts.trouble(c).isEmpty());
        assertEquals(0,nm.getActiveNotifications().length);
    }
    @Test public void fallbackLockedIdleAndRevoked() throws Exception {
        setupTransferBlock(false);
        shadowOf(c.getSystemService(PowerManager.class)).setIsInteractive(false);
        shadowOf(c.getSystemService(PowerManager.class)).setIsDeviceIdleMode(true);
        shadowOf(c.getSystemService(KeyguardManager.class)).setKeyguardLocked(true);
        ClipService.state="Off";
        JSONObject old=event("abcdef1123456789",7200000);
        Keeper.checkAlerts(c,()->Alerts.check(c,()->result(old)));
        assertEquals(1,Alerts.list(c).size());
        assertTrue(p.contains("pending.drive"));
        assertEquals(0,nm.getActiveNotifications().length);
        assertFalse(ClipClient.on(c));
        ClipClient.sp(c).edit().putStringSet("grants",Collections.emptySet()).apply();
        Keeper.checkAlerts(c,()->fail("Revoked capability"));
        Alerts.check(c,()->{fail("Revoked capability");return null;});
        Activity a=Robolectric.buildActivity(AlertsActivity.class).setup().get();
        android.widget.LinearLayout page=Ui.page(a);
        Critical.panel(a,page,()->{});
        android.widget.LinearLayout box=(android.widget.LinearLayout)page.getChildAt(0);
        assertTrue(((android.widget.TextView)box.getChildAt(2)).getText().toString().contains("Delayed"));
        Release314Test.tap(a,"Acknowledge");
        assertFalse(p.contains("pending.drive"));
        setupTransferBlock(false);
        ClipService.state="Connected";
        Keeper.checkAlerts(c,()->Alerts.check(c,()->result(old)));
        assertFalse(p.contains("pending.drive"));
        assertEquals(0,nm.getActiveNotifications().length);
        JSONObject newer=event("1234567890123456",500);
        Keeper.checkAlerts(c,()->Alerts.check(c,()->result(old,newer)));
        assertEquals(1,nm.getActiveNotifications().length);
        assertFalse(ClipClient.on(c));
    }
    @Test public void revocationDuringFetch(){
        setupTransferBlock(true);
        Alerts.check(c,()->{
            ClipClient.sp(c).edit().putStringSet("grants",Collections.emptySet()).apply();
            return result(event("1234123412341234",1));
        });
        assertTrue(Alerts.list(c).isEmpty());assertEquals(0,nm.getActiveNotifications().length);
    }
    @Test public void missedStreamHint(){
        setupTransferBlock(true);
        ClipService.state="Connected";
        p.edit().putLong("noticesCheckedAt",System.currentTimeMillis()-1_800_000L).apply();
        Keeper.checkAlerts(c,()->Alerts.check(c,()->result(event("abcdeabcdeabcdea",2000))));
        assertTrue("Connected stream skipped stale reconciliation",p.contains("pending.drive"));
    }
    @Test public void staleAcknowledgementCannotDismissEscalation() throws Exception {
        JSONObject first=event("1234567890abcdef",3000);
        Critical.receive(c,List.of(first));
        Activity a=Robolectric.buildActivity(AlertsActivity.class).setup().get();
        Critical.receive(c,List.of(event("abcdef1234567890",1000).put("severity",2)));
        Release314Test.tap(a,"Acknowledge");
        assertTrue(p.getString("pending.drive","").startsWith("Escalated"));
        assertNotNull(shadowOf(nm).getNotification("critical",8100));
        Release314Test.tap(a,"Acknowledge");
        assertFalse(p.contains("pending.drive"));
        assertEquals(0,nm.getActiveNotifications().length);
        Critical.receive(c,List.of(first));
        assertFalse(p.contains("pending.drive"));
    }
    @Test public void blockedPostStillHasReceipt(){
        setupTransferBlock(false);
        shadowOf(nm).setNotificationsEnabled(false);
        Alerts.check(c,()->result(event("0011001100110011",2000)));
        assertTrue(p.contains("pending.drive"));assertEquals(1,Alerts.list(c).size());
        assertEquals(0,nm.getActiveNotifications().length);
    }
}
