package app.shelf.sync;

import android.net.Network;
import android.net.NetworkCapabilities;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowNetwork;
import org.robolectric.shadows.ShadowNetworkCapabilities;
import java.io.IOException;
import java.util.ArrayList;
import java.util.Arrays;
import static android.net.NetworkCapabilities.*;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;
import static app.shelf.sync.HotspotService.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={34,35})
public class HotspotRouteTest {
    final Network phone=ShadowNetwork.newInstance(51);
    final Link original=new Link(phone);
    final NetworkCapabilities caps=ShadowNetworkCapabilities.newInstance();
    final ArrayList<Integer> ports=new ArrayList<>();
    Link callback=original;
    Network active=phone;
    String reply="Wifi is connected to \"Phone\"";
    boolean fail, bound, changed, lost, paused, switchAfter;
    int reads;

    final Path route=new Path(){
        public Link current(){return callback;}
        public boolean allowed(){return !paused && direct(phone,active,caps);}
        public void bind() throws IOException{
            if(fail) throw new IOException();
            bound=true;
        }
        public String status(){
            assertTrue(bound);
            reads++;
            if(changed) callback=new Link(phone);
            if(lost) active=null;
            return reply;
        }
        public void send(int port){
            assertTrue(bound);
            assertTrue(reads>0);
            ports.add(port);
            if(switchAfter) callback=null;
        }
    };
    public HotspotRouteTest(){
        shadowOf(caps).addTransportType(TRANSPORT_WIFI);
        shadowOf(caps).addCapability(NET_CAPABILITY_NOT_VPN);
    }
    @Test public void staleCallbackAndReusedHandle(){
        callback=new Link(ShadowNetwork.newInstance(52));
        pulse(original,"Phone",route);
        assertFalse(bound);
        callback=original;
        changed=true;
        pulse(original,"Phone",route);
        assertTrue(ports.isEmpty());
    }
    @Test public void failedBind(){
        fail=true;
        pulse(original,"Phone",route);
        assertFalse(bound);assertEquals(0,reads);assertTrue(ports.isEmpty());
    }
    @Test public void lostOrVpnOrCellular(){
        callback=null;
        pulse(original,"Phone",route);
        callback=original;
        active=ShadowNetwork.newInstance(55);
        pulse(original,"Phone",route);
        active=phone;
        shadowOf(caps).addTransportType(TRANSPORT_VPN);
        pulse(original,"Phone",route);
        shadowOf(caps).removeTransportType(TRANSPORT_VPN);
        shadowOf(caps).addTransportType(TRANSPORT_CELLULAR);
        pulse(original,"Phone",route);
        assertFalse(bound);assertTrue(ports.isEmpty());
    }
    @Test public void lostDuringLookupAndPaused(){
        paused=true;
        pulse(original,"Phone",route);
        assertFalse(bound);
        paused=false;lost=true;
        pulse(original,"Phone",route);
        assertTrue(bound);assertTrue(ports.isEmpty());
    }
    @Test public void wrongOrAmbiguousIdentity(){
        for(String status:new String[]{"Wifi is connected to Home","Wifi is connected to phone",
                "Wifi is connected to Phone ","Wifi is connected to Phone\nWifi is connected to Home",
                "Wifi is not connected","Wifi is connected to <unknown ssid>","",null}){
            reply=status;
            pulse(original,"Phone",route);
        }
        assertTrue(ports.isEmpty());
    }
    @Test public void allowedBoundAndVerified(){
        pulse(original,"Phone",route);
        assertEquals(Arrays.asList(53,9),ports);
        assertEquals(1,reads);
        ports.clear();switchAfter=true;
        pulse(original,"Phone",route);
        assertEquals(Arrays.asList(53),ports);
    }
    @Test public void unknownNeverFallsBack() throws Exception{
        WifiPlaces w=new WifiPlaces();
        w.places.add(new WifiPlaces.Place("Fixture",0,0,150,"Home",true));
        assertNull(WifiPlaceService.target(w,WifiPlaces.UNKNOWN));
        assertNull(WifiPlaceService.target(w,5));
        assertEquals("Home",WifiPlaceService.target(w,0));
        assertEquals("hs0079",WifiPlaceService.target(w,WifiPlaces.OUTSIDE));
        WifiPlaceTest.Fake fake=new WifiPlaceTest.Fake();
        WifiPlaces.Visit visit=new WifiPlaces.Visit();
        visit.select(fake,WifiPlaces.UNKNOWN,"hs0079",1,()->true);
        assertEquals(0,fake.joins);assertEquals(0,fake.scans);
        visit.select(fake,WifiPlaces.OUTSIDE,"HS0079",2,()->true);
        assertEquals(0,fake.joins);
        new WifiPlaces.Visit().select(fake,WifiPlaces.OUTSIDE,WifiPlaceService.target(w,WifiPlaces.OUTSIDE),3,()->true);
        assertEquals(1,fake.joins);
    }
}
