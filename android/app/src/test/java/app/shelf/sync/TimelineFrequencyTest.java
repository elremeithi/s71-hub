package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.location.*;
import android.os.PowerManager;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;
import static app.shelf.sync.Release314Test.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class TimelineFrequencyTest {
    Application app;
    SharedPreferences prefs;
    LocationManager manager;
    long start;
    @Before public void setup() {
        app=RuntimeEnvironment.getApplication();
        prefs=TimelineService.sp(app);
        prefs.edit().clear().apply();
        ClipClient.sp(app).edit().putString("hub","https://fixture.invalid").putString("token","fixture").apply();
        TimelineStore.clear(app);
        shadowOf(app).grantPermissions("android.permission.ACCESS_FINE_LOCATION","android.permission.ACCESS_COARSE_LOCATION",
                "android.permission.ACCESS_BACKGROUND_LOCATION","android.permission.POST_NOTIFICATIONS");
        shadowOf(app.getSystemService(NotificationManager.class)).setNotificationsEnabled(true);
        manager=app.getSystemService(LocationManager.class);
        shadowOf(manager).setProviderEnabled("gps",true);
        shadowOf(manager).setProviderEnabled("network",true);
        start=System.currentTimeMillis()-3600_000;
    }

    @Test @Config(qualifiers="w320dp-h568dp")
    public void timelinePageHasInlineControlsOnCompactPhone() {
        String hub=ActivityCopyTest.HUB;
        Db.get(app).getReadableDatabase();
        Hub.saveAddresses(app,hub,"");
        BrowseActivity a=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        android.view.View root=a.findViewById(android.R.id.content);
        HubWeb web=ActivityCopyTest.find(root);
        java.util.function.Consumer<String> visit=path->{
            String url=hub+"/#/"+path;
            web.loadUrl(url);
            web.getWebViewClient().doUpdateVisitedHistory(web,url,false);
            web.getWebViewClient().onPageFinished(web,url);
        };
        visit.accept("home");
        assertNull(find(root,"Tracking frequency Low"));
        visit.accept("timeline");
        assertEquals("#/timeline",a.where());
        root.measure(android.view.View.MeasureSpec.makeMeasureSpec(Ui.dp(a,320),android.view.View.MeasureSpec.EXACTLY),
                android.view.View.MeasureSpec.makeMeasureSpec(Ui.dp(a,568),android.view.View.MeasureSpec.EXACTLY));
        root.layout(0,0,root.getMeasuredWidth(),root.getMeasuredHeight());
        for(String label:new String[]{"Always on","Schedule","Tracking frequency Low","Tracking frequency Medium",
                "Tracking frequency High","Tracking frequency Off"}) {
            android.view.View button=find(root,label);
            assertNotNull(label,button);
            assertTrue(label,button.isShown() && button.isClickable());
            assertTrue(label+" bounds "+button.getWidth()+" x "+button.getHeight(),
                    button.getWidth()>=Ui.dp(a,48) && button.getHeight()>=Ui.dp(a,48));
            android.graphics.Rect visible=new android.graphics.Rect();
            assertTrue(label,button.getGlobalVisibleRect(visible));
            assertEquals(button.getWidth(),visible.width());
        }
        android.view.View viewport=(android.view.View)web.getParent();
        assertTrue("viewport "+viewport.getHeight()+" web "+web.getHeight()+" root "+root.getHeight(),web.isShown() && viewport.getHeight()>=Ui.dp(a,200));
        tap(a,"More");
        android.widget.PopupMenu menu=org.robolectric.shadows.ShadowPopupMenu.getLatestPopupMenu();
        assertNull(menu.getMenu().findItem(8));
        assertEquals("Reload",menu.getMenu().findItem(1).getTitle());
        assertEquals("Check for updates",menu.getMenu().findItem(7).getTitle());
        menu.dismiss();
        tap(a,"Tracking frequency Low");
        assertFalse(TimelineService.on(a));
        tap(a,"Schedule");
        android.widget.EditText range=(android.widget.EditText)find(root,"Recording hours");
        range.setText("21:00-06:00");
        android.widget.CheckBox monday=(android.widget.CheckBox)find(root,"Mon");
        assertTrue(monday.isClickable() && monday.isChecked());
        monday.performClick();
        assertFalse(monday.isChecked());
        visit.accept("timeline/settings");
        assertSame(range,find(root,"Recording hours"));
        tap(a,"Use schedule");
        assertTrue(TimelineService.on(a));
        assertEquals(126,prefs.getInt("days",0));
        assertEquals("21:00-06:00",prefs.getString("ranges",""));
        tap(a,"Tracking frequency Off");
        assertFalse(TimelineService.on(a));
        assertFalse(TimelineBoundary.accepts(a,System.currentTimeMillis(),System.currentTimeMillis()));
        tap(a,"Schedule");
        tap(a,"Cancel");
        assertFalse(TimelineService.on(a));
        tap(a,"Hide settings");
        tap(a,"Recording settings");
        assertTrue(find(root,"Tracking frequency Off").isSelected());
        android.view.View start=find(root,"Always on");
        ClipClient.sp(app).edit().putStringSet("grants",java.util.Collections.emptySet()).apply();
        start.performClick();
        assertFalse(TimelineService.on(a));
        visit.accept("timeline/places");
        assertNull(find(root,"Tracking frequency Off"));
        assertNotNull(find(root,"Set up Timeline on this phone"));
        visit.accept("home");
        assertNull(find(root,"Set up Timeline on this phone"));
    }

    @Test public void menuUsesOneOffAndDoesNotStartOnSelection() {
        BrowseActivity drawer=menu();
        tap(drawer,"Timeline recording");
        Intent intent=shadowOf(drawer).getNextStartedActivity();
        assertEquals(TimelineActivity.class.getName(),intent.getComponent().getClassName());
        TimelineActivity a=Robolectric.buildActivity(TimelineActivity.class,intent).setup().get();
        assertEquals(Detail.MEDIUM,Detail.level(a));
        assertFalse(Detail.navigation(a));
        for (int i=0;i<3;i++) {
            tap(a,"Tracking frequency "+Detail.NAMES[i]);
            assertEquals(i,Detail.level(a));
            assertFalse(TimelineService.on(a));
        }
        tap(a,"Always on");
        assertTrue(TimelineService.on(a));
        assertFalse(Detail.navigation(a));
        tap(a,"Extra navigation detail");
        assertTrue(Detail.navigation(a));
        tap(a,"Schedule");
        tap(a,"Use schedule");
        assertTrue(prefs.getBoolean("scheduled",false));
        tap(a,"Tracking frequency Off");
        assertFalse(TimelineService.on(a));
        assertEquals("Off",TimelineService.state);
        assertTrue(prefs.getBoolean("scheduled",false));
        assertEquals(Detail.HIGH,Detail.level(a));
        tap(a,"Tracking frequency Low");
        assertFalse(TimelineService.on(app));
        assertTrue(Detail.navigation(a));
        assertFalse(TimelineStore.record(a,System.currentTimeMillis(),"rejected"));
    }

    private Location fixture(int seconds) {
        Location f=new Location("gps");
        f.setTime(start+seconds*1000L);
        f.setLatitude(1+seconds*.0001);
        f.setLongitude(1);
        f.setSpeed(12);
        f.setAccuracy(5);
        return f;
    }
    private TimelineRecordingTest.OfflineService service(int level,boolean nav) {
        prefs.edit().putBoolean("on",true).putInt("detail",level).putBoolean("denseNavigation",nav).apply();
        shadowOf(app.getSystemService(PowerManager.class)).setIsInteractive(false);
        assertFalse(app.getSystemService(PowerManager.class).isInteractive());
        TimelineRecordingTest.OfflineService s=Robolectric.buildService(TimelineRecordingTest.OfflineService.class).create().get();
        assertEquals(Service.START_STICKY,s.onStartCommand(null,0,1));
        return s;
    }
    @Test public void lowScreenOffIgnoresRapidNavigationAndStopsLateWrites() {
        var s=service(Detail.LOW,true);
        LocationListener passive=ReflectionHelpers.getField(s,"others");
        assertTrue(shadowOf(manager).getLegacyLocationRequests("gps").isEmpty());
        assertEquals(180000,shadowOf(manager).getLegacyLocationRequests("network").get(0).getIntervalMillis());
        var request=shadowOf(manager).getLegacyLocationRequests("passive").get(0);
        if (android.os.Build.VERSION.SDK_INT>=31) {
            assertEquals(LocationRequest.PASSIVE_INTERVAL,request.getIntervalMillis());
            assertEquals(180000,request.getLocationRequest().getMinUpdateIntervalMillis());
        } else assertEquals(180000,request.getIntervalMillis());
        ReflectionHelpers.callInstanceMethod(s,"lookOnce");
        assertTrue(shadowOf(manager).getLegacyLocationRequests("gps").isEmpty());
        assertEquals(1,shadowOf(manager).getLegacyLocationRequests("network").size());
        s.onLocationChanged(fixture(0));
        for(int i=1;i<=179;i++) passive.onLocationChanged(fixture(i));
        assertEquals(1,TimelineStore.size(app));
        assertFalse(TimelineStore.record(app,start+179000,"too early"));
        passive.onLocationChanged(fixture(180));
        assertEquals(2,TimelineStore.size(app));
        ReflectionHelpers.callInstanceMethod(s,"setMoving",ReflectionHelpers.ClassParameter.from(boolean.class,false));
        assertEquals(600000,shadowOf(manager).getLegacyLocationRequests("network").get(0).getIntervalMillis());
        s.onLocationChanged(fixture(779));
        assertEquals(2,TimelineStore.size(app));
        s.onLocationChanged(fixture(780));
        assertEquals(3,TimelineStore.size(app));
        prefs.edit().putBoolean("scheduled",true).putInt("days",0).apply();
        passive.onLocationChanged(fixture(1500));
        assertEquals(3,TimelineStore.size(app));
        prefs.edit().putBoolean("scheduled",false).apply();
        Detail.set(app,Detail.OFF);
        s.onLocationChanged(fixture(2000));
        assertFalse(TimelineStore.record(app,start+2000000,"after stop"));
        assertEquals(3,TimelineStore.size(app));
        s.onDestroy();
    }
    @Test public void gpsFallbackAndStationaryLow() {
        shadowOf(manager).setProviderEnabled("network",false);
        var s=service(Detail.LOW,false);
        var request=shadowOf(manager).getLegacyLocationRequests("gps").get(0);
        assertEquals(180000,request.getIntervalMillis());
        assertEquals(50f,request.getMinUpdateDistanceMeters(),0f);
        s.onLocationChanged(fixture(0));
        Location still=fixture(180);
        still.setLatitude(1);
        still.setSpeed(0);
        s.onLocationChanged(still);
        assertEquals(1,TimelineStore.size(app));
        s.onLocationChanged(fixture(181));
        assertEquals(2,TimelineStore.size(app));
        Detail.set(app,Detail.OFF);
        assertEquals(Service.START_NOT_STICKY,s.onStartCommand(null,0,2));
        s.onDestroy();
    }

    @Test public void mediumWithoutNavigationThenExplicitMapDetail() {
        var s=service(Detail.MEDIUM,false);
        LocationListener passive=ReflectionHelpers.getField(s,"others");
        s.onLocationChanged(fixture(0));
        for(int i=1;i<30;i++) passive.onLocationChanged(fixture(i));
        assertEquals(1,TimelineStore.size(app));
        s.onLocationChanged(fixture(60));
        assertEquals(2,TimelineStore.size(app));
        prefs.edit().putBoolean("denseNavigation",true).apply();
        s.onStartCommand(null,0,2);
        passive.onLocationChanged(fixture(61));
        passive.onLocationChanged(fixture(71));
        assertEquals(3,TimelineStore.size(app));
        s.onDestroy();
    }
    @Test public void highScreenOffNoMapAndLegacyPreference() {
        prefs.edit().putBoolean("on",true).putInt("detail",Detail.HIGH).apply();
        assertTrue(Detail.navigation(app));
        assertEquals(Detail.HIGH,Detail.level(app));
        var s=service(Detail.HIGH,false);
        assertEquals(5000,shadowOf(manager).getLegacyLocationRequests("gps").get(0).getIntervalMillis());
        s.onLocationChanged(fixture(0));
        s.onLocationChanged(fixture(5));
        s.onLocationChanged(fixture(10));
        assertEquals(2,TimelineStore.size(app));
        assertTrue(new Detail.Plan(Detail.LOW,Power.OFF).requestGps(false,true,Power.OFF));
        assertFalse(new Detail.Plan(Detail.HIGH,Power.SUPER).close);
        s.onDestroy();
    }
}
