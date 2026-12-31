package app.shelf.sync;

import android.Manifest;
import android.app.*;
import android.content.*;
import android.content.pm.PackageManager;
import android.graphics.*;
import android.hardware.*;
import android.location.*;
import android.net.Uri;
import android.os.*;
import android.provider.Settings;
import android.text.InputType;
import android.view.*;
import android.widget.*;
import java.io.*;
import java.time.*;
import java.time.format.DateTimeFormatter;
import java.util.*;

/** Offline prayer times and Qibla finder. Settings and GPS are isolated from hub/Timeline. */
public final class PrayerActivity extends Activity implements SensorEventListener {
    static final String QIBLA="showQibla";
    static final int GPS_PERMISSION=71301, NOTIFY_PERMISSION=71302, AUDIO=71303, CSV=71304;
    PrayerPrefs p;
    boolean qibla;
    LocalDate date;
    LinearLayout body;
    TextView next,heading,gpsText;
    Compass compass;
    SensorManager sensors;
    Sensor rotation;
    int accuracy=SensorManager.SENSOR_STATUS_UNRELIABLE;
    LocationManager location;
    LocationListener listener;
    final Handler handler=new Handler(Looper.getMainLooper());
    String selectedSource=PrayerSchedule.AWQAF;
    final Runnable gpsTimeout=()->{stopGps();Toast.makeText(this,"GPS fix unavailable. Try outside or choose a city.",Toast.LENGTH_LONG).show();};
    final Runnable tick=new Runnable(){public void run(){updateNext();handler.postDelayed(this,1000);}};
    @Override public void onCreate(Bundle saved){
        super.onCreate(saved);p=new PrayerPrefs(this);qibla=saved==null?getIntent().getBooleanExtra(QIBLA,false):saved.getBoolean(QIBLA);
        date=LocalDate.now(p.zone());setTitle("Prayer & Qibla");
        PrayerAlerts.channels(this);sensors=getSystemService(SensorManager.class);rotation=sensors.getDefaultSensor(Sensor.TYPE_ROTATION_VECTOR);
        draw();
    }
    @Override public void onSaveInstanceState(Bundle b){b.putBoolean(QIBLA,qibla);super.onSaveInstanceState(b);}
    @Override public void onResume(){super.onResume();PrayerAlerts.refresh(this);listen();handler.removeCallbacks(tick);handler.post(tick);}
    @Override public void onPause(){handler.removeCallbacks(tick);stopGps();if(sensors!=null)sensors.unregisterListener(this);super.onPause();}
    @Override public void onDestroy(){handler.removeCallbacksAndMessages(null);super.onDestroy();}
    private TextView label(LinearLayout l,String text,int size,boolean bold){TextView t=Ui.text(this,text,size,bold?R.color.text:R.color.dim,bold);Ui.add(l,t,8);return t;}
    private Button button(LinearLayout l,String s,Runnable run,boolean primary){Button b=Ui.button(this,s,primary);Ui.add(l,b,8);b.setOnClickListener(v->run.run());return b;}
    private void check(LinearLayout l,String label,String key){
        CheckBox b=new CheckBox(this);b.setText(label);b.setChecked(p.flag(key));Ui.add(l,b,4);
        b.setOnCheckedChangeListener((v,value)->{p.prefs.edit().putBoolean(key,value).apply();changed();});
    }
    private void choose(String title,String[] options,int value,java.util.function.IntConsumer set){
        new AlertDialog.Builder(this).setTitle(title).setSingleChoiceItems(options,value,(d,i)->{d.dismiss();set.accept(i);}).setNegativeButton("Cancel",null).show();
    }
    private void changed(){PrayerAlerts.refresh(this);draw();}
    private void place(String id,String name,double lat,double lon,String zone){
        p.setPlace(id,name,lat,lon,zone);date=LocalDate.now(p.zone());changed();
    }
    private void draw(){
        if(sensors!=null)sensors.unregisterListener(this);
        body=Ui.page(this);next=null;heading=null;compass=null;
        LinearLayout tabs=Ui.row(this);
        Button prayer=Ui.button(this,"Prayer times",!qibla),direction=Ui.button(this,"Qibla",qibla);
        tabs.addView(prayer,Ui.weight(this,0));tabs.addView(direction,Ui.weight(this,8));Ui.add(body,tabs,4);
        prayer.setOnClickListener(v->{qibla=false;draw();});direction.setOnClickListener(v->{qibla=true;draw();});
        label(body,p.name(),20,true);
        if(p.located())label(body,String.format(Locale.ROOT,"%.5f°, %.5f°  ·  %s",p.lat(),p.lon(),p.zone()),13,false);
        LinearLayout selection=Ui.row(this);
        Button city=Ui.button(this,"Find city",true),gps=Ui.button(this,"GPS",false);
        selection.addView(city,Ui.weight(this,0));selection.addView(gps,Ui.weight(this,8));Ui.add(body,selection,8);
        city.setOnClickListener(v->cityDialog());gps.setOnClickListener(v->confirmGps());
        button(body,"Manual coordinates & time zone",this::manual,false);
        label(body,"Offline · No tracking · Location stays on this device.",12,false);
        if(qibla)drawQibla();else drawPrayer();
        listen();
    }
    private void cityDialog(){
        LinearLayout l=Ui.column(this);l.setPadding(Ui.dp(this,16),0,Ui.dp(this,16),0);
        EditText input=Ui.input(this,"City name (at least 2 letters)");Ui.add(l,input,4);
        TextView status=label(l,"Search 238,200 populated places offline.",13,false);
        AlertDialog d=new AlertDialog.Builder(this).setTitle("Find a city").setView(l).setNegativeButton("Cancel",null).setPositiveButton("Search",null).show();
        d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{
            String query=input.getText().toString().trim();if(query.length()<2||query.length()>100){input.setError("Enter 2–100 characters");return;}
            status.setText("Searching offline catalog…");d.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(false);
            Ui.IO.execute(()->{try{
                java.util.List<OfflineCities.City> found=OfflineCities.search(this,query,60);
                runOnUiThread(()->{if(isDestroyed()||!d.isShowing())return;
                    d.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(true);
                    if(found.isEmpty()){status.setText("No matching city; try alternate spelling or manual coordinates.");return;}
                    d.dismiss();
                    String[] choices=found.stream().map(OfflineCities.City::label).toArray(String[]::new);
                    new AlertDialog.Builder(this).setTitle("Select exact city").setItems(choices,(dialog,i)->{
                        OfflineCities.City c=found.get(i);
                        place("gn:"+c.id,c.name+", "+c.country,c.latitude,c.longitude,c.zone);
                    }).setNegativeButton("Cancel",null).show();
                });
            }catch(IOException e){runOnUiThread(()->{if(d.isShowing()){status.setText("Catalog unavailable. Enter coordinates manually.");d.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(true);}});}});
        });
    }
    private void manual(){
        LinearLayout l=Ui.column(this);l.setPadding(Ui.dp(this,16),0,Ui.dp(this,16),0);
        EditText name=Ui.input(this,"Location name"),lat=Ui.input(this,"Latitude e.g. 24.45",InputType.TYPE_CLASS_NUMBER|InputType.TYPE_NUMBER_FLAG_DECIMAL|InputType.TYPE_NUMBER_FLAG_SIGNED),
            lon=Ui.input(this,"Longitude e.g. 54.38",InputType.TYPE_CLASS_NUMBER|InputType.TYPE_NUMBER_FLAG_DECIMAL|InputType.TYPE_NUMBER_FLAG_SIGNED),zone=Ui.input(this,"IANA time zone e.g. Asia/Dubai");
        if(p.located()){name.setText(p.name());lat.setText(Double.toString(p.lat()));lon.setText(Double.toString(p.lon()));}
        zone.setText(p.zone().getId());
        for(View v:new View[]{name,lat,lon,zone})Ui.add(l,v,6);
        AlertDialog d=new AlertDialog.Builder(this).setTitle("Manual location").setView(l).setNegativeButton("Cancel",null).setPositiveButton("Use",null).show();
        d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{try{
            String n=name.getText().toString().trim();if(n.isEmpty())n="Manual location";
            place("manual",n,Double.parseDouble(lat.getText().toString()),Double.parseDouble(lon.getText().toString()),zone.getText().toString().trim());d.dismiss();
        }catch(Exception bad){zone.setError("Check coordinates, name and time-zone ID");}});
    }
    private void confirmGps(){
        new AlertDialog.Builder(this).setTitle("Use device GPS once?").setMessage("Uses a foreground satellite fix only. No network location, tracking, hub or background sharing. Confirm the time zone yourself.")
            .setNegativeButton("Cancel",null).setPositiveButton("Use GPS",(d,w)->{
                if(checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION)!=PackageManager.PERMISSION_GRANTED){
                    requestPermissions(new String[]{Manifest.permission.ACCESS_FINE_LOCATION,Manifest.permission.ACCESS_COARSE_LOCATION},GPS_PERMISSION);
                }else startGps();
            }).show();
    }
    @Override public void onRequestPermissionsResult(int code,String[] permissions,int[] grants){
        super.onRequestPermissionsResult(code,permissions,grants);
        if(code==GPS_PERMISSION){if(checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION)==PackageManager.PERMISSION_GRANTED)startGps();else Toast.makeText(this,"Precise GPS permission not granted; city and manual entry still work.",Toast.LENGTH_LONG).show();}
        if(code==NOTIFY_PERMISSION)changed();
    }
    @SuppressWarnings("MissingPermission") private void startGps(){
        if(checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION)!=PackageManager.PERMISSION_GRANTED)return;
        stopGps();location=getSystemService(LocationManager.class);
        try{
            if(!location.isProviderEnabled(LocationManager.GPS_PROVIDER))throw new IllegalStateException("GPS disabled");
            listener=new LocationListener(){
                @Override public void onLocationChanged(Location fix){
                    if(!PrayerEngine.valid(fix.getLatitude(),fix.getLongitude())||!fix.hasAccuracy()||fix.getAccuracy()>100||Math.abs(System.currentTimeMillis()-fix.getTime())>120000)return;
                    stopGps();String tz=ZoneId.systemDefault().getId();
                    new AlertDialog.Builder(PrayerActivity.this).setTitle("Confirm location")
                        .setMessage(String.format(Locale.ROOT,"GPS accuracy ±%.0f m. Use the device time zone %s? Change it afterward if needed.",fix.getAccuracy(),tz))
                        .setNegativeButton("Cancel",null).setPositiveButton("Use",(d,w)->place("gps","GPS location",fix.getLatitude(),fix.getLongitude(),tz)).show();
                }
                @Override public void onProviderEnabled(String provider){}
                @Override public void onProviderDisabled(String provider){stopGps();}
                @Override public void onStatusChanged(String provider,int status,Bundle extras){}
            };
            location.requestLocationUpdates(LocationManager.GPS_PROVIDER,1000,0,listener,Looper.getMainLooper());
            handler.postDelayed(gpsTimeout,45000);Toast.makeText(this,"Waiting for a fresh satellite fix…",Toast.LENGTH_SHORT).show();
        }catch(Exception unavailable){stopGps();Toast.makeText(this,"GPS unavailable. Choose a city or enter coordinates.",Toast.LENGTH_LONG).show();}
    }
    private void stopGps(){handler.removeCallbacks(gpsTimeout);if(location!=null&&listener!=null)try{location.removeUpdates(listener);}catch(Exception ignored){}listener=null;}
    private void drawQibla(){
        label(body,"Direction of the Kaaba",21,true);
        if(!p.located())return;
        double bearing=PrayerEngine.bearing(p.lat(),p.lon());
        if(!Double.isFinite(bearing)){label(body,"No unique direction at this position.",16,true);return;}
        label(body,String.format(Locale.ROOT,"%.2f° true north • WGS84 ellipsoid",bearing),22,true);
        label(body,String.format(Locale.ROOT,"%.0f km to the Kaaba · great-circle comparison %.2f°",PrayerEngine.inverse(p.lat(),p.lon()).s12/1000,PrayerEngine.sphericalBearing(p.lat(),p.lon())),13,false);
        compass=new Compass(this);compass.target=bearing;Ui.add(body,compass,8);
        heading=label(body,"Waiting for compass readings…",15,true);
        label(body,"Compass is valid only if you are physically at the selected location. Keep phone flat, rotate away from metal, speakers and car mounts. Magnetic declination is corrected with Android's geomagnetic model. Sensor accuracy and model age limit precision; compare with a known landmark if unsure. For city-center location, use GPS for more precise direction.",13,false);
        if(rotation==null){heading.setText("Compass unavailable. Use the true-north bearing above.");}
    }
    private void listen(){
        if(sensors==null||!qibla||compass==null||rotation==null)return;
        sensors.unregisterListener(this);accuracy=SensorManager.SENSOR_STATUS_UNRELIABLE;
        sensors.registerListener(this,rotation,SensorManager.SENSOR_DELAY_UI);
    }
    @Override public void onAccuracyChanged(Sensor sensor,int value){accuracy=value;}
    @Override public void onSensorChanged(SensorEvent e){
        if(compass==null||heading==null||!qibla)return;
        float[] r=new float[9], out=new float[9],orientation=new float[3];
        SensorManager.getRotationMatrixFromVector(r,e.values);
        int display=getWindowManager().getDefaultDisplay().getRotation();
        int x=SensorManager.AXIS_X,y=SensorManager.AXIS_Y;
        if(display==Surface.ROTATION_90){x=SensorManager.AXIS_Y;y=SensorManager.AXIS_MINUS_X;}
        if(display==Surface.ROTATION_180){x=SensorManager.AXIS_MINUS_X;y=SensorManager.AXIS_MINUS_Y;}
        if(display==Surface.ROTATION_270){x=SensorManager.AXIS_MINUS_Y;y=SensorManager.AXIS_X;}
        if(!SensorManager.remapCoordinateSystem(r,x,y,out))return;
        SensorManager.getOrientation(out,orientation);
        boolean flat=Math.abs(Math.toDegrees(orientation[1]))<25&&Math.abs(Math.toDegrees(orientation[2]))<25;
        float declination=new GeomagneticField((float)p.lat(),(float)p.lon(),0,System.currentTimeMillis()).getDeclination();
        double trueHeading=PrayerEngine.wrap(Math.toDegrees(orientation[0])+declination);
        double delta=PrayerEngine.difference(compass.target,trueHeading);
        boolean reliable=accuracy>=SensorManager.SENSOR_STATUS_ACCURACY_MEDIUM&&e.accuracy>=SensorManager.SENSOR_STATUS_ACCURACY_MEDIUM&&flat;
        compass.relative=delta;compass.reliable=reliable;compass.invalidate();
        heading.setText(!flat?"Hold the phone flat":!reliable?"Low sensor accuracy — calibrate by moving in a figure eight":
            String.format(Locale.ROOT,"Heading %.1f° true · %s",trueHeading,Math.abs(delta)<3?"Aligned":String.format(Locale.ROOT,"turn %.0f° %s",Math.abs(delta),delta>0?"right":"left")));
    }
    private static final class Compass extends View {
        final Paint paint=new Paint(Paint.ANTI_ALIAS_FLAG);double target,relative;boolean reliable;
        Compass(Context c){super(c);setContentDescription("Qibla compass; true-north bearing and heading shown in text");setMinimumHeight(Ui.dp(c,240));}
        @Override protected void onMeasure(int w,int h){setMeasuredDimension(MeasureSpec.getSize(w),Ui.dp(getContext(),240));}
        @Override protected void onDraw(Canvas c){
            super.onDraw(c);float cx=getWidth()/2f,cy=getHeight()/2f,r=Math.min(cx,cy)-Ui.dp(getContext(),14);
            if(r<=0)return;
            paint.setColor(getContext().getColor(R.color.panel));paint.setStyle(Paint.Style.FILL);c.drawCircle(cx,cy,r,paint);
            paint.setColor(getContext().getColor(R.color.line));paint.setStyle(Paint.Style.STROKE);paint.setStrokeWidth(2);c.drawCircle(cx,cy,r,paint);
            paint.setStyle(Paint.Style.FILL);paint.setTextAlign(Paint.Align.CENTER);paint.setTextSize(Ui.dp(getContext(),12));paint.setColor(getContext().getColor(R.color.text));c.drawText("PHONE TOP",cx,cy-r+Ui.dp(getContext(),20),paint);
            if(!reliable){paint.setColor(getContext().getColor(R.color.dim));c.drawText("Compass not yet reliable",cx,cy,paint);return;}
            c.save();c.rotate((float)relative,cx,cy);paint.setColor(getContext().getColor(R.color.accent));Path arrow=new Path();arrow.moveTo(cx,cy-r*.78f);arrow.lineTo(cx-r*.18f,cy+r*.18f);arrow.lineTo(cx,cy+r*.08f);arrow.lineTo(cx+r*.18f,cy+r*.18f);arrow.close();c.drawPath(arrow,paint);c.restore();
        }
    }
    private void drawPrayer(){
        if(!p.located()){label(body,"Choose a location to calculate prayer times.",16,true);sources();return;}
        next=label(body,"Next prayer…",20,true);
        LinearLayout days=Ui.row(this);
        Button prev=Ui.button(this,"‹",false),today=Ui.button(this,date.toString(),false),after=Ui.button(this,"›",false);
        days.addView(prev,Ui.weight(this,0));days.addView(today,new LinearLayout.LayoutParams(0,-2,2));days.addView(after,Ui.weight(this,0));Ui.add(body,days,4);
        prev.setOnClickListener(v->{date=date.minusDays(1);draw();});after.setOnClickListener(v->{date=date.plusDays(1);draw();});today.setOnClickListener(v->{date=LocalDate.now(p.zone());draw();});
        PrayerEngine.Day day=p.day(date);
        if(day!=null){
            label(body,day.source,14,true);
            if(day.estimated)label(body,"High latitude substitute, not observed local solar events. Confirm with your local mosque.",13,false);
            if(day.valid()){
                DateTimeFormatter f=DateTimeFormatter.ofPattern("HH:mm",Locale.getDefault()).withZone(day.zone);
                for(int i=0;i<6;i++){
                    final int index=i;LinearLayout row=Ui.row(this);
                    String time=f.format(day.time[i])+(day.time[i].atZone(day.zone).toLocalDate().equals(date)?"":" (next/other day)");
                    TextView name=Ui.text(this,PrayerEngine.NAMES[i]+"     "+time,18,R.color.text,true);
                    row.addView(name,new LinearLayout.LayoutParams(0,-2,1));
                    if(i!=1){
                        CheckBox alert=new CheckBox(this);alert.setChecked((p.mask()&(1<<i))!=0);alert.setContentDescription("Athan alert for "+PrayerEngine.NAMES[i]);row.addView(alert);
                        alert.setOnCheckedChangeListener((v,checked)->{
                            int mask=checked?p.mask()|(1<<index):p.mask()&~(1<<index);
                            p.prefs.edit().putInt("alerts",mask).apply();PrayerAlerts.refresh(this);
                            if(checked&&Build.VERSION.SDK_INT>=33&&checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED)requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},NOTIFY_PERMISSION);
                        });
                    }
                    Ui.add(body,row,8);
                }
                label(body,"Sunrise is informational; alerts are optional for the five prayers.",12,false);
            }else label(body,"No valid times available. Change source, high-latitude rule or consult a local authority; no alert is scheduled for invalid data.",14,true);
        }
        button(body,"Method: "+PrayerEngine.LABELS[p.method()],()->choose("Calculated prayer method",PrayerEngine.LABELS,p.method(),i->{p.prefs.edit().putInt("method",i).apply();changed();}),false);
        button(body,"Asr: "+(p.flag("hanafi")?"Hanafi (shadow ×2)":"Standard (shadow ×1)"),()->choose("Asr jurisprudence",new String[]{"Standard (Shafi/Maliki/Hanbali)","Hanafi"},p.flag("hanafi")?1:0,i->{p.prefs.edit().putBoolean("hanafi",i==1).apply();changed();}),false);
        button(body,"High latitude: "+PrayerEngine.HIGH_LABELS[p.high()],()->choose("High-latitude twilight handling",PrayerEngine.HIGH_LABELS,p.high(),i->{p.prefs.edit().putInt("high",i).apply();changed();}),false);
        check(body,"Polar fallback: calculate at 48.5° latitude if local events absent", "polar");
        check(body,"Umm Al-Qura Ramadan Isha +30 min (manual toggle)","ramadan");
        button(body,"Adjust each calculated time ±60 minutes",this::offsets,false);
        label(body,"Calculated estimates are not an official mosque timetable; select your local authority or import its dated schedule.",13,false);
        sources();
        label(body,"Athan reminders",18,true);
        if(!PrayerAlerts.exact(this)){label(body,"Exact alarm permission unavailable. Android may delay reminders.",13,false);if(Build.VERSION.SDK_INT>=31)button(body,"Allow exact alarms",()->{try{startActivity(new Intent(Settings.ACTION_REQUEST_SCHEDULE_EXACT_ALARM,Uri.parse("package:"+getPackageName())));}catch(Exception ignored){}},false);}
        if(!PrayerAlerts.manager(this).areNotificationsEnabled())label(body,"Notification permission is off. Enable it in Android settings.",13,false);
        button(body,"Prayer notification settings",()->startActivity(new Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE,getPackageName()).putExtra(Settings.EXTRA_CHANNEL_ID,PrayerAlerts.CHANNEL)),false);
        button(body,PrayerAudio.file(this).exists()?"Replace Athan audio":"Import your Athan audio",()->pick(AUDIO,"audio/*"),false);
        if(PrayerAudio.file(this).exists()){
            check(body,"Use local Athan recording instead of notification tone","customAudio");
            button(body,"Preview local recording",()->{
                if(PrayerAlerts.manager(this).areNotificationsEnabled())try{startForegroundService(new Intent(this,PrayerAudio.class).putExtra("title","Athan preview").putExtra("detail","Your local recording"));}catch(Exception bad){Toast.makeText(this,"Playback unavailable",Toast.LENGTH_SHORT).show();}
                else Toast.makeText(this,"Enable notifications for playback controls.",Toast.LENGTH_SHORT).show();
            },false);
            button(body,"Remove imported audio",()->{stopService(new Intent(this,PrayerAudio.class));PrayerAudio.file(this).delete();p.prefs.edit().putBoolean("customAudio",false).apply();changed();},false);
        }
        label(body,"Only use audio that you recorded or have permission to reuse. Playback respects Do Not Disturb and may be delayed by Android.",12,false);
        button(body,"Forget prayer settings and local data",()->new AlertDialog.Builder(this).setTitle("Remove prayer data?").setMessage("Deletes only stored prayer location, schedule, audio and alerts. Other RaidPilot settings remain untouched.").setNegativeButton("Cancel",null).setPositiveButton("Remove",(d,w)->{
            PrayerAlerts.cancel(this);stopService(new Intent(this,PrayerAudio.class));PrayerAudio.file(this).delete();p.reset();date=LocalDate.now(p.zone());draw();}).show(),false);
        updateNext();
    }
    private void updateNext(){
        if(next==null||!p.located())return;
        // Cache expensive astronomy for up to 30 seconds, while countdown still refreshes each second.
        Instant now=Instant.now();String key=p.placeKey()+"|"+p.prefs.getAll().hashCode();
        if(cachedAt==null||Duration.between(cachedAt,now).abs().getSeconds()>=30||!key.equals(cacheKey)||(cached!=null&&!cached.day.time[cached.prayer].isAfter(now))){
            cached=PrayerAlerts.next(p,now,61);cachedAt=now;cacheKey=key;
        }
        if(cached==null){next.setText("No upcoming prayer time available");return;}
        long secs=Math.max(0,Duration.between(now,cached.day.time[cached.prayer]).getSeconds());
        next.setText(String.format(Locale.ROOT,"Next: %s · %d:%02d:%02d",PrayerEngine.NAMES[cached.prayer],secs/3600,secs%3600/60,secs%60));
    }
    private PrayerAlerts.Next cached;private Instant cachedAt;private String cacheKey="";
    private void offsets(){
        LinearLayout l=Ui.column(this);l.setPadding(Ui.dp(this,16),0,Ui.dp(this,16),0);
        EditText[] fields=new EditText[6];int[] old=p.offsets();
        for(int i=0;i<6;i++){label(l,PrayerEngine.NAMES[i],13,false);fields[i]=Ui.input(this,"Minutes",InputType.TYPE_CLASS_NUMBER|InputType.TYPE_NUMBER_FLAG_SIGNED);fields[i].setText(""+old[i]);Ui.add(l,fields[i],2);}
        ScrollView scroll=new ScrollView(this);scroll.addView(l);
        AlertDialog d=new AlertDialog.Builder(this).setTitle("Calculated time corrections").setView(scroll).setNegativeButton("Cancel",null).setPositiveButton("Save",null).show();
        d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{try{
            int[] a=new int[6];for(int i=0;i<6;i++){a[i]=Integer.parseInt(fields[i].getText().toString());if(Math.abs(a[i])>60){fields[i].setError("−60 to +60");return;}}
            SharedPreferences.Editor edit=p.prefs.edit();for(int i=0;i<6;i++)edit.putInt("offset"+i,a[i]);edit.apply();d.dismiss();changed();
        }catch(Exception bad){Toast.makeText(this,"Enter valid signed minutes",Toast.LENGTH_SHORT).show();}});
    }
    private void sources(){
        label(body,"Official-source schedules",18,true);
        label(body,"Awqaf’s official API requires an access token; Dulook publishes government prayer timings but no authorized API is verified. No live feed enabled. Import an exact dated schedule from either source; imported data is labeled and bound to your selected location.",13,false);
        button(body,"Awqaf open-data portal ↗",()->source("https://www.awqaf.gov.ae/opendata/open-data-api"),false);
        button(body,"Awqaf API documentation ↗",()->source("https://api.government.ae/#default/apiDetails/c.restObject.API-Portal.ygHf8Yd0Ee02_gBQVopEeg.-1"),false);
        button(body,"Dulook / Dubai official website ↗",()->source("https://ipt.iacad.gov.ae/"),false);
        if(p.located()){
            button(body,"Import source CSV (date,fajr,sunrise,dhuhr,asr,maghrib,isha, 24h HH:mm)",()->choose("Source of your file",new String[]{PrayerSchedule.AWQAF,PrayerSchedule.DULOOK},-1,i->{selectedSource=i==0?PrayerSchedule.AWQAF:PrayerSchedule.DULOOK;pick(CSV,"text/*");}),false);
            button(body,"Preferred source: "+p.prefs.getString("preferredSchedule",PrayerSchedule.AWQAF),()->choose("Prefer exact imported schedule",new String[]{PrayerSchedule.AWQAF,PrayerSchedule.DULOOK},PrayerSchedule.DULOOK.equals(p.prefs.getString("preferredSchedule",PrayerSchedule.AWQAF))?1:0,i->{p.prefs.edit().putString("preferredSchedule",i==0?PrayerSchedule.AWQAF:PrayerSchedule.DULOOK).apply();changed();}),false);
            for(String src:new String[]{PrayerSchedule.AWQAF,PrayerSchedule.DULOOK}){PrayerEngine.Day other=PrayerSchedule.find(p,date,src);if(other!=null){DateTimeFormatter f=DateTimeFormatter.ofPattern("HH:mm").withZone(p.zone());StringBuilder summary=new StringBuilder(src+": ");for(int i=0;i<6;i++){if(i>0)summary.append(" · ");summary.append(PrayerEngine.NAMES[i]).append(" ").append(f.format(other.time[i]));}label(body,summary.toString(),12,false);}}
            check(body,"Use imported schedule first", "imported");
            check(body,"Allow calculated fallback if exact imported date is absent","fallback");
        }
        label(body,OfflineCities.CREDIT+" · geonames.org/export • Adhan MIT • GeographicLib MIT",12,false);
    }
    private void source(String url){
        new AlertDialog.Builder(this).setTitle("Open official website?").setMessage("Leaves offline mode and opens the website in your browser. RaidPilot does not send your location.")
            .setNegativeButton("Cancel",null).setPositiveButton("Open",(d,w)->{try{startActivity(new Intent(Intent.ACTION_VIEW,Uri.parse(url)));}catch(Exception unavailable){Toast.makeText(this,"No browser available",Toast.LENGTH_SHORT).show();}}).show();
    }
    private void pick(int request,String type){Intent i=new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType(type);try{startActivityForResult(i,request);}catch(Exception unavailable){Toast.makeText(this,"File picker unavailable",Toast.LENGTH_SHORT).show();}}
    @Override protected void onActivityResult(int request,int result,Intent data){
        super.onActivityResult(request,result,data);if(result!=RESULT_OK||data==null||data.getData()==null)return;
        Uri uri=data.getData();String source=selectedSource,placeKey=p.placeKey();ZoneId zone=p.zone();
        Ui.IO.execute(()->{
            String message;
            try{
                if(request==AUDIO){PrayerAudio.store(this,uri);message="Audio imported privately. Enable it to use for reminders.";}
                else if(request==CSV){
                    if(!p.located())throw new IOException("Choose a location first");
                    byte[] bytes;try(InputStream in=getContentResolver().openInputStream(uri);ByteArrayOutputStream out=new ByteArrayOutputStream()){
                        if(in==null)throw new IOException("Missing file");byte[] buffer=new byte[4096];int n,total=0;while((n=in.read(buffer))!=-1){if((total+=n)>512000)throw new IOException("Schedule file too large");out.write(buffer,0,n);}bytes=out.toByteArray();
                    }
                    org.json.JSONObject schedule=PrayerSchedule.parse(new ByteArrayInputStream(bytes),source,placeKey,zone);
                    if(!p.placeKey().equals(placeKey))throw new IOException("Location changed; import again.");
                    p.prefs.edit().putString(PrayerSchedule.key(source),schedule.toString()).putString("preferredSchedule",source).putBoolean("imported",true).apply();
                    message="Imported "+schedule.getJSONObject("rows").length()+" dated rows for this exact location.";
                }else return;
            }catch(Exception bad){message="Import failed: "+bad.getMessage();}
            String done=message;runOnUiThread(()->{if(!isDestroyed()){Toast.makeText(this,done,Toast.LENGTH_LONG).show();changed();}});
        });
    }
}
