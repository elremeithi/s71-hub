package app.shelf.sync;

import com.batoulapps.adhan.*;
import com.batoulapps.adhan.data.DateComponents;
import net.sf.geographiclib.Geodesic;
import net.sf.geographiclib.GeodesicData;
import java.time.*;
import java.util.*;

/** All calculations offline. Karney's WGS84 inverse geodesic and Adhan's Meeus solar engine. */
final class PrayerEngine {
    private PrayerEngine(){}
    static final double KAABA_LAT=21.4225,KAABA_LON=39.8262;
    static final String[] NAMES={"Fajr","Sunrise","Dhuhr","Asr","Maghrib","Isha"};
    static final CalculationMethod[] METHODS={CalculationMethod.DUBAI,CalculationMethod.MUSLIM_WORLD_LEAGUE,CalculationMethod.EGYPTIAN,CalculationMethod.KARACHI,CalculationMethod.UMM_AL_QURA,CalculationMethod.MOON_SIGHTING_COMMITTEE,CalculationMethod.NORTH_AMERICA,CalculationMethod.KUWAIT,CalculationMethod.QATAR,CalculationMethod.SINGAPORE};
    static final String[] LABELS={"Dubai / Gulf (calculated)","Muslim World League","Egyptian General Authority of Survey","University of Islamic Sciences, Karachi","Umm Al-Qura (Makkah)","Moonsighting Committee","North America / ISNA","Kuwait","Qatar","Singapore"};
    static final String[] HIGH_LABELS={"Middle of night","One-seventh of night","Twilight angle"};
    static boolean valid(double lat,double lon){return Double.isFinite(lat)&&Double.isFinite(lon)&&Math.abs(lat)<=90&&Math.abs(lon)<=180;}
    static double wrap(double angle){return ((angle%360)+360)%360;}
    static double difference(double to,double from){return (wrap(to-from+180)-180);}
    static GeodesicData inverse(double lat,double lon){
        if(!valid(lat,lon))throw new IllegalArgumentException("Invalid coordinates");
        return Geodesic.WGS84.Inverse(lat,lon,KAABA_LAT,KAABA_LON);
    }
    static double bearing(double lat,double lon){
        GeodesicData g=inverse(lat,lon);
        // At the Kaaba or precisely antipodal, no unique meaningful heading; poles lack local true-north orientation.
        if(g.s12<5 || Math.abs(lat)==90 || (Math.abs(lat+KAABA_LAT)<1e-8&&Math.abs(Math.abs(lon-KAABA_LON)-180)<1e-8))return Double.NaN;
        return wrap(g.azi1);
    }
    static double sphericalBearing(double lat,double lon){
        double a=Math.toRadians(lat),b=Math.toRadians(KAABA_LAT),d=Math.toRadians(KAABA_LON-lon);
        return wrap(Math.toDegrees(Math.atan2(Math.sin(d)*Math.cos(b),Math.cos(a)*Math.sin(b)-Math.sin(a)*Math.cos(b)*Math.cos(d))));
    }
    static final class Day {
        final LocalDate date;final ZoneId zone;final Instant[] time;final String source;
        final boolean estimated;
        Day(LocalDate d,ZoneId z,Instant[] t,String s,boolean approximate){date=d;zone=z;time=t;source=s;estimated=approximate;}
        boolean valid(){if(time==null||time.length!=6)return false;for(int i=0;i<6;i++)if(time[i]==null||(i>0&&!time[i].isAfter(time[i-1])))return false;return true;}
    }
    private static Instant[] calculate(double lat,double lon,ZoneId zone,LocalDate day,int method,boolean hanafi,int high,boolean ramadan,int[] offsets){
        CalculationParameters p=METHODS[method].getParameters();
        p.madhab=hanafi?Madhab.HANAFI:Madhab.SHAFI;
        p.highLatitudeRule=new HighLatitudeRule[]{HighLatitudeRule.MIDDLE_OF_THE_NIGHT,HighLatitudeRule.SEVENTH_OF_THE_NIGHT,HighLatitudeRule.TWILIGHT_ANGLE}[high];
        // Umm Al-Qura's documented extra 30 minutes is explicitly user-controlled.
        p.adjustments=new PrayerAdjustments(offsets[0],offsets[1],offsets[2],offsets[3],offsets[4],offsets[5]+((ramadan&&METHODS[method]==CalculationMethod.UMM_AL_QURA)?30:0));
        // Match solar noon's civil date; near the international date line UTC calculation date can differ.
        for(int shift:new int[]{0,-1,1}){
            LocalDate d=day.plusDays(shift);
            PrayerTimes t=new PrayerTimes(new Coordinates(lat,lon),new DateComponents(d.getYear(),d.getMonthValue(),d.getDayOfMonth()),p);
            if(t.dhuhr==null||!t.dhuhr.toInstant().atZone(zone).toLocalDate().equals(day))continue;
            Date[] raw={t.fajr,t.sunrise,t.dhuhr,t.asr,t.maghrib,t.isha};
            Instant[] result=new Instant[6];
            for(int i=0;i<6;i++)if(raw[i]!=null)result[i]=raw[i].toInstant();
            return result;
        }
        return null;
    }
    static Day day(double lat,double lon,ZoneId zone,LocalDate date,int method,boolean hanafi,int high,boolean polarApprox,boolean ramadan,int[] offsets){
        if(!valid(lat,lon)||method<0||method>=METHODS.length||high<0||high>=HIGH_LABELS.length||offsets.length!=6)throw new IllegalArgumentException("Invalid prayer settings");
        Instant[] result=calculate(lat,lon,zone,date,method,hanafi,high,ramadan,offsets);
        Day direct=new Day(date,zone,result,LABELS[method]+" · Adhan calculation",false);
        if(direct.valid()||!polarApprox||Math.abs(lat)<=48.5)return direct;
        Instant[] approx=calculate(Math.copySign(48.5,lat),lon,zone,date,method,hanafi,high,ramadan,offsets);
        return new Day(date,zone,approx,LABELS[method]+" · 48.5° latitude approximation",true);
    }
    static int next(Day day,Instant now,int mask){
        if(day==null||!day.valid())return -1;
        for(int i=0;i<6;i++)if(i!=1&&(mask&(1<<i))!=0&&day.time[i].isAfter(now))return i;
        return -1;
    }
}
