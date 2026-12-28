package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.os.*;
import org.json.*;
import java.util.Calendar;

/** The alarms and the timer: what's set, and Android's wake-up for the next one. They ring without RaidPilot's server. From Rise 1.4. */
public class AlarmClock extends BroadcastReceiver {
    static final String FIRE="app.shelf.sync.alarm.FIRE";
    static final int FLAGS=PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT;
    static SharedPreferences prefs(Context c){
        return c.createDeviceProtectedStorageContext().getSharedPreferences("alarms",0);
    }
    static String read(Context c){return prefs(c).getString("state","null");}
    static boolean exact(Context c){
        return Build.VERSION.SDK_INT<31 || c.getSystemService(AlarmManager.class).canScheduleExactAlarms();
    }
    static PendingIntent screen(Context c){
        return PendingIntent.getActivity(c,7100,new Intent(c,AlarmsActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK|Intent.FLAG_ACTIVITY_SINGLE_TOP),FLAGS);
    }
    static long next(JSONObject a,long now)throws JSONException{
        String[] hm=a.getString("time").split(":");
        String days=a.getString("repeat");
        Calendar d=Calendar.getInstance();
        for(int i=0;i<=7;i++){
            d.setTimeInMillis(now);
            d.add(Calendar.DATE,i);
            d.set(Calendar.HOUR_OF_DAY,Integer.parseInt(hm[0]));
            d.set(Calendar.MINUTE,Integer.parseInt(hm[1]));
            d.set(Calendar.SECOND,0);
            d.set(Calendar.MILLISECOND,0);
            if(d.getTimeInMillis()>now && (days.isEmpty()||days.contains(""+(d.get(Calendar.DAY_OF_WEEK)-1))))
                return d.getTimeInMillis();
        }
        throw new JSONException("No matching day");
    }
    static synchronized void store(Context c,JSONObject state)throws JSONException{
        long when=Long.MAX_VALUE;
        JSONArray list=state.getJSONArray("alarms");
        for(int i=0;i<list.length();i++){
            JSONObject a=list.getJSONObject(i);
            if(a.getBoolean("on"))when=Math.min(when,a.getLong("due"));
        }
        JSONObject timer=state.optJSONObject("timer");
        if(timer!=null)when=Math.min(when,timer.optLong("end",Long.MAX_VALUE));
        prefs(c).edit().putString("state",state.toString()).commit();
        AlarmManager am=c.getSystemService(AlarmManager.class);
        PendingIntent event=PendingIntent.getBroadcast(c,7101,new Intent(c,AlarmClock.class).setAction(FIRE),FLAGS);
        if(when==Long.MAX_VALUE||!exact(c))am.cancel(event);
        else try{am.setAlarmClock(new AlarmManager.AlarmClockInfo(when,screen(c)),event);}
        catch(SecurityException ignored){am.cancel(event);}
        if(state.getJSONArray("queue").length()==0)c.stopService(new Intent(c,AlarmSound.class));
    }
    static synchronized void refresh(Context c,String action)throws JSONException{
        if(read(c).equals("null"))return;
        JSONObject state=new JSONObject(read(c));
        long now=System.currentTimeMillis();
        boolean changed=Intent.ACTION_TIME_CHANGED.equals(action)||Intent.ACTION_TIMEZONE_CHANGED.equals(action);
        JSONArray list=state.getJSONArray("alarms"),queue=state.getJSONArray("queue");
        for(int i=0;i<list.length();i++){
            JSONObject a=list.getJSONObject(i);
            if(!a.getBoolean("on"))continue;
            if(changed&&!a.has("until"))a.put("due",next(a,now));
            if(a.getLong("due")<=now){
                if(now-a.getLong("due")<3600000)queue.put(new JSONObject(a.toString()));
                a.remove("until");
                a.remove("used");
                if(a.getString("repeat").isEmpty())a.put("on",false);
                else a.put("due",next(a,now));
            }
        }
        JSONObject timer=state.optJSONObject("timer");
        if(timer!=null&&timer.optLong("end",Long.MAX_VALUE)<=now){
            state.remove("timer");
            queue.put(new JSONObject().put("timer",true).put("label","Timer").put("chain",new JSONArray()).put("snooze",0).put("tone",state.optInt("timerTone",0)));
        }
        store(c,state);
        if(queue.length()>0){
            // Android 15 restricts starting playback directly from boot receivers.
            if(action!=null&&action.endsWith("BOOT_COMPLETED")&&exact(c)){
                AlarmManager am=c.getSystemService(AlarmManager.class);
                am.setAlarmClock(new AlarmManager.AlarmClockInfo(now+2000,screen(c)),
                    PendingIntent.getBroadcast(c,7102,new Intent(c,AlarmClock.class).setAction(FIRE),FLAGS));
            }else c.startForegroundService(new Intent(c,AlarmSound.class));
        }
    }
    static final String TOGGLE="app.shelf.sync.alarm.TOGGLE_TIMER";
    static synchronized void toggleTimer(Context c)throws JSONException{
        JSONObject state=new JSONObject(read(c));
        JSONObject t=state.optJSONObject("timer");
        if(t==null||state.getJSONArray("queue").length()>0)return;
        long now=System.currentTimeMillis();
        if(t.has("end")){
            long left=t.getLong("end")-now;
            if(left<=0)return;
            t.remove("end");
            t.put("left",left);
        }else{
            t.put("end",now+t.getLong("left"));
            t.remove("left");
        }
        store(c,state);
    }
    public void onReceive(Context c,Intent i){
        try{if(TOGGLE.equals(i.getAction()))toggleTimer(c);else refresh(c,i.getAction());}catch(Exception e){android.util.Log.e("RaidPilot","Alarm refresh failed",e);}
    }
}
