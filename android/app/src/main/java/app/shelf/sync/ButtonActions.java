package app.shelf.sync;

import android.app.Activity;
import android.content.Intent;
import android.app.KeyguardManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.os.PowerManager;
import android.view.KeyEvent;
import android.widget.Toast;

/** Only fixed, local destinations. No arbitrary shell, global text inspection or key history. */
final class ButtonActions {
    private ButtonActions() {}
    static final String[] ACTIONS={"default","menu","calculator","qr","alarms","routines","prayer","qibla"};
    static final String[] LABELS={"System default / no change","Open RaidPilot side menu","Calculator","QR scanner","Alarms","Phone automations","Prayer times","Qibla finder"};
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
            else Go.run(c,"do:"+action);
            return true;
        }catch(RuntimeException ex){return false;}
    }
    static void tap(Activity a,String button){
        if(!unlocked(a))return;
        if(button.equals("back")){a.onBackPressed();return;}
        if(button.equals("home")){a.startActivity(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME));return;}
        if(!button.equals("recents"))return;
        if(ButtonActionService.navigate(android.accessibilityservice.AccessibilityService.GLOBAL_ACTION_RECENTS))return;
        if(!ClipWatch.shizukuAllowed()){Toast.makeText(a,"Recents needs accessibility or Shizuku",Toast.LENGTH_SHORT).show();return;}
        Ui.IO.execute(()->{boolean ok=false;try{
            if(unlocked(a)&&ClipWatch.shizukuAllowed())ok=ClipWatch.shell("input","keyevent","187")==0;
        }catch(Exception ignored){} final boolean done=ok;a.runOnUiThread(()->{if(!done)Toast.makeText(a,"System rejected the navigation tap",Toast.LENGTH_SHORT).show();});});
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
