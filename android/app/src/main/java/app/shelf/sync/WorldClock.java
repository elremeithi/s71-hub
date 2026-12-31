package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.icu.text.TimeZoneNames;
import org.json.*;
import java.text.Normalizer;
import java.time.*;
import java.time.format.DateTimeFormatter;
import java.time.temporal.ChronoUnit;
import java.util.*;

/** Offline world clock: Android's installed IANA TZDB rules, no location or network. */
final class WorldClock {
    static final String PREFS="world-clock-local", KEY="zones";
    static final int MAX_CLOCKS=64, MAX_RESULTS=100;
    private static final Set<String> IDS=Collections.unmodifiableSet(ZoneId.getAvailableZoneIds());
    private static volatile List<Choice> catalog;
    static final class Choice {
        final String zone, name, search;
        Choice(String zone,String name) {
            this.zone=zone; this.name=name;
            search=normalize(name+" "+zone.replace('_',' '));
        }
        JSONObject json() throws JSONException {
            return new JSONObject().put("zone",zone).put("name",name);
        }
    }
    private static String normalize(String s) {
        return Normalizer.normalize(s,Normalizer.Form.NFD).replaceAll("\\p{M}+","")
            .toLowerCase(Locale.ROOT).trim();
    }
    static boolean validZone(String id) {
        return id != null && ("UTC".equals(id)||IDS.contains(id));
    }
    private static String cityName(String id) {
        if("UTC".equals(id))return "UTC";
        String name=TimeZoneNames.getInstance(Locale.ENGLISH).getExemplarLocationName(id);
        if(name!=null&&!name.trim().isEmpty())return name;
        return id.substring(id.lastIndexOf('/')+1).replace('_',' ');
    }
    private static List<Choice> catalog() {
        List<Choice> c=catalog;
        if(c!=null)return c;
        synchronized(WorldClock.class){
            if(catalog!=null)return catalog;
            List<Choice> out=new ArrayList<>();
            out.add(new Choice("UTC","UTC"));
            // Region IDs represent all installed IANA zones; exclude fixed-offset pseudo cities.
            for(String id:IDS)if(id.contains("/")&&!id.startsWith("Etc/")&&!id.startsWith("SystemV/"))
                out.add(new Choice(id,cityName(id)));
            // Familiar city labels whose IANA ID represents a broader city/region.
            alias(out,"Asia/Dubai","Abu Dhabi");
            alias(out,"Asia/Kolkata","New Delhi");
            alias(out,"Asia/Kolkata","Mumbai");
            alias(out,"Asia/Kolkata","Bengaluru");
            alias(out,"Asia/Riyadh","Mecca");
            alias(out,"Asia/Riyadh","Medina");
            alias(out,"Europe/London","Manchester");
            alias(out,"Europe/Paris","Marseille");
            alias(out,"America/Los_Angeles","San Francisco");
            alias(out,"America/New_York","Boston");
            alias(out,"America/New_York","Miami");
            alias(out,"Australia/Sydney","Canberra");
            out.sort(Comparator.comparing((Choice a)->a.name,String.CASE_INSENSITIVE_ORDER).thenComparing(a->a.zone));
            catalog=Collections.unmodifiableList(out);
            return catalog;
        }
    }
    private static void alias(List<Choice> choices,String zone,String name) {
        if(validZone(zone))choices.add(new Choice(zone,name));
    }
    static JSONArray search(String query) throws JSONException {
        String q=normalize(query==null?"":query.substring(0,Math.min(128,query.length()))).replace('_',' ');
        String[] terms=q.split("\\s+");
        List<Choice> found=new ArrayList<>();
        for(Choice c:catalog()) {
            boolean match=true;
            for(String term:terms)if(!c.search.contains(term)){match=false;break;}
            if(match)found.add(c);
        }
        found.sort(Comparator.comparingInt((Choice c)->normalize(c.name).equals(q)?0:normalize(c.name).startsWith(q)?1:2)
            .thenComparing(c->c.name,String.CASE_INSENSITIVE_ORDER).thenComparing(c->c.zone));
        JSONArray result=new JSONArray();
        for(int n=0;n<Math.min(MAX_RESULTS,found.size());n++)result.put(found.get(n).json());
        return result;
    }
    private static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences(PREFS,Context.MODE_PRIVATE);
    }
    static JSONArray validate(String json) throws JSONException {
        if(json==null||json.length()>32768)throw new JSONException("World clock size");
        JSONArray source=new JSONArray(json);
        if(source.length()>MAX_CLOCKS)throw new JSONException("Too many clocks");
        JSONArray out=new JSONArray();
        Set<String> seen=new HashSet<>();
        for(int i=0;i<source.length();i++){
            JSONObject raw=source.getJSONObject(i);
            String zone=raw.getString("zone"),name=raw.getString("name").trim();
            if(!validZone(zone)||name.isEmpty()||name.length()>100||name.codePoints().anyMatch(Character::isISOControl))
                throw new JSONException("Invalid world clock");
            String key=zone+"\n"+normalize(name);
            if(!seen.add(key))throw new JSONException("Duplicate world clock");
            out.put(new Choice(zone,name).json());
        }
        return out;
    }
    static JSONArray read(Context c) {
        try{return validate(prefs(c).getString(KEY,"[]"));}catch(Exception e){return new JSONArray();}
    }
    static boolean store(Context c,String raw) {
        try{return prefs(c).edit().putString(KEY,validate(raw).toString()).commit();}
        catch(Exception e){return false;}
    }
    private static final DateTimeFormatter CLOCK_24=DateTimeFormatter.ofPattern("HH:mm:ss",Locale.ENGLISH);
    private static final DateTimeFormatter CLOCK_12=DateTimeFormatter.ofPattern("h:mm:ss a",Locale.ENGLISH);
    private static final DateTimeFormatter DATE=DateTimeFormatter.ofPattern("EEE, d MMM yyyy",Locale.ENGLISH);
    static JSONObject at(Instant instant,ZoneId deviceZone,ZoneId zone,boolean military) throws JSONException {
        ZonedDateTime now=instant.atZone(zone), local=instant.atZone(deviceZone);
        long shift=ChronoUnit.DAYS.between(local.toLocalDate(),now.toLocalDate());
        String offset=now.getOffset().getId();
        return new JSONObject().put("time",(military?CLOCK_24:CLOCK_12).format(now))
            .put("date",DATE.format(now)).put("dayShift",shift)
            .put("offset","UTC"+("Z".equals(offset)?"+00:00":offset))
            .put("zone",zone.getId());
    }
    static JSONObject snapshot(Context c,boolean military,Instant instant,ZoneId deviceZone) throws JSONException {
        JSONArray saved=read(c), clocks=new JSONArray();
        for(int i=0;i<saved.length();i++){
            JSONObject item=saved.getJSONObject(i);
            JSONObject clock=at(instant,deviceZone,ZoneId.of(item.getString("zone")),military);
            clock.put("name",item.getString("name"));
            clocks.put(clock);
        }
        return new JSONObject().put("local",at(instant,deviceZone,deviceZone,military))
            .put("clocks",clocks);
    }
}
