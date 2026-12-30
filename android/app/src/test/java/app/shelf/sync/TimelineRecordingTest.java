package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.location.*;
import android.widget.EditText;
import java.time.Instant;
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
public class TimelineRecordingTest {
    Application app;
    SharedPreferences p;

    @Before public void prepare(){
        app=RuntimeEnvironment.getApplication();
        ClipClient.sp(app).edit().putString("hub","https://fixture.invalid").putString("token","fake").apply();
        p=TimelineService.sp(app);
        p.edit().clear().apply();
        TimelineStore.clear(app);
        shadowOf(app).grantPermissions("android.permission.ACCESS_FINE_LOCATION","android.permission.ACCESS_COARSE_LOCATION",
                "android.permission.ACCESS_BACKGROUND_LOCATION","android.permission.POST_NOTIFICATIONS");
        shadowOf(app.getSystemService(NotificationManager.class)).setNotificationsEnabled(true);
    }
    static long time(String s){return Instant.parse(s).toEpochMilli();}

    @Test public void overnightAndDST(){
        TimelineHours h=new TimelineHours("Asia/Dubai",1,"08:00-10:00,22:00-06:00");
        long start=time("2026-01-05T18:00:00Z"),end=time("2026-01-06T02:00:00Z");
        assertFalse(h.covers(start-1)); assertTrue(h.covers(start));
        assertTrue(h.covers(end-1)); assertFalse(h.covers(end));
        assertEquals(end,h.next(start));
        assertTrue(h.covers(time("2026-01-05T04:30:00Z")));
        assertFalse(h.covers(time("2026-01-06T04:30:00Z")));
        TimelineHours repeated=new TimelineHours("America/New_York",64,"01:15-01:45");
        assertTrue(repeated.covers(time("2026-11-01T05:20:00Z")));
        assertTrue(repeated.covers(time("2026-11-01T06:20:00Z")));
        assertEquals(time("2026-11-01T06:15:00Z"),repeated.next(time("2026-11-01T06:00:00Z")));
        TimelineHours gap=new TimelineHours("America/New_York",64,"02:15-03:30");
        assertEquals(time("2026-03-08T07:00:00Z"),gap.next(time("2026-03-08T06:55:00Z")));
        for(String r:new String[]{"09:00-09:00","25:00-26:00","09:00-10:00,","missing"}){
            try {new TimelineHours("UTC",1,r); fail(r);}catch(RuntimeException expected){}
        }
    }

    @Test public void drawerModesAndPermissions(){
        BrowseActivity a=menu();
        tap(a,"Timeline recording");
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(TimelineActivity.class.getName(),i.getComponent().getClassName());
        TimelineActivity t=Robolectric.buildActivity(TimelineActivity.class,i).setup().get();
        assertFalse(TimelineService.on(t));
        tap(t,"Schedule");
        AlertDialog d=ShadowAlertDialog.getLatestAlertDialog();
        EditText ranges=(EditText)find(d.getWindow().getDecorView(),"Recording hours");
        ranges.setText("bad");
        d.getButton(-1).performClick();
        assertTrue(d.isShowing());assertFalse(TimelineService.on(t));
        ranges.setText("21:00-07:30");
        d.getButton(-1).performClick();
        assertTrue(p.getBoolean("scheduled",false));assertTrue(TimelineService.on(t));
        tap(t,"Pause");assertEquals("Paused",TimelineService.state);
        tap(t,"Resume");assertFalse(p.getBoolean("paused",true));
        tap(t,"Always on");assertFalse(p.getBoolean("scheduled",true));
        assertEquals("21:00-07:30",p.getString("ranges",""));
        shadowOf(app.getSystemService(NotificationManager.class)).setNotificationsEnabled(false);
        TimelineService.sync(t);
        assertEquals("Waiting for notification access",TimelineService.state);
        shadowOf(app).denyPermissions("android.permission.ACCESS_FINE_LOCATION","android.permission.ACCESS_COARSE_LOCATION");
        TimelineService.sync(t);
        assertEquals("Waiting for location access",TimelineService.state);
        tap(t,"Off");assertFalse(TimelineService.on(t));
    }

    @Test @Config(sdk=35) public void backgroundWithoutGrantWaitsForOwner(){
        p.edit().putBoolean("on",true).apply();
        shadowOf(app).denyPermissions("android.permission.ACCESS_BACKGROUND_LOCATION");
        TimelineService.sync(app,true);
        assertTrue(TimelineService.state.startsWith("Waiting for Android"));
        NotificationManager nm=app.getSystemService(NotificationManager.class);
        assertNotNull(shadowOf(nm).getNotification(TimelineBoundary.REMINDER));
        assertNull(shadowOf(app).getNextStartedService());
        new TimelineBoundary().onReceive(app,new Intent(TimelineBoundary.STOP));
        assertNull(shadowOf(nm).getNotification(TimelineBoundary.REMINDER));
    }

    public static class OfflineService extends TimelineService {
        @Override void upload() { /* never contact a hub */ }
    }
    @Test public void lockedWithoutMapsAndDelayedStop(){
        p.edit().putBoolean("on",true).apply();
        shadowOf(app.getSystemService(KeyguardManager.class)).setKeyguardLocked(true);
        assertTrue(app.getSystemService(KeyguardManager.class).isKeyguardLocked());
        shadowOf(app.getSystemService(LocationManager.class)).setProviderEnabled("gps",true);
        OfflineService svc=Robolectric.buildService(OfflineService.class).create().get();
        assertEquals(Service.START_STICKY,svc.onStartCommand(null,0,1));
        Notification n=shadowOf(svc).getLastForegroundNotification();
        assertEquals(TimelineService.CH,n.getChannelId());
        assertEquals("Pause",n.actions[1].title);
        long now=System.currentTimeMillis();
        Location fix=new Location("gps");
        fix.setTime(now);fix.setLatitude(1);fix.setLongitude(2);fix.setAccuracy(10);
        svc.onLocationChanged(fix);
        assertEquals(1,TimelineStore.size(app));
        p.edit().putBoolean("scheduled",true).putInt("days",1).putString("zone","UTC").putString("ranges","10:00-11:00").apply();
        long inside=time("2026-01-05T10:30:00Z"), outside=time("2026-01-05T11:00:00Z");
        assertTrue(TimelineBoundary.accepts(app,inside,inside));
        assertFalse(TimelineBoundary.accepts(app,inside,outside));
        assertFalse(TimelineBoundary.accepts(app,inside-3600000,inside));
        assertFalse(TimelineStore.record(app,inside-3600000,"late"));
        TimelineBoundary receiver=new TimelineBoundary();
        receiver.onReceive(app,new Intent(TimelineBoundary.PAUSE));
        assertFalse(TimelineStore.record(app,now,"paused"));
        receiver.onReceive(app,new Intent(TimelineBoundary.STOP));
        assertFalse(TimelineStore.record(app,now,"off"));
        assertEquals(1,TimelineStore.peek(app,10).size());
        svc.onDestroy();
    }
}
