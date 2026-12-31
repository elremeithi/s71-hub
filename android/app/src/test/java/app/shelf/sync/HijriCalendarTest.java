package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.view.*;
import android.widget.*;
import java.time.*;
import org.json.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35},application=Application.class)
public class HijriCalendarTest {
 Context c;String raw;Instant time=Instant.parse("2026-12-31T12:00:00Z");
 @Before public void setup()throws Exception{c=RuntimeEnvironment.getApplication();HijriCalendar.prefs(c).edit().clear().commit();new PrayerPrefs(c).reset();raw=HijriCalendar.read(c.getAssets().open("prayer/hijri-ae.json"),100000);}
 private HijriCalendar.Month month(HijriCalendar h,String id){return h.months.stream().filter(m->m.id.equals(id)).findFirst().get();}
 @Test public void sourceAndUaeDates()throws Exception{
  HijriCalendar h=HijriCalendar.parse(raw,time);
  assertEquals("2026-02-18",month(h,"1447-09").start.toString());assertEquals("announced",month(h,"1447-09").how);
  assertEquals("2026-03-20",month(h,"1447-10").start.toString());assertEquals("2026-05-18",month(h,"1447-12").start.toString());
  assertEquals("expected",month(h,"1448-09").how);assertTrue(h.events().stream().anyMatch(e->e.name.equals("Eid Al Adha")&&e.date().equals(LocalDate.parse("2026-05-27"))));
  assertTrue(h.events().stream().anyMatch(e->e.name.equals("Ashura")));assertTrue(h.events().stream().anyMatch(e->e.name.contains("Last ten nights")));
  for(int i=0;i<h.months.size()-1;i++)assertTrue(h.months.get(i).length==29||h.months.get(i).length==30);
 }
 @Test public void malformedAndWrongSourceFailClosed()throws Exception{
  JSONObject bad=new JSONObject(raw);JSONObject ae=bad.getJSONObject("hijri").getJSONArray("by").getJSONObject(0);
  ae.getJSONObject("known").getJSONArray("1447-09").put(3,"http://example.com");
  final String badSource=bad.toString();assertThrows(Exception.class,()->HijriCalendar.parse(badSource,time));
  bad=new JSONObject(raw);bad.put("made","2099-01-01T00:00:00Z");final String future=bad.toString();
  assertThrows(Exception.class,()->HijriCalendar.parse(future,time));
  assertFalse(HijriCalendar.redirect(new java.net.URL("https://evil.com/holidays.json.gz")));
  assertFalse(HijriCalendar.redirect(new java.net.URL("https://github.com/user/repo/holidays.json.gz")));
  assertTrue(HijriCalendar.redirect(new java.net.URL(HijriCalendar.FEED)));
 }
 @Test public void downgradeRejectedAndWatchWindows()throws Exception{
  HijriCalendar h=HijriCalendar.parse(raw,time);
  JSONObject j=new JSONObject(raw);j.getJSONObject("hijri").getJSONArray("by").getJSONObject(0).getJSONObject("known").remove("1447-09");
  HijriCalendar modified=HijriCalendar.parse(j.toString(),time);assertThrows(Exception.class,()->HijriCalendar.newer(h,modified));
  LocalDate date=month(h,"1448-09").start;
  assertEquals(900000,HijriCalendar.interval(h,date.atTime(19,0).atZone(HijriCalendar.UAE).toInstant()));
  assertEquals(900000,HijriCalendar.interval(h,date.atTime(10,0).atZone(HijriCalendar.UAE).toInstant()));
  assertEquals(86400000,HijriCalendar.interval(h,date.atTime(14,0).atZone(HijriCalendar.UAE).toInstant()));
 }
 private View find(View v,String s){
  if(v instanceof TextView&&((TextView)v).getText().toString().equals(s))return v;
  if(v instanceof ViewGroup){ViewGroup g=(ViewGroup)v;for(int i=0;i<g.getChildCount();i++){View hit=find(g.getChildAt(i),s);if(hit!=null)return hit;}}return null;
 }
 @Test public void nativeTabAndPrivacyDefault(){
  PrayerActivity a=Robolectric.buildActivity(PrayerActivity.class,new Intent(c,PrayerActivity.class)).create().get();
  assertNotNull(find(a.getWindow().getDecorView(),"Hijri Calendar"));
  find(a.getWindow().getDecorView(),"Hijri Calendar").performClick();
  assertNotNull(find(a.getWindow().getDecorView(),"UAE Hijri calendar"));assertNotNull(find(a.getWindow().getDecorView(),"Moon-sighting updates"));
  assertFalse(HijriCalendar.prefs(c).getBoolean("automatic",false));
  assertFalse(a.qibla);assertTrue(a.hijri);assertNull(a.compass);
  find(a.getWindow().getDecorView(),"Qibla").performClick();
  assertTrue(a.qibla);assertFalse(a.hijri);
 }
}
