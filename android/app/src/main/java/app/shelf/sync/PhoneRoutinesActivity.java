package app.shelf.sync;

import android.Manifest;
import android.app.*;
import android.content.*;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.*;
import android.provider.Settings;
import android.text.InputType;
import android.view.*;
import android.widget.*;
import org.json.*;
import java.time.*;
import java.time.format.DateTimeFormatter;
import java.util.*;

public final class PhoneRoutinesActivity extends Activity {
    private static final int LOC_REQUEST=8117, SHIZUKU_REQUEST=8118, NOTICE_REQUEST=8119;
    @Override public void onCreate(Bundle state){super.onCreate(state);draw();}
    @Override protected void onResume(){super.onResume();draw();}
    private void message(String text){Toast.makeText(this,text,Toast.LENGTH_LONG).show();}
    private Switch toggle(LinearLayout page,String title,boolean state,java.util.function.Consumer<Boolean> fn){
        Switch sw=new Switch(this);sw.setText(title);sw.setChecked(state);
        sw.setMinHeight(Ui.dp(this,48));Ui.add(page,sw,8);
        sw.setOnCheckedChangeListener((v,on)->fn.accept(on));return sw;
    }
    private void button(LinearLayout page,String text,Runnable action){
        Button b=Ui.button(this,text,false); b.setOnClickListener(v->action.run());Ui.add(page,b,8);
    }
    private void note(LinearLayout p,String text){Ui.add(p,Ui.text(this,text,14,R.color.dim,false),6);}
    private void heading(LinearLayout p,String text){Ui.add(p,Ui.text(this,text,18,R.color.text,true),16);}
    private void draw(){
        LinearLayout p=Ui.page(this);
        heading(p,"Phone automations");
        note(p,"Private routines are disabled by default. No account, cloud or tracking. Background checks are best effort (15 min or later); while RaidPilot is alive, phone state changes can be observed sooner. Time routines allow a 45 minute late window; no guarantee of exact timing.");
        toggle(p,"Enable automations on this phone",PhoneRoutines.enabled(this),on->{
            if(!on){PhoneRoutines.setEnabled(this,false);draw();return;}
            new AlertDialog.Builder(this).setTitle("Enable saved routines?")
                .setMessage("Enabled routines may change the selected phone settings or post notifications even when RaidPilot is closed. Nothing executes until its matching conditions are confirmed. You can disable all routines here.")
                .setNegativeButton("Cancel",(d,w)->draw()).setOnCancelListener(d->draw())
                .setPositiveButton("Enable",(d,w)->{PhoneRoutines.setEnabled(this,true);draw();}).show();
        });
        heading(p,"Optional access");
        toggle(p,"Allow background GPS checks for geofences",PhoneRoutines.locationEnabled(this),on->{
            if(!on){PhoneRoutines.setOption(this,PhoneRoutines.KEY_BACKGROUND_LOCATION,false);draw();return;}
            new AlertDialog.Builder(this).setTitle("Use location for routines?")
                .setMessage("This opt-in permits background GPS checks only for enabled geofence routines. RaidPilot checks GPS fixes locally, never records a location history, never sends them, and will skip a check without a fresh accurate fix. Background access is optional and must also be explicitly granted in Android settings.")
                .setNegativeButton("Cancel",(d,w)->draw()).setOnCancelListener(d->draw())
                .setPositiveButton("Allow GPS checks",(d,w)->{
                    PhoneRoutines.setOption(this,PhoneRoutines.KEY_BACKGROUND_LOCATION,true);
                    if(!PhoneRoutines.locationPermission(this,false))
                        requestPermissions(new String[]{Manifest.permission.ACCESS_FINE_LOCATION,Manifest.permission.ACCESS_COARSE_LOCATION},LOC_REQUEST);
                    draw();
                }).show();
        });
        note(p,"GPS permission: "+(PhoneRoutines.locationPermission(this,false)?"precise granted":"not granted")+
            " · Background: "+(PhoneRoutines.locationPermission(this,true)?"granted":"not granted")+
            ". Uses recent GPS fixes or a bounded single fix on Android 11+; not continuous tracking. Missing or uncertain fixes do not trigger actions.");
        if(PhoneRoutines.locationEnabled(this)&&!PhoneRoutines.locationPermission(this,false))
            button(p,"Request precise GPS access",()->requestPermissions(new String[]{Manifest.permission.ACCESS_FINE_LOCATION,Manifest.permission.ACCESS_COARSE_LOCATION},LOC_REQUEST));
        if(PhoneRoutines.locationEnabled(this)&&Build.VERSION.SDK_INT>=29&&!PhoneRoutines.locationPermission(this,true))
            button(p,"Open app permission settings (optional background location)",()->startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS,Uri.parse("package:"+getPackageName()))));
        toggle(p,"Allow Shizuku battery-saver actions",PhoneRoutines.shizukuEnabled(this),on->{
            if(!on){PhoneRoutines.setOption(this,PhoneRoutines.KEY_SHIZUKU,false);draw();return;}
            new AlertDialog.Builder(this).setTitle("Allow fixed Shizuku actions?")
                .setMessage("Only battery saver on/off can use Shizuku. There is no arbitrary command input, permission granting or phone unlocking. Each rule must also be separately enabled. Shizuku must grant RaidPilot access.")
                .setNegativeButton("Cancel",(d,w)->draw()).setOnCancelListener(d->draw())
                .setPositiveButton("Allow",(d,w)->{
                    PhoneRoutines.setOption(this,PhoneRoutines.KEY_SHIZUKU,true);
                    requestShizuku();draw();
                }).show();
        });
        note(p,ClipWatch.shizukuAllowed()?"Shizuku permission granted":"Shizuku not authorized or not running");
        if(PhoneRoutines.shizukuEnabled(this)&&!ClipWatch.shizukuAllowed())button(p,"Request Shizuku authorization",this::requestShizuku);
        NotificationManager nm=getSystemService(NotificationManager.class);
        if(nm!=null&&!nm.isNotificationPolicyAccessGranted())
            button(p,"Optional ring-mode permission",()->startActivity(new Intent(Settings.ACTION_NOTIFICATION_POLICY_ACCESS_SETTINGS)));
        if(Build.VERSION.SDK_INT>=33&&checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED)
            button(p,"Allow routine reminders",()->requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},NOTICE_REQUEST));
        heading(p,"Your routines");
        button(p,"+ Create routine",()->edit(new PhoneRoutineEngine.Rule(),true));
        List<PhoneRoutineEngine.Rule> all=PhoneRoutines.rules(this);
        if(all.isEmpty())note(p,"No routines yet.");
        for(PhoneRoutineEngine.Rule r:all){
            LinearLayout card=Ui.card(this);
            Ui.add(card,Ui.text(this,r.name,17,R.color.text,true),0);
            note(card,label(r.trigger)+" → "+label(r.action)+" · "+r.cooldown+" min cooldown");
            if(r.location()&&(!PhoneRoutines.locationEnabled(this)||!PhoneRoutines.locationPermission(this,true)))
                note(card,"Location access required for background checks");
            if(r.shizuku()&&(!PhoneRoutines.shizukuEnabled(this)||!ClipWatch.shizukuAllowed()))
                note(card,"Shizuku action permission required");
            toggle(card,"Routine enabled",r.enabled,on->{
                if(!on){r.enabled=false;PhoneRoutines.save(this,r);draw();return;}
                new AlertDialog.Builder(this).setTitle("Enable "+r.name+"?")
                    .setMessage("Allow this routine to "+label(r.action).toLowerCase(Locale.ROOT)+" when "+label(r.trigger).toLowerCase(Locale.ROOT)+" and its conditions match?")
                    .setNegativeButton("Cancel",(d,w)->draw()).setOnCancelListener(d->draw())
                    .setPositiveButton("Enable",(d,w)->{r.enabled=true;PhoneRoutines.save(this,r);draw();}).show();
            });
            button(card,"Edit",()->edit(r.copy(),false));
            button(card,"Preview without running",()->preview(r));
            button(card,"Delete",()->new AlertDialog.Builder(this).setTitle("Delete routine?").setMessage(r.name)
                .setNegativeButton("Cancel",null).setPositiveButton("Delete",(d,w)->{PhoneRoutines.remove(this,r.id);draw();}).show());
            Ui.add(p,card,10);
        }
        heading(p,"Local activity");
        button(p,"Refresh",this::draw);
        JSONArray history=PhoneRoutines.history(this);
        if(history.length()==0)note(p,"No routines have acted yet.");
        for(int i=0;i<Math.min(20,history.length());i++){
            JSONObject j=history.optJSONObject(i);if(j==null)continue;
            String when=DateTimeFormatter.ofPattern("dd MMM HH:mm",Locale.ROOT)
                .format(Instant.ofEpochMilli(j.optLong("at")).atZone(ZoneId.systemDefault()));
            note(p,when+" · "+j.optString("name")+" · "+j.optString("result"));
        }
        if(history.length()>0)button(p,"Clear routine activity",()->new AlertDialog.Builder(this).setTitle("Clear local activity?")
            .setNegativeButton("Cancel",null).setPositiveButton("Clear",(d,w)->{PhoneRoutines.clearHistory(this);draw();}).show());
        Ui.add(p,Ui.text(this,"Automation status changes only after a successful local check; a blocked action is recorded, not silently retried.",13,R.color.dim,false),10);
    }
    private void requestShizuku(){
        try{if(ClipWatch.shizukuRunning()&&!ClipWatch.shizukuAllowed())rikka.shizuku.Shizuku.requestPermission(SHIZUKU_REQUEST);
            else if(!ClipWatch.shizukuRunning())message("Start the Shizuku app first.");}
        catch(RuntimeException e){message("Shizuku unavailable");}
    }
    @Override public void onRequestPermissionsResult(int request,String[] permissions,int[] result){
        super.onRequestPermissionsResult(request,permissions,result);draw();
    }
    private void preview(PhoneRoutineEngine.Rule r){
        PhoneRoutineEngine.Snapshot snap=PhoneRoutines.snapshot(this,r.location(),false);
        String detail=PhoneRoutineEngine.preview(r,snap);
        if(r.location()&&snap.lat==null)detail+="\nNo fresh, precise GPS sample. No coordinates saved.";
        new AlertDialog.Builder(this).setTitle("Dry run: "+r.name).setMessage(detail+"\nNothing changed.")
            .setPositiveButton("Close",null).show();
    }
    private static String label(Enum<?> e){
        switch(e.name()){
            case "DAILY":return "Scheduled time";
            case "GEOFENCE_ENTER":return "Enter geofence";
            case "GEOFENCE_EXIT":return "Leave geofence";
            case "SAVER_ON":return "Battery saver on";
            case "SAVER_OFF":return "Battery saver off";
            case "RING_NORMAL":return "Normal ringtone";
            case "RING_VIBRATE":return "Vibrate";
            case "REMINDER":return "Post a reminder";
            case "MEDIA_VOLUME":return "Set media volume";
            case "BATTERY_LOW":return "Battery below threshold";
            case "WIFI":return "Wi-Fi";
            case "MOBILE":return "Mobile network";
            case "OFFLINE":return "No active network";
            case "LOCKED":return "Device locked";
            case "UNLOCKED":return "Device unlocked";
            case "ANY":return "Any";
            default:String s=e.name().toLowerCase(Locale.ROOT).replace('_',' ');return Character.toUpperCase(s.charAt(0))+s.substring(1);
        }
    }
    private Spinner choices(LinearLayout card,String title,Enum<?>[] values,Enum<?> selected){
        note(card,title);
        Spinner s=new Spinner(this);
        ArrayList<String> options=new ArrayList<>();for(Enum<?> v:values)options.add(label(v));
        ArrayAdapter<String> adapter=new ArrayAdapter<>(this,android.R.layout.simple_spinner_dropdown_item,options);
        s.setAdapter(adapter);s.setSelection(selected.ordinal());s.setContentDescription(title);
        s.setMinimumHeight(Ui.dp(this,48));Ui.add(card,s,4);return s;
    }
    private EditText entry(LinearLayout p,String label,String initial,int type){
        note(p,label);
        EditText e=Ui.input(this,label,type);e.setText(initial);e.setImeOptions(android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);e.setContentDescription(label);e.setTag("routine-input-"+label);Ui.add(p,e,3);return e;
    }
    private void edit(PhoneRoutineEngine.Rule draft,boolean fresh){
        LinearLayout panel=Ui.column(this);panel.setPadding(Ui.dp(this,16),0,Ui.dp(this,16),Ui.dp(this,12));
        int num=InputType.TYPE_CLASS_NUMBER, decimal=num|InputType.TYPE_NUMBER_FLAG_DECIMAL|InputType.TYPE_NUMBER_FLAG_SIGNED;
        EditText name=entry(panel,"Routine name",draft.name,InputType.TYPE_CLASS_TEXT);
        Spinner trig=choices(panel,"Trigger",PhoneRoutineEngine.Trigger.values(),draft.trigger);
        LinearLayout time=Ui.column(this),battery=Ui.column(this),geo=Ui.column(this),volume=Ui.column(this);
        final int[] clock={draft.minute};
        Button clockButton=Ui.button(this,formatMinute(clock[0]),false);
        clockButton.setContentDescription("Scheduled time");
        clockButton.setOnClickListener(v->new TimePickerDialog(this,(d,h,m)->{clock[0]=h*60+m;clockButton.setText(formatMinute(clock[0]));},clock[0]/60,clock[0]%60,true).show());
        Ui.add(time,clockButton,4);
        CheckBox[] weekdays=new CheckBox[7];String[] dayNames={"Monday","Tuesday","Wednesday","Thursday","Friday","Saturday","Sunday"};
        for(int i=0;i<7;i++){CheckBox b=new CheckBox(this);b.setText(dayNames[i]);b.setChecked((draft.days&(1<<i))!=0);weekdays[i]=b;Ui.add(time,b,2);}
        Ui.add(panel,time,4);
        EditText threshold=entry(battery,"Battery threshold (%)",String.valueOf(draft.threshold),num);
        Ui.add(panel,battery,4);
        EditText lat=entry(geo,"Latitude (-90 to 90)",fresh?"":String.valueOf(draft.latitude),decimal);
        EditText lon=entry(geo,"Longitude (-180 to 180)",fresh?"":String.valueOf(draft.longitude),decimal);
        EditText rad=entry(geo,"Radius in metres (100–50,000)",String.valueOf(draft.radius),num);
        note(geo,"Enter coordinates manually; uncertain GPS or stale samples never trigger. Enable optional location checks separately.");
        Ui.add(panel,geo,4);
        heading(panel,"Additional conditions (all must match)");
        Spinner charging=choices(panel,"Charging",PhoneRoutineEngine.Condition.values(),draft.charging);
        Spinner locked=choices(panel,"Device locked",PhoneRoutineEngine.Condition.values(),draft.locked);
        Spinner network=choices(panel,"Network",PhoneRoutineEngine.NetCondition.values(),draft.network);
        EditText max=entry(panel,"Maximum battery % (100 = any)",String.valueOf(draft.maxBattery),num);
        heading(panel,"Action");
        Spinner act=choices(panel,"Action",PhoneRoutineEngine.Action.values(),draft.action);
        EditText vol=entry(volume,"Media volume %",String.valueOf(draft.volume),num);Ui.add(panel,volume,4);
        EditText cd=entry(panel,"Cooldown minutes (5–1440)",String.valueOf(draft.cooldown),num);
        note(panel,"Saving a changed routine disables it. Enable it explicitly from the list after previewing.");
        Runnable visibility=()->{
            PhoneRoutineEngine.Trigger t=PhoneRoutineEngine.Trigger.values()[trig.getSelectedItemPosition()];
            time.setVisibility(t==PhoneRoutineEngine.Trigger.DAILY?View.VISIBLE:View.GONE);
            battery.setVisibility(t==PhoneRoutineEngine.Trigger.BATTERY_LOW?View.VISIBLE:View.GONE);
            geo.setVisibility(t==PhoneRoutineEngine.Trigger.GEOFENCE_ENTER||t==PhoneRoutineEngine.Trigger.GEOFENCE_EXIT?View.VISIBLE:View.GONE);
            volume.setVisibility(act.getSelectedItemPosition()==PhoneRoutineEngine.Action.MEDIA_VOLUME.ordinal()?View.VISIBLE:View.GONE);
        };
        AdapterView.OnItemSelectedListener changed=new AdapterView.OnItemSelectedListener(){
            public void onItemSelected(AdapterView<?> p,View v,int i,long id){visibility.run();}
            public void onNothingSelected(AdapterView<?> p){}
        };
        trig.setOnItemSelectedListener(changed);act.setOnItemSelectedListener(changed);visibility.run();
        java.util.function.Supplier<PhoneRoutineEngine.Rule> read=()->{
            PhoneRoutineEngine.Rule r=draft.copy();if(r==null)throw new IllegalArgumentException();
            r.name=name.getText().toString().trim();r.enabled=false;r.trigger=PhoneRoutineEngine.Trigger.values()[trig.getSelectedItemPosition()];
            r.action=PhoneRoutineEngine.Action.values()[act.getSelectedItemPosition()];
            r.minute=clock[0];r.days=0;for(int i=0;i<7;i++)if(weekdays[i].isChecked())r.days|=1<<i;
            if(r.trigger!=PhoneRoutineEngine.Trigger.DAILY&&r.days==0)r.days=127;
            if(r.trigger==PhoneRoutineEngine.Trigger.BATTERY_LOW)r.threshold=Integer.parseInt(threshold.getText().toString());
            if(r.location()){r.latitude=Double.parseDouble(lat.getText().toString());r.longitude=Double.parseDouble(lon.getText().toString());r.radius=Integer.parseInt(rad.getText().toString());}
            r.charging=PhoneRoutineEngine.Condition.values()[charging.getSelectedItemPosition()];
            r.locked=PhoneRoutineEngine.Condition.values()[locked.getSelectedItemPosition()];
            r.network=PhoneRoutineEngine.NetCondition.values()[network.getSelectedItemPosition()];
            r.maxBattery=Integer.parseInt(max.getText().toString());
            if(r.action==PhoneRoutineEngine.Action.MEDIA_VOLUME)r.volume=Integer.parseInt(vol.getText().toString());
            r.cooldown=Integer.parseInt(cd.getText().toString());
            if(!r.valid())throw new IllegalArgumentException();return r;
        };
        ScrollView scroll=new ScrollView(this);scroll.addView(panel);
        AlertDialog dialog=new AlertDialog.Builder(this).setTitle(fresh?"Create routine":"Edit routine")
            .setView(scroll).setNegativeButton("Cancel",null).setNeutralButton("Preview",null).setPositiveButton("Save disabled",null).create();
        dialog.show();
            dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{
                try{PhoneRoutineEngine.Rule r=read.get();if(!PhoneRoutines.save(this,r)){message("Maximum 40 routines");return;}dialog.dismiss();draw();}
                catch(RuntimeException e){message("Check name, selected days and numeric limits.");}
            });
            dialog.getButton(AlertDialog.BUTTON_NEUTRAL).setOnClickListener(v->{
                try{preview(read.get());}catch(RuntimeException e){message("Check name, selected days and numeric limits.");}
            });
    }
    private static String formatMinute(int minute){return String.format(Locale.ROOT,"%02d:%02d",minute/60,minute%60);}
}
