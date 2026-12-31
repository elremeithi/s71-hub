package app.shelf.sync;

import android.content.*;
import androidx.annotation.NonNull;
import androidx.work.*;
import java.time.*;
import java.util.concurrent.TimeUnit;

/** The sole network entry for the Hijri calendar. Disabled unless explicitly opted in. */
public final class HijriRefresh extends Worker {
    static final String PERIODIC="hijri-uae-calendar-periodic";
    static final String MANUAL="hijri-uae-calendar-refresh";
    private static final Object LOCK=new Object();
    private static boolean running;
    public HijriRefresh(@NonNull Context c,@NonNull WorkerParameters p){super(c,p);}
    static void toggle(Context c,boolean enabled){
        synchronized(LOCK){HijriCalendar.prefs(c).edit().putBoolean("automatic",enabled).apply();}
        WorkManager w=WorkManager.getInstance(c);
        if(enabled){
            w.enqueueUniquePeriodicWork(PERIODIC,ExistingPeriodicWorkPolicy.KEEP,new PeriodicWorkRequest.Builder(HijriRefresh.class,15,TimeUnit.MINUTES)
                    .setConstraints(new Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()).build());
        }else w.cancelUniqueWork(PERIODIC);
    }
    static void manual(Context c){
        WorkManager.getInstance(c).enqueueUniqueWork(MANUAL,ExistingWorkPolicy.KEEP,new OneTimeWorkRequest.Builder(HijriRefresh.class)
                .setInputData(new Data.Builder().putBoolean("manual",true).build())
                .setConstraints(new Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()).build());
    }
    @NonNull @Override public Result doWork(){
        Context c=getApplicationContext();SharedPreferences p=HijriCalendar.prefs(c);boolean manual=getInputData().getBoolean("manual",false);
        long now=System.currentTimeMillis();HijriCalendar old;
        synchronized(LOCK){
            if(!manual&&!p.getBoolean("automatic",false))return Result.success();
            if(running)return Result.retry();
            try{old=HijriCalendar.load(c);}catch(Exception e){return Result.failure();}
            if(!manual&&now-p.getLong("attempt",0)<HijriCalendar.interval(old,Instant.ofEpochMilli(now))&&now>=p.getLong("attempt",0))return Result.success();
            running=true;p.edit().putLong("attempt",now).apply();
        }
        try{
            HijriCalendar fresh=HijriCalendar.download(Instant.ofEpochMilli(now));
            HijriCalendar.newer(old,fresh);
            if(fresh.index(LocalDate.now(HijriCalendar.UAE))<0)throw new java.io.IOException("Missing current month");
            synchronized(LOCK){
                if(!isStopped()&&(manual||p.getBoolean("automatic",false)))
                    p.edit().putString("cache",fresh.json).putLong("checked",System.currentTimeMillis()).putBoolean("failed",false).apply();
            }
        }catch(Exception e){synchronized(LOCK){if(!isStopped()&&(manual||p.getBoolean("automatic",false)))p.edit().putBoolean("failed",true).apply();}}
        finally{synchronized(LOCK){running=false;}}
        return Result.success();
    }
}
