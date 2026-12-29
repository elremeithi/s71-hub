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
    static void notifyUser(Context c,int i,String title) {
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        if(!nm.areNotificationsEnabled() || channel(c).getImportance()==0) return;
        PendingIntent open=PendingIntent.getActivity(c,8100+i,new Intent(c,AlertsActivity.class),
            PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        Notification n=new Notification.Builder(c,CHANNEL).setSmallIcon(R.drawable.ic_bell)
            .setContentTitle(title).setContentText("Tap to review, acknowledge or mute")
            .setVisibility(Notification.VISIBILITY_PRIVATE).setContentIntent(open)
            .setAutoCancel(i==KEYS.length).setOngoing(i!=KEYS.length).build();
        try { nm.notify("critical",8100+i,n); } catch(SecurityException ignored) {}
    }
    static synchronized void receive(Context c,List<JSONObject> events) {
        SharedPreferences p=Alerts.sp(c);
        boolean[] used=new boolean[KEYS.length];
        for(JSONObject x:events) {
            if(!valid(x)) continue;
            int i=index(x);
            if(used[i]) continue;
            used[i]=true;
            String key=KEYS[i], id=x.optString("id");
            long age=System.currentTimeMillis()-x.optLong("at");
            if(age < -60000 || age>3600000 || id.equals(p.getString("last."+key,""))) continue;
            String title=(x.optInt("severity")==2?"Escalated: ":"Critical: ")+NAMES[i];
            p.edit().putString("last."+key,id).putString("pending."+key,title).apply();
            if(p.getBoolean("sound."+key,true) && p.getLong("mute."+key,0)<=System.currentTimeMillis())
                notifyUser(c,i,title);
        }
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
    static void panel(Activity a,LinearLayout page,Runnable redraw) {
        SharedPreferences p=Alerts.sp(a);
        NotificationManager nm=a.getSystemService(NotificationManager.class);
        NotificationChannel ch=channel(a);
        LinearLayout box=Ui.card(a);
        Ui.add(page,box,10);
        box.addView(Ui.text(a,"Panic and critical alerts",18,R.color.text,true));
        for(int j=0;j<KEYS.length;j++) {
            int i=j;
            String key=KEYS[i], pending=p.getString("pending."+key,"");
            long remaining=p.getLong("mute."+key,0)-System.currentTimeMillis();
            if(!pending.isEmpty()) {
                Ui.add(box,Ui.text(a,pending,17,R.color.danger,true),10);
                action(a,box,"Acknowledge",()->{
                    p.edit().remove("pending."+key).apply();
                    nm.cancel("critical",8100+i);
                    redraw.run();
                });
            }
            if(!pending.isEmpty() || remaining>0) action(a,box,remaining>0?"Unmute "+NAMES[i]:"Mute for 1 hour",()->{
                p.edit().putLong("mute."+key,remaining>0?0:System.currentTimeMillis()+3600000).apply();
                nm.cancel("critical",8100+i);
                redraw.run();
            });
        }
        String status="Notifications "+(nm.areNotificationsEnabled()?"allowed":"blocked")+
            " · Channel "+(ch.getImportance()>=4?"high":ch.getImportance()==0?"blocked":"reduced")+
            " · Sound "+(ch.getSound()==null?"off":"set")+
            "\nPolicy access "+(nm.isNotificationPolicyAccessGranted()?"granted":"off")+
            " · DND bypass "+(ch.canBypassDnd()?"on":"off")+
            "\nAllow policy access, then enable Override Do Not Disturb in this channel. Priority mode only. Full silence, volume and phone settings may prevent sound.";
        Ui.add(box,Ui.text(a,status,14,R.color.dim,false),8);
        action(a,box,"Do Not Disturb access",()->settings(a,new Intent(Settings.ACTION_NOTIFICATION_POLICY_ACCESS_SETTINGS)));
        action(a,box,"Critical channel settings",()->settings(a,new Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE,a.getPackageName()).putExtra(Settings.EXTRA_CHANNEL_ID,CHANNEL)));
        action(a,box,"Test critical sound and vibration",()->notifyUser(a,KEYS.length,"TEST · No incident"));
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
