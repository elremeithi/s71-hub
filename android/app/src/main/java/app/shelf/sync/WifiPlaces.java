package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.location.Location;
import org.json.*;
import java.util.*;
import java.util.function.BooleanSupplier;

/** Configuration only. Never persist the current fix or the visited place. */
final class WifiPlaces {
    static final int UNKNOWN = -2, OUTSIDE = -1;
    static final long MAX_AGE = 150000, DWELL = 60000;
    static final class Place {
        final String name, ssid;
        final double lat, lon;
        final int radius;
        final boolean keep;
        Place(String name, double lat, double lon, int radius, String ssid, boolean keep) {
            if (name.trim().isEmpty() || !(Math.abs(lat)<=90 && Math.abs(lon)<=180)
                    || radius<50 || radius>50000 || (!ssid.isEmpty() && !valid(ssid)))
                throw new IllegalArgumentException();
            this.name=name; this.lat=lat; this.lon=lon; this.radius=radius;
            this.ssid=ssid; this.keep=keep;
        }
    }
    final List<Place> places = new ArrayList<>();
    boolean restrict, map, paused, invalid;
    String fallback="hs0079";

    static boolean valid(String s) {
        return !s.trim().isEmpty() && s.getBytes(java.nio.charset.StandardCharsets.UTF_8).length<=32
                && s.chars().noneMatch(Character::isISOControl);
    }
    static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences("local_wifi_places", Context.MODE_PRIVATE);
    }
    static WifiPlaces read(Context c) {
        WifiPlaces w=new WifiPlaces();
        SharedPreferences p=prefs(c);
        w.restrict=p.getBoolean("restrict",false);
        w.map=p.getBoolean("map",false);
        w.paused=p.getBoolean("paused",false);
        w.fallback=p.getString("outside","hs0079");
        try {
            JSONArray a=new JSONArray(p.getString("places","[]"));
            for(int i=0;i<a.length();i++){
                JSONObject o=a.getJSONObject(i);
                w.places.add(new Place(o.getString("label"),o.getDouble("lat"),o.getDouble("lon"),
                        o.getInt("radius"),o.getString("ssid"),o.getBoolean("keep")));
            }
        } catch (JSONException | IllegalArgumentException e) { w.invalid=true; }
        return w;
    }
    void save(Context c) {
        JSONArray a=new JSONArray();
        try {
            for(Place z:places) a.put(new JSONObject().put("label",z.name).put("lat",z.lat)
                    .put("lon",z.lon).put("radius",z.radius).put("ssid",z.ssid).put("keep",z.keep));
        } catch(JSONException e) { throw new IllegalArgumentException(e); }
        prefs(c).edit().putString("places",a.toString()).putString("outside",fallback)
                .putBoolean("restrict",restrict).putBoolean("map",map).putBoolean("paused",paused).apply();
    }
    String error(){
        if(invalid || places.isEmpty()) return "Add a valid place first";
        if(restrict && places.stream().noneMatch(z->z.keep)) return "Mark a place for hotspot keep-alive";
        if(map && (!valid(fallback) || places.stream().anyMatch(z->!valid(z.ssid))))
            return "Choose a Wi-Fi name for every place and outside";
        return null;
    }
    static boolean fresh(Location l,long now){
        if(l==null || !l.hasAccuracy() || !(l.getAccuracy()>0 && l.getAccuracy()<=100)
                || !(Math.abs(l.getLatitude())<=90 && Math.abs(l.getLongitude())<=180)) return false;
        long t=l.getElapsedRealtimeNanos()/1000000;
        return t>0 && t<=now && now-t<=MAX_AGE;
    }
    int locate(Location l,long now){
        if(!fresh(l,now) || places.isEmpty() || invalid) return UNKNOWN;
        float[] d=new float[1];
        int zone=OUTSIDE;
        for(int i=0;i<places.size();i++){
            Place z=places.get(i);
            Location.distanceBetween(z.lat,z.lon,l.getLatitude(),l.getLongitude(),d);
            // Require the accuracy circle plus a margin to clear the boundary on either side.
            if(Math.abs(d[0]-z.radius)<=l.getAccuracy()+15) return UNKNOWN;
            if(d[0]<z.radius) {
                if(zone!=OUTSIDE) return UNKNOWN;
                zone=i;
            }
        }
        return zone;
    }
    static final class Dwell {
        private int candidate=UNKNOWN;
        private long first,last;
        int sample(int zone,long time){
            if(zone==UNKNOWN || zone!=candidate || time<last || time-last>MAX_AGE){
                candidate=zone; first=time;
            }
            last=time;
            return time-first>=DWELL ? zone : UNKNOWN;
        }
    }

    // One successful selection per settled visit. Never toggle the radio, forget a
    // network, retry a rejected join, or fight a subsequent manual selection.
    static final class Visit {
        int zone=UNKNOWN;
        long retryAt;
        boolean settled;
        String initial;
        String status="";
        String select(Hotspot.Phone phone,int here,String ssid,long now,BooleanSupplier allowed) throws Exception {
            if(here<OUTSIDE || ssid==null || !valid(ssid) || !allowed.getAsBoolean()) return "Paused";
            if(here!=zone){ zone=here; settled=false; initial=null; retryAt=0; }
            if(settled || now<retryAt) return status;
            retryAt=now+300000;
            status="Choose Wi-Fi manually";
            String raw=phone.run("cmd wifi status");
            String before=Hotspot.connected(raw);
            if(before==null) return status="Wi-Fi is off";
            if(ssid.equals(before)){ settled=true; return status="Already connected"; }
            if(before.isEmpty() && !raw.contains("Wifi is not connected")) return status;
            if(initial!=null && !initial.equals(before)){settled=true;return status="Manual selection kept";}
            initial=before;
            Integer id=Hotspot.known(phone.run("cmd wifi list-networks")).get(ssid);
            if(id==null) return status="Save this exact network in Android first";
            if(!allowed.getAsBoolean()) return "Paused";
            phone.run("cmd wifi start-scan");
            phone.sleep(5000);
            Double age=Hotspot.around(phone.run("cmd wifi list-scan-results")).get(ssid);
            if(age==null || !(age>=0 && age<30)) return status="Network unavailable · retry in 5 minutes";
            if(!before.equals(Hotspot.connected(phone.run("cmd wifi status"))) ||
                    !id.equals(Hotspot.known(phone.run("cmd wifi list-networks")).get(ssid))){
                settled=true; return status="Wi-Fi changed · manual selection kept";
            }
            if(!allowed.getAsBoolean()) return "Paused";
            settled=true;
            phone.join(id);
            phone.sleep(5000);
            return status=ssid.equals(Hotspot.connected(phone.run("cmd wifi status"))) ?
                    "Connected · manual changes respected" : "Join unconfirmed · choose Wi-Fi manually";
        }
    }
}
