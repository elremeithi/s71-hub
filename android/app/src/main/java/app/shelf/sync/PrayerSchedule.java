package app.shelf.sync;

import java.io.*;
import java.nio.charset.StandardCharsets;
import java.time.*;
import java.time.format.*;
import java.util.*;
import org.json.*;

/** User-imported source schedule. No unverified network endpoints, no silent authority claims.
 * Exact date/location matching; imported schedule times remain unchanged. */
final class PrayerSchedule {
    static final String HEADER="date,fajr,sunrise,dhuhr,asr,maghrib,isha";
    static final String AWQAF="Awqaf (user-imported)";
    static final String DULOOK="Dulook / IACAD (user-imported)";
    private static final DateTimeFormatter HM=new DateTimeFormatterBuilder().appendPattern("HH:mm").toFormatter(Locale.ROOT).withResolverStyle(ResolverStyle.STRICT);
    static JSONObject parse(InputStream stream,String source,String placeKey,ZoneId zone) throws IOException,JSONException {
        if(!source.equals(AWQAF)&&!source.equals(DULOOK))throw new IOException("Invalid source");
        JSONObject result=new JSONObject().put("source",source).put("place",placeKey);
        JSONObject rows=new JSONObject();
        try(BufferedReader reader=new BufferedReader(new InputStreamReader(stream,StandardCharsets.UTF_8))){
            String head=reader.readLine();
            if(head==null||!head.replace("\uFEFF","").trim().equalsIgnoreCase(HEADER))throw new IOException("Expected "+HEADER);
            String line;int count=0;
            while((line=reader.readLine())!=null){
                if(line.trim().isEmpty())continue;
                if(line.length()>100||++count>3660)throw new IOException("Schedule too large");
                String[] a=line.split(",",-1);
                if(a.length!=7)throw new IOException("Invalid row "+count);
                LocalDate date=LocalDate.parse(a[0].trim());
                if(date.getYear()<2000||date.getYear()>2100||rows.has(date.toString()))throw new IOException("Duplicate or invalid date");
                JSONArray minutes=new JSONArray();
                Instant previous=null;
                for(int i=1;i<=6;i++){
                    LocalTime t=LocalTime.parse(a[i].trim(),HM);
                    LocalDate day=date;
                    // Isha can be after midnight, and only Isha crosses the civil-date boundary.
                    Instant at=unambiguous(day,t,zone);
                    if(i==6&&previous!=null&&!at.isAfter(previous))at=unambiguous(day.plusDays(1),t,zone);
                    if(previous!=null&&!at.isAfter(previous))throw new IOException("Unordered schedule row "+count);
                    previous=at;minutes.put(at.toEpochMilli());
                }
                rows.put(date.toString(),minutes);
            }
            if(count==0)throw new IOException("Empty schedule");
        }catch(DateTimeException bad){throw new IOException("Invalid date/time or ambiguous DST transition",bad);}
        return result.put("rows",rows);
    }
    static Instant unambiguous(LocalDate d,LocalTime t,ZoneId z)throws IOException{
        LocalDateTime dt=d.atTime(t);
        java.util.List<ZoneOffset> offsets=z.getRules().getValidOffsets(dt);
        if(offsets.size()!=1)throw new IOException("Schedule time is ambiguous or nonexistent during DST transition");
        return dt.toInstant(offsets.get(0));
    }
    static String key(String source){return source.equals(DULOOK)?"schedule-dulook":"schedule-awqaf";}
    static PrayerEngine.Day find(PrayerPrefs p,LocalDate date) {return find(p,date,p.prefs.getString("preferredSchedule",AWQAF));}
    static PrayerEngine.Day find(PrayerPrefs p,LocalDate date,String source) {
        try{
            JSONObject root=new JSONObject(p.prefs.getString(key(source),"{}"));
            if(!p.placeKey().equals(root.optString("place")))return null;
            String src=root.getString("source");
            if(!source.equals(src)||(!AWQAF.equals(src)&&!DULOOK.equals(src)))return null;
            JSONArray a=root.getJSONObject("rows").getJSONArray(date.toString());
            Instant[] times=new Instant[6];for(int i=0;i<6;i++)times[i]=Instant.ofEpochMilli(a.getLong(i));
            PrayerEngine.Day row=new PrayerEngine.Day(date,p.zone(),times,src,false);
            return row.valid()?row:null;
        }catch(Exception unavailable){return null;}
    }
}
