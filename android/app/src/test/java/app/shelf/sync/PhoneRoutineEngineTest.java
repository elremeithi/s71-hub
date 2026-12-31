package app.shelf.sync;

import java.time.*;
import org.junit.Test;
import static org.junit.Assert.*;

public class PhoneRoutineEngineTest {
    private PhoneRoutineEngine.Snapshot at(String date){return new PhoneRoutineEngine.Snapshot(ZonedDateTime.parse(date));}
    @Test public void disabledAndDailyWeekdayOnceCooldownDst(){
        PhoneRoutineEngine.Rule r=new PhoneRoutineEngine.Rule();r.minute=8*60;r.days=31;
        PhoneRoutineEngine.State s=new PhoneRoutineEngine.State();
        PhoneRoutineEngine.Snapshot t=at("2026-12-31T08:01:00+04:00[Asia/Dubai]");
        assertFalse(PhoneRoutineEngine.test(r,t,s,true).execute);
        r.enabled=true;assertFalse(PhoneRoutineEngine.test(r,t,s,false).execute);
        assertTrue(PhoneRoutineEngine.test(r,t,s,true).execute);
        assertFalse(PhoneRoutineEngine.test(r,at("2026-12-31T08:20:00+04:00[Asia/Dubai]"),s,true).execute);
        assertFalse(PhoneRoutineEngine.test(r,at("2026-12-30T08:20:00+04:00[Asia/Dubai]"),s,true).execute);
        assertFalse(PhoneRoutineEngine.test(r,at("2027-01-01T09:00:00+04:00[Asia/Dubai]"),s,true).execute);
        assertTrue(PhoneRoutineEngine.test(r,at("2027-01-01T08:05:00+04:00[Asia/Dubai]"),s,true).execute);
        assertFalse(PhoneRoutineEngine.test(r,at("2027-01-02T08:05:00+04:00[Asia/Dubai]"),s,true).execute);
        r.days=127;r.minute=2*60+30;
        assertEquals(PhoneRoutineEngine.Match.YES,PhoneRoutineEngine.match(r,at("2026-03-08T03:35:00-04:00[America/New_York]")));
    }
    @Test public void edgeRequiresTwoObservationsSeparatedAndUnknownDoesNotFabricateEdge(){
        PhoneRoutineEngine.Rule r=new PhoneRoutineEngine.Rule();r.enabled=true;r.trigger=PhoneRoutineEngine.Trigger.CHARGING;
        PhoneRoutineEngine.State s=new PhoneRoutineEngine.State();
        ZonedDateTime t=ZonedDateTime.parse("2026-12-31T08:00:00+04:00[Asia/Dubai]");
        PhoneRoutineEngine.Snapshot x=new PhoneRoutineEngine.Snapshot(t);x.charging=false;
        assertFalse(PhoneRoutineEngine.test(r,x,s,true).execute);
        assertFalse(PhoneRoutineEngine.test(r,x,s,true).execute);
        x=new PhoneRoutineEngine.Snapshot(t.plusSeconds(20));x.charging=false;
        assertFalse(PhoneRoutineEngine.test(r,x,s,true).execute);assertEquals(PhoneRoutineEngine.Match.NO,s.prior);
        x=new PhoneRoutineEngine.Snapshot(t.plusSeconds(21));x.charging=true;
        assertFalse(PhoneRoutineEngine.test(r,x,s,true).execute);
        x=new PhoneRoutineEngine.Snapshot(t.plusSeconds(40));x.charging=true;
        assertTrue(PhoneRoutineEngine.test(r,x,s,true).execute);
        x=new PhoneRoutineEngine.Snapshot(t.plusSeconds(90));
        assertFalse(PhoneRoutineEngine.test(r,x,s,true).execute);
        x=new PhoneRoutineEngine.Snapshot(t.plusSeconds(110));x.charging=true;
        assertFalse(PhoneRoutineEngine.test(r,x,s,true).execute);
        x=new PhoneRoutineEngine.Snapshot(t.plusSeconds(130));x.charging=true;
        assertFalse(PhoneRoutineEngine.test(r,x,s,true).execute);
        assertEquals(PhoneRoutineEngine.Match.YES,s.prior);
    }
    @Test public void geofenceUncertaintyAccuracyAndFreshnessFailClosed(){
        PhoneRoutineEngine.Rule r=new PhoneRoutineEngine.Rule();r.trigger=PhoneRoutineEngine.Trigger.GEOFENCE_ENTER;
        r.latitude=24.45;r.longitude=54.38;r.radius=200;
        PhoneRoutineEngine.Snapshot x=at("2026-12-31T08:01:00+04:00[Asia/Dubai]");
        assertEquals(PhoneRoutineEngine.Match.UNKNOWN,PhoneRoutineEngine.match(r,x));
        x.lat=24.45;x.lon=54.38;x.accuracy=15.0;x.locationAge=100;
        assertEquals(PhoneRoutineEngine.Match.YES,PhoneRoutineEngine.match(r,x));
        x.locationAge=301000;assertEquals(PhoneRoutineEngine.Match.UNKNOWN,PhoneRoutineEngine.match(r,x));
        x.locationAge=100;x.accuracy=102.0;assertEquals(PhoneRoutineEngine.Match.UNKNOWN,PhoneRoutineEngine.match(r,x));
        x.accuracy=15.0;x.lat=24.4518;assertEquals(PhoneRoutineEngine.Match.UNKNOWN,PhoneRoutineEngine.match(r,x));
        x.lat=24.46;assertEquals(PhoneRoutineEngine.Match.NO,PhoneRoutineEngine.match(r,x));
        r.trigger=PhoneRoutineEngine.Trigger.GEOFENCE_EXIT;assertEquals(PhoneRoutineEngine.Match.YES,PhoneRoutineEngine.match(r,x));
    }
    @Test public void conditionsAndCorruptRuleFailClosed(){
        PhoneRoutineEngine.Rule r=new PhoneRoutineEngine.Rule();r.charging=PhoneRoutineEngine.Condition.YES;r.locked=PhoneRoutineEngine.Condition.NO;
        r.network=PhoneRoutineEngine.NetCondition.WIFI;r.maxBattery=50;
        PhoneRoutineEngine.Snapshot x=at("2026-12-31T08:01:00+04:00[Asia/Dubai]");
        assertEquals(PhoneRoutineEngine.Match.UNKNOWN,PhoneRoutineEngine.conditions(r,x));
        x.charging=true;x.locked=false;x.battery=51;x.network=PhoneRoutineEngine.Network.WIFI;
        assertEquals(PhoneRoutineEngine.Match.NO,PhoneRoutineEngine.conditions(r,x));
        x.battery=49;assertEquals(PhoneRoutineEngine.Match.YES,PhoneRoutineEngine.conditions(r,x));
        assertNotNull(PhoneRoutineEngine.Rule.parse(r.json()));r.radius=Double.NaN;assertFalse(r.valid());
        org.json.JSONObject j=new PhoneRoutineEngine.Rule().json();try{j.put("action","arbitrary shell");}catch(Exception e){throw new AssertionError(e);}
        assertNull(PhoneRoutineEngine.Rule.parse(j));
    }
}
