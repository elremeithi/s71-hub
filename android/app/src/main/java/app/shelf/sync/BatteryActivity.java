package app.shelf.sync;
import android.app.*;
import android.content.*;
import android.net.Uri;
import android.os.*;
import android.provider.Settings;
import android.view.*;
import android.widget.*;
import android.graphics.Paint;
import android.graphics.Canvas;
import java.util.*;
import java.util.concurrent.*;
import java.io.*;
import rikka.shizuku.Shizuku;
import static app.shelf.sync.BatteryBook.*;

public final class BatteryActivity extends Activity {
    SharedPreferences s;
    LinearLayout page;
    TextView live,details,sessions,usage,status;
    Chart chart;
    List<Point> all=new ArrayList<>();
    String selected;
    int days=1;
    BatteryTools tools;
    final Handler main=new Handler(Looper.getMainLooper());
    final Shizuku.OnBinderDeadListener dead=()->runOnUiThread(this::resetTools);
    final Shizuku.OnRequestPermissionResultListener result=(code,grant)->{
        if(code==713)runOnUiThread(this::resetTools);
    };
    final BroadcastReceiver changes=new BroadcastReceiver(){
        public void onReceive(Context c,Intent i){
            Point p=read(c,i);
            live.setText(p==null?"Battery unavailable":p.now());
        }
    };
    TextView text(String value,int size){
        TextView v=Ui.text(this,value,size,size>=18?R.color.accent:R.color.text,size>=18);
        v.setPadding(0,16,0,16);
        page.addView(v);
        return v;
    }
    void button(String label,Runnable action){
        Button b=new Button(this);
        b.setText(label);b.setAllCaps(false);b.setOnClickListener(v->action.run());
        page.addView(b,-1,-2);
    }
    void toggle(String key,String title){
        Switch b=new Switch(this);b.setText(title);b.setChecked(s.getBoolean(key,false));
        b.setMinHeight(Ui.dp(this,48));
        b.setOnCheckedChangeListener((v,on)->{
            s.edit().putBoolean(key,on).apply();
            if(key.equals("record")){
                ((App)getApplication()).batteryWatch.update(this);
                if(on&&Build.VERSION.SDK_INT>=33&&checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS)!=android.content.pm.PackageManager.PERMISSION_GRANTED)
                    requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS},713);
                reload();
            }
            if(key.equals("light")||key.equals("simple"))BatteryWidget.refresh(this,read(this,null));
        });page.addView(b,-1,-2);
    }
    void number(String key,String title,int def,int min,int max){
        button(title,()->{
            NumberPicker n=new NumberPicker(this);
            n.setMinValue(min);n.setMaxValue(max);n.setValue(s.getInt(key,def));
            new AlertDialog.Builder(this).setTitle(title).setView(n).setPositiveButton("Save",(d,w)->{
                n.clearFocus();s.edit().putInt(key,n.getValue()).apply();show();
            }).setNegativeButton("Cancel",null).show();
        });
    }
    @Override protected void onCreate(Bundle state){
        super.onCreate(state);
        s=prefs(this);selected=device(this);
        // The platform action bar overlapped this un-inset scroll view on edge-to-edge
        // Android. Own the header and the page in one vertical, inset-aware layout.
        LinearLayout frame=Ui.column(this);
        frame.setTag("battery-frame");
        frame.setBackgroundColor(getColor(R.color.bg));
        LinearLayout header=Ui.row(this);
        header.setTag("battery-header");
        header.setBackgroundColor(getColor(R.color.pane));
        ImageButton back=new ImageButton(this);
        back.setTag("battery-back");
        back.setImageResource(R.drawable.hub_back);
        back.setColorFilter(getColor(R.color.text));
        back.setContentDescription("Go back (hold for side menu)");
        back.setTooltipText("Go back · hold for side menu");
        back.setBackground(new android.graphics.drawable.RippleDrawable(android.content.res.ColorStateList.valueOf(0x33FFFFFF),null,null));
        back.setOnClickListener(v->onBackPressed());
        back.setOnLongClickListener(v->{BrowseActivity.showDrawer(this);finish();return true;});
        header.addView(back,new LinearLayout.LayoutParams(Ui.dp(this,48),Ui.dp(this,48)));
        TextView title=Ui.text(this,"Battery monitor",18,R.color.text,true);
        title.setSingleLine(true);
        title.setEllipsize(android.text.TextUtils.TruncateAt.END);
        header.addView(title,new LinearLayout.LayoutParams(0,-2,1));
        frame.addView(header,new LinearLayout.LayoutParams(-1,Ui.dp(this,48)));
        ScrollView scroll=new ScrollView(this);
        scroll.setTag("battery-scroll");
        scroll.setFillViewport(true);
        page=Ui.column(this);
        int pad=Ui.dp(this,18);page.setPadding(pad,pad,pad,pad);
        scroll.addView(page);
        frame.addView(scroll,new LinearLayout.LayoutParams(-1,0,1));
        if(Build.VERSION.SDK_INT>=30) {
            getWindow().setDecorFitsSystemWindows(false);
            frame.setOnApplyWindowInsetsListener((v,w)->{
                android.graphics.Insets i=w.getInsets(WindowInsets.Type.systemBars()|WindowInsets.Type.displayCutout());
                int bottom=Math.max(i.bottom,w.getInsets(WindowInsets.Type.ime()).bottom);
                frame.setPadding(i.left,i.top,i.right,bottom);
                return WindowInsets.CONSUMED;
            });
        }
        setContentView(frame);
        frame.requestApplyInsets();
        live=text("Reading Android battery data…",20);
        text("BatteryManager · positive current enters the battery. Sampling and alerts run only while RaidPilot is alive. No cloud history.",14);
        toggle("record","Record locally and enable selected alerts");
        status=text("",14);
        button("Refresh history",this::reload);
        button("Choose device",()->{
            Set<String> ids=new LinkedHashSet<>();ids.add(device(this));
            for(Point p:all)ids.add(p.id);
            String[] choices=ids.toArray(new String[0]);
            new AlertDialog.Builder(this).setTitle("This phone first").setItems(choices,(d,i)->{selected=choices[i];show();}).show();
        });
        text("Battery level",19);
        button("Switch 24 hours / 7 days",()->{days=days==1?7:1;show();});
        chart=new Chart(this);page.addView(chart,-1,Ui.dp(this,156));
        details=text("",15);
        number("rated","Rated capacity • mAh",4000,300,30000);
        text("Recent sessions",19);sessions=text("",14);
        text("Alerts",19);text("Requires recording and Android notification permission. Alerts fire on crossings.",14);
        toggle("high","Charge target");number("upper","Target %",85,50,100);
        toggle("low","Low charge");number("lower","Low %",20,1,49);
        toggle("hot","High temperature");number("limit","Temperature °C",42,30,65);
        toggle("connect","Connected");toggle("disconnect","Disconnected");
        button("Sound and vibration",()->{
            BatteryWatch.channel(this);
            try{startActivity(new Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE,getPackageName()).putExtra(Settings.EXTRA_CHANNEL_ID,BatteryWatch.CHANNEL));}
            catch(ActivityNotFoundException e){message("Open Android notification settings");}
        });
        text("Shizuku • optional",19);text("Read aggregate battery statistics on demand. App identifiers stay on this screen. No history saved.",14);
        usage=text("",14);
        button("Allow Shizuku",()->{
            try{if(ClipWatch.shizukuRunning()&&!ClipWatch.shizukuAllowed())Shizuku.requestPermission(713);else resetTools();}
            catch(RuntimeException e){resetTools();}
        });
        button("Read app power and wake locks",this::query);
        text("Home widget",19);
        toggle("simple","Level only");toggle("light","Light background");
        button("Widget label",()->{
            EditText label=new EditText(this);label.setSingleLine();label.setText(s.getString("label","Battery"));
            label.setFilters(new android.text.InputFilter[]{new android.text.InputFilter.LengthFilter(18)});
            new AlertDialog.Builder(this).setTitle("Widget label").setView(label).setPositiveButton("Save",(d,w)->{
                s.edit().putString("label",label.getText().toString()).apply();BatteryWidget.refresh(this,read(this,null));
            }).setNegativeButton("Cancel",null).show();
        });
        text("Local data",19);
        text("Newest 12,000 samples across devices. Portable ZIP contains unencrypted measurements and random device labels. Choose local storage. Battery One schemas are detected only, pending verification.",14);
        button("Export RaidPilot ZIP",()->pick(51));
        button("Preview import",()->pick(52));
        button("Clear history",()->new AlertDialog.Builder(this).setTitle("Delete all local battery measurements?").setMessage("Includes imported devices. Recording will stop.").setNegativeButton("Cancel",null).setPositiveButton("Delete",(d,w)->{
            s.edit().putBoolean("record",false).remove("error").apply();
            ((App)getApplication()).batteryWatch.update(this);
            IOJob(()->{try(BatteryBook b=new BatteryBook(this)){b.getWritableDatabase().delete("samples",null,null);}runOnUiThread(this::recreate);});
        }).show());
    }
    @Override protected void onStart(){
        super.onStart();
        Shizuku.addBinderDeadListener(dead);
        Shizuku.addRequestPermissionResultListener(result);
        registerReceiver(changes,new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
    }
    @Override protected void onResume(){super.onResume();resetTools();reload();}
    @Override protected void onPause(){resetTools();super.onPause();}
    @Override protected void onStop(){
        unregisterReceiver(changes);
        Shizuku.removeBinderDeadListener(dead);
        Shizuku.removeRequestPermissionResultListener(result);
        super.onStop();
    }
    void resetTools(){
        BatteryTools old=tools;tools=null;
        if(old!=null)old.stop();
        usage.setText(ClipWatch.shizukuAllowed()?"Permission available · tap to read":BatteryTools.NONE);
    }
    void query(){
        resetTools();
        if(!ClipWatch.shizukuAllowed())return;
        BatteryTools task=tools=new BatteryTools();
        usage.setText("Reading…");
        main.postDelayed(()->{if(tools==task)resetTools();},9000);
        new Thread(()->{
            String answer=task.query(getPackageManager());
            runOnUiThread(()->{if(tools==task){tools=null;usage.setText(ClipWatch.shizukuAllowed()?answer:BatteryTools.NONE);}});
        },"battery-stats").start();
    }
    void reload(){
        IOJob(()->{
            try(BatteryBook b=new BatteryBook(this)){
                List<Point> data=b.displayRows();
                runOnUiThread(()->{if(!isDestroyed()){all=data;show();}});
            }
        });
    }
    void show(){
        List<Point> rows=new ArrayList<>();
        for(Point p:all)if(selected.equals(p.id))rows.add(p);
        Stats stats=new Stats(rows);
        status.setText((selected.equals(device(this))?"This phone":selected.substring(0,8))+" · "+rows.size()+" samples · "+days+"d chart"+
            (s.getBoolean("error",false)?" · recording error":"")+
            (getSystemService(NotificationManager.class).areNotificationsEnabled()?"":" · notifications blocked"));
        details.setText(stats.report(selected.equals(device(this))?s.getInt("rated",0):0));
        sessions.setText(stats.history.isEmpty()?"No continuous sessions yet":stats.history);
        chart.set(rows,days);
    }
    void message(String text){runOnUiThread(()->{if(!isDestroyed())Toast.makeText(this,text,Toast.LENGTH_LONG).show();});}
    interface Job{void run()throws Exception;}
    void IOJob(Job j){BatteryWatch.IO.execute(()->{try{j.run();}catch(Exception e){message("Operation failed. Check file format, storage or history capacity.");}});}
    void pick(int code){
        Intent i=new Intent(code==51?Intent.ACTION_CREATE_DOCUMENT:Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_LOCAL_ONLY,true);
        if(code==51)i.setType("application/zip").putExtra(Intent.EXTRA_TITLE,"RaidPilot-battery.zip");
        else i.setType("*/*");
        try{startActivityForResult(i,code);}catch(ActivityNotFoundException e){message("Document picker unavailable");}
    }
    @Override protected void onActivityResult(int code,int result,Intent data){
        super.onActivityResult(code,result,data);
        if(result!=RESULT_OK||data==null||data.getData()==null||(code!=51&&code!=52))return;
        Uri uri=data.getData();
        if(!"content".equals(uri.getScheme()))return;
        IOJob(()->{
            try(BatteryBook b=new BatteryBook(this)){
                if(code==51){
                    try(OutputStream out=getContentResolver().openOutputStream(uri,"wt")){BatteryTransfer.write(b.rows(),out);}
                    message("Exported");return;
                }
                try(InputStream in=getContentResolver().openInputStream(uri)){
                    List<Point> dataRows;
                    try{dataRows=BatteryTransfer.read(in);}catch(IOException e){
                        String why=e.getMessage();
                        message(why!=null&&(why.startsWith("SQLite database detected.")||why.startsWith("Unrecognized ZIP schema."))?why:"Invalid or unsupported archive");return;
                    }
                    BatteryTransfer.Preview p=new BatteryTransfer.Preview(b.rows(),dataRows);
                    runOnUiThread(()->preview(p));
                }
            }
        });
    }
    void preview(BatteryTransfer.Preview p){
        if(isFinishing()||isDestroyed())return;
        new AlertDialog.Builder(this).setTitle("Review import").setMessage(p.summary()).setNegativeButton("Cancel",null)
            .setPositiveButton("Import new samples",(d,w)->IOJob(()->{
                try(BatteryBook b=new BatteryBook(this)){p.commit(b);}
                message("Imported "+p.add.size());reload();
            })).show();
    }
    static class Chart extends View{
        final Paint paint=new Paint(Paint.ANTI_ALIAS_FLAG);
        List<Point> data=new ArrayList<>();
        long end,span;
        int index=-1;
        private String caption="No samples in range";
        Chart(Context c){super(c);setClickable(true);paint.setTextSize(Ui.dp(c,13));paint.setStrokeWidth(Ui.dp(c,2));setContentDescription(caption);}
        void set(List<Point> rows,int days){
            end=System.currentTimeMillis();span=days*86400000L;
            data.clear();
            if(rows!=null&&span>0)for(Point p:rows){
                if(p!=null&&p.id!=null&&p.level>=0&&p.level<=100&&p.t>=end-span&&p.t<=end)data.add(p);
            }
            index=data.size()-1;update();
        }
        void update(){
            caption=index<0?"No samples in range":new Date(data.get(index).t)+" · "+data.get(index).level+"%";
            setContentDescription(caption);
            invalidate();
        }
        @Override public boolean performClick(){
            super.performClick();if(!data.isEmpty()){index=index<=0?data.size()-1:index-1;update();}return true;
        }
        @Override protected void onDraw(Canvas c){
            paint.setColor(getContext().getColor(R.color.accent));
            float base=getHeight()-paint.getTextSize()*2;
            Point prev=null;float x0=0,y0=0;
            for(Point p:data){
                float x=getWidth()*(1f-(end-p.t)/(float)span),y=(100-p.level)*base/100;
                if(contiguous(prev,p))c.drawLine(x0,y0,x,y,paint);
                c.drawCircle(x,y,p==data.get(index)?7:2,paint);prev=p;x0=x;y0=y;
            }
            c.drawText(caption,0,getHeight()-6,paint);
        }
    }
}
