package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.media.AudioAttributes;
import android.net.Uri;
import android.provider.Settings;
import android.widget.*;
import java.util.List;
import org.json.JSONObject;

final class Critical {
    static final String CHANNEL = "rp_critical_v1";
    static final String[] KEYS = {"drive","parity","login","rewrite","s61"};
    static final String[] NAMES = {"Failed or disabled drive","Parity degraded or invalid",
        "Repeated failed sign-ins","Possible ransomware activity","S61 critical system event"};
    static int index(JSONObject x) {
        for (int i=0;i<KEYS.length;i++) if (KEYS[i].equals(x.optString("critical"))) return i;
        return -1;
    }
    static boolean valid(JSONObject x) {
        int rank=x.optInt("severity");
        return index(x)>=0 && "ALERT".equals(x.optString("level")) && (rank==1||rank==2)
            && x.optString("id").matches("[a-f0-9]{16}") && x.optLong("at")>0;
    }
    static NotificationChannel channel(Context c) {
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        NotificationChannel ch=nm.getNotificationChannel(CHANNEL);
        if(ch==null) {
            ch=new NotificationChannel(CHANNEL,"Panic and critical alerts",NotificationManager.IMPORTANCE_HIGH);
            ch.setSound(Uri.parse("android.resource://"+c.getPackageName()+"/raw/alarm_pulse"),
                new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION).build());
            ch.setVibrationPattern(new long[]{0,350,120,350,120,700});
            ch.enableVibration(true);
            if(nm.isNotificationPolicyAccessGranted()) ch.setBypassDnd(true);
            nm.createNotificationChannel(ch);
        }
        return nm.getNotificationChannel(CHANNEL);
    }
    static final int TEST = 8100 + KEYS.length;
    static final String DEMO = "TEST · No incident";
    static boolean testActive(Context c) {
        for (var n:c.getSystemService(NotificationManager.class).getActiveNotifications())
            if ("critical".equals(n.getTag()) && n.getId()==TEST) return true;
        return false;
    }
    static void endTest(Context c) {
        c.getSystemService(NotificationManager.class).cancel("critical",TEST);
    }
    static String test(Context c) {
        String result=notifyUser(c,KEYS.length,DEMO);
        return result+" · "+diagnostics(c);
    }
    // Merely visiting Dashboard must not create a channel or request DND bypass.
    static String dashboardStatus(Context c) {
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        if(nm.getNotificationChannel(CHANNEL)!=null) return diagnostics(c);
        return "Notifications "+(nm.areNotificationsEnabled()?"allowed":"blocked")+
            " · Channel not created yet · Sound unavailable until setup"+
            "\nDND bypass not configured · Policy access "+(nm.isNotificationPolicyAccessGranted()?"granted":"off");
    }
    static String diagnostics(Context c) {
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        NotificationChannel ch=channel(c);
        String filter=switch(nm.getCurrentInterruptionFilter()){
            case NotificationManager.INTERRUPTION_FILTER_UNKNOWN -> "unknown";
            case NotificationManager.INTERRUPTION_FILTER_ALL -> "off";
            case NotificationManager.INTERRUPTION_FILTER_PRIORITY -> "priority";
            case NotificationManager.INTERRUPTION_FILTER_ALARMS -> "alarms only";
            case NotificationManager.INTERRUPTION_FILTER_NONE -> "total silence";
            default -> "unknown";
        };
        android.media.AudioManager audio=c.getSystemService(android.media.AudioManager.class);
        return "Notifications "+(nm.areNotificationsEnabled()?"allowed":"blocked")+
            " · Channel "+(ch.getImportance()>=4?"high":ch.getImportance()==0?"blocked":"reduced")+
            " · Sound "+(ch.getSound()==null?"off":"set")+
            " · Vibration "+(ch.shouldVibrate()?"on":"off")+
            (audio.getStreamVolume(android.media.AudioManager.STREAM_NOTIFICATION)==0?" · Volume zero":"")+
            (audio.getRingerMode()!=android.media.AudioManager.RINGER_MODE_NORMAL?" · Silent or vibrate":"")+
            "\nDND "+filter+" · Policy access "+(nm.isNotificationPolicyAccessGranted()?"granted":"off")+
            " · DND bypass "+(ch.canBypassDnd()?"on":"off");
    }
    static String notifyUser(Context c,int i,String title) {
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        if(!nm.areNotificationsEnabled()) return "Blocked · allow RaidPilot notifications";
        if(channel(c).getImportance()==NotificationManager.IMPORTANCE_NONE) return "Blocked · enable the critical channel";
        PendingIntent open=PendingIntent.getActivity(c,8100+i,new Intent(c,AlertsActivity.class),
            PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        Notification n=new Notification.Builder(c,CHANNEL).setSmallIcon(R.drawable.ic_bell)
            .setContentTitle(title).setCategory(Notification.CATEGORY_EVENT)
            .setContentText(i==KEYS.length?"Local test only · tap for alert settings":"Tap to review, acknowledge or mute")
            .setVisibility(Notification.VISIBILITY_PRIVATE).setContentIntent(open)
            .setAutoCancel(i==KEYS.length).setOngoing(i!=KEYS.length).build();
        try {
            if(i==KEYS.length) endTest(c);
            nm.notify("critical",8100+i,n);
            return "Notification submitted to Android";
        } catch(SecurityException denied) { return "Blocked by Android"; }
    }
    static synchronized void receive(Context c,List<JSONObject> events) {
        SharedPreferences p=Alerts.sp(c);
        long now=System.currentTimeMillis();
        JSONObject[] latest=new JSONObject[KEYS.length];
        for(JSONObject x:events) {
            if(!valid(x)) continue;
            long at=x.optLong("at");
            if(at>now+60_000L || now-at>30L*86400000) continue;
            int i=index(x);
            JSONObject prior=latest[i];
            if(prior==null || at>prior.optLong("at") ||
                    (at==prior.optLong("at") && x.optInt("severity")>prior.optInt("severity")))
                latest[i]=x;
        }
        for(int i=0;i<latest.length;i++) {
            JSONObject x=latest[i];
            if(x==null) continue;
            String key=KEYS[i], id=x.optString("id");
            long at=x.optLong("at"), previous=p.getLong("at."+key,0);
            int rank=x.optInt("severity");
            if(at<previous || (at==previous && rank<=p.getInt("rank."+key,0))) continue;
            SharedPreferences.Editor update=p.edit().putLong("at."+key,at).putInt("rank."+key,rank);
            if(id.equals(p.getString("last."+key,""))) {
                // Migrate the pre-timestamp dedup marker without reopening an acknowledged item.
                if(previous==0) update.apply();
                continue;
            }
            String title=(rank==2?"Escalated: ":"Critical: ")+NAMES[i];
            update.putString("last."+key,id).putString("pending."+key,title).apply();
            if(now-at<=3600000 && p.getBoolean("sound."+key,true) && p.getLong("mute."+key,0)<=now)
                notifyUser(c,i,title);
        }
    }

    private static synchronized void acknowledge(Context c,String key,String id,int index) {
        SharedPreferences p=Alerts.sp(c);
        if(!id.equals(p.getString("last."+key,""))) return;
        p.edit().remove("pending."+key).apply();
        c.getSystemService(NotificationManager.class).cancel("critical",8100+index);
    }
    static void action(Activity a,LinearLayout box,String text,Runnable run) {
        Button b=Ui.button(a,text,false);
        b.setOnClickListener(v->run.run());
        Ui.add(box,b,6);
    }
    static void settings(Activity a,Intent intent) {
        try {a.startActivity(intent);} catch(ActivityNotFoundException|SecurityException e) {
            Toast.makeText(a,"Open notification settings for RaidPilot in Android",Toast.LENGTH_LONG).show();
        }
    }
    static synchronized void panel(Activity a,LinearLayout page,Runnable redraw) {
        SharedPreferences p=Alerts.sp(a);
        NotificationManager nm=a.getSystemService(NotificationManager.class);
        LinearLayout box=Ui.card(a);
        Ui.add(page,box,10);
        box.addView(Ui.text(a,"Panic and critical alerts",18,R.color.text,true));
        for(int j=0;j<KEYS.length;j++) {
            int i=j;
            String key=KEYS[i], pending=p.getString("pending."+key,"");
            long remaining=p.getLong("mute."+key,0)-System.currentTimeMillis();
            if(!pending.isEmpty()) {
                Ui.add(box,Ui.text(a,pending,17,R.color.danger,true),10);
                long at=p.getLong("at."+key,0);
                String id=p.getString("last."+key,"");
                if(at>0 && System.currentTimeMillis()-at>3600000)
                    Ui.add(box,Ui.text(a,"Delayed · Unacknowledged on this phone · "+Ui.ago(at)
                            +". Current incident status unknown.",14,R.color.dim,false),4);
                action(a,box,"Acknowledge",()->{
                    acknowledge(a,key,id,i);
                    redraw.run();
                });
            }
            if(!pending.isEmpty() || remaining>0) action(a,box,remaining>0?"Unmute "+NAMES[i]:"Mute for 1 hour",()->{
                p.edit().putLong("mute."+key,remaining>0?0:System.currentTimeMillis()+3600000).apply();
                nm.cancel("critical",8100+i);
                redraw.run();
            });
        }
        String status=diagnostics(a)+"\nFor a pop-up, allow high importance and Pop on screen. For priority DND, allow policy access and enable Override Do Not Disturb on the critical channel. Phone settings, full silence and notification cooldown can suppress sound or pop-ups.";
        Ui.add(box,Ui.text(a,status,14,R.color.dim,false),8);
        action(a,box,"Android notification settings",()->settings(a,new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE,a.getPackageName())));
        action(a,box,"Do Not Disturb access",()->settings(a,new Intent(Settings.ACTION_NOTIFICATION_POLICY_ACCESS_SETTINGS)));
        action(a,box,"Critical channel settings",()->settings(a,new Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE,a.getPackageName()).putExtra(Settings.EXTRA_CHANNEL_ID,CHANNEL)));
        action(a,box,"Test critical sound and vibration",()->{
            String result=test(a);
            Toast.makeText(a,result.split(" · ")[0],Toast.LENGTH_LONG).show();
            redraw.run();
        });
        action(a,box,"Acknowledge test",()->{endTest(a);redraw.run();});
        Ui.add(box,Ui.text(a,"Tests this phone only. Hub delivery and monitoring are separate.",14,R.color.dim,false),8);
        JSONObject coverage;
        try {coverage=new JSONObject(p.getString("coverage","{}"));} catch(Exception e){coverage=new JSONObject();}
        Ui.add(box,Ui.text(a,Alerts.wanted(a)&&Alerts.trouble(a).isEmpty()?"Sound by category · last reported coverage":"Alerts disconnected or disabled",15,R.color.text,true),10);
        for(int j=0;j<KEYS.length;j++) {
            String key=KEYS[j];
            Switch sw=new Switch(a);
            sw.setText(NAMES[j]+(coverage.optBoolean(j<2?"array":key)?"":" · unavailable"));
            sw.setChecked(p.getBoolean("sound."+key,true));
            sw.setOnCheckedChangeListener((v,on)->p.edit().putBoolean("sound."+key,on).apply());
            Ui.add(box,sw,10);
        }
        Ui.add(box,Ui.text(a,"SMART trends and confirmed intrusion telemetry unavailable. Sign-in failures and unusual rewrites are warnings, not proof of an intrusion.",14,R.color.dim,false),8);
    }
}
