package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.provider.Settings;
import android.widget.*;
import android.os.Handler;
import android.os.Looper;

/** Device-only feature with explicit Android settings permission and an always-visible stop action. */
public final class SmartBrightnessActivity extends Activity {
    private final Handler main=new Handler(Looper.getMainLooper());
    private TextView status, samples;
    private final Runnable refresh=new Runnable(){public void run(){
        if(status!=null){status.setText(SmartBrightnessService.status(SmartBrightnessActivity.this));
            samples.setText("Learned corrections: "+SmartBrightnessService.model(SmartBrightnessActivity.this).corrections());}
        main.postDelayed(this,1500);
    }};
    @Override protected void onResume(){super.onResume();draw();main.removeCallbacks(refresh);main.post(refresh);}
    @Override protected void onPause(){main.removeCallbacks(refresh);super.onPause();}
    private void button(LinearLayout p,String label,boolean primary,Runnable action){Button b=Ui.button(this,label,primary);b.setOnClickListener(v->action.run());Ui.add(p,b,10);}
    private void draw(){
        LinearLayout p=Ui.page(this);
        button(p,"‹ Back",false,this::finish);
        Ui.add(p,Ui.text(this,"Smart brightness",24,R.color.text,true),12);
        Ui.add(p,Ui.text(this,"Pixel / GrapheneOS · local learning",15,R.color.accent,true),4);
        status=Ui.text(this,SmartBrightnessService.status(this),16,R.color.text,true);Ui.add(p,status,16);
        samples=Ui.text(this,"Learned corrections: "+SmartBrightnessService.model(this).corrections(),15,R.color.dim,false);Ui.add(p,samples,8);
        Ui.add(p,Ui.text(this,"Learns preferred brightness in different lighting from settled system slider adjustments. Smooth changes, a 30-second manual override, and safe brightness limits. No camera, location, internet, telemetry or cloud AI. It uses the ambient light sensor only while your screen is unlocked.",15,R.color.dim,false),12);
        if(!SmartBrightnessService.available(this)){Ui.add(p,Ui.text(this,"An ambient light sensor is unavailable.",15,R.color.text,true),12);return;}
        boolean allowed=SmartBrightnessService.permitted(this);
        if(!allowed){
            button(p,"Allow modify system settings",true,()->startActivity(new Intent(Settings.ACTION_MANAGE_WRITE_SETTINGS,Uri.parse("package:"+getPackageName()))));
        }else if(SmartBrightnessService.active==null){
            if(SmartBrightnessService.prefs(this).getBoolean("restore-pending",false))
                button(p,"Restore previous Android brightness mode",true,()->{SmartBrightnessService.recover(this);draw();});
            button(p,"Start smart brightness",true,()->new AlertDialog.Builder(this).setTitle("Use RaidPilot brightness control?")
                .setMessage("While running, RaidPilot replaces Android adaptive brightness with a local learning curve. Stop restores the previous automatic/manual mode. After a force-stop or restart, reopen this page and restore it if needed. You can always use Android Display settings.")
                .setNegativeButton("Cancel",null).setPositiveButton("Start",(d,w)->{
                    try{startForegroundService(new Intent(this,SmartBrightnessService.class));}catch(RuntimeException e){Toast.makeText(this,"Unable to start brightness service",Toast.LENGTH_LONG).show();}
                    main.postDelayed(this::draw,500);
                }).show());
        }else button(p,"Stop and restore Android brightness",true,()->{stopService(new Intent(this,SmartBrightnessService.class));main.postDelayed(this::draw,500);});
        button(p,"Android Display settings",false,()->startActivity(new Intent(Settings.ACTION_DISPLAY_SETTINGS)));
        if(SmartBrightnessService.active==null)button(p,"Reset learned preferences",false,()->new AlertDialog.Builder(this).setTitle("Reset brightness learning?")
            .setMessage("Clears only the local brightness curve and correction count.")
            .setNegativeButton("Cancel",null).setPositiveButton("Reset",(d,w)->{SmartBrightnessService.prefs(this).edit().remove("knots").remove("corrections").apply();draw();}).show());
        Ui.add(p,Ui.text(this,"Android retains thermal and hardware brightness limits. No root or Shizuku is required. Native adaptive brightness can be re-enabled in Display settings at any time.",13,R.color.dim,false),12);
    }
}
