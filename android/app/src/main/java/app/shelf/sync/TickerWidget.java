package app.shelf.sync;
import android.appwidget.*;
import android.content.*;
import android.widget.RemoteViews;

public class TickerWidget extends AppWidgetProvider {
    static void refresh(Context c){
        AppWidgetManager m=AppWidgetManager.getInstance(c);
        if(m==null)return;
        RemoteViews v=new RemoteViews(c.getPackageName(),R.layout.market);
        v.setTextViewText(R.id.market_panel,CryptoTicker.styled(CryptoTicker.display(c,false)));
        v.setOnClickPendingIntent(R.id.market_panel,CryptoTicker.open(c));
        m.updateAppWidget(new ComponentName(c,TickerWidget.class),v);
    }
    @Override public void onUpdate(Context c,AppWidgetManager m,int[] ids){refresh(c);}
}
