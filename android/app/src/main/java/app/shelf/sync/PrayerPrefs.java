package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import java.time.*;
import java.util.*;
import org.json.*;

/** Isolated local settings: no account, hub sync, network or Timeline access. */
final class PrayerPrefs {
    static final String FILE="prayer-local-v1";
    final Context context;
    final SharedPreferences prefs;
    PrayerPrefs(Context c){context=c.getApplicationContext();prefs=c.getSharedPreferences(FILE,Context.MODE_PRIVATE);}
    double lat(){return Double.longBitsToDouble(prefs.getLong("lat",Double.doubleToLongBits(Double.NaN)));}
    double lon(){return Double.longBitsToDouble(prefs.getLong("lon",Double.doubleToLongBits(Double.NaN)));}
    boolean located(){return PrayerEngine.valid(lat(),lon());}
    String locationId(){return prefs.getString("id","");}
    String name(){return prefs.getString("name","Choose a city or coordinates");}
    ZoneId zone(){try{return ZoneId.of(prefs.getString("zone",ZoneId.systemDefault().getId()));}catch(Exception e){return ZoneId.systemDefault();}}
    int method(){return Math.max(0,Math.min(PrayerEngine.METHODS.length-1,prefs.getInt("method",0)));}
    int high(){return Math.max(0,Math.min(2,prefs.getInt("high",0)));}
    int mask(){return prefs.getInt("alerts",0)&61;}
    boolean flag(String key){return prefs.getBoolean(key,false);}
    int[] offsets(){int[] a=new int[6];for(int i=0;i<6;i++)a[i]=Math.max(-60,Math.min(60,prefs.getInt("offset"+i,0)));return a;}
    void setPlace(String id,String name,double lat,double lon,String zone){
        if(!PrayerEngine.valid(lat,lon)||name.length()>200)throw new IllegalArgumentException("Invalid location");
        ZoneId.of(zone);
        prefs.edit().putString("id",id).putString("name",name).putLong("lat",Double.doubleToLongBits(lat)).putLong("lon",Double.doubleToLongBits(lon)).putString("zone",zone).apply();
    }
    String placeKey(){return locationId()+"|"+Double.toHexString(lat())+"|"+Double.toHexString(lon())+"|"+zone().getId();}
    PrayerEngine.Day calculate(LocalDate date){
        return PrayerEngine.day(lat(),lon(),zone(),date,method(),flag("hanafi"),high(),flag("polar"),flag("ramadan"),offsets());
    }
    PrayerEngine.Day day(LocalDate date){
        if(!located()) return null;
        if(flag("imported")){
            PrayerEngine.Day imported=PrayerSchedule.find(this,date);
            if(imported!=null)return imported;
            if(!flag("fallback"))return new PrayerEngine.Day(date,zone(),null,"No imported schedule for this city/date. Local fallback disabled.",false);
        }
        return calculate(date);
    }
    void reset(){prefs.edit().clear().apply();}
}
