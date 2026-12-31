package app.shelf.sync;

import java.time.*;
import java.util.*;
import org.json.*;

/** Pure local predicate evaluation. Unknown sensor state never matches; command strings are never data. */
final class PhoneRoutineEngine {
    enum Trigger { DAILY, CHARGING, UNPLUGGED, BATTERY_LOW, WIFI, MOBILE, OFFLINE, LOCKED, UNLOCKED, SAVER_ON, GEOFENCE_ENTER, GEOFENCE_EXIT }
    enum Action { REMINDER, MEDIA_VOLUME, RING_VIBRATE, RING_NORMAL, SAVER_ON, SAVER_OFF }
    enum Network { WIFI, MOBILE, OTHER, OFFLINE, UNKNOWN }
    enum Match { YES, NO, UNKNOWN }
    enum Condition { ANY, YES, NO }
    enum NetCondition { ANY, WIFI, MOBILE, OFFLINE }
    static final long MINUTE=60000, MAX_FIX_AGE=5*MINUTE;
    static final int MAX_RULES=40, MAX_HISTORY=100;
    static final class Rule {
        String id=UUID.randomUUID().toString(), name="New routine";
        boolean enabled;
        Trigger trigger=Trigger.DAILY;
        Action action=Action.REMINDER;
        int minute=8*60, days=127, threshold=20, cooldown=30, volume=40, maxBattery=100;
        double latitude=0, longitude=0, radius=200;
        Condition charging=Condition.ANY, locked=Condition.ANY;
        NetCondition network=NetCondition.ANY;
        Rule copy(){return parse(json());}
        JSONObject json(){
            JSONObject j=new JSONObject();
            try{j.put("id",id).put("name",name).put("enabled",enabled).put("trigger",trigger.name())
              .put("action",action.name()).put("minute",minute).put("days",days).put("threshold",threshold)
              .put("cooldown",cooldown).put("volume",volume).put("maxBattery",maxBattery)
              .put("latitude",latitude).put("longitude",longitude).put("radius",radius)
              .put("charging",charging.name()).put("locked",locked.name()).put("network",network.name());}
            catch(JSONException e){throw new IllegalArgumentException(e);}
            return j;
        }
        static Rule parse(JSONObject j){
            Rule r=new Rule();
            try{
                r.id=j.getString("id"); if(!r.id.matches("[a-f0-9-]{36}"))return null;
                r.name=j.getString("name");r.enabled=j.getBoolean("enabled");
                r.trigger=Trigger.valueOf(j.getString("trigger"));r.action=Action.valueOf(j.getString("action"));
                r.minute=j.getInt("minute");r.days=j.getInt("days");r.threshold=j.getInt("threshold");
                r.cooldown=j.getInt("cooldown");r.volume=j.getInt("volume");r.maxBattery=j.getInt("maxBattery");
                r.latitude=j.getDouble("latitude");r.longitude=j.getDouble("longitude");r.radius=j.getDouble("radius");
                r.charging=Condition.valueOf(j.getString("charging"));r.locked=Condition.valueOf(j.getString("locked"));
                r.network=NetCondition.valueOf(j.getString("network"));
                return r.valid()?r:null;
            }catch(Exception bad){return null;}
        }
        boolean valid(){
            return name!=null&&!name.trim().isEmpty()&&name.length()<=60&&minute>=0&&minute<1440&&days>0&&days<=127
                &&threshold>=1&&threshold<=100&&cooldown>=5&&cooldown<=1440&&volume>=0&&volume<=100
                &&maxBattery>=1&&maxBattery<=100&&Double.isFinite(latitude)&&Math.abs(latitude)<=90
                &&Double.isFinite(longitude)&&Math.abs(longitude)<=180&&Double.isFinite(radius)&&radius>=100&&radius<=50000;
        }
        boolean location(){return trigger==Trigger.GEOFENCE_ENTER||trigger==Trigger.GEOFENCE_EXIT;}
        boolean shizuku(){return action==Action.SAVER_ON||action==Action.SAVER_OFF;}
    }
    static final class Snapshot {
        final ZonedDateTime time; final long millis;
        int battery=-1; Boolean charging,locked,saver;
        Network network=Network.UNKNOWN;
        Double lat,lon,accuracy;long locationAge=Long.MAX_VALUE;
        Snapshot(ZonedDateTime time){this.time=time;millis=time.toInstant().toEpochMilli();}
    }
    static final class State {
        Match prior=Match.UNKNOWN,pending=Match.UNKNOWN;
        int observations;
        long lastRun=Long.MIN_VALUE,pendingSince;
        String dateToken="";
        JSONObject json(){
            JSONObject j=new JSONObject();
            try{j.put("prior",prior.name()).put("pending",pending.name()).put("observations",observations)
                .put("lastRun",lastRun).put("pendingSince",pendingSince).put("dateToken",dateToken);}catch(JSONException ignored){}
            return j;
        }
        static State from(JSONObject j){
            State s=new State();if(j==null)return s;
            try{s.prior=Match.valueOf(j.getString("prior"));s.pending=Match.valueOf(j.getString("pending"));
                s.observations=Math.min(2,Math.max(0,j.getInt("observations")));s.lastRun=j.getLong("lastRun");s.pendingSince=j.optLong("pendingSince");
                s.dateToken=j.getString("dateToken");}catch(Exception ignored){}
            return s;
        }
    }
    static final class Decision {
        final boolean execute;final String description;
        Decision(boolean execute,String description){this.execute=execute;this.description=description;}
    }
    static Decision test(Rule r,Snapshot x,State s,boolean global){
        if(!global||!r.enabled)return new Decision(false,"Disabled");
        if(!r.valid())return new Decision(false,"Invalid routine");
        Match trigger=match(r,x), conditions=conditions(r,x);
        Match all=and(trigger,conditions);
        if(all==Match.UNKNOWN){s.pending=Match.UNKNOWN;s.observations=0;return new Decision(false,"Waiting for available phone state or permitted fresh location");}
        if(r.trigger==Trigger.DAILY){
            if(all!=Match.YES)return new Decision(false,"Not in time window or conditions do not match");
            String date=x.time.toLocalDate().toString();
            if(!s.dateToken.isEmpty()&&date.compareTo(s.dateToken)<=0)return new Decision(false,"Already evaluated for this date");
            if(!cool(s,x,r))return new Decision(false,"Cooldown");
            s.dateToken=date;s.lastRun=x.millis;
            return new Decision(true,"Time and conditions matched");
        }
        // Require two successive, known observations before changing stable state. First sample
        // after enabling is a baseline, never an entry/exit. Unknown readings do not fabricate edges.
        if(s.pending!=all){s.pending=all;s.pendingSince=x.millis;s.observations=1;return new Decision(false,"Confirming state");}
        if(x.millis<s.pendingSince||x.millis-s.pendingSince<15000)return new Decision(false,"Confirming state");
        s.observations=Math.min(2,s.observations+1);
        if(s.observations<2)return new Decision(false,"Confirming state");
        if(s.prior==Match.UNKNOWN){s.prior=all;return new Decision(false,"Initial state recorded");}
        boolean edge=s.prior==Match.NO&&all==Match.YES;
        s.prior=all;
        if(!edge)return new Decision(false,all==Match.YES?"Already matched":"Waiting for matching state");
        if(!cool(s,x,r))return new Decision(false,"Cooldown: edge skipped");
        s.lastRun=x.millis;
        return new Decision(true,"New matching state confirmed");
    }
    private static boolean cool(State s,Snapshot x,Rule r){
        return s.lastRun==Long.MIN_VALUE||x.millis>=s.lastRun&&x.millis-s.lastRun>=r.cooldown*MINUTE;
    }
    static Match and(Match a,Match b){if(a==Match.NO||b==Match.NO)return Match.NO;return a==Match.UNKNOWN||b==Match.UNKNOWN?Match.UNKNOWN:Match.YES;}
    static Match bool(Boolean value,boolean expected){return value==null?Match.UNKNOWN:value==expected?Match.YES:Match.NO;}
    static Match network(Network actual,Network expected){return actual==Network.UNKNOWN?Match.UNKNOWN:actual==expected?Match.YES:Match.NO;}
    static Match conditions(Rule r,Snapshot x){
        Match m=Match.YES;
        if(r.maxBattery<100)m=and(m,x.battery<0?Match.UNKNOWN:x.battery<=r.maxBattery?Match.YES:Match.NO);
        if(r.charging!=Condition.ANY)m=and(m,bool(x.charging,r.charging==Condition.YES));
        if(r.locked!=Condition.ANY)m=and(m,bool(x.locked,r.locked==Condition.YES));
        if(r.network!=NetCondition.ANY)m=and(m,network(x.network,Network.valueOf(r.network.name())));
        return m;
    }
    static Match match(Rule r,Snapshot x){
        switch(r.trigger){
            case DAILY:{
                if((r.days&(1<<(x.time.getDayOfWeek().getValue()-1)))==0)return Match.NO;
                Instant scheduled=x.time.toLocalDate().atStartOfDay().plusMinutes(r.minute).atZone(x.time.getZone()).toInstant();
                long delta=x.millis-scheduled.toEpochMilli();
                return delta>=0&&delta<=45*MINUTE?Match.YES:Match.NO;
            }
            case CHARGING:return bool(x.charging,true);
            case UNPLUGGED:return bool(x.charging,false);
            case BATTERY_LOW:return x.battery<0?Match.UNKNOWN:x.battery<=r.threshold?Match.YES:Match.NO;
            case WIFI:return network(x.network,Network.WIFI);
            case MOBILE:return network(x.network,Network.MOBILE);
            case OFFLINE:return network(x.network,Network.OFFLINE);
            case LOCKED:return bool(x.locked,true);
            case UNLOCKED:return bool(x.locked,false);
            case SAVER_ON:return bool(x.saver,true);
            case GEOFENCE_ENTER:case GEOFENCE_EXIT:
                if(x.lat==null||x.lon==null||x.accuracy==null||x.locationAge<0||x.locationAge>MAX_FIX_AGE
                    ||!Double.isFinite(x.accuracy)||x.accuracy<0||x.accuracy>r.radius/2
                    ||!Double.isFinite(x.lat)||!Double.isFinite(x.lon)||Math.abs(x.lat)>90||Math.abs(x.lon)>180)return Match.UNKNOWN;
                double d=distance(r.latitude,r.longitude,x.lat,x.lon),margin=Math.max(25,x.accuracy);
                if(d+margin<r.radius)return r.trigger==Trigger.GEOFENCE_ENTER?Match.YES:Match.NO;
                if(d-margin>r.radius)return r.trigger==Trigger.GEOFENCE_EXIT?Match.YES:Match.NO;
                return Match.UNKNOWN;
            default:return Match.UNKNOWN;
        }
    }
    static double distance(double a,double b,double c,double d){
        double p=Math.toRadians(c-a),q=Math.toRadians(d-b);
        double h=Math.sin(p/2)*Math.sin(p/2)+Math.cos(Math.toRadians(a))*Math.cos(Math.toRadians(c))*Math.sin(q/2)*Math.sin(q/2);
        return 6371008.8*2*Math.asin(Math.sqrt(Math.min(1,Math.max(0,h))));
    }
    static String preview(Rule r,Snapshot x){
        return "Trigger: "+match(r,x)+" · Conditions: "+conditions(r,x)+" · Action: "+r.action.name().replace('_',' ')+" (not run)";
    }
}
