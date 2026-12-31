package app.shelf.sync;

import android.app.Application;
import android.content.Context;
import org.json.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import java.time.*;
import java.util.*;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class WorldClockTest {
    Application c;
    @Before public void setup(){
        c=RuntimeEnvironment.getApplication();
        c.getSharedPreferences(WorldClock.PREFS,Context.MODE_PRIVATE).edit().clear().commit();
    }
    @Test public void dstAndFractionalOffsets() throws Exception {
        ZoneId utc=ZoneId.of("UTC"), ny=ZoneId.of("America/New_York");
        Instant before=Instant.parse("2026-03-08T06:59:59Z"), after=before.plusSeconds(1);
        JSONObject winter=WorldClock.at(before,utc,ny,true), summer=WorldClock.at(after,utc,ny,true);
        assertEquals("01:59:59",winter.getString("time"));
        assertEquals("03:00:00",summer.getString("time"));
        assertEquals("UTC-05:00",winter.getString("offset"));
        assertEquals("UTC-04:00",summer.getString("offset"));
        assertEquals("UTC+05:45",WorldClock.at(after,utc,ZoneId.of("Asia/Kathmandu"),true).getString("offset"));
        assertEquals("UTC+05:30",WorldClock.at(after,utc,ZoneId.of("Asia/Kolkata"),true).getString("offset"));
    }
    @Test public void crossDateLineAndAmPm() throws Exception {
        Instant i=Instant.parse("2026-06-07T10:30:00Z");
        ZoneId utc=ZoneId.of("UTC"), hawaii=ZoneId.of("Pacific/Honolulu"), kiribati=ZoneId.of("Pacific/Kiritimati");
        JSONObject east=WorldClock.at(i,hawaii,kiribati,false);
        assertEquals("12:30:00 AM",east.getString("time"));
        assertEquals(1,east.getInt("dayShift"));
        assertEquals(-1,WorldClock.at(i,kiribati,hawaii,false).getInt("dayShift"));
        assertEquals(0,WorldClock.at(i,utc,utc,true).getInt("dayShift"));
        assertEquals("Mon, 8 Jun 2026",east.getString("date"));
    }
    @Test public void offlineSearchAndPersistenceAreSeparateFromAlarmState() throws Exception {
        assertEquals("Asia/Dubai",WorldClock.search("abu dhabi").getJSONObject(0).getString("zone"));
        assertEquals("America/New_York",WorldClock.search("NEW YORK").getJSONObject(0).getString("zone"));
        assertEquals("Asia/Kathmandu",WorldClock.search("Asia/Kathmandu").getJSONObject(0).getString("zone"));
        assertEquals(0,WorldClock.search("ZZZ no timezone").length());
        String alarms=AlarmClock.read(c);
        assertTrue(WorldClock.store(c,"[{zone:'Asia/Dubai',name:'Abu Dhabi'},{zone:'America/New_York',name:'New York'}]"));
        assertEquals("Abu Dhabi",WorldClock.read(c).getJSONObject(0).getString("name"));
        assertTrue(WorldClock.store(c,"[{zone:'America/New_York',name:'NYC'},{zone:'Asia/Dubai',name:'Abu Dhabi'}]"));
        JSONArray clocks=WorldClock.snapshot(c,true,Instant.parse("2026-06-07T10:30:00Z"),ZoneId.of("UTC")).getJSONArray("clocks");
        assertEquals("NYC",clocks.getJSONObject(0).getString("name"));
        assertEquals("14:30:00",clocks.getJSONObject(1).getString("time"));
        assertEquals(alarms,AlarmClock.read(c));
        assertTrue(WorldClock.store(c,"[]"));
        assertEquals(0,WorldClock.read(c).length());
    }
    @Test public void invalidAndDuplicateSelectionsDoNotOverwrite() throws Exception {
        assertTrue(WorldClock.store(c,"[{zone:'UTC',name:'UTC'}]"));
        assertFalse(WorldClock.store(c,"[{zone:'Invalid/City',name:'fake'}]"));
        assertFalse(WorldClock.store(c,"[{zone:'UTC',name:'UTC'},{zone:'UTC',name:'utc'}]"));
        assertFalse(WorldClock.store(c,"not JSON"));
        assertEquals("UTC",WorldClock.read(c).getJSONObject(0).getString("zone"));
    }
    @Test public void actualAlarmsBridgeUsesNativeLocalStorage() throws Exception {
        AlarmsActivity a=Robolectric.buildActivity(AlarmsActivity.class).get();
        AlarmsActivity.Bridge bridge=a.new Bridge();
        assertEquals("Asia/Tokyo",new JSONArray(bridge.worldClockSearch("Tokyo")).getJSONObject(0).getString("zone"));
        assertTrue(bridge.worldClockWrite("[{zone:'Asia/Tokyo',name:'Tokyo'}]"));
        assertEquals("Tokyo",new JSONArray(bridge.worldClockRead()).getJSONObject(0).getString("name"));
        JSONObject now=new JSONObject(bridge.worldClockNow(true));
        assertEquals("Asia/Tokyo",now.getJSONArray("clocks").getJSONObject(0).getString("zone"));
    }
}
