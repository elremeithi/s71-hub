package app.shelf.sync;
import android.app.*;
import android.content.*;
import android.os.*;
import android.widget.*;
import static app.shelf.sync.CryptoTicker.*;

public class TickerActivity extends Activity {
    LinearLayout list;
    TextView summary;
    final Runnable update=this::render;
    Request request(){return new Request();}
    static Switch master(Activity a,Runnable changed){
        Switch sw=new Switch(a);
        sw.setEnabled(enabled(a)||Hub.capability(a,"phone-ticker"));sw.setText("Enable crypto ticker");sw.setChecked(enabled(a));sw.setMinHeight(Ui.dp(a,48));
        sw.setPadding(Ui.dp(a,16),0,Ui.dp(a,16),0);
        sw.setOnCheckedChangeListener((button,on)->{
            if(enabled(a)==on)return;
            if(on&&!Hub.capability(a,"phone-ticker")){button.setChecked(false);return;}
            prefs(a).edit().putBoolean("enabled",on).apply();
            configure(a);changed.run();
        });
        return sw;
    }
    @Override protected void onCreate(Bundle state){
        super.onCreate(state);
        ScrollView scroll=new ScrollView(this);list=new LinearLayout(this);list.setOrientation(LinearLayout.VERTICAL);
        int pad=Ui.dp(this,16);list.setPadding(pad,pad,pad,pad);scroll.addView(list);setContentView(scroll);
        build();
    }
    void button(String title,Runnable action){
        Button b=new Button(this);b.setText(title);b.setAllCaps(false);
        b.setOnClickListener(v->action.run());list.addView(b,-1,-2);
    }
    void build(){
        list.removeAllViews();
        list.addView(master(this,this::build),-1,-2);
        summary=Ui.text(this,"",17,R.color.accent,true);
        summary.setPadding(0,22,0,22);list.addView(summary);
        render();
        if(!enabled(this))return;
        if (Hub.capability(this,"marketnews")) button("Crypto market news",()->startActivity(BrowseActivity.at(this,"#/marketnews")));
        button("Refresh now",()->{
            if(!start(this,request(),()->{}))Toast.makeText(this,"Refresh pending or cooling down",Toast.LENGTH_SHORT).show();
            render();
        });
        for(String coin:COINS)toggle(coin,coin+" / USDT");
        toggle("index","Fear & Greed · Alternative.me");
        toggle("notify","Ticker notification");
        button("Refresh every "+minutes(this)+" min",()->new AlertDialog.Builder(this).setTitle("Approximate background interval")
            .setItems(new String[]{"15 minutes","30 minutes","1 hour","4 hours"},(d,i)->{
                prefs(this).edit().putInt("minutes",new int[]{15,30,60,240}[i]).apply();
                configure(this);build();
            }).show());
        list.addView(Ui.text(this,"Informational only. Android may delay updates. Add RaidPilot Crypto to your home screen from Widgets.",14,R.color.dim,false));
    }
    void toggle(String key,String label){
        boolean notification=key.equals("notify");
        String preference=notification?key:"show_"+key;
        Switch sw=new Switch(this);sw.setText(label);sw.setMinHeight(Ui.dp(this,48));
        sw.setChecked(prefs(this).getBoolean(preference,!notification));
        sw.setOnCheckedChangeListener((v,on)->{
            prefs(this).edit().putBoolean(preference,on).apply();
            if(notification){
                if(on&&Build.VERSION.SDK_INT>=33&&checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS)!=android.content.pm.PackageManager.PERMISSION_GRANTED)
                    requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS},88);
                publish(this);
            }else configure(this);
        });
        list.addView(sw,-1,-2);
    }
    void render(){
        String note="";
        if(enabled(this)){
            if(!prefs(this).getBoolean("scheduled",false))note+="\nAutomatic refresh unavailable";
            if(current!=null)note+="\nRefreshing…";
            if(prefs(this).getBoolean("notify",false)&&!getSystemService(NotificationManager.class).areNotificationsEnabled())note+="\nNotifications blocked in Android";
        }
        summary.setText(display(this,true)+note);
    }
    @Override public void onRequestPermissionsResult(int code,String[] permissions,int[] grants){
        super.onRequestPermissionsResult(code,permissions,grants);
        if(code==88)publish(this);
    }
    @Override protected void onResume(){super.onResume();observing=update;build();}
    @Override protected void onPause(){if(observing==update)observing=null;super.onPause();}
}
