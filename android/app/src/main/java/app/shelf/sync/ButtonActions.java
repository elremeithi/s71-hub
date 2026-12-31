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
import android.accessibilityservice.AccessibilityService;
import android.view.KeyEvent;
import android.widget.Toast;

/** Only fixed, local destinations. No arbitrary shell, global text inspection or key history. */
final class ButtonActions {
    private ButtonActions() {}
    static final String[] ACTIONS={"default","menu","notifications","quick_settings","device_settings","phone_home","phone_recents","calculator","qr","alarms","routines","prayer","qibla","apps","battery"};
    static final String[] LABELS={"System default / no change","Open RaidPilot side menu","Open notifications","Expand Quick Settings (tiles)","Device Settings","Go to phone Home","Open recent apps","Calculator","QR scanner","Alarms","Phone automations","Prayer times","Qibla finder","Phone apps","Battery monitor"};
    static SharedPreferences prefs(Context c){return c.getSharedPreferences("button-actions-v1",Context.MODE_PRIVATE);}
    static boolean global(Context c){return prefs(c).getBoolean("global",false);}
    static void global(Context c,boolean on){prefs(c).edit().putBoolean("global",on).apply();}
    static boolean known(String s){for(String a:ACTIONS)if(a.equals(s))return true;return false;}
    static String action(Context c,String button){
        if(!button.equals("back")&&!button.equals("recents")&&!button.equals("home")&&!button.equals("shortcut"))return "default";
        String a=prefs(c).getString(button,button.equals("back")||button.equals("shortcut")?"menu":"default");
        return known(a)?a:"default";
    }
    static void set(Context c,String button,String action){
        if((button.equals("back")||button.equals("recents")||button.equals("home")||button.equals("shortcut"))&&known(action))
            prefs(c).edit().putString(button,action).apply();
    }
    static boolean available(Context c,String a){
        if(!known(a)||a.equals("default"))return false;
        if(a.equals("qr"))return QrScanner.enabled(c);
        if(a.equals("device_settings")||a.equals("phone_home"))return true;
        if(systemAction(a)!=0)return ButtonActionService.connected()||ClipWatch.shizukuAllowed();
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
            else if(systemAction(action)!=0)return runSystem(c,action);
            else Go.run(c,"do:"+action);
            return true;
        }catch(RuntimeException ex){return false;}
    }
    /** The only OS shade/navigation actions this tool can dispatch. */
    static int systemAction(String action){
        return switch(action){
            case "notifications" -> AccessibilityService.GLOBAL_ACTION_NOTIFICATIONS;
            case "quick_settings" -> AccessibilityService.GLOBAL_ACTION_QUICK_SETTINGS;
            case "phone_recents" -> AccessibilityService.GLOBAL_ACTION_RECENTS;
            default -> 0;
        };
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
        int code=systemAction(action);
        if(code==0||!unlocked(c))return false;
        // Android's supported accessibility action takes priority, without Shizuku.
        if(ButtonActionService.navigate(code))return true;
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
            Toast.makeText(a,"Recents needs accessibility or Shizuku",Toast.LENGTH_SHORT).show();
    }
    static String label(String action){for(int i=0;i<ACTIONS.length;i++)if(ACTIONS[i].equals(action))return LABELS[i];return LABELS[0];}
    static String rawButton(int key){
        // Home is owned by Android's assistant flow. Never intercept it.
        if(key==KeyEvent.KEYCODE_BACK)return "back";
        if(key==KeyEvent.KEYCODE_APP_SWITCH)return "recents";
        return null;
    }
    /** Matching down/up only; repeats do not trigger anything. Never synthesize arbitrary keys. */
    static final class Hold {
        int key=-1,device;
        long down;
        String action;
        boolean start(int key,int device,long down,String action){
            if(this.key!=-1||rawButton(key)==null||!known(action)||action.equals("default"))return false;
            this.key=key;this.device=device;this.down=down;this.action=action;return true;
        }
        boolean matches(int key,int device,long down){return this.key==key&&this.device==device&&this.down==down;}
        boolean longEnough(long up,int threshold){return up>=down&&up-down>=threshold;}
        void clear(){key=-1;action=null;down=0;}
    }
}
