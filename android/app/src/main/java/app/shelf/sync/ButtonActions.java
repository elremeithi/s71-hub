package app.shelf.sync;

import android.app.Activity;
import android.content.Intent;
import android.app.KeyguardManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.os.PowerManager;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.provider.Settings;
import android.widget.Toast;

/** Only fixed, local destinations. No arbitrary shell, global text inspection or key history. */
final class ButtonActions {
    private ButtonActions() {}
    static final String[] ACTIONS={"default","menu","notifications","quick_settings","device_settings","phone_home","phone_recents","calculator","qr","alarms","routines","prayer","qibla","apps","battery"};
    static final String[] LABELS={"System default / no change","Open RaidPilot side menu","Open notifications","Expand Quick Settings (tiles)","Device Settings","Go to phone Home","Open recent apps","Calculator","QR scanner","Alarms","Phone automations","Prayer times","Qibla finder","Phone apps","Battery monitor"};
    static SharedPreferences prefs(Context c){return c.getSharedPreferences("button-actions-v1",Context.MODE_PRIVATE);}
    static boolean known(String s){for(String a:ACTIONS)if(a.equals(s))return true;return false;}
    static String action(Context c,String button){
        if(!button.equals("back")&&!button.equals("recents")&&!button.equals("home"))return "default";
        String a=prefs(c).getString(button,button.equals("back")?"menu":"default");
        return known(a)?a:"default";
    }
    static void set(Context c,String button,String action){
        if((button.equals("back")||button.equals("recents")||button.equals("home"))&&known(action))
            prefs(c).edit().putString(button,action).apply();
    }
    static boolean available(Context c,String a){
        if(!known(a)||a.equals("default"))return false;
        if(a.equals("qr"))return QrScanner.enabled(c);
        if(a.equals("device_settings")||a.equals("phone_home"))return true;
        if(shellArgs(a)!=null)return ClipWatch.shizukuAllowed();
        return a.equals("menu")||Hub.capability(c,"phone-"+a);
    }
    static boolean unlocked(Context c){
        KeyguardManager k=c.getSystemService(KeyguardManager.class);
        PowerManager p=c.getSystemService(PowerManager.class);
        return k!=null&&!k.isKeyguardLocked()&&p!=null&&p.isInteractive();
    }
    static boolean run(Context c,String action){
        if(!available(c,action)||!unlocked(c))return false;
        try{
            if(action.equals("menu"))BrowseActivity.showDrawer(c);
            else if(action.equals("device_settings"))c.startActivity(new Intent(Settings.ACTION_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
            else if(action.equals("phone_home"))c.startActivity(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
            else if(action.equals("battery"))c.startActivity(new Intent(c,BatteryActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
            else if(shellArgs(action)!=null)return runSystem(c,action);
            else Go.run(c,"do:"+action);
            return true;
        }catch(RuntimeException ex){return false;}
    }
    /** Fixed arguments, never sourced from a preference or command string. */
    static String[] shellArgs(String action){
        return switch(action){
            case "notifications" -> new String[]{"cmd","statusbar","expand-notifications"};
            case "quick_settings" -> new String[]{"cmd","statusbar","expand-settings"};
            case "phone_recents" -> new String[]{"input","keyevent","187"};
            default -> null;
        };
    }
    static boolean runSystem(Context c,String action){
        if(!unlocked(c))return false;
        if(!ClipWatch.shizukuAllowed())return false;
        String[] cmd=shellArgs(action);
        if(cmd==null)return false;
        Context app=c.getApplicationContext();
        long requested=SystemClock.elapsedRealtime();
        // One explicit invocation, dropped if the context changed or permission was revoked.
        Ui.URGENT.execute(()->{
            boolean ok=false;
            try{
                if(SystemClock.elapsedRealtime()-requested<=1500&&unlocked(app)&&ClipWatch.shizukuAllowed())
                    ok=ClipWatch.shell(cmd)==0;
            }catch(Exception ignored){}
            if(!ok)new Handler(Looper.getMainLooper()).post(()->Toast.makeText(app,"Android did not accept "+label(action),Toast.LENGTH_SHORT).show());
        });
        return true;
    }
    static void tap(Activity a,String button){
        if(!unlocked(a))return;
        if(button.equals("back")){a.onBackPressed();return;}
        if(button.equals("home")){run(a,"phone_home");return;}
        if(button.equals("recents")&&!run(a,"phone_recents"))
            Toast.makeText(a,"Recents needs Shizuku",Toast.LENGTH_SHORT).show();
    }
    static String label(String action){for(int i=0;i<ACTIONS.length;i++)if(ACTIONS[i].equals(action))return LABELS[i];return LABELS[0];}
}
