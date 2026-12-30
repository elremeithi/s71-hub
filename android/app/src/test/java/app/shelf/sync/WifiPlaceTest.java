package app.shelf.sync;

import android.Manifest;
import android.app.*;
import android.location.*;
import android.widget.*;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;
import static app.shelf.sync.Release314Test.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34})
public class WifiPlaceTest {
    Application app=RuntimeEnvironment.getApplication();
    static void type(Activity a,String field,String value){
        ((EditText)find(a.findViewById(android.R.id.content),field)).setText(value);
    }
    static void toggle(Activity a,String label){
        CheckBox b=(CheckBox)find(a.findViewById(android.R.id.content),label);
        boolean old=b.isChecked();b.performClick();assertNotEquals(old,b.isChecked());
    }
    @Test public void settings(){
        HotspotActivity h=Robolectric.buildActivity(HotspotActivity.class).setup().get();
        tap(h,"Wi-Fi by location");
        assertEquals(WifiPlaceActivity.class.getName(),shadowOf(h).getNextStartedActivity().getComponent().getClassName());
        WifiPlaceActivity a=Robolectric.buildActivity(WifiPlaceActivity.class).setup().get();
        assertFalse(WifiPlaceService.managed(a));
        tap(a,"Add place");type(a,"Place name","Test");type(a,"Latitude","0");type(a,"Longitude","0");
        type(a,"Saved SSID","Home");toggle(a,"Allow hotspot here");tap(a,"Done");
        toggle(a,"Choose saved Wi-Fi by location");
        shadowOf(app).denyPermissions(Manifest.permission.ACCESS_FINE_LOCATION);
        tap(a,"Save and start");
        assertFalse(WifiPlaceService.managed(a));
        shadowOf(app).grantPermissions(Manifest.permission.ACCESS_FINE_LOCATION,Manifest.permission.ACCESS_COARSE_LOCATION);
        shadowOf(a.getSystemService(LocationManager.class)).setProviderEnabled("gps",true);
        tap(a,"Save and start");
        WifiPlaces w=WifiPlaces.read(a);
        assertTrue(w.map);assertFalse(w.restrict);assertEquals("hs0079",w.fallback);
        assertEquals("Home",w.places.get(0).ssid);
        assertFalse(WifiPlaceService.permits(a,null));
        tap(a,"Pause location rules");assertTrue(WifiPlaces.read(a).paused);
        toggle(a,"Choose saved Wi-Fi by location");toggle(a,"Limit hotspot to marked places");
        tap(a,"Save and start");assertTrue(WifiPlaces.read(a).restrict);assertFalse(WifiPlaces.read(a).map);
    }
    static Location fix(double lat,long time){
        Location l=new Location("gps");l.setLatitude(lat);l.setLongitude(0);
        l.setElapsedRealtimeNanos(time*1000000);l.setAccuracy(5);return l;
    }
    @Test public void boundary(){
        WifiPlaces w=new WifiPlaces();
        w.places.add(new WifiPlaces.Place("Test",0,0,110,"Home",true));
        assertEquals(-2,w.locate(null,5000));
        assertEquals(-2,w.locate(fix(0,5000),200000));
        assertEquals(0,w.locate(fix(0,5000),5000));
        assertEquals(-2,w.locate(fix(.001,5000),5000));
        assertEquals(-1,w.locate(fix(.01,5000),5000));
        w.places.add(w.places.get(0));assertEquals(-2,w.locate(fix(0,5000),5000));
        WifiPlaces.Dwell d=new WifiPlaces.Dwell();
        assertEquals(-2,d.sample(0,100));assertEquals(-2,d.sample(0,60000));
        assertEquals(0,d.sample(0,60100));assertEquals(-2,d.sample(-1,70000));
        assertEquals(-1,d.sample(-1,130000));assertEquals(-2,d.sample(-1,300000));
    }
    static class Fake implements Hotspot.Phone {
        int joins,scans;
        String state="Wifi is connected to Home";
        boolean near=true;
        public String run(String cmd){
            switch(cmd){
                case "cmd wifi status":return state;
                case "cmd wifi start-scan":scans++;return "";
                case "cmd wifi list-networks":return "7   hs0079    wpa2";
                case "cmd wifi list-scan-results":return near?"aa:bb:cc:dd:ee:ff 2412 -60 1  hs0079  [WPA2]":"";
                default:throw new AssertionError(cmd);
            }
        }
        public String join(int id){assertEquals(7,id);joins++;state="Wifi is connected to hs0079";return "";}
        public void sleep(long ms){}
    }
    @Test public void manualAndUnavailable() throws Exception {
        Fake f=new Fake();WifiPlaces.Visit v=new WifiPlaces.Visit();
        v.select(f,-2,"hs0079",0,()->true);
        v.select(f,0,"HS0079",1,()->true);
        assertEquals(0,f.scans);
        f.near=false;v.select(f,-1,"hs0079",10,()->true);
        f.near=true;v.select(f,-1,"hs0079",20,()->true);assertEquals(1,f.scans);assertEquals(0,f.joins);
        v.select(f,-1,"hs0079",300010,()->true);assertEquals(1,f.joins);
        f.state="Wifi is connected to Manual";
        v.select(f,-1,"hs0079",900020,()->true);assertEquals(1,f.joins);
        f.state="Wifi is disabled";v.select(f,0,"hs0079",900030,()->true);assertEquals(1,f.joins);
        f.state="Wifi is connected to Manual";
        int[] calls={0};v.select(f,-1,"hs0079",900040,()->++calls[0]<3);assertEquals(1,f.joins);
    }
}
