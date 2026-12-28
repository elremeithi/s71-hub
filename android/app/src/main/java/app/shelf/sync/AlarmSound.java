package app.shelf.sync;

import android.app.*;
import android.os.*;
import android.media.*;
import android.content.*;
import org.json.*;

/** Rings and shakes until the alarm is answered. From Rise 1.4. */
public class AlarmSound extends Service {
    static final String CHANNEL="alarms";
    static void channel(Context c){
        NotificationChannel ch=new NotificationChannel(CHANNEL,"Ringing alarms",NotificationManager.IMPORTANCE_HIGH);
        ch.setSound(null,null);
        ch.setLockscreenVisibility(Notification.VISIBILITY_PUBLIC);
        c.getSystemService(NotificationManager.class).createNotificationChannel(ch);
    }
    final Handler handler=new Handler(Looper.getMainLooper());
    void fadeIn(float target,int seconds){
        long start=SystemClock.elapsedRealtime();
        Runnable ramp=new Runnable(){
            public void run(){
                if(player==null)return;
                float progress=Math.min(1f,(SystemClock.elapsedRealtime()-start)/(seconds*1000f));
                float volume=target*(0.1f+progress*0.9f);
                player.setVolume(volume,volume);
                if(progress<1f)handler.postDelayed(this,200);
            }
        };
        ramp.run();
    }
    static AudioAttributes attributes(){
        return new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_ALARM)
                .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION).build();
    }
    // Stable persisted indexes. Append new sounds only.
    private static final int[] TONES={R.raw.alarm_day,R.raw.alarm_chime,R.raw.alarm_pulse,R.raw.alarm_piano,
        R.raw.alarm_marimba,R.raw.alarm_musicbox,R.raw.alarm_garden,R.raw.alarm_arcade,R.raw.alarm_bell};
    static int resource(int index){return TONES[index>=0&&index<TONES.length?index:0];}
    MediaPlayer player;
    Vibrator vibrator;
    String playing="";
    public IBinder onBind(Intent i){return null;}
    public int onStartCommand(Intent intent,int flags,int id){
        try{
            JSONObject state=new JSONObject(AlarmClock.read(this));
            JSONObject a=state.getJSONArray("queue").optJSONObject(0);
            if(a==null){stopSelf();return START_NOT_STICKY;}
            channel(this);
            PendingIntent show=AlarmClock.screen(this);
            Notification n=new Notification.Builder(this,CHANNEL)
                .setSmallIcon(R.drawable.ic_alarm_rings).setContentTitle(a.getString("label"))
                .setContentText("Tap to answer the alarm")
                .setCategory(Notification.CATEGORY_ALARM).setOngoing(true).setOnlyAlertOnce(true)
                .setContentIntent(show).setFullScreenIntent(show,true).build();
            startForeground(7100,n);
            if(playing.equals(a.toString()))return START_STICKY;
            release();
            playing=a.toString();
            AudioAttributes attrs=attributes();
            vibrator=getSystemService(Vibrator.class);
            int pattern=state.optInt("vibration",1);
            if(pattern!=0&&vibrator!=null&&vibrator.hasVibrator()){
                long[] pulse=pattern==2?new long[]{0,180,160,180,160,180,850}:
                    pattern==3?new long[]{0,1200,600}:new long[]{0,500,350,500,1200};
                vibrator.vibrate(VibrationEffect.createWaveform(pulse,0),attrs);
            }

            player=MediaPlayer.create(this,resource(a.optInt("tone",0)),attrs,AudioManager.AUDIO_SESSION_ID_GENERATE);
            // an alarm that stays silent is the worst there is: then the phone's own sound
            if(player==null)player=MediaPlayer.create(this,RingtoneManager.getDefaultUri(RingtoneManager.TYPE_ALARM),null,attrs,AudioManager.AUDIO_SESSION_ID_GENERATE);
            float vol=state.optInt("volume",65)/100f;
            player.setWakeMode(this,PowerManager.PARTIAL_WAKE_LOCK);
            int seconds=a.optBoolean("timer")?0:state.optInt("fade",0);
            if(seconds>0)fadeIn(vol,seconds);
            else player.setVolume(vol,vol);
            player.setLooping(true);
            player.start();
        }catch(Exception e){android.util.Log.e("RaidPilot","Playback failed",e);}
        return START_STICKY;
    }
    void release(){
        handler.removeCallbacksAndMessages(null);
        if(player!=null){player.release();player=null;}
        if(vibrator!=null)vibrator.cancel();
    }
    public void onDestroy(){release();super.onDestroy();}
}
