package app.shelf.sync;

import android.Manifest;
import android.app.*;
import android.content.*;
import android.content.pm.PackageManager;
import android.location.*;
import android.media.AudioManager;
import android.net.*;
import android.os.*;
import androidx.work.*;
import org.json.*;
import java.time.*;
import java.util.*;
import java.util.concurrent.TimeUnit;

/** Per-device rule store, Android state readers and fixed action allowlist. Nothing is sent to the hub. */
final class PhoneRoutines {
    static final String PREFS="phone-routines-v1", PERIODIC="phone-routines-periodic", EVENT="phone-routines-event", RECHECK="phone-routines-recheck", DAILY="phone-routines-daily";
    static final String CHANNEL="phone-routines", KEY_ACTIVE="active", KEY_BACKGROUND_LOCATION="background-location", KEY_SHIZUKU="shizuku";
    static final Object LOCK=new Object();
    private static BroadcastReceiver listener;
    private static ConnectivityManager.NetworkCallback networkListener;
    private static Handler eventHandler;
    private static Runnable queued;
    private static volatile android.os.CancellationSignal gpsRequest;
    private PhoneRoutines(){}
    static SharedPreferences prefs(Context c){return c.getSharedPreferences(PREFS,Context.MODE_PRIVATE);}
    static boolean enabled(Context c){return prefs(c).getBoolean(KEY_ACTIVE,false);}
    static boolean locationEnabled(Context c){return prefs(c).getBoolean(KEY_BACKGROUND_LOCATION,false);}
    static boolean shizukuEnabled(Context c){return prefs(c).getBoolean(KEY_SHIZUKU,false);}
    static List<PhoneRoutineEngine.Rule> rules(Context c){
        ArrayList<PhoneRoutineEngine.Rule> rules=new ArrayList<>();
        try{
            JSONArray a=new JSONArray(prefs(c).getString("rules","[]"));
            Set<String> ids=new HashSet<>();
            for(int i=0;i<Math.min(a.length(),PhoneRoutineEngine.MAX_RULES);i++){
                JSONObject j=a.optJSONObject(i);if(j==null)continue;
                PhoneRoutineEngine.Rule r=PhoneRoutineEngine.Rule.parse(j);
                if(r!=null&&ids.add(r.id))rules.add(r);
            }
        }catch(Exception ignored){}
        return rules;
    }
    static PhoneRoutineEngine.Rule find(Context c,String id){for(PhoneRoutineEngine.Rule r:rules(c))if(r.id.equals(id))return r;return null;}
    static boolean save(Context c,PhoneRoutineEngine.Rule rule){
        if(!rule.valid())return false;
        synchronized(LOCK){
            List<PhoneRoutineEngine.Rule> all=rules(c); boolean edit=false;
            JSONArray a=new JSONArray();
            for(PhoneRoutineEngine.Rule old:all){
                if(old.id.equals(rule.id)){a.put(rule.json());edit=true;}else a.put(old.json());
            }
            if(!edit){if(all.size()>=PhoneRoutineEngine.MAX_RULES)return false;a.put(rule.json());}
            PhoneRoutineEngine.State prior=state(c,rule.id), reset=new PhoneRoutineEngine.State();
            reset.lastRun=prior.lastRun; reset.dateToken=prior.dateToken;
            prefs(c).edit().putString("rules",a.toString()).putString("state-"+rule.id,reset.json().toString()).commit();
        }
        schedule(c,true);
        return true;
    }
    static void remove(Context c,String id){
        synchronized(LOCK){JSONArray a=new JSONArray();for(PhoneRoutineEngine.Rule r:rules(c))if(!r.id.equals(id))a.put(r.json());
            prefs(c).edit().putString("rules",a.toString()).remove("state-"+id).commit();}
        schedule(c,true);
    }
    static void setEnabled(Context c,boolean enabled){
        synchronized(LOCK){
            SharedPreferences.Editor ed=prefs(c).edit().putBoolean(KEY_ACTIVE,enabled);
            if(!enabled)for(PhoneRoutineEngine.Rule r:rules(c)){
                PhoneRoutineEngine.State prior=state(c,r.id), reset=new PhoneRoutineEngine.State();
                reset.lastRun=prior.lastRun;reset.dateToken=prior.dateToken;
                ed.putString("state-"+r.id,reset.json().toString());
            }
            ed.commit();
        }
        if(enabled)install(c);else {cancelGps();uninstall(c);}
        schedule(c,true);
    }
    static void setOption(Context c,String key,boolean value){
        if(!key.equals(KEY_BACKGROUND_LOCATION)&&!key.equals(KEY_SHIZUKU))return;
        synchronized(LOCK){prefs(c).edit().putBoolean(key,value).commit();}
        if(key.equals(KEY_BACKGROUND_LOCATION)&&!value)cancelGps();
        schedule(c,true);
    }
    static PhoneRoutineEngine.State state(Context c,String id){
        try{return PhoneRoutineEngine.State.from(new JSONObject(prefs(c).getString("state-"+id,"{}")));}catch(Exception e){return new PhoneRoutineEngine.State();}
    }
    static JSONArray history(Context c){
        try{return new JSONArray(prefs(c).getString("history","[]"));}catch(Exception e){return new JSONArray();}
    }
    static void clearHistory(Context c){synchronized(LOCK){prefs(c).edit().remove("history").apply();}}
    static void log(Context c,PhoneRoutineEngine.Rule r,String outcome){
        synchronized(LOCK){
            JSONArray next=new JSONArray(), old=history(c);
            try{next.put(new JSONObject().put("at",System.currentTimeMillis()).put("name",r.name)
                .put("action",r.action.name()).put("result",outcome));}
            catch(JSONException ignored){}
            for(int i=0;i<Math.min(old.length(),PhoneRoutineEngine.MAX_HISTORY-1);i++)if(old.optJSONObject(i)!=null)next.put(old.optJSONObject(i));
            prefs(c).edit().putString("history",next.toString()).commit();
        }
    }
    private static boolean work(Context c){return enabled(c)&&rules(c).stream().anyMatch(r->r.enabled);}
    static void schedule(Context context,boolean immediate){
        Context c=context.getApplicationContext();
        try{
            WorkManager wm=WorkManager.getInstance(c);
            if(!work(c)){for(String id:List.of(PERIODIC,EVENT,RECHECK,DAILY))wm.cancelUniqueWork(id);return;}
            PeriodicWorkRequest recurring=new PeriodicWorkRequest.Builder(PhoneRoutineWorker.class,15,TimeUnit.MINUTES).build();
            wm.enqueueUniquePeriodicWork(PERIODIC,ExistingPeriodicWorkPolicy.KEEP,recurring);
            planDaily(c,wm);
            if(immediate)event(c);
        }catch(RuntimeException ignored){}
    }
    static Instant nextDaily(Context c,ZonedDateTime now){
        Instant nearest=null;
        for(PhoneRoutineEngine.Rule r:rules(c))if(r.enabled&&r.trigger==PhoneRoutineEngine.Trigger.DAILY){
            for(int off=0;off<8;off++){
                LocalDate date=now.toLocalDate().plusDays(off);
                if((r.days&(1<<(date.getDayOfWeek().getValue()-1)))==0)continue;
                Instant when=date.atStartOfDay().plusMinutes(r.minute).atZone(now.getZone()).toInstant();
                if(when.isAfter(now.toInstant())&&(nearest==null||when.isBefore(nearest)))nearest=when;
            }
        }
        return nearest;
    }
    static void planDaily(Context c,WorkManager wm){
        Instant now=Instant.now(),next=nextDaily(c,ZonedDateTime.now());
        if(next==null){wm.cancelUniqueWork(DAILY);return;}
        OneTimeWorkRequest req=new OneTimeWorkRequest.Builder(PhoneRoutineWorker.class)
            .setInputData(new Data.Builder().putBoolean("daily",true).build())
            .setInitialDelay(Math.max(1000,next.toEpochMilli()-now.toEpochMilli()),TimeUnit.MILLISECONDS).build();
        // Caller is UI or a periodic worker, not the daily worker itself.
        wm.enqueueUniqueWork(DAILY,ExistingWorkPolicy.REPLACE,req);
    }
    static void event(Context context){
        Context c=context.getApplicationContext();if(!work(c))return;
        try{
            WorkManager wm=WorkManager.getInstance(c);
            wm.enqueueUniqueWork(EVENT,ExistingWorkPolicy.KEEP,new OneTimeWorkRequest.Builder(PhoneRoutineWorker.class).build());
            wm.enqueueUniqueWork(RECHECK,ExistingWorkPolicy.REPLACE,new OneTimeWorkRequest.Builder(PhoneRoutineWorker.class)
                .setInitialDelay(20,TimeUnit.SECONDS).build());
        }catch(RuntimeException ignored){}
    }
    static synchronized void install(Context context){
        Context c=context.getApplicationContext();
        if(!enabled(c)||listener!=null)return;
        eventHandler=new Handler(Looper.getMainLooper());queued=()->event(c);
        listener=new BroadcastReceiver(){
            @Override public void onReceive(Context x,Intent i){debounce();}
        };
        IntentFilter f=new IntentFilter();
        for(String action:List.of(Intent.ACTION_POWER_CONNECTED,Intent.ACTION_POWER_DISCONNECTED,Intent.ACTION_BATTERY_CHANGED,
            Intent.ACTION_SCREEN_ON,Intent.ACTION_SCREEN_OFF,Intent.ACTION_USER_PRESENT,PowerManager.ACTION_POWER_SAVE_MODE_CHANGED))f.addAction(action);
        try{
            if(Build.VERSION.SDK_INT>=33)c.registerReceiver(listener,f,Context.RECEIVER_NOT_EXPORTED);
            else c.registerReceiver(listener,f);
        }catch(RuntimeException ignored){listener=null;}
        ConnectivityManager cm=c.getSystemService(ConnectivityManager.class);
        networkListener=new ConnectivityManager.NetworkCallback(){
            @Override public void onAvailable(Network n){debounce();}
            @Override public void onLost(Network n){debounce();}
            @Override public void onCapabilitiesChanged(Network n,NetworkCapabilities caps){debounce();}
        };
        try{if(cm!=null)cm.registerDefaultNetworkCallback(networkListener);}catch(RuntimeException bad){networkListener=null;}
    }
    private static synchronized void debounce(){
        if(eventHandler!=null&&queued!=null){eventHandler.removeCallbacks(queued);eventHandler.postDelayed(queued,1500);}
    }
    static synchronized void uninstall(Context context){
        Context c=context.getApplicationContext();
        if(eventHandler!=null&&queued!=null)eventHandler.removeCallbacks(queued);
        if(listener!=null)try{c.unregisterReceiver(listener);}catch(Exception ignored){}
        if(networkListener!=null)try{c.getSystemService(ConnectivityManager.class).unregisterNetworkCallback(networkListener);}catch(Exception ignored){}
        networkListener=null;listener=null;queued=null;eventHandler=null;
    }
    private static void cancelGps(){android.os.CancellationSignal current=gpsRequest;if(current!=null)current.cancel();}
    static boolean locationPermission(Context c,boolean background){
        return c.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION)==PackageManager.PERMISSION_GRANTED
            &&(!background||Build.VERSION.SDK_INT<29||c.checkSelfPermission(Manifest.permission.ACCESS_BACKGROUND_LOCATION)==PackageManager.PERMISSION_GRANTED);
    }
    static PhoneRoutineEngine.Snapshot snapshot(Context c,boolean readLocation,boolean background){
        PhoneRoutineEngine.Snapshot x=new PhoneRoutineEngine.Snapshot(ZonedDateTime.now());
        try{Intent i=c.registerReceiver(null,new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
            if(i!=null){int level=i.getIntExtra(BatteryManager.EXTRA_LEVEL,-1),scale=i.getIntExtra(BatteryManager.EXTRA_SCALE,-1);
                if(level>=0&&scale>0)x.battery=Math.min(100,Math.round(level*100f/scale));
                int plug=i.getIntExtra(BatteryManager.EXTRA_PLUGGED,-1);if(plug>=0)x.charging=plug>0;}}
        catch(RuntimeException ignored){}
        try{PowerManager p=c.getSystemService(PowerManager.class);if(p!=null)x.saver=p.isPowerSaveMode();
            KeyguardManager k=c.getSystemService(KeyguardManager.class);if(k!=null)x.locked=k.isDeviceLocked();}
        catch(RuntimeException ignored){}
        try{ConnectivityManager cm=c.getSystemService(ConnectivityManager.class);
            if(cm!=null){Network n=cm.getActiveNetwork();NetworkCapabilities cap=n==null?null:cm.getNetworkCapabilities(n);
                if(n==null)x.network=PhoneRoutineEngine.Network.OFFLINE;
                else if(cap!=null){
                    if(cap.hasTransport(NetworkCapabilities.TRANSPORT_VPN))x.network=PhoneRoutineEngine.Network.UNKNOWN;
                    else if(cap.hasTransport(NetworkCapabilities.TRANSPORT_WIFI))x.network=PhoneRoutineEngine.Network.WIFI;
                    else if(cap.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR))x.network=PhoneRoutineEngine.Network.MOBILE;
                    else x.network=PhoneRoutineEngine.Network.OTHER;}}}
        catch(RuntimeException ignored){}
        if(readLocation&&locationEnabled(c)&&locationPermission(c,background)
            &&c.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION)==PackageManager.PERMISSION_GRANTED){
            try{
                LocationManager lm=c.getSystemService(LocationManager.class);
                // No network provider, historical track, continuous GPS service or cloud lookup.
                Location fix=lm==null||!lm.isProviderEnabled(LocationManager.GPS_PROVIDER)?null:lm.getLastKnownLocation(LocationManager.GPS_PROVIDER);
                if(background&&Build.VERSION.SDK_INT>=30&&lm!=null&&lm.isProviderEnabled(LocationManager.GPS_PROVIDER)
                    &&(fix==null||!fix.hasAccuracy()||android.os.SystemClock.elapsedRealtimeNanos()-fix.getElapsedRealtimeNanos()>PhoneRoutineEngine.MAX_FIX_AGE*1000000L)){
                    android.os.CancellationSignal cancel=new android.os.CancellationSignal();
                    gpsRequest=cancel;
                    java.util.concurrent.CountDownLatch wait=new java.util.concurrent.CountDownLatch(1);
                    java.util.concurrent.atomic.AtomicReference<Location> answer=new java.util.concurrent.atomic.AtomicReference<>();
                    try{
                        if(enabled(c)&&locationEnabled(c)&&c.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION)==PackageManager.PERMISSION_GRANTED)lm.getCurrentLocation(LocationManager.GPS_PROVIDER,cancel,Runnable::run,loc->{answer.set(loc);wait.countDown();});
                        else wait.countDown();
                        if(wait.await(12,TimeUnit.SECONDS)&&answer.get()!=null)fix=answer.get();
                    }catch(InterruptedException interrupted){Thread.currentThread().interrupt();}
                    finally{cancel.cancel();if(gpsRequest==cancel)gpsRequest=null;}
                }
                if(fix!=null&&fix.hasAccuracy()&&!fix.isFromMockProvider()){
                    long age=(android.os.SystemClock.elapsedRealtimeNanos()-fix.getElapsedRealtimeNanos())/1000000;
                    if(age>=0&&age<=PhoneRoutineEngine.MAX_FIX_AGE){
                        x.lat=fix.getLatitude();x.lon=fix.getLongitude();x.accuracy=(double)fix.getAccuracy();x.locationAge=age;
                    }
                }
            }catch(RuntimeException ignored){}
        }
        return x;
    }
    static String action(Context c,PhoneRoutineEngine.Rule r){
        // Re-check app consent at point of action; no arbitrary input reaches a shell.
        PhoneRoutineEngine.Rule current=find(c,r.id);
        if(!enabled(c)||current==null||!current.enabled||!current.json().toString().equals(r.json().toString()))return "Skipped: changed or disabled";
        if(r.location()&&(!locationEnabled(c)||!locationPermission(c,true)))return "Blocked: location approval unavailable";
        try{
            AudioManager audio=c.getSystemService(AudioManager.class);
            NotificationManager nm=c.getSystemService(NotificationManager.class);
            switch(r.action){
                case REMINDER:
                    if(nm==null||!nm.areNotificationsEnabled()||Build.VERSION.SDK_INT>=33&&c.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED)
                        return "Blocked: notification permission";
                    nm.createNotificationChannel(new NotificationChannel(CHANNEL,"Phone routines",NotificationManager.IMPORTANCE_DEFAULT));
                    NotificationChannel ch=nm.getNotificationChannel(CHANNEL);
                    if(ch==null||ch.getImportance()==NotificationManager.IMPORTANCE_NONE)return "Blocked: notification channel";
                    PendingIntent open=PendingIntent.getActivity(c,0,new Intent(c,PhoneRoutinesActivity.class),PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
                    nm.notify(r.id.hashCode(),new Notification.Builder(c,CHANNEL).setSmallIcon(R.drawable.ic_bell)
                        .setContentTitle("Phone routine").setContentText(r.name).setAutoCancel(true).setContentIntent(open).build());
                    return "Reminder posted";
                case MEDIA_VOLUME:
                    if(audio==null||audio.isVolumeFixed())return "Unavailable: fixed media volume";
                    int max=audio.getStreamMaxVolume(AudioManager.STREAM_MUSIC);
                    int min=Build.VERSION.SDK_INT>=28?audio.getStreamMinVolume(AudioManager.STREAM_MUSIC):0;
                    int target=Math.max(min,Math.min(max,Math.round(max*r.volume/100f)));
                    audio.setStreamVolume(AudioManager.STREAM_MUSIC,target,0);
                    return audio.getStreamVolume(AudioManager.STREAM_MUSIC)==target?"Media volume set":"Blocked: Android did not apply volume";
                case RING_NORMAL:case RING_VIBRATE:
                    if(audio==null||audio.isVolumeFixed()||nm==null||!nm.isNotificationPolicyAccessGranted())return "Blocked: notification policy access";
                    if(nm.getCurrentInterruptionFilter()!=NotificationManager.INTERRUPTION_FILTER_ALL)return "Skipped: Do Not Disturb active";
                    int mode=r.action==PhoneRoutineEngine.Action.RING_NORMAL?AudioManager.RINGER_MODE_NORMAL:AudioManager.RINGER_MODE_VIBRATE;
                    audio.setRingerMode(mode);
                    return audio.getRingerMode()==mode?"Ring mode set":"Blocked: ring mode unchanged";
                case SAVER_ON:case SAVER_OFF:
                    if(!shizukuEnabled(c)||!ClipWatch.shizukuAllowed())return "Blocked: Shizuku opt-in or permission unavailable";
                    boolean on=r.action==PhoneRoutineEngine.Action.SAVER_ON;
                    PowerManager pm=c.getSystemService(PowerManager.class);
                    if(pm==null)return "Unavailable: power manager";
                    if(pm.isPowerSaveMode()==on)return "Battery saver already set";
                    int exit=ClipWatch.shell("cmd","power","set-mode",on?"1":"0");
                    // Only fixed literals reach shell, no editable command or permission grant.
                    return exit==0&&pm.isPowerSaveMode()==on?"Battery saver set":"Blocked: device did not apply battery saver";
                default:return "Unsupported";
            }
        }catch(Exception|LinkageError e){return "Blocked: Android or Shizuku refused action";}
    }
    static void evaluate(Context c){
        List<PhoneRoutineEngine.Rule> selected=new ArrayList<>();
        if(!enabled(c))return;
        List<PhoneRoutineEngine.Rule> all=rules(c);
        boolean location=all.stream().anyMatch(r->r.enabled&&r.location());
        PhoneRoutineEngine.Snapshot snap=snapshot(c,location,true);
        synchronized(LOCK){
            if(!enabled(c))return;
            for(PhoneRoutineEngine.Rule r:rules(c)){
                PhoneRoutineEngine.State s=state(c,r.id);
                PhoneRoutineEngine.Decision decision=PhoneRoutineEngine.test(r,snap,s,true);
                // Reserve the occurrence before running an action; a crash never repeats a side effect.
                prefs(c).edit().putString("state-"+r.id,s.json().toString()).commit();
                if(decision.execute)selected.add(r);
            }
        }
        for(PhoneRoutineEngine.Rule r:selected){
            if(!enabled(c))break;
            log(c,r,action(c,r));
        }
    }
}
