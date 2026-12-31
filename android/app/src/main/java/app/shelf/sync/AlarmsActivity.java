package app.shelf.sync;

import android.app.*;
import android.media.MediaPlayer;
import java.io.*;
import android.content.*;
import android.content.pm.PackageManager;
import android.os.*;
import android.provider.Settings;
import android.view.*;
import android.widget.FrameLayout;
import android.webkit.*;
import android.net.Uri;
import org.json.*;

/** Alarms, timer, stopwatch and the wake-up challenges: a page of the app's own, without the internet. From Rise 1.4. */
public class AlarmsActivity extends Activity {
    WebView web;
    FrameLayout safeArea;
    void applyTheme(String mode){
        boolean dark="dark".equals(mode)||"oled".equals(mode);
        int color=!dark?0xffffffff:("oled".equals(mode)?0xff000000:0xff1c1c1c);
        safeArea.setBackgroundColor(color);
        web.setBackgroundColor(color);
        getWindow().setStatusBarColor(color);
        getWindow().setNavigationBarColor(color);
        if(Build.VERSION.SDK_INT>=30){
            WindowInsetsController controller=getWindow().getInsetsController();
            int light=WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS|WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
            if(controller!=null)controller.setSystemBarsAppearance(dark?0:light,light);
        }else{
            getWindow().getDecorView().setSystemUiVisibility(dark?0:
                View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR|View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);
        }
    }
    boolean ringing;
    final Handler ui=new Handler(Looper.getMainLooper());
    void lockScreen(boolean show){
        ringing=show;if(show)stopPreview();
        if(Build.VERSION.SDK_INT>=27){
            setShowWhenLocked(show);
            setTurnScreenOn(show);
        }
        int flags=WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON;
        if(Build.VERSION.SDK_INT<27)flags|=WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED|WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON;
        if(show)getWindow().addFlags(flags);else getWindow().clearFlags(flags);
    }
    boolean pending(){
        try{return new JSONObject(AlarmClock.read(this)).getJSONArray("queue").length()>0;}
        catch(Exception e){return false;}
    }
    public void onCreate(Bundle saved){
        super.onCreate(saved);
        AlarmSound.channel(this);
        lockScreen(pending());
        if(!getSystemService(UserManager.class).isUserUnlocked()){
            // WebView cannot start before the first device unlock.
            new AlertDialog.Builder(this).setTitle("Alarms").setMessage("Unlock your phone to answer the alarm.")
                .setPositiveButton("Unlock",(d,w)->{
                    getSystemService(KeyguardManager.class).requestDismissKeyguard(this,new KeyguardManager.KeyguardDismissCallback(){
                        public void onDismissSucceeded(){recreate();}
                        public void onDismissCancelled(){finish();}
                    });
                }).setNegativeButton("Stop alarm",(d,w)->{
                    try{
                        JSONObject s=new JSONObject(AlarmClock.read(this));s.put("queue",new JSONArray());AlarmClock.store(this,s);
                    }catch(JSONException ignored){}
                    finish();
                }).show();
            return;
        }
        web=new WebView(this);
        // Resize the actual WebView viewport so fixed HTML controls stay inside it.
        safeArea=new FrameLayout(this);
        safeArea.setBackgroundColor(0xff1c1c1c);
        safeArea.addView(web,new FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,ViewGroup.LayoutParams.MATCH_PARENT));
        if(Build.VERSION.SDK_INT>=30){
            getWindow().setDecorFitsSystemWindows(false);
            safeArea.setOnApplyWindowInsetsListener((view,insets)->{
                android.graphics.Insets edges=insets.getInsets(WindowInsets.Type.systemBars()
                        |WindowInsets.Type.displayCutout()|WindowInsets.Type.ime());
                view.setPadding(edges.left,edges.top,edges.right,edges.bottom);
                return WindowInsets.CONSUMED;
            });
        }
        // On Android 8–10 the window already fits the system bars and uses adjustResize.
        setContentView(safeArea);
        String theme="dark";
        try{theme=new JSONObject(AlarmClock.read(this)).optString("theme","dark");}catch(JSONException ignored){}
        applyTheme(theme);
        safeArea.requestApplyInsets();
        WebSettings s=web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        s.setBlockNetworkLoads(true);
        web.setWebViewClient(new WebViewClient(){
            public boolean shouldOverrideUrlLoading(WebView v,WebResourceRequest r){return true;}
        });
        web.addJavascriptInterface(new Bridge(),"Native");
        web.loadUrl("file:///android_asset/alarms/index.html");
    }
    public void onResume(){
        super.onResume();
        if(web!=null){
            try{AlarmClock.refresh(this,"resume");}catch(JSONException ignored){}
            lockScreen(pending());
            if(timerFull&&!ringing)fullTimer(true);
            web.onResume();
            web.evaluateJavascript("window.syncRise&&syncRise()",null);
        }
    }
    public void onPause(){stopPreview();if(web!=null)web.onPause();super.onPause();}
    public void onDestroy(){ui.removeCallbacks(refreshMini);if(web!=null)web.destroy();super.onDestroy();}
    public void onBackPressed(){
        if(web==null||ringing){super.onBackPressed();return;}
        web.evaluateJavascript("dlg.open?(dlg.close(),true):timerBack()|| (page===4?(leaveSettings(),true):false)",r->{if(!"true".equals(r))finish();});
    }
    /** With Shizuku one tap does it; what's left needs Android's own page. */
    void permission(int i){
        if((i==1||i==2)&&ClipWatch.shizukuAllowed()){
            Ui.IO.execute(()->{
                boolean done=false;
                try{
                    String p=getPackageName();
                    ClipWatch.shell(i==1?new String[]{"pm","grant",p,"android.permission.POST_NOTIFICATIONS"}:new String[]{"cmd","appops","set",p,"USE_FULL_SCREEN_INTENT","allow"});
                    Thread.sleep(300);
                    NotificationManager nm=getSystemService(NotificationManager.class);
                    done=i==1?nm.areNotificationsEnabled():Build.VERSION.SDK_INT<34||nm.canUseFullScreenIntent();
                }catch(Exception ignored){}
                if(!done)ui.post(()->{if(!isDestroyed())settings(i);});
            });
            return;
        }
        settings(i);
    }
    void settings(int i){
        Intent target;
        if(i==0 && Build.VERSION.SDK_INT>=31)
            target=new Intent(Settings.ACTION_REQUEST_SCHEDULE_EXACT_ALARM);
        else if(i==1){
            if(Build.VERSION.SDK_INT>=33&&checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED&&!AlarmClock.prefs(this).getBoolean("asked",false)){
                AlarmClock.prefs(this).edit().putBoolean("asked",true).apply();
                requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS},12);
                return;
            }
            target=new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE,getPackageName());
        }else if(i==2&&Build.VERSION.SDK_INT>=34)
            target=new Intent(Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT);
        else if(i==3){
            startActivity(new Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
              .putExtra(Settings.EXTRA_APP_PACKAGE,getPackageName()).putExtra(Settings.EXTRA_CHANNEL_ID,AlarmSound.CHANNEL));return;
        }else return;
        Uri app=Uri.parse("package:"+getPackageName());
        if(i!=1)target.setData(app);
        try{startActivity(target);}catch(ActivityNotFoundException e){startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS,app));}
    }
    static final int EXPORT=101, IMPORT=102;
    static final int MAX_BACKUP=2*1024*1024;
    MediaPlayer preview;
    void stopPreview(){
        if(preview!=null){preview.release();preview=null;}
    }
    void previewTone(int tone,int volume){
        stopPreview();
        if(tone<0||ringing||pending()||!hasWindowFocus())return;
        try{
            preview=MediaPlayer.create(this,AlarmSound.resource(tone),AlarmSound.attributes(),0);
            float gain=Math.max(1,Math.min(100,volume))/100f;
            preview.setVolume(gain,gain);
            preview.setOnCompletionListener(p->{if(p==preview)stopPreview();});
            preview.start();
        }catch(Exception e){stopPreview();notice("Unable to play this ringtone");}
    }
    void notice(String message){
        ui.post(()->android.widget.Toast.makeText(this,message,android.widget.Toast.LENGTH_LONG).show());
    }
    void chooseDocument(boolean export){
        Intent i=new Intent(export?Intent.ACTION_CREATE_DOCUMENT:Intent.ACTION_OPEN_DOCUMENT);
        i.addCategory(Intent.CATEGORY_OPENABLE).setType(export?"application/json":"*/*");
        if(export)i.putExtra(Intent.EXTRA_TITLE,"RaidPilot-alarms-"+java.time.LocalDate.now()+".json");
        try{startActivityForResult(i,export?EXPORT:IMPORT);}
        catch(ActivityNotFoundException e){notice("No file picker available");}
    }
    byte[] backup() throws Exception{
        JSONObject state=new JSONObject(AlarmClock.read(this));
        state.remove("timer");
        state.remove("queue");
        JSONArray alarms=state.getJSONArray("alarms");
        for(int i=0;i<alarms.length();i++){
            JSONObject a=alarms.getJSONObject(i);
            if(a.has("until")&&a.getString("repeat").isEmpty())a.put("on",false);
            for(String key:new String[]{"until","used","due","id"})a.remove(key);
        }
        byte[] bytes=new JSONObject().put("format","rise-backup").put("version",1)
            .put("created",System.currentTimeMillis()).put("state",state).toString(2).getBytes("UTF-8");
        if(bytes.length>MAX_BACKUP)throw new IOException();
        return bytes;
    }
    @Override protected void onActivityResult(int code,int result,Intent intent){
        super.onActivityResult(code,result,intent);
        if(result!=RESULT_OK||intent==null||intent.getData()==null||(code!=EXPORT&&code!=IMPORT))return;
        Uri uri=intent.getData();
        if(!"content".equals(uri.getScheme())){notice("Choose a file in Android Files");return;}
        new Thread(()->{
            try{
                if(code==EXPORT){
                    byte[] bytes=backup();
                    try(OutputStream out=getContentResolver().openOutputStream(uri,"wt")){out.write(bytes);}
                    notice("Your alarms are saved");
                }else{
                    ByteArrayOutputStream bytes=new ByteArrayOutputStream();
                    try(InputStream in=getContentResolver().openInputStream(uri)){
                        byte[] buf=new byte[8192];
                        int n;
                        while((n=in.read(buf))!=-1){
                            if(bytes.size()+n>MAX_BACKUP)throw new IOException();
                            bytes.write(buf,0,n);
                        }
                    }
                    String encoded=android.util.Base64.encodeToString(bytes.toByteArray(),android.util.Base64.NO_WRAP);
                    ui.post(()->{
                        if(isDestroyed()||isFinishing()||pending()||web==null){notice("Open Alarms and try again");return;}
                        web.evaluateJavascript("reviewBackup('"+encoded+"')",null);
                    });
                }
            }catch(Exception e){notice(code==EXPORT?"Backup failed. Choose another location.":"Cannot read this backup. Choose a backup of RaidPilot's alarms or of Rise, under 2 MB.");}
        }).start();
    }
    boolean timerFull,miniVisible;
    android.widget.TextView mini;
    String miniState="";
    void fullTimer(boolean enable){
        timerFull=enable;
        if(enable)getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        else if(!ringing)getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        if(Build.VERSION.SDK_INT>=30){
            WindowInsetsController ctl=getWindow().getInsetsController();
            if(ctl==null)return;
            if(enable){
                ctl.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
                ctl.hide(WindowInsets.Type.systemBars());
            }else ctl.show(WindowInsets.Type.systemBars());
        }else{
            View decor=getWindow().getDecorView();
            int hide=View.SYSTEM_UI_FLAG_FULLSCREEN|View.SYSTEM_UI_FLAG_HIDE_NAVIGATION|View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY;
            int flags=decor.getSystemUiVisibility();
            decor.setSystemUiVisibility(enable?flags|hide:flags&~hide);
        }
    }
    PictureInPictureParams params(String state){
        PictureInPictureParams.Builder b=new PictureInPictureParams.Builder()
            .setAspectRatio(new android.util.Rational(2,1));
        java.util.List<RemoteAction> buttons=new java.util.ArrayList<>();
        if(!state.isEmpty()){
            boolean run=state.equals("running");
            String label=run?"Pause":"Resume";
            android.graphics.drawable.Icon icon=android.graphics.drawable.Icon.createWithResource(this,
                run?android.R.drawable.ic_media_pause:android.R.drawable.ic_media_play);
            PendingIntent toggle=PendingIntent.getBroadcast(this,7103,
                new Intent(this,AlarmClock.class).setAction(AlarmClock.TOGGLE),AlarmClock.FLAGS);
            buttons.add(new RemoteAction(icon,label,label,toggle));
        }
        return b.setActions(buttons).build();
    }
    void popOut(){
        if(ringing||pending()||isFinishing()||web==null)return;
        try{
            if(getPackageManager().hasSystemFeature("android.software.picture_in_picture")){
                JSONObject t=new JSONObject(AlarmClock.read(this)).optJSONObject("timer");
                if(t==null)return;
                fullTimer(false);
                if(enterPictureInPictureMode(params(t.has("end")?"running":"paused")))return;
            }
        }catch(Exception ignored){}
        web.evaluateJavascript("timerMode('mini')",null);
        notice("Allow picture-in-picture for RaidPilot in Android's settings. Until then it's a pop-up in here.");
    }
    final Runnable refreshMini=new Runnable(){
        public void run(){
            if(!miniVisible)return;
            try{
                JSONObject s=new JSONObject(AlarmClock.read(AlarmsActivity.this));
                JSONObject t=s.optJSONObject("timer");
                String state="";
                String label="Open Alarms";
                if(s.getJSONArray("queue").length()>0)label="Alarm · Expand";
                else if(t!=null){
                    boolean run=t.has("end");
                    long ms=run?t.getLong("end")-System.currentTimeMillis():t.getLong("left");
                    long sec=Math.max(0,(ms+999)/1000);
                    state=run?"running":"paused";
                    label=String.format(java.util.Locale.US,"%02d:%02d:%02d",sec/3600,(sec/60)%60,sec%60);
                    if(!run)label="Ⅱ "+label;
                }
                if(!label.contentEquals(mini.getText()))mini.setText(label);
                if(!miniState.equals(state)){
                    setPictureInPictureParams(params(state));
                    miniState=state;
                }
            }catch(Exception e){mini.setText("Open Alarms");}
            ui.postDelayed(this,300);
        }
    };
    @Override public void onPictureInPictureModeChanged(boolean active,android.content.res.Configuration config){
        super.onPictureInPictureModeChanged(active,config);
        if(web==null)return;
        miniVisible=active;
        ui.removeCallbacks(refreshMini);
        if(active){
            mini=new android.widget.TextView(this);
            mini.setTextColor(0xffff8c2f);
            mini.setBackgroundColor(0xff000000);
            mini.setGravity(Gravity.CENTER);
            mini.setTypeface(android.graphics.Typeface.MONOSPACE,android.graphics.Typeface.BOLD);
            mini.setMaxLines(1);
            mini.setAutoSizeTextTypeWithDefaults(android.widget.TextView.AUTO_SIZE_TEXT_TYPE_UNIFORM);
            int pad=(int)(getResources().getDisplayMetrics().density*8);
            mini.setPadding(pad,0,pad,0);
            safeArea.addView(mini,new FrameLayout.LayoutParams(-1,-1));
            web.setVisibility(View.INVISIBLE);
            refreshMini.run();
        }else{
            if(mini!=null)safeArea.removeView(mini);
            mini=null;
            miniState="";
            web.setVisibility(View.VISIBLE);
            web.evaluateJavascript("window.returnFromPip&&returnFromPip()",null);
        }
    }
    public class Bridge {
        @JavascriptInterface public void leave(){ui.post(()->{if(!ringing)finish();});}
        @JavascriptInterface public void timerFullscreen(boolean enabled){ui.post(()->fullTimer(enabled));}
        @JavascriptInterface public void pictureInPicture(){ui.post(()->popOut());}
        @JavascriptInterface public void document(boolean export){ui.post(()->chooseDocument(export));}
        @JavascriptInterface public void sample(int tone,int volume){ui.post(()->previewTone(tone,volume));}
        @JavascriptInterface public void theme(String mode){ui.post(()->applyTheme(mode));}
        @JavascriptInterface public String read(){return AlarmClock.read(AlarmsActivity.this);}
        @JavascriptInterface public String worldClockSearch(String query){
            try{return WorldClock.search(query).toString();}catch(Exception e){return "[]";}
        }
        // This optional integration reuses the prayer tool's single licensed GeoNames catalog.
        private final java.util.concurrent.atomic.AtomicInteger worldCityGeneration=new java.util.concurrent.atomic.AtomicInteger();
        @JavascriptInterface public void worldClockCitySearch(String query,int generation){
            worldCityGeneration.set(generation);
            if(query==null||query.trim().length()<2||query.length()>100)return;
            Ui.IO.execute(()->{
                if(worldCityGeneration.get()!=generation)return;
                JSONArray matches=new JSONArray();
                try{
                    for(OfflineCities.City c:OfflineCities.search(AlarmsActivity.this,query,60)){
                        if(!WorldClock.validZone(c.zone)||c.name.length()>100)continue;
                        matches.put(new JSONObject().put("zone",c.zone).put("name",c.name)
                            .put("detail",c.country+(c.region.isEmpty()?"":" / "+c.region)));
                    }
                }catch(Exception ignored){}
                String response=JSONObject.quote(matches.toString());
                ui.post(()->{
                    if(!isDestroyed()&&web!=null&&worldCityGeneration.get()==generation)
                        web.evaluateJavascript("window.wcCatalogResults&&wcCatalogResults("+generation+","+response+")",null);
                });
            });
        }
        @JavascriptInterface public String worldClockRead(){return WorldClock.read(AlarmsActivity.this).toString();}
        @JavascriptInterface public boolean worldClockWrite(String clocks){return WorldClock.store(AlarmsActivity.this,clocks);}
        @JavascriptInterface public String worldClockNow(boolean military){
            try{return WorldClock.snapshot(AlarmsActivity.this,military,java.time.Instant.now(),
                    java.time.ZoneId.systemDefault()).toString();}
            catch(Exception e){return "{}";}
        }
        @JavascriptInterface public String access(){
            NotificationManager nm=getSystemService(NotificationManager.class);
            return "["+AlarmClock.exact(AlarmsActivity.this)+","+nm.areNotificationsEnabled()+","+
                (Build.VERSION.SDK_INT<34||nm.canUseFullScreenIntent())+","+
                (nm.getNotificationChannel(AlarmSound.CHANNEL).getImportance()>=NotificationManager.IMPORTANCE_HIGH)+"]";
        }
        @JavascriptInterface public void request(int i){ui.post(()->permission(i));}
        @JavascriptInterface public void display(boolean r){ui.post(()->lockScreen(r));}
        @JavascriptInterface public boolean write(String prev,String text){
            synchronized(AlarmClock.class){
                if(!read().equals(prev))return false;
                try{
                    JSONObject state=new JSONObject(text);
                    AlarmClock.store(AlarmsActivity.this,state);
                    if(state.getJSONArray("queue").length()>0)
                        startForegroundService(new Intent(AlarmsActivity.this,AlarmSound.class));
                    return true;
                }catch(JSONException e){return false;}
            }
        }
    }
}
