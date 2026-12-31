package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.os.Bundle;
import android.net.Uri;
import android.provider.Settings;
import android.widget.*;

/** Local settings and a safe testing surface. Shizuku is optional and only sends a single
 * explicit, allowlisted navigation command while the phone is unlocked. */
public final class ButtonActionsActivity extends Activity {
    private static final int REQUEST=8171;
    private TextView diagnostic;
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
        note(p,"Choose what a hold does. Normal taps are unchanged. Android may reserve its software Back and Recents buttons; Shizuku cannot make SystemUI deliver missing hold events. The built-in Home assistant setting is kept intact.");
        choose(p,"back","Hold Back");
        choose(p,"recents","Hold Recents");
        choose(p,"home","Hold in-app Home button");
        choose(p,"shortcut","Accessibility shortcut");
        button(p,"System Home assistant settings",()->{
            try{startActivity(new Intent(Settings.ACTION_VOICE_INPUT_SETTINGS));}catch(Exception ex){startActivity(new Intent(Settings.ACTION_SETTINGS));}
        });
        heading(p,"System button support (optional)");
        note(p,"Android accessibility access is optional. This service requests no screen content, does not record typing or send anything, and only handles Back/Recents key events if you enable the switch. Android owns Home and gesture navigation.");
        button(p,ButtonActionService.connected()?"Accessibility settings · connected":"Enable accessibility shortcut in Android settings",()->openSettings(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS)));
        heading(p,"Restricted settings help");
        note(p,"Android may restrict sensitive permissions for sideloaded apps. Attempt the intended permission in Android settings first, then open that app's App info. If Android offers Allow restricted settings in its three-dot menu, approve only for an app you trust. We open the system screen; we never change this protection or grant permissions for you.");
        button(p,"Open RaidPilot app info",()->openSettings(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package",getPackageName(),null))));
        button(p,"Open all apps in Android Settings",()->openSettings(new Intent(Settings.ACTION_APPLICATION_SETTINGS)));
        button(p,"Open notification access settings",()->openSettings(new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)));
        Switch sw=new Switch(this);sw.setText("Try global Back / Recents hold recognition");sw.setChecked(ButtonActions.global(this));Ui.add(p,sw,8);
        sw.setOnCheckedChangeListener((v,on)->{
            if(!on){ButtonActions.global(this,false);draw();return;}
            new AlertDialog.Builder(this).setTitle("Try global navigation keys?")
              .setMessage("Only if Android delivers actual Back or Recents key events. Short presses are replayed as the normal navigation action; gestures, Home and other keys are untouched. If navigation feels different, disable this here or in Android Accessibility settings. No screen or keyboard data is stored.")
              .setPositiveButton("Enable",(d,w)->{ButtonActions.global(this,true);draw();})
              .setNegativeButton("Cancel",(d,w)->draw()).setOnCancelListener(d->draw()).show();
        });
        diagnostic=Ui.text(this,"Last navigation diagnostic: "+ButtonActionService.status(),14,R.color.dim,false);
        Ui.add(p,diagnostic,8);
        button(p,"Refresh diagnostic",()->draw());
        note(p,"If holding a system button sends no event, use the accessibility shortcut (assigned in Android settings), or the in-app Back/Home/Recents shortcuts below.");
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
        note(p,"The shade and Quick Settings use accessibility first, then Shizuku when authorized. Opening them does not change notification contents or toggle any tiles.");
        tryAction(p,"notifications");
        tryAction(p,"quick_settings");
        tryAction(p,"device_settings");
        button(p,"Open side menu now",()->BrowseActivity.showDrawer(this));
        button(p,"Disable global remapping",()->{ButtonActions.global(this,false);draw();});
    }
    private void openSettings(Intent intent){
        try{startActivity(intent);}
        catch(RuntimeException ex){Toast.makeText(this,"Android did not provide that settings page. Open Settings manually.",Toast.LENGTH_LONG).show();}
    }
    private void tryAction(LinearLayout p,String action){
        button(p,ButtonActions.label(action)+" now",()->{
            if(!ButtonActions.run(this,action))
                Toast.makeText(this,"Unlock the phone and enable accessibility or Shizuku for system actions.",Toast.LENGTH_LONG).show();
        });
    }
    private void test(LinearLayout p,String title,String key){
        Button b=Ui.button(this,title+" · tap normal / hold custom",false);
        b.setOnClickListener(v->ButtonActions.tap(this,key));
        b.setOnLongClickListener(v->{if(!ButtonActions.run(this,ButtonActions.action(this,key)))Toast.makeText(this,"No custom action selected",Toast.LENGTH_SHORT).show();return true;});
        Ui.add(p,b,8);
    }
}
