package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.database.ContentObserver;
import android.hardware.*;
import android.os.*;
import android.provider.Settings;

/** Explicit foreground session; pauses sensors on lock/screen off; no boot restart. */
public final class SmartBrightnessService extends Service implements SensorEventListener {
    static final String PREFS="smart-brightness-local-v1", CHANNEL="smart-brightness-v1";
    static final int ID=78429;
    static volatile SmartBrightnessService active;
    static SharedPreferences prefs(Context c){return c.getSharedPreferences(PREFS,MODE_PRIVATE);}
    static boolean permitted(Context c){return Settings.System.canWrite(c);}
    static boolean available(Context c){SensorManager sm=c.getSystemService(SensorManager.class);return sm!=null&&sm.getDefaultSensor(Sensor.TYPE_LIGHT)!=null;}
    static BrightnessLearner model(Context c){SharedPreferences p=prefs(c);return new BrightnessLearner(p.getString("knots",null),p.getInt("corrections",0));}
    static int brightness(Context c){return Settings.System.getInt(c.getContentResolver(),Settings.System.SCREEN_BRIGHTNESS,128);}
    static int mode(Context c){return Settings.System.getInt(c.getContentResolver(),Settings.System.SCREEN_BRIGHTNESS_MODE,Settings.System.SCREEN_BRIGHTNESS_MODE_MANUAL);}
    static void recover(Context c){
        SharedPreferences p=prefs(c);
        if(active!=null||!p.getBoolean("restore-pending",false)||!permitted(c))return;
        try{
            int old=p.getInt("prior-mode",0);
            // Respect a user who has already restored native adaptive brightness.
            if(mode(c)==Settings.System.SCREEN_BRIGHTNESS_MODE_MANUAL&&old==Settings.System.SCREEN_BRIGHTNESS_MODE_AUTOMATIC)
                if(!Settings.System.putInt(c.getContentResolver(),Settings.System.SCREEN_BRIGHTNESS_MODE,old))return;
            p.edit().remove("restore-pending").remove("prior-mode").apply();
        }catch(RuntimeException ignored){}
    }
    private final Handler main=new Handler(Looper.getMainLooper());
    private SensorManager manager;
    private Sensor light;
    private BrightnessLearner learner;
    private boolean running, listening, receiverRegistered, observerRegistered, restoring;
    private int expected=-1, lastObserved=-1, candidate=-1;
    private long ownWriteAt=-10000, manualAt=-10000, lastTick, stableSince;
    private double lux=-1, stable=-1, rawLux=-1;
    private final Runnable tick=this::tick;
    private final Runnable finishCorrection=this::finishCorrection;
    private final BroadcastReceiver screen=new BroadcastReceiver(){@Override public void onReceive(Context c,Intent i){updateSensor();}};
    private final ContentObserver observer=new ContentObserver(main){@Override public void onChange(boolean self){observe();}};
    @Override public IBinder onBind(Intent i){return null;}
    private boolean screenReady(){
        PowerManager p=getSystemService(PowerManager.class);
        KeyguardManager k=getSystemService(KeyguardManager.class);
        return p!=null&&p.isInteractive()&&(k==null||!k.isKeyguardLocked());
    }
    static String status(Context c){
        SmartBrightnessService s=active;
        if(s==null)return prefs(c).getBoolean("restore-pending",false)?"Stopped unexpectedly; restore Android brightness mode":"Off";
        if(!s.listening)return "Waiting for unlocked screen";
        if(!BrightnessLearner.validLux(s.lux))return "Waiting for light sensor";
        if(SystemClock.elapsedRealtime()-s.manualAt<30000)return "Manual adjustment respected";
        return "Active · "+Math.round(s.lux)+" lux · "+Math.round(brightness(c)*100f/255)+"% brightness";
    }
    private Notification note(){
        PendingIntent open=PendingIntent.getActivity(this,ID,new Intent(this,SmartBrightnessActivity.class),PendingIntent.FLAG_IMMUTABLE);
        PendingIntent stop=PendingIntent.getService(this,ID+1,new Intent(this,SmartBrightnessService.class).setAction("stop"),PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this,CHANNEL).setSmallIcon(R.drawable.ic_brightness)
            .setContentTitle("Smart brightness").setContentText("On-device adaptive brightness · tap to manage")
            .setOngoing(true).setOnlyAlertOnce(true).setContentIntent(open)
            .addAction(new Notification.Action.Builder(null,"Stop",stop).build()).build();
    }
    @Override public int onStartCommand(Intent i,int f,int id){
        if(i!=null&&"stop".equals(i.getAction())){stopSelf();return START_NOT_STICKY;}
        if(running)return START_NOT_STICKY;
        if(!permitted(this)||!available(this)){stopSelf();return START_NOT_STICKY;}
        recover(this);
        if(prefs(this).getBoolean("restore-pending",false)){stopSelf();return START_NOT_STICKY;}
        manager=getSystemService(SensorManager.class);light=manager.getDefaultSensor(Sensor.TYPE_LIGHT);
        learner=model(this);
        try{
            getSystemService(NotificationManager.class).createNotificationChannel(new NotificationChannel(CHANNEL,"Smart brightness",NotificationManager.IMPORTANCE_LOW));
            startForeground(ID,note());
            int old=mode(this);
            if(!prefs(this).edit().putBoolean("restore-pending",true).putInt("prior-mode",old).commit())throw new IllegalStateException();
            if(!Settings.System.putInt(getContentResolver(),Settings.System.SCREEN_BRIGHTNESS_MODE,Settings.System.SCREEN_BRIGHTNESS_MODE_MANUAL))throw new SecurityException();
            lastObserved=brightness(this);
            IntentFilter filter=new IntentFilter();filter.addAction(Intent.ACTION_SCREEN_ON);filter.addAction(Intent.ACTION_SCREEN_OFF);filter.addAction(Intent.ACTION_USER_PRESENT);
            if(Build.VERSION.SDK_INT>=33)registerReceiver(screen,filter,Context.RECEIVER_NOT_EXPORTED);else registerReceiver(screen,filter);
            receiverRegistered=true;
            getContentResolver().registerContentObserver(Settings.System.getUriFor(Settings.System.SCREEN_BRIGHTNESS),false,observer);
            observerRegistered=true;
            getContentResolver().registerContentObserver(Settings.System.getUriFor(Settings.System.SCREEN_BRIGHTNESS_MODE),false,observer);
            running=true;active=this;updateSensor();
        }catch(RuntimeException e){stopSelf();}
        return START_NOT_STICKY;
    }
    private void updateSensor(){
        if(!running)return;
        boolean want=screenReady();
        if(want==listening)return;
        if(!want){
            manager.unregisterListener(this);listening=false;lux=stable=rawLux=-1;candidate=-1;main.removeCallbacks(finishCorrection);main.removeCallbacks(tick);
        }else{
            lux=stable=rawLux=-1;stableSince=0;lastObserved=brightness(this);
            listening=manager.registerListener(this,light,SensorManager.SENSOR_DELAY_NORMAL);
            if(!listening)stopSelf();else {main.removeCallbacks(tick);main.post(tick);}
        }
    }
    @Override public void onSensorChanged(SensorEvent event){
        if(!running||!listening||event.sensor.getType()!=Sensor.TYPE_LIGHT||event.values.length==0)return;
        double raw=event.values[0];if(!BrightnessLearner.validLux(raw))return;
        // A logarithmic EMA tames transient shadows; on-change light sensors may emit once.
        rawLux=raw;
        if(lux<0){lux=stable=raw;stableSince=SystemClock.elapsedRealtime();}
        else if(Math.abs(Math.log1p(raw)-Math.log1p(stable))>.30){stable=raw;stableSince=SystemClock.elapsedRealtime();}
    }
    @Override public void onAccuracyChanged(Sensor sensor,int accuracy){}
    private void observe(){
        if(!running||restoring)return;
        if(!permitted(this)){stopSelf();return;}
        if(mode(this)!=Settings.System.SCREEN_BRIGHTNESS_MODE_MANUAL){stopSelf();return;}
        int now=brightness(this);
        if(now==lastObserved)return;lastObserved=now;
        if(now==expected&&SystemClock.elapsedRealtime()-ownWriteAt<2500)return;
        expected=-1;manualAt=SystemClock.elapsedRealtime();
        candidate=now;
        main.removeCallbacks(finishCorrection);
        if(listening&&BrightnessLearner.validLux(lux)&&manualAt-stableSince>=1800)
            main.postDelayed(finishCorrection,1500);
    }
    private void finishCorrection(){
        if(!running||!listening||!screenReady()||!permitted(this)||mode(this)!=0||candidate!=brightness(this)||candidate<5)return;
        if(SystemClock.elapsedRealtime()-stableSince<1800)return;
        if(learner.learn(lux,candidate))prefs(this).edit().putString("knots",learner.encode()).putInt("corrections",learner.corrections()).apply();
        candidate=-1;
    }
    private void tick(){
        if(!running)return;
        if(!permitted(this)||mode(this)!=0){stopSelf();return;}
        updateSensor();observe();
        long now=SystemClock.elapsedRealtime();
        if(listening&&BrightnessLearner.validLux(rawLux)) lux=Math.expm1(.65*Math.log1p(lux)+.35*Math.log1p(rawLux));
        if(listening&&BrightnessLearner.validLux(lux)&&now-stableSince>=1800&&now-manualAt>=30000&&now-lastTick>=1200){
            lastTick=now;int current=brightness(this),next=BrightnessLearner.next(current,learner.predict(lux));
            if(next!=current)try{
                expected=next;ownWriteAt=now;
                if(!Settings.System.putInt(getContentResolver(),Settings.System.SCREEN_BRIGHTNESS,next)){stopSelf();return;}
                lastObserved=next;
            }catch(RuntimeException e){stopSelf();return;}
        }
        if(listening)main.postDelayed(tick,1200);
    }
    @Override public void onDestroy(){
        running=false;restoring=true;main.removeCallbacksAndMessages(null);
        if(manager!=null)manager.unregisterListener(this);
        if(receiverRegistered)unregisterReceiver(screen);
        if(observerRegistered)getContentResolver().unregisterContentObserver(observer);
        if(active==this)active=null;
        // If an external user selected automatic brightness, leave it exactly as selected.
        recover(this);
        stopForeground(STOP_FOREGROUND_REMOVE);super.onDestroy();
    }
}
