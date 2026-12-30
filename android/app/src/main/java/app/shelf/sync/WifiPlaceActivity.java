package app.shelf.sync;

import android.Manifest;
import android.app.*;
import android.content.*;
import android.location.*;
import android.os.*;
import android.provider.Settings;
import android.widget.*;

public class WifiPlaceActivity extends Activity implements LocationListener {
    private WifiPlaces rules;
    private TextView status;
    private EditText lat,lon;
    private final Handler main=new Handler(Looper.getMainLooper());
    private final Runnable timeout=()->{stopFix();say("No accurate fix yet. Enter coordinates or try outdoors.");};
    private final Runnable refresh=new Runnable(){
        public void run(){
            status.setText(WifiPlaceService.status(WifiPlaceActivity.this));
            main.postDelayed(this,3000);
        }
    };
    @Override protected void onCreate(Bundle b){
        super.onCreate(b);
        if(getActionBar()!=null) getActionBar().setDisplayHomeAsUpEnabled(true);
        rules=WifiPlaces.read(this);
        draw();
    }
    @Override public boolean onNavigateUp(){finish();return true;}
    @Override protected void onResume(){super.onResume();refresh.run();}
    @Override protected void onPause(){main.removeCallbacks(refresh);stopFix();super.onPause();}
    private void say(String s){Toast.makeText(this,s,Toast.LENGTH_LONG).show();}
    private void text(LinearLayout p,String s){Ui.add(p,Ui.text(this,s,15,R.color.dim,false),10);}
    private void button(LinearLayout p,String label,boolean primary,Runnable action){
        Button b=Ui.button(this,label,primary);
        b.setOnClickListener(v->action.run());
        Ui.add(p,b,10);
    }
    private EditText field(LinearLayout p,String hint,String value){
        EditText t=Ui.input(this,hint);
        t.setContentDescription(hint);
        t.setText(value);
        Ui.add(p,t,8);
        return t;
    }
    private CheckBox check(LinearLayout p,String name,boolean value){
        CheckBox b=new CheckBox(this);
        b.setText(name);b.setTextColor(getColor(R.color.text));b.setChecked(value);
        b.setMinHeight(Ui.dp(this,48));Ui.add(p,b,4);return b;
    }
    private void draw(){
        LinearLayout p=Ui.page(this);
        status=Ui.text(this,WifiPlaceService.status(this),16,R.color.text,true);
        Ui.add(p,status,12);
        if(WifiPlaceService.managed(this)) {
            button(p,"Pause location rules",false,()->{
                rules=WifiPlaces.read(this);rules.paused=true;WifiPlaceService.apply(this,rules);draw();
            });
        }
        text(p,"Local only. Tap Save and start after editing or restarting. Pause before changing Wi-Fi manually.");
        check(p,"Limit hotspot to marked places",rules.restrict).setOnCheckedChangeListener((v,on)->rules.restrict=on);
        text(p,"Requires Keep it connected. Turning this limit off allows your existing hotspot settings everywhere. This cannot turn on an iPhone hotspot.");
        check(p,"Choose saved Wi-Fi by location",rules.map).setOnCheckedChangeListener((v,on)->rules.map=on);
        text(p,"After one minute in a clear zone, the mapped network takes priority over hotspot reconnects. Uncertain location pauses both rules. Use exact saved names. Automatic joins need Android 11+ and authorized Shizuku.");
        for(int i=0;i<rules.places.size();i++){
            int index=i;
            WifiPlaces.Place z=rules.places.get(i);
            button(p,z.name+" · "+z.radius+" m"+(z.keep?" · hotspot":"")+(z.ssid.isEmpty()?"":" → "+z.ssid),false,()->edit(index));
        }
        button(p,"Add place",false,()->edit(-1));
        text(p,"Outside all places");
        EditText outside=field(p,"Fallback SSID",rules.fallback);
        outside.addTextChangedListener(new android.text.TextWatcher(){
            public void beforeTextChanged(CharSequence s,int a,int b,int c){}
            public void onTextChanged(CharSequence s,int a,int b,int c){rules.fallback=s.toString();}
            public void afterTextChanged(android.text.Editable e){}
        });
        button(p,"Pick saved fallback",false,()->pick(outside));
        button(p,"Save and start",true,()->{
            boolean enabled=rules.restrict||rules.map;
            if(enabled && rules.error()!=null){say(rules.error());return;}
            if(enabled && !permission()) return;
            if(enabled && !WifiPlaceService.ready(this)){say("Turn on Location first");return;}
            rules.paused=false;
            WifiPlaceService.apply(this,rules);draw();
            say(enabled?"Saved · waiting for location":"Saved · location rules off");
        });
        button(p,"Open Wi-Fi settings",false,()->startActivity(new Intent(Settings.ACTION_WIFI_SETTINGS)));
        button(p,"Open location settings",false,()->startActivity(new Intent(Settings.ACTION_LOCATION_SOURCE_SETTINGS)));
        button(p,"App permissions",false,()->startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                android.net.Uri.parse("package:"+getPackageName()))));
    }
    private boolean permission(){
        if(TimelineService.fine(this)) return true;
        say("Allow precise location while using the app, then try again");
        requestPermissions(new String[]{Manifest.permission.ACCESS_COARSE_LOCATION,Manifest.permission.ACCESS_FINE_LOCATION},81);
        return false;
    }
    private void edit(int index){
        WifiPlaces.Place z=index<0?null:rules.places.get(index);
        LinearLayout p=Ui.page(this);
        EditText label=field(p,"Place name",z==null?"":z.name);
        lat=field(p,"Latitude",z==null?"":String.valueOf(z.lat));
        lon=field(p,"Longitude",z==null?"":String.valueOf(z.lon));
        button(p,"Use current location",false,this::fix);
        text(p,"Radius in metres · 50 to 50,000");
        EditText radius=field(p,"Radius",z==null?"200":String.valueOf(z.radius));
        CheckBox keep=check(p,"Allow hotspot here",z!=null&&z.keep);
        EditText network=field(p,"Saved SSID",z==null?"":z.ssid);
        button(p,"Choose saved Wi-Fi",false,()->pick(network));
        button(p,"Done",true,()->{
            try {
                WifiPlaces.Place next=new WifiPlaces.Place(label.getText().toString(),
                        Double.parseDouble(lat.getText().toString()),Double.parseDouble(lon.getText().toString()),
                        Integer.parseInt(radius.getText().toString()),network.getText().toString(),keep.isChecked());
                if(index<0)rules.places.add(next);else rules.places.set(index,next);
                stopFix();draw();
            }catch(IllegalArgumentException e){say("Check place name, coordinates, radius and Wi-Fi name");}
        });
        if(z!=null)button(p,"Remove place",false,()->{stopFix();rules.places.remove(index);draw();});
        button(p,"Cancel",false,()->{stopFix();draw();});
    }
    private void pick(EditText out){
        if(Build.VERSION.SDK_INT<30 || !ClipWatch.shizukuAllowed()){say("Authorize Shizuku or type the exact saved name");return;}
        Ui.IO.execute(()->{
            try {
                String[] names=Hotspot.known(Awake.shell("cmd wifi list-networks")).keySet().toArray(new String[0]);
                runOnUiThread(()->{
                    if(!out.isAttachedToWindow())return;
                    if(names.length==0){say("No saved networks available");return;}
                    new AlertDialog.Builder(this).setTitle("Saved Wi-Fi").setItems(names,(d,i)->out.setText(names[i])).show();
                });
            } catch(Exception e){runOnUiThread(()->say("Type the exact saved name"));}
        });
    }
    private boolean locating;
    private void fix(){
        if(!permission())return;
        if(checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION)!=android.content.pm.PackageManager.PERMISSION_GRANTED)return;
        if(!WifiPlaceService.ready(this)){say("Turn on Location first");return;}
        stopFix();
        LocationManager lm=getSystemService(LocationManager.class);
        locating=true;
        try{
            for(String p:new String[]{"gps","network"}) if(lm.isProviderEnabled(p))
                lm.requestLocationUpdates(p,3000,0,this);
            main.postDelayed(timeout,45000);
            say("Locating…");
        } catch(RuntimeException e){stopFix();say("Location unavailable");}
    }
    private void stopFix(){
        main.removeCallbacks(timeout);
        if(locating)getSystemService(LocationManager.class).removeUpdates(this);
        locating=false;
    }
    @Override public void onLocationChanged(Location l){
        if(!locating||!WifiPlaces.fresh(l,SystemClock.elapsedRealtime()))return;
        stopFix();lat.setText(String.valueOf(l.getLatitude()));lon.setText(String.valueOf(l.getLongitude()));
    }
    @Override public void onProviderDisabled(String p){}
    @Override public void onProviderEnabled(String p){}
    @Override public void onStatusChanged(String p,int s,Bundle b){}
}
