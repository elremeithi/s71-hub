package app.shelf.sync;
import android.app.*;
import android.appwidget.*;
import android.content.*;
import android.os.Bundle;
import android.widget.RemoteViews;
import static app.shelf.sync.BatteryBook.*;

public class BatteryWidget extends AppWidgetProvider {
    static PendingIntent open(Context c){
        return PendingIntent.getActivity(c,78021,new Intent(c,BatteryActivity.class),PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
    }
    static RemoteViews render(Context c,Point p,boolean compact){
        RemoteViews v=new RemoteViews(c.getPackageName(),R.layout.battery_monitor);
        SharedPreferences s=prefs(c);
        String label=s.getString("label","Battery");
        v.setTextViewText(R.id.battery_panel,p==null?"Battery unavailable":
            label+"   "+(compact||s.getBoolean("simple",false)?p.level+"%":p.now()));
        v.setInt(R.id.battery_panel,"setBackgroundColor",s.getBoolean("light",false)?0xfffef4e8:0xff202020);
        v.setTextColor(R.id.battery_panel,s.getBoolean("light",false)?0xff652600:0xffff913e);
        v.setOnClickPendingIntent(R.id.battery_panel,open(c));
        return v;
    }
    static void refresh(Context c,Point p){
        AppWidgetManager m=AppWidgetManager.getInstance(c);
        if(m==null)return;
        for(int id:m.getAppWidgetIds(new ComponentName(c,BatteryWidget.class))){
            Bundle b=m.getAppWidgetOptions(id);
            m.updateAppWidget(id,render(c,p,b.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_WIDTH)<190||b.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_HEIGHT)<112));
        }
    }
    @Override public void onUpdate(Context c,AppWidgetManager m,int[] ids){refresh(c,read(c,null));}
    @Override public void onAppWidgetOptionsChanged(Context c,AppWidgetManager m,int id,Bundle b){refresh(c,read(c,null));}
}
