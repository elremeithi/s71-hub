package app.shelf.sync;
import android.content.*;
import android.app.*;
import android.view.*;
import android.widget.*;
import java.time.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(org.robolectric.RobolectricTestRunner.class)
@Config(sdk={26,35},application=android.app.Application.class)
public class PrayerActivityTest {
    Context c;
    @Before public void setup(){c=RuntimeEnvironment.getApplication();new PrayerPrefs(c).reset();}
    @Test public void catalogSearchReturnsCityAndZone()throws Exception{
        var cities=OfflineCities.search(c,"Abu Dhabi",10);assertFalse(cities.isEmpty());assertEquals("Asia/Dubai",cities.get(0).zone);assertEquals("AE",cities.get(0).country);
        assertTrue(OfflineCities.search(c,"x",10).isEmpty());
        assertFalse(OfflineCities.search(c,"Reykjavik",10).isEmpty());
    }
    private boolean has(View v,String text){
        if(v instanceof TextView&&((TextView)v).getText().toString().contains(text))return true;
        if(v instanceof ViewGroup){ViewGroup g=(ViewGroup)v;for(int i=0;i<g.getChildCount();i++)if(has(g.getChildAt(i),text))return true;}
        return false;
    }
    @Test public void nativePrayerEntryAndQiblaRoute(){
        PrayerPrefs p=new PrayerPrefs(c);
        p.setPlace("fixture","Public City",24.45,54.38,"Asia/Dubai");
        assertTrue(MenuPins.local(c,"do:prayer"));assertTrue(MenuPins.local(c,"do:qibla"));
        assertNotNull(LauncherShortcuts.find(c,"do:qibla"));
        PrayerActivity a=Robolectric.buildActivity(PrayerActivity.class,new Intent(c,PrayerActivity.class)).create().get();
        assertTrue(has(a.getWindow().getDecorView(),"Fajr"));
        assertTrue(has(a.getWindow().getDecorView(),"Awqaf"));
        a.finish();
        PrayerActivity q=Robolectric.buildActivity(PrayerActivity.class,new Intent(c,PrayerActivity.class).putExtra(PrayerActivity.QIBLA,true)).create().get();
        assertTrue(has(q.getWindow().getDecorView(),"WGS84 ellipsoid"));
        q.finish();
    }
    @Test public void alertOffAndImportedFallbackDoNotInventTimes(){
        PrayerPrefs p=new PrayerPrefs(c);p.setPlace("fixture","Public City",24.45,54.38,"Asia/Dubai");
        assertNull(PrayerAlerts.next(p,Instant.now(),0));
        p.prefs.edit().putBoolean("imported",true).apply();
        assertFalse(p.day(LocalDate.now(p.zone())).valid());
        assertNull(PrayerAlerts.next(p,Instant.now(),61));
        p.prefs.edit().putBoolean("fallback",true).apply();
        assertTrue(p.day(LocalDate.now(p.zone())).valid());
        assertNotNull(PrayerAlerts.next(p,Instant.now(),61));
    }
    @Test public void bothAuthoritySchedulesRemainIndependent() throws Exception {
        PrayerPrefs p=new PrayerPrefs(c);p.setPlace("fixture","Public City",24.45,54.38,"Asia/Dubai");
        LocalDate date=LocalDate.parse("2026-12-31");
        for(String src:new String[]{PrayerSchedule.AWQAF,PrayerSchedule.DULOOK}){
            String data=PrayerSchedule.HEADER+"\n2026-12-31,05:42,07:01,12:26,15:23,17:45,19:04\n";
            org.json.JSONObject schedule=PrayerSchedule.parse(new java.io.ByteArrayInputStream(data.getBytes()),src,p.placeKey(),p.zone());
            p.prefs.edit().putString(PrayerSchedule.key(src),schedule.toString()).apply();
        }
        p.prefs.edit().putBoolean("imported",true).putString("preferredSchedule",PrayerSchedule.DULOOK).apply();
        assertEquals(PrayerSchedule.DULOOK,p.day(date).source);
        assertEquals(PrayerSchedule.AWQAF,PrayerSchedule.find(p,date,PrayerSchedule.AWQAF).source);
        p.setPlace("fixture2","Other city",25.2,55.3,"Asia/Dubai");
        assertFalse(p.day(date).valid());
    }
}
