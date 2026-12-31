package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.os.Build;
import java.time.ZoneId;

/** Local clock boundaries only. No location in intents, alarms or notifications. */
public final class TimelineBoundary extends BroadcastReceiver {
    static final String PAUSE="timeline.pause", STOP="timeline.stop";
    static final int REMINDER=7296;

    static TimelineHours hours(SharedPreferences p) {
        return new TimelineHours(p.getString("zone",ZoneId.systemDefault().getId()),
                p.getInt("days",127),p.getString("ranges","08:00-18:00"));
    }

    static boolean visible(Context c) {
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        NotificationChannel ch=nm.getNotificationChannel(TimelineService.CH);
        return nm.areNotificationsEnabled() && (ch==null || ch.getImportance()!=NotificationManager.IMPORTANCE_NONE);
    }

    static String blocked(Context c,long now) {
        SharedPreferences p=TimelineService.sp(c);
        if (!TimelineService.on(c)) return "Off";
        if (p.getBoolean("paused",false)) return "Paused";
        if (!ClipClient.allows(c,"timeline")) return "Not signed in to the hub";
        if (!TimelineService.allowed(c)) return "Waiting for location access";
        if (!visible(c)) return "Waiting for notification access";
        if (p.getBoolean("scheduled",false)) {
            try { if (!hours(p).covers(now)) return "Waiting for scheduled hours"; }
            catch (RuntimeException e) { return "Paused · check schedule"; }
        }
        return null;
    }

    static boolean accepts(Context c,long fix,long now) {
        SharedPreferences p=TimelineService.sp(c);
        if (fix<=0 || fix>now || fix<p.getLong("since",0L) || blocked(c,now)!=null) return false;
        return !p.getBoolean("scheduled",false) || hours(p).covers(fix);
    }

    static PendingIntent action(Context c,String action) {
        return PendingIntent.getBroadcast(c,0,new Intent(c,TimelineBoundary.class).setAction(action),PendingIntent.FLAG_IMMUTABLE);
    }

    static void plan(Context c) {
        AlarmManager am=c.getSystemService(AlarmManager.class);
        PendingIntent pi=action(c,"timeline.boundary");
        am.cancel(pi);
        SharedPreferences p=TimelineService.sp(c);
        if (!TimelineService.on(c) || !p.getBoolean("scheduled",false) || p.getBoolean("paused",false) || !ClipClient.allows(c,"timeline")) return;
        long at;
        try { at=hours(p).next(System.currentTimeMillis()); }
        catch (RuntimeException invalid) {return;}
        if (Build.VERSION.SDK_INT<31 || am.canScheduleExactAlarms()) {
            try { am.setExactAndAllowWhileIdle(AlarmManager.RTC_WAKEUP,at,pi); return; }
            catch (SecurityException ignored) { /* Access can change between check and call. */ }
        }
        am.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP,at,pi);
    }

    static void waiting(Context c) {
        TimelineService.state="Waiting for Android · open Timeline recording";
        if (blocked(c,System.currentTimeMillis())!=null) return;
        TimelineService.channel(c);
        Notification n=new Notification.Builder(c,TimelineService.CH)
            .setSmallIcon(R.drawable.hub_timeline).setContentTitle("Timeline is waiting")
            .setContentText("Tap to resume recording while your recording hours are active")
            .setContentIntent(PendingIntent.getActivity(c,0,new Intent(c,TimelineActivity.class),PendingIntent.FLAG_IMMUTABLE))
            .setAutoCancel(true).build();
        try { c.getSystemService(NotificationManager.class).notify(REMINDER,n); }
        catch (SecurityException ignored) { }
    }

    @Override public void onReceive(Context c,Intent i) {
        if (PAUSE.equals(i.getAction())) TimelineService.sp(c).edit().putBoolean("paused",true).apply();
        if (STOP.equals(i.getAction())) TimelineService.sp(c).edit().putBoolean("on",false).putBoolean("paused",false).apply();
        TimelineService.sync(c,true);
    }
}
