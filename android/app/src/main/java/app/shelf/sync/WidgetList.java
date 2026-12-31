package app.shelf.sync;

import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.view.View;
import android.widget.RemoteViews;
import android.widget.RemoteViewsService;

import org.json.JSONObject;

import java.time.OffsetDateTime;
import java.util.ArrayList;
import java.util.List;

/** The lines of the widgets that hold a list: apps, copies and sync folders. */
public class WidgetList extends RemoteViewsService {
    static Intent of(Context c, String kind, int id) {
        return new Intent(c, WidgetList.class).setData(Uri.parse("list:" + kind + "/" + id)); // the address tells the widgets apart
    }

    @Override
    public RemoteViewsFactory onGetViewFactory(Intent i) {
        String[] at = String.valueOf(i.getData().getSchemeSpecificPart()).split("/");
        return new Lines(getApplicationContext(), at[0], Integer.parseInt(at[1]));
    }

    static List<RemoteViews> lines(Context c, String kind, int id) {
        List<RemoteViews> out = new ArrayList<>();
        if (kind.equals("apps") || kind.equals(AllShortcutsWidget.KIND)) {
            boolean shortcuts = kind.equals(AllShortcutsWidget.KIND);
            for (Go.Target t : shortcuts ? AllShortcutsWidget.items(c,id) : Widgets.apps(c, id)) {
                RemoteViews v = new RemoteViews(c.getPackageName(), R.layout.w_app);
                v.setImageViewResource(R.id.icon, t.icon);
                v.setInt(R.id.icon, "setColorFilter", BrandIcons.tint(t.icon, c.getColor(Go.ink(t.kind))));
                v.setInt(R.id.icon, "setBackgroundResource", Go.tile(t.kind));
                v.setTextViewText(R.id.name, t.name);
                v.setOnClickFillInIntent(R.id.item, new Intent().putExtra(shortcuts ? LauncherShortcuts.EXTRA : "go", t.key));
                out.add(v);
            }
        } else if (kind.equals("clip")) {
            List<JSONObject> items;
            synchronized (ClipService.items) { items = new ArrayList<>(ClipService.items); }
            if (!Widgets.clipOn(c)) items.clear();
            for (JSONObject it : items.subList(0, Math.min(20, items.size()))) {
                String what = it.optString("kind"), text = it.optString("text").trim().replaceAll("\\s+", " ");
                // A code stays off the home screen, where anyone near could read it. Tapping still copies it.
                if (what.equals("otp")) text = "One-time code";
                else if (what.equals("image")) text = "Picture" + (text.isEmpty() ? "" : ": " + text);
                boolean mine = it.optString("fromId").equals(ClipService.you);
                RemoteViews v = line(c, text.length() > 160 ? text.substring(0, 160) + "…" : text, (mine ? "This phone" : it.optString("from")) + clock(it.optString("at")), false);
                v.setOnClickFillInIntent(R.id.item, new Intent().putExtra("id", it.optString("id"))); // only its number: the text stays in this app
                out.add(v);
            }
        } else if (kind.equals("sync")) {
            for (Db.Pair p : Db.get(c).pairs()) {
                boolean live = SyncWorker.LIVE.containsKey(p.id), wait = SyncWorker.PENDING.contains(p.id);
                String more = live ? "Syncing now" : wait ? "Waiting to start" : p.lastRun == 0 ? "Not synced yet"
                        : (p.lastOk ? "" : "Problem: ") + p.lastResult.split("\n")[0] + " · " + Widgets.when(p.lastRun);
                RemoteViews v = line(c, p.localName, more, !live && !wait && !p.lastOk);
                v.setOnClickFillInIntent(R.id.item, new Intent().putExtra("go", "do:folders"));
                out.add(v);
            }
        }
        return out;
    }

    private static RemoteViews line(Context c, String name, String more, boolean bad) {
        RemoteViews v = new RemoteViews(c.getPackageName(), R.layout.w_line);
        v.setTextViewText(R.id.name, name);
        v.setTextViewText(R.id.more, more);
        v.setViewVisibility(R.id.more, more.isEmpty() ? View.GONE : View.VISIBLE);
        v.setTextColor(R.id.more, c.getColor(bad ? R.color.danger : R.color.dim));
        return v;
    }

    private static String clock(String iso) {
        try { return " · " + Widgets.when(OffsetDateTime.parse(iso).toInstant().toEpochMilli()); } catch (Exception e) { return ""; }
    }

    private static final class Lines implements RemoteViewsFactory {
        private final Context c;
        private final String kind;
        private final int id;
        private List<RemoteViews> list = new ArrayList<>();

        Lines(Context c, String kind, int id) { this.c = c; this.kind = kind; this.id = id; }

        @Override public void onCreate() { }
        @Override public void onDataSetChanged() { list = lines(c, kind, id); }
        @Override public void onDestroy() { }
        @Override public int getCount() { return list.size(); }
        // The list may have become shorter since the launcher counted it.
        @Override public RemoteViews getViewAt(int i) { List<RemoteViews> l = list; return i < l.size() ? l.get(i) : null; }
        @Override public RemoteViews getLoadingView() { return null; }
        @Override public int getViewTypeCount() { return 1; }
        @Override public long getItemId(int i) { return i; }
        @Override public boolean hasStableIds() { return false; }
    }
}
