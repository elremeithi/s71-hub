package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.os.Build;
import android.media.*;
import java.time.*;

public final class PrayerAlerts extends BroadcastReceiver {
    static final String CHANNEL="prayer-alerts-v1", SILENT="prayer-playing-v1";
    static final String ACTION="app.shelf.sync.PRAYER_ALERT";
    static final int REQUEST=71281, NOTE=71282;
    static NotificationManager manager(Context c){return c.getSystemService(NotificationManager.class);}
    static void channels(Context c){
        NotificationManager nm=manager(c);
        NotificationChannel ch=new NotificationChannel(CHANNEL,"Prayer times • Athan",NotificationManager.IMPORTANCE_HIGH);
        ch.setDescription("Local prayer reminders; respects your notification settings");
        nm.createNotificationChannel(ch);
        NotificationChannel silent=new NotificationChannel(SILENT,"Playing your Athan recording",NotificationManager.IMPORTANCE_LOW);
        silent.setSound(null,null);nm.createNotificationChannel(silent);
    }
    private static PendingIntent alarm(Context c){return PendingIntent.getBroadcast(c,REQUEST,new Intent(c,PrayerAlerts.class).setAction(ACTION),PendingIntent.FLAG_UPDATE_CURRENT|PendingIntent.FLAG_IMMUTABLE);}
    static boolean audibleChannel(Context c){
        NotificationChannel channel=manager(c).getNotificationChannel(CHANNEL);
        return channel!=null && channel.getImportance()>=NotificationManager.IMPORTANCE_DEFAULT && channel.getSound()!=null;
    }
    static boolean exact(Context c){return Build.VERSION.SDK_INT<31||c.getSystemService(AlarmManager.class).canScheduleExactAlarms();}
    static final class Next {final PrayerEngine.Day day;final int prayer;Next(PrayerEngine.Day d,int i){day=d;prayer=i;}}
    static Next next(PrayerPrefs p,Instant now,int mask){
        if(!p.located()||mask==0)return null;
        LocalDate today=now.atZone(p.zone()).toLocalDate();
        // Isha on previous local date might be after midnight; search chronological candidates.
        Next earliest=null;
        for(int d=-1;d<=2;d++){
            PrayerEngine.Day day=p.day(today.plusDays(d));
            int i=PrayerEngine.next(day,now,mask);
            if(i>=0&&(earliest==null||day.time[i].isBefore(earliest.day.time[earliest.prayer])))earliest=new Next(day,i);
        }
        return earliest;
    }
    static void cancel(Context c){c.getSystemService(AlarmManager.class).cancel(alarm(c));new PrayerPrefs(c).prefs.edit().remove("scheduled").remove("scheduledPrayer").remove("scheduledSource").apply();}
    static void refresh(Context c){
        PrayerPrefs p=new PrayerPrefs(c);
        cancel(c);
        if(p.mask()==0||!p.located())return;
        Instant now=Instant.now();
        Next next=next(p,now,p.mask());
        // If official-only cache is exhausted, recheck after twelve hours without announcing a made-up time.
        long when=next==null?now.plusSeconds(43200).toEpochMilli():next.day.time[next.prayer].toEpochMilli();
        p.prefs.edit().putLong("scheduled",when).putInt("scheduledPrayer",next==null?-1:next.prayer).putString("scheduledSource",next==null?"":next.day.source).apply();
        AlarmManager am=c.getSystemService(AlarmManager.class);
        try{
            if(exact(c))am.setExactAndAllowWhileIdle(AlarmManager.RTC_WAKEUP,when,alarm(c));
            else am.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP,when,alarm(c));
        }catch(SecurityException denied){am.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP,when,alarm(c));}
    }
    static PendingIntent screen(Context c){return PendingIntent.getActivity(c,REQUEST,new Intent(c,PrayerActivity.class),PendingIntent.FLAG_UPDATE_CURRENT|PendingIntent.FLAG_IMMUTABLE);}
    static Notification.Builder note(Context c,String channel,String title,String text){
        return new Notification.Builder(c,channel).setSmallIcon(R.drawable.ic_alarm).setContentTitle(title).setContentText(text).setContentIntent(screen(c)).setVisibility(Notification.VISIBILITY_PRIVATE).setAutoCancel(true);
    }
    public void onReceive(Context context,Intent intent){
        PrayerPrefs p=new PrayerPrefs(context);
        if(ACTION.equals(intent.getAction())){
            long scheduled=p.prefs.getLong("scheduled",0);
            int index=p.prefs.getInt("scheduledPrayer",-1);
            long delay=System.currentTimeMillis()-scheduled;
            // No stale call to prayer after power loss/clock jump; no duplicates after settings change.
            if(index>=0&&index<6&&(p.mask()&(1<<index))!=0&&delay>=0&&delay<120000&&manager(context).areNotificationsEnabled()){
                String detail=p.name()+" · "+p.prefs.getString("scheduledSource","");
                channels(context);
                boolean custom=false;
                if(p.flag("customAudio")&&PrayerAudio.file(context).isFile()&&audibleChannel(context)&&manager(context).getCurrentInterruptionFilter()==NotificationManager.INTERRUPTION_FILTER_ALL){
                    try{context.startForegroundService(new Intent(context,PrayerAudio.class).putExtra("title",PrayerEngine.NAMES[index]+" • Athan").putExtra("detail",detail));custom=true;}
                    catch(RuntimeException blocked){/* Standard tone is fallback if Android blocks FGS. */}
                }
                if(!custom)manager(context).notify(NOTE,note(context,CHANNEL,PrayerEngine.NAMES[index]+" • Prayer time",detail).build());
            }
        }
        refresh(context);
    }
}
