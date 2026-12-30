package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.location.*;
import android.os.*;
import android.provider.Settings;
import java.util.concurrent.*;

public class WifiPlaceService extends Service implements LocationListener {
    private static final String CHANNEL="wifi_places";
    static volatile WifiPlaceService active;
    private static final int ID=78362;
    private final Handler main=new Handler(Looper.getMainLooper());
    private final ExecutorService worker=Executors.newSingleThreadExecutor();
    private LocationManager lm;
    private WifiPlaces rules;
    private WifiPlaces.Dwell dwell;
    private volatile WifiPlaces.Visit visit;
    private volatile int zone=WifiPlaces.UNKNOWN;
    private volatile long stamp;
    private volatile String message="Waiting for a precise fix";
    private boolean busy;

    static boolean enabled(Context c,String key){ return WifiPlaces.prefs(c).getBoolean(key,false); }
    static boolean managed(Context c){ return enabled(c,"restrict") || enabled(c,"map"); }
    static boolean ready(Context c){
        try {
            LocationManager lm=c.getSystemService(LocationManager.class);
            return TimelineService.fine(c) && (lm.isProviderEnabled("gps") || lm.isProviderEnabled("network"));
        } catch(RuntimeException ignored){return false;}
    }
    private boolean current(){
        return active==this && zone!=WifiPlaces.UNKNOWN && SystemClock.elapsedRealtime()-stamp<=WifiPlaces.MAX_AGE
                && ready(this) && !enabled(this,"paused");
    }
    static String target(WifiPlaces rules,int z){
        if(z==WifiPlaces.OUTSIDE) return rules.fallback;
        return z>=0 && z<rules.places.size() ? rules.places.get(z).ssid : null;
    }
    static boolean permits(Context c,String ssid){
        if(!managed(c)) return true;
        WifiPlaceService s=active;
        if(s==null || !s.current()) return false;
        int z=s.zone;
        if(z==WifiPlaces.UNKNOWN || (s.rules.restrict && (z<0 || !s.rules.places.get(z).keep))) return false;
        return !s.rules.map || (ssid!=null && ssid.equals(target(s.rules,z)));
    }
    static String status(Context c){
        if(!managed(c)) return "Location rules off";
        if(enabled(c,"paused")) return "Paused manually";
        if(!ready(c)) return "Paused · allow precise location and turn on Location";
        WifiPlaceService s=active;
        if(s==null) return "Stopped · tap Start after a restart";
        if(SystemClock.elapsedRealtime()-s.stamp>WifiPlaces.MAX_AGE) return "Waiting for a fresh fix";
        return s.message;
    }
    static void apply(Context c,WifiPlaces w){
        active=null;
        w.save(c);
        Intent i=new Intent(c,WifiPlaceService.class);
        if(managed(c) && !w.paused && w.error()==null && ready(c)){
            try { c.startForegroundService(i); return; } catch(RuntimeException ignored){}
        }
        c.stopService(i);
        if(!managed(c) && Hotspot.on(c)) HotspotService.sync(c);
    }
    @Override public IBinder onBind(Intent i){return null;}
    @Override public int onStartCommand(Intent i,int flags,int id){
        unregister();
        rules=WifiPlaces.read(this);
        if(!managed(this)||rules.paused||rules.error()!=null||!ready(this)){stopSelf();return START_NOT_STICKY;}
        dwell=new WifiPlaces.Dwell();
        visit=new WifiPlaces.Visit();
        zone=WifiPlaces.UNKNOWN;
        stamp=0;
        active=this;
        lm=getSystemService(LocationManager.class);
        getSystemService(NotificationManager.class).createNotificationChannel(
                new NotificationChannel(CHANNEL,"Wi-Fi by location",NotificationManager.IMPORTANCE_LOW));
        try {
            startForeground(ID,note());
            if(checkSelfPermission(android.Manifest.permission.ACCESS_FINE_LOCATION)!=android.content.pm.PackageManager.PERMISSION_GRANTED) throw new SecurityException();
            for(String p:new String[]{"network","gps"}) if(lm.getAllProviders().contains(p))
                lm.requestLocationUpdates(p,60000,0,this,Looper.getMainLooper());
        } catch(RuntimeException e){ unregister(); stopSelf(); }
        return START_NOT_STICKY;
    }
    private Notification note(){
        PendingIntent open=PendingIntent.getActivity(this,ID,new Intent(this,WifiPlaceActivity.class),PendingIntent.FLAG_IMMUTABLE);
        Intent panel=new Intent(Build.VERSION.SDK_INT>=29?Settings.Panel.ACTION_WIFI:Settings.ACTION_WIFI_SETTINGS);
        return new BackgroundNotice(this,CHANNEL).setSmallIcon(R.drawable.ic_hotspot)
                .setContentTitle("Wi-Fi by location").setContentText(status(this)).setOnlyAlertOnce(true)
                .setContentIntent(open).addAction(new Notification.Action.Builder(null,"Wi-Fi",
                        PendingIntent.getActivity(this,ID,panel,PendingIntent.FLAG_IMMUTABLE)).build()).build();
    }
    private void show(String s){
        message=s;
        if(active==this) getSystemService(NotificationManager.class).notify(ID,note());
    }
    private void unknown(){
        zone=WifiPlaces.UNKNOWN;
        dwell=new WifiPlaces.Dwell();
        show("Waiting for a reliable location");
    }
    @Override public void onLocationChanged(Location l){
        if(active!=this) return;
        long now=SystemClock.elapsedRealtime(), t=l.getElapsedRealtimeNanos()/1000000;
        if(t<stamp) return;
        int raw=rules.locate(l,now);
        if(raw==WifiPlaces.UNKNOWN || !ready(this)){unknown();return;}
        int previous=zone;
        if(raw!=previous) zone=WifiPlaces.UNKNOWN;
        stamp=t;
        zone=dwell.sample(raw,t);
        main.removeCallbacksAndMessages(null);
        main.postDelayed(this::unknown,WifiPlaces.MAX_AGE+1-(now-t));
        if(!current()){show("Checking location for one minute");return;}
        if(previous!=zone && Hotspot.on(this)) HotspotService.sync(this);
        if(!rules.map){show(permits(this,null)?"Hotspot allowed here":"Hotspot paused here");return;}
        if(busy) return;
        int here=zone;
        WifiPlaces.Visit v=visit;
        if(!canJoin()){show("Choose Wi-Fi manually · check Shizuku and airplane mode");return;}
        busy=true;
        worker.execute(()->{
            String result;
            try {
                synchronized(Hotspot.class){
                    result=v.select(Hotspot.phone(this),here,target(rules,here),now,
                            ()->current() && visit==v && zone==here && canJoin());
                }
            } catch(Exception e){result="Choose Wi-Fi manually";}
            String text=result;
            main.post(()->{
                busy=false;
                if(visit==v && current() && zone==here) show(text);
            });
        });
    }
    private boolean canJoin(){
        return Build.VERSION.SDK_INT>=30 && ClipWatch.shizukuAllowed()
                && Settings.Global.getInt(getContentResolver(),Settings.Global.AIRPLANE_MODE_ON,0)==0;
    }
    @Override public void onProviderDisabled(String p){unknown();}
    @Override public void onProviderEnabled(String p){}
    @Override public void onStatusChanged(String p,int s,Bundle b){}
    private void unregister(){
        if(active==this) active=null;
        if(lm!=null) lm.removeUpdates(this);
        main.removeCallbacksAndMessages(null);
    }
    @Override public void onDestroy(){unregister();worker.shutdownNow();super.onDestroy();}
}
