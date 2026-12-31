package app.shelf.sync;

import android.app.*;
import android.app.role.RoleManager;
import android.os.Build;
import android.content.*;
import android.os.Bundle;
import android.net.Uri;
import android.provider.Settings;
import android.widget.*;

/** Local settings and a safe testing surface. Shizuku is optional and only sends a single
 * explicit, allowlisted navigation command while the phone is unlocked. */
public final class ButtonActionsActivity extends Activity {
    private static final int REQUEST=8171;
    private final rikka.shizuku.Shizuku.OnRequestPermissionResultListener permissionResult=(request,result)->{
        if(request==REQUEST)runOnUiThread(()->{if(!isFinishing())draw();});
    };
    @Override protected void onCreate(Bundle b){super.onCreate(b);rikka.shizuku.Shizuku.addRequestPermissionResultListener(permissionResult);}
    @Override protected void onDestroy(){rikka.shizuku.Shizuku.removeRequestPermissionResultListener(permissionResult);super.onDestroy();}
    @Override protected void onResume(){super.onResume();draw();}
    private void note(LinearLayout p,String s){Ui.add(p,Ui.text(this,s,14,R.color.dim,false),7);}
    private void heading(LinearLayout p,String s){Ui.add(p,Ui.text(this,s,18,R.color.text,true),14);}
    private void button(LinearLayout p,String s,Runnable f){Button b=Ui.button(this,s,false);b.setOnClickListener(v->f.run());Ui.add(p,b,6);}
    private void choose(LinearLayout p,String key,String title){
        button(p,title+" · "+ButtonActions.label(ButtonActions.action(this,key)),()->{
            new AlertDialog.Builder(this).setTitle(title).setSingleChoiceItems(ButtonActions.LABELS,
                java.util.Arrays.asList(ButtonActions.ACTIONS).indexOf(ButtonActions.action(this,key)),(d,w)->{
                    ButtonActions.set(this,key,ButtonActions.ACTIONS[w]);d.dismiss();draw();
                }).setNegativeButton("Cancel",null).show();
        });
    }
    private void draw(){
        LinearLayout p=Ui.page(this);
        heading(p,"Button Actions");
        note(p,"Choose what a hold does. Normal taps are unchanged. You can assign Home hold through Android’s digital assistant role. Back and Recents holds work on RaidPilot’s own buttons; Shizuku cannot receive the operating system’s reserved navigation-bar hold events.");
        choose(p,"home","Hold Home (assistant & in-app)");
        choose(p,"back","Hold Back");
        choose(p,"recents","Hold Recents");
        heading(p,"Native Home assistant");
        note(p,HomeActionActivity.selected(this)?"RaidPilot is the selected assistant. The physical Home hold invokes your selected action if Android delivers the assistant gesture.":"Choose RaidPilot as your digital assistant to replace the existing Home-hold assistant. Android asks for your consent; no accessibility service or floating shortcut is used.");
        note(p,"Only the selected local action runs. RaidPilot does not read assist context, screenshots, or voice input. If no custom action is selected, Home hold opens these settings.");
        button(p,"Choose RaidPilot as digital assistant",this::chooseAssistant);
        button(p,"Android digital assistant settings",()->openSettings(new Intent(Settings.ACTION_VOICE_INPUT_SETTINGS)));
        heading(p,"Restricted settings help");
        note(p,"Android may restrict sensitive permissions for sideloaded apps. Attempt the intended permission in Android settings first, then open that app's App info. If Android offers Allow restricted settings in its three-dot menu, approve only for an app you trust. We open the system screen; we never change this protection or grant permissions for you.");
        button(p,"Open RaidPilot app info",()->openSettings(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package",getPackageName(),null))));
        button(p,"Open all apps in Android Settings",()->openSettings(new Intent(Settings.ACTION_APPLICATION_SETTINGS)));
        button(p,"Open notification access settings",()->openSettings(new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)));
        heading(p,"Shizuku & button test");
        note(p,ClipWatch.shizukuAllowed()?"Shizuku allowed. It can open notifications, Quick Settings or Recents on demand, not listen to SystemUI holds.":ClipWatch.shizukuRunning()?"Shizuku running; permission not granted.":"Shizuku is not running. Open Shizuku if you want optional system button actions.");
        if(!ClipWatch.shizukuAllowed())button(p,"Connect Shizuku",()->{
            try{
                if(ClipWatch.shizukuRunning())rikka.shizuku.Shizuku.requestPermission(REQUEST);
                else {Intent i=getPackageManager().getLaunchIntentForPackage("moe.shizuku.privileged.api");if(i!=null)startActivity(i);else Toast.makeText(this,"Start Shizuku first",Toast.LENGTH_SHORT).show();}
            }catch(RuntimeException ex){Toast.makeText(this,"Shizuku unavailable",Toast.LENGTH_SHORT).show();}
        });
        test(p,"Back","back");
        test(p,"Home","home");
        test(p,"Recents","recents");
        heading(p,"Try system actions");
        note(p,"The shade and Quick Settings use Shizuku when authorized. Opening them does not change notification contents or toggle any tiles.");
        tryAction(p,"notifications");
        tryAction(p,"quick_settings");
        tryAction(p,"device_settings");
        button(p,"Open side menu now",()->BrowseActivity.showDrawer(this));
    }
    private void chooseAssistant(){
        if(Build.VERSION.SDK_INT>=29){
            RoleManager role=getSystemService(RoleManager.class);
            if(role!=null&&role.isRoleAvailable(RoleManager.ROLE_ASSISTANT)&&!role.isRoleHeld(RoleManager.ROLE_ASSISTANT)){
                try{startActivityForResult(role.createRequestRoleIntent(RoleManager.ROLE_ASSISTANT),8172);return;}
                catch(RuntimeException ignored){}
            }
        }
        openSettings(new Intent(Settings.ACTION_VOICE_INPUT_SETTINGS));
    }
    private void openSettings(Intent intent){
        try{startActivity(intent);}
        catch(RuntimeException ex){Toast.makeText(this,"Android did not provide that settings page. Open Settings manually.",Toast.LENGTH_LONG).show();}
    }
    private void tryAction(LinearLayout p,String action){
        button(p,ButtonActions.label(action)+" now",()->{
            if(!ButtonActions.run(this,action))
                Toast.makeText(this,"Unlock the phone and connect Shizuku for system actions.",Toast.LENGTH_LONG).show();
        });
    }
    private void test(LinearLayout p,String title,String key){
        Button b=Ui.button(this,title+" · tap normal / hold custom",false);
        b.setOnClickListener(v->ButtonActions.tap(this,key));
        b.setOnLongClickListener(v->{if(!ButtonActions.run(this,ButtonActions.action(this,key)))Toast.makeText(this,"No custom action selected",Toast.LENGTH_SHORT).show();return true;});
        Ui.add(p,b,8);
    }
}
