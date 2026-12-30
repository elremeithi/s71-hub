package app.shelf.sync;

import android.app.PendingIntent;
import android.appwidget.AppWidgetManager;
import android.appwidget.AppWidgetProvider;
import android.appwidget.AppWidgetProviderInfo;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.widget.RemoteViews;

import org.json.JSONArray;
import org.json.JSONException;
import java.util.ArrayList;
import java.util.List;

/** A scrollable grid of enabled destinations. Configuration and refresh are entirely on-device;
 * the widget does not contact the hub, read the clipboard, or perform actions in the background. */
public final class AllShortcutsWidget extends AppWidgetProvider {
    static final String REFRESH="app.shelf.sync.widget.SHORTCUTS_REFRESH";
    private static final String SCHEME="raidpilot-shortcut-widget";
    static final String KIND="shortcuts";

    static boolean owns(Context c,int id) {
        if(id<=0) return false;
        try {
            AppWidgetProviderInfo p=AppWidgetManager.getInstance(c).getAppWidgetInfo(id);
            return p!=null && new ComponentName(c,AllShortcutsWidget.class).equals(p.provider);
        } catch(RuntimeException e) { return false; }
    }

    static boolean showAll(Context c,int id) { return Widgets.sp(c).getBoolean("shortcuts-all:"+id,true); }
    static List<String> picks(Context c,int id) {
        List<String> keys=new ArrayList<>();
        try {
            JSONArray a=new JSONArray(Widgets.sp(c).getString("shortcuts-picks:"+id,"[]"));
            for(int i=0;i<a.length();i++) keys.add(a.getString(i));
        } catch(JSONException ignored) { }
        return keys;
    }

    static List<Go.Target> items(Context c,int id) {
        boolean all=showAll(c,id);
        List<String> picked=picks(c,id);
        List<Go.Target> out=new ArrayList<>();
        for(Go.Target t:LauncherShortcuts.all(c)) if(all || Go.among(picked,t)) out.add(t);
        return out;
    }

    static void save(Context c,int id,boolean all,List<String> keys) {
        if(!owns(c,id)) return;
        Widgets.sp(c).edit().putBoolean("shortcuts-all:"+id,all)
                .putString("shortcuts-picks:"+id,new JSONArray(keys).toString()).apply();
        draw(c,AppWidgetManager.getInstance(c),id);
    }

    static boolean permitted(Context c,Intent i,String key) {
        Uri d=i.getData();
        if(d==null||!SCHEME.equals(d.getScheme())) return false;
        try {
            int id=Integer.parseInt(d.getSchemeSpecificPart());
            if(!owns(c,id)) return false;
            for(Go.Target t:items(c,id)) if(t.key.equals(key)) return true;
        } catch(RuntimeException ignored) { }
        return false;
    }

    private static Uri address(int id) { return Uri.parse(SCHEME+":"+id); }

    static void draw(Context c,AppWidgetManager m,int id) {
        RemoteViews v=new RemoteViews(c.getPackageName(),R.layout.w_shortcuts);
        v.setRemoteAdapter(R.id.list,WidgetList.of(c,KIND,id));
        v.setEmptyView(R.id.list,R.id.empty);
        Intent tap=new Intent(c,ShortcutLaunchActivity.class).setAction(Intent.ACTION_VIEW)
                .setData(address(id)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK|Intent.FLAG_ACTIVITY_NO_ANIMATION);
        int mutable=PendingIntent.FLAG_UPDATE_CURRENT|(Build.VERSION.SDK_INT>=31?PendingIntent.FLAG_MUTABLE:0);
        // Collection fill-in supplies only the key. Explicit component and widget instance stay fixed.
        v.setPendingIntentTemplate(R.id.list,PendingIntent.getActivity(c,id,tap,mutable));
        Intent setup=new Intent(c,WidgetSetupActivity.class).setData(address(id))
            .putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID,id).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        PendingIntent configure=PendingIntent.getActivity(c,id,setup,PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
        v.setOnClickPendingIntent(R.id.shortcut_configure,configure);
        v.setOnClickPendingIntent(R.id.empty,configure);
        Intent refresh=new Intent(c,AllShortcutsWidget.class).setAction(REFRESH).setData(address(id))
            .putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID,id);
        v.setOnClickPendingIntent(R.id.shortcut_refresh,PendingIntent.getBroadcast(c,id,refresh,PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT));
        try {
            m.updateAppWidget(id,v);
            m.notifyAppWidgetViewDataChanged(id,R.id.list);
        } catch(RuntimeException removed) { /* Widget was removed during update. */ }
    }

    static void refresh(Context c) {
        AppWidgetManager m=AppWidgetManager.getInstance(c);
        for(int id:Widgets.ids(c,AllShortcutsWidget.class)) draw(c,m,id);
    }

    @Override public void onUpdate(Context c,AppWidgetManager m,int[] ids) { for(int id:ids) draw(c,m,id); }
    @Override public void onAppWidgetOptionsChanged(Context c,AppWidgetManager m,int id,Bundle o) { draw(c,m,id); }
    @Override public void onReceive(Context c,Intent i) {
        if(REFRESH.equals(i.getAction())) {
            int id=i.getIntExtra(AppWidgetManager.EXTRA_APPWIDGET_ID,0);
            if(owns(c,id) && address(id).equals(i.getData())) draw(c,AppWidgetManager.getInstance(c),id);
        } else super.onReceive(c,i);
    }
    @Override public void onDeleted(Context c,int[] ids) {
        android.content.SharedPreferences.Editor e=Widgets.sp(c).edit();
        for(int id:ids) e.remove("shortcuts-all:"+id).remove("shortcuts-picks:"+id);
        e.apply();
    }
}
