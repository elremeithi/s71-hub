package app.shelf.sync;
import android.app.*;
import android.content.*;
import android.database.sqlite.SQLiteDatabase;
import android.os.*;
import java.util.concurrent.*;
import static app.shelf.sync.BatteryBook.*;

final class BatteryWatch extends BroadcastReceiver {
    static final ExecutorService IO=Executors.newSingleThreadExecutor();
    static final String CHANNEL="battery_thresholds_v1";
    private boolean listening;
    private Point last;
    private int previous=-1;
    void update(Context c){
        Context app=c.getApplicationContext();
        boolean enabled=prefs(c).getBoolean("record",false);
        if(enabled==listening)return;
        listening=enabled;
        last=null;previous=-1;
        if(enabled){
            IntentFilter f=new IntentFilter(Intent.ACTION_BATTERY_CHANGED);
            f.addAction(Intent.ACTION_SCREEN_ON); f.addAction(Intent.ACTION_SCREEN_OFF);
            app.registerReceiver(this,f);
        }else{
            app.unregisterReceiver(this);
            app.getSystemService(NotificationManager.class).cancel(78021);
        }
    }
    static int flags(Point p,SharedPreferences s){
        return (s.getBoolean("high",false)&&p.level>=s.getInt("upper",85)?1:0)|
            (s.getBoolean("low",false)&&p.level<=s.getInt("lower",20)?2:0)|
            (s.getBoolean("hot",false)&&p.temp!=NA&&p.temp>=s.getInt("limit",42)*10?4:0);
    }
    static String alert(int before,int after,boolean plugged,boolean now,SharedPreferences s){
        if(before<0)return "";
        int rise=after&~before;
        if((rise&4)!=0)return "High battery temperature";
        if((rise&2)!=0)return "Battery low";
        if((rise&1)!=0)return "Charge target reached";
        if(now!=plugged&&s.getBoolean(now?"connect":"disconnect",false))return now?"Power connected":"Power disconnected";
        return "";
    }
    static NotificationChannel channel(Context c){
        NotificationChannel n=new NotificationChannel(CHANNEL,"Battery alerts",NotificationManager.IMPORTANCE_HIGH);
        n.enableVibration(true);
        NotificationManager m=c.getSystemService(NotificationManager.class);
        m.createNotificationChannel(n);
        return m.getNotificationChannel(CHANNEL);
    }
    public void onReceive(Context c,Intent i){
        if(!listening||!prefs(c).getBoolean("record",false))return;
        Point p=read(c,Intent.ACTION_BATTERY_CHANGED.equals(i.getAction())?i:null);
        if(p==null)return;
        SharedPreferences s=prefs(c);
        int mask=flags(p,s);
        String msg=alert(previous,mask,last!=null&&last.plug!=0,p.plug!=0,s);
        previous=mask;
        if(!msg.isEmpty()&&c.getSystemService(NotificationManager.class).areNotificationsEnabled()){
            channel(c);
            Notification n=new Notification.Builder(c,CHANNEL).setSmallIcon(R.drawable.ic_battery)
                .setContentTitle(msg).setContentText(p.level+"% · "+p.source()).setAutoCancel(true)
                .setContentIntent(BatteryWidget.open(c)).build();
            try{c.getSystemService(NotificationManager.class).notify(78021,n);}catch(SecurityException ignored){}
        }
        if(last!=null&&last.level==p.level&&last.screen==p.screen&&last.plug==p.plug&&p.t>=last.t&&p.t-last.t<120000)return;
        last=p;
        BatteryWidget.refresh(c,p);
        PendingResult result=goAsync();
        IO.execute(()->{
            try(BatteryBook book=new BatteryBook(c)){
                if(!prefs(c).getBoolean("record",false))return;
                SQLiteDatabase d=book.getWritableDatabase();
                d.beginTransaction();
                try{
                    insert(d,p);
                    d.execSQL("DELETE FROM samples WHERE rowid IN (SELECT rowid FROM samples ORDER BY utc_ms DESC LIMIT -1 OFFSET "+MAX+")");
                    d.setTransactionSuccessful();
                }finally{d.endTransaction();}
            }catch(RuntimeException e){s.edit().putBoolean("error",true).apply();}
            finally{if(result!=null)result.finish();}
        });
    }
}
