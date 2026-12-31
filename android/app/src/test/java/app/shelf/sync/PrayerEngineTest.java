package app.shelf.sync;
import org.junit.Test;
import static org.junit.Assert.*;
import java.time.*;
import java.io.*;
import org.json.*;

public class PrayerEngineTest {
    static final int[] ZERO=new int[6];
    static PrayerEngine.Day day(double lat,double lon,String zone,String date,int method,boolean hanafi,boolean polar){
        return PrayerEngine.day(lat,lon,ZoneId.of(zone),LocalDate.parse(date),method,hanafi,0,polar,false,ZERO);
    }
    @Test public void qiblaBearingAndWrap(){
        assertEquals(260.5,PrayerEngine.bearing(24.4539,54.3773),1.0);
        assertEquals(119,PrayerEngine.bearing(51.5074,-0.1278),1.5);
        assertEquals(58.4,PrayerEngine.bearing(40.7128,-74.006),1.5);
        assertEquals(277.5,PrayerEngine.bearing(-33.8688,151.2093),1.5);
        assertTrue(Double.isNaN(PrayerEngine.bearing(PrayerEngine.KAABA_LAT,PrayerEngine.KAABA_LON)));
        assertTrue(Double.isNaN(PrayerEngine.bearing(-PrayerEngine.KAABA_LAT,PrayerEngine.KAABA_LON-180)));
        assertEquals(20,PrayerEngine.difference(10,350),0.01);
        assertEquals(-20,PrayerEngine.difference(350,10),0.01);
    }
    @Test public void tenMethodsAndHanafi(){
        for(int i=0;i<PrayerEngine.METHODS.length;i++){
            PrayerEngine.Day standard=day(24.4539,54.3773,"Asia/Dubai","2026-12-31",i,false,false);
            PrayerEngine.Day hanafi=day(24.4539,54.3773,"Asia/Dubai","2026-12-31",i,true,false);
            assertTrue("method "+i,standard.valid());assertTrue(hanafi.valid());
            assertTrue(hanafi.time[3].isAfter(standard.time[3]));
        }
    }
    @Test public void historicDubaiOfficialComparison(){
        PrayerEngine.Day d=day(25.263056,55.297222,"Asia/Dubai","2018-01-01",0,false,false);
        assertTrue(d.valid());String[] fixture={"05:42","07:01","12:25","15:24","17:44","19:03"};
        for(int i=0;i<6;i++){
            long delta=Math.abs(Duration.between(LocalTime.parse(fixture[i]),d.time[i].atZone(d.zone).toLocalTime()).toMinutes());
            assertTrue("Historical AWQAF example "+i+" calculated "+d.time[i].atZone(d.zone),delta<=3);
        }
    }
    @Test public void dateLineAndDst(){
        for(String zone:new String[]{"Pacific/Kiritimati","Pacific/Pago_Pago","Pacific/Auckland"}){
            double lon=zone.contains("Kiritimati")?-157.4:zone.contains("Pago")?-170.7:174.76;
            PrayerEngine.Day d=day(-8,lon,zone,"2026-12-31",1,false,false);
            assertTrue(zone,d.valid());assertEquals(LocalDate.parse("2026-12-31"),d.time[2].atZone(d.zone).toLocalDate());
        }
        PrayerEngine.Day before=day(40.7,-74,"America/New_York","2026-03-07",1,false,false),after=day(40.7,-74,"America/New_York","2026-03-08",1,false,false);
        assertTrue(before.valid()&&after.valid());assertNotEquals(before.time[2].atZone(before.zone).getOffset(),after.time[2].atZone(after.zone).getOffset());
    }
    @Test public void polarRequiresOptIn(){
        assertFalse(day(78.22,15.65,"Arctic/Longyearbyen","2026-06-21",1,false,false).valid());
        PrayerEngine.Day polar=day(78.22,15.65,"Arctic/Longyearbyen","2026-06-21",1,false,true);
        assertTrue(polar.valid());assertTrue(polar.estimated);
    }
    @Test public void ramadanAdjustment(){
        LocalDate d=LocalDate.parse("2026-02-20");ZoneId zone=ZoneId.of("Asia/Riyadh");
        PrayerEngine.Day a=PrayerEngine.day(21.4,39.8,zone,d,4,false,0,false,false,ZERO),b=PrayerEngine.day(21.4,39.8,zone,d,4,false,0,false,true,ZERO);
        assertEquals(30,Duration.between(a.time[5],b.time[5]).toMinutes());
    }
    @Test public void csvSourceAndTimeValidation()throws Exception{
        String good=PrayerSchedule.HEADER+"\n2026-12-31,05:42,07:01,12:26,15:23,17:45,19:04\n";
        JSONObject schedule=PrayerSchedule.parse(new ByteArrayInputStream(good.getBytes()),PrayerSchedule.AWQAF,"test",ZoneId.of("Asia/Dubai"));
        assertEquals(PrayerSchedule.AWQAF,schedule.getString("source"));
        assertEquals(6,schedule.getJSONObject("rows").getJSONArray("2026-12-31").length());
        try{PrayerSchedule.parse(new ByteArrayInputStream((PrayerSchedule.HEADER+"\n2026-12-31,07:42,07:01,12:26,15:23,17:45,19:04").getBytes()),PrayerSchedule.AWQAF,"test",ZoneId.of("Asia/Dubai"));fail("unordered");}catch(IOException expected){}
        try{PrayerSchedule.parse(new ByteArrayInputStream(good.getBytes()),"not-authority","test",ZoneId.of("Asia/Dubai"));fail("source");}catch(IOException expected){}
    }
}
