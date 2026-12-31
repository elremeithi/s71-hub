package app.shelf.sync;

import android.app.PendingIntent;
import android.appwidget.AppWidgetManager;
import android.appwidget.AppWidgetProvider;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.View;
import android.webkit.CookieManager;
import android.widget.RemoteViews;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.TimeUnit;

/**
 * The widgets on the home screen: the hub's apps, the server, Pi-hole, the clipboard and the
 * sync folders. The class names of the five are what the home screen remembers: don't rename them.
 *
 * The Server and Pi-hole figures come from the hub's /api/glance with the web view's own sign-in.
 * A widget asks by itself only over https, which proves that it's the hub: at a plain http
 * address any network could answer in the hub's place and be handed the sign-in. Such an address
 * is asked only after a tap, or when the app was just in use, like opening the app there.
 */
final class Widgets {
    private Widgets() {}

    static final Class<?>[] ALL = {AllShortcutsWidget.class, Apps.class, Server.class, Pihole.class, Clip.class, Sync.class};
    private static final String REFRESH = "app.shelf.sync.widget.REFRESH", PAUSE = "app.shelf.sync.widget.PAUSE", RESUME = "app.shelf.sync.widget.RESUME", COPY = "app.shelf.sync.widget.COPY";
    private static final long OLD = 45 * 60_000L;

    static int icon(Class<?> k) {
        return (k == Apps.class || k == AllShortcutsWidget.class) ? R.drawable.ic_widgets : k == Server.class ? R.drawable.hub_power : k == Pihole.class ? R.drawable.brand_pihole
                : k == Clip.class ? R.drawable.ic_clip : R.drawable.ic_sync;
    }

    static int about(Class<?> k) {
        return k == AllShortcutsWidget.class ? R.string.widget_shortcuts : k == Apps.class ? R.string.widget_apps : k == Server.class ? R.string.widget_server : k == Pihole.class ? R.string.widget_pihole
                : k == Clip.class ? R.string.widget_clip : R.string.widget_sync;
    }

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("widgets", Context.MODE_PRIVATE); }

    static int[] ids(Context c, Class<?> k) {
        try { return AppWidgetManager.getInstance(c).getAppWidgetIds(new ComponentName(c, k)); }
        catch (RuntimeException e) { return new int[0]; } // a device without widgets
    }

    // ---------- the five ----------

    abstract static class Base extends AppWidgetProvider {
        @Override
        public void onUpdate(Context c, AppWidgetManager m, int[] ids) {
            for (int id : ids) draw(c, m, id);
            GlanceWorker.plan(c);
        }

        @Override public void onAppWidgetOptionsChanged(Context c, AppWidgetManager m, int id, Bundle o) { draw(c, m, id); }
        @Override public void onDisabled(Context c) { GlanceWorker.plan(c); }

        @Override
        public void onDeleted(Context c, int[] ids) {
            SharedPreferences.Editor e = sp(c).edit();
            for (int id : ids) e.remove("pick:" + id);
            e.apply();
        }

        private void draw(Context c, AppWidgetManager m, int id) { Widgets.draw(c, m, getClass(), id); }
    }

    public static class Apps extends Base { }

    public static class Clip extends Base {
        @Override
        public void onReceive(Context c, Intent i) {
            if (COPY.equals(i.getAction())) copy(c, i.getStringExtra("id")); else super.onReceive(c, i);
        }
    }

    public static class Sync extends Base { }

    /** The two with figures. They're asked for at once when the widget is put on the home screen. */
    abstract static class Figures extends Base {
        @Override public void onEnabled(Context c) { work(c, null); }

        @Override
        public void onReceive(Context c, Intent i) {
            if (REFRESH.equals(i.getAction())) work(c, null);
            else if (PAUSE.equals(i.getAction())) work(c, false);
            else if (RESUME.equals(i.getAction())) work(c, true);
            else super.onReceive(c, i);
        }

        /** Asks the hub now, because of a tap; `blocking` first turns Pi-hole's blocking on or pauses it. */
        private void work(Context c, Boolean blocking) {
            busy = true;
            figures(c);
            PendingResult pr = goAsync();
            Ui.IO.execute(() -> {
                java.util.concurrent.Future<?> f = Ui.IO.submit(() -> {
                    String fail = null;
                    try { if (blocking != null) block(c, blocking); } catch (Exception e) { fail = String.valueOf(e.getMessage()); }
                    try { refresh(c, true); } finally { busy = false; figures(c); }
                    if (fail != null) say(c, fail);
                });
                // Android gives a receiver some seconds only; a slow answer still arrives if the app lives on.
                try { f.get(8, TimeUnit.SECONDS); } catch (Exception ignored) { }
                if (pr != null) pr.finish();
            });
        }
    }

    public static class Server extends Figures { }

    public static class Pihole extends Figures { }

    private static volatile boolean busy;

    private static void say(Context c, String s) { new Handler(Looper.getMainLooper()).post(() -> Toast.makeText(c, s, Toast.LENGTH_LONG).show()); }

    // ---------- drawing ----------

    static void draw(Context c, AppWidgetManager m, Class<?> k, int id) {
        RemoteViews v;
        if (k == Server.class) {
            Bundle o = m.getAppWidgetOptions(id);
            // Upright it's as tall as the most it gets and on its side as the least.
            v = new RemoteViews(server(c, o.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_HEIGHT, 200) >= 135), server(c, o.getInt(AppWidgetManager.OPTION_APPWIDGET_MAX_HEIGHT, 200) >= 135));
        } else if (k == Pihole.class) v = pihole(c);
        else if (k == Clip.class) v = clip(c, id);
        else if (k == Sync.class) v = syncs(c, id);
        else v = grid(c, id);
        try { m.updateAppWidget(id, v); } catch (RuntimeException ignored) { } // removed just now
        if (v.getLayoutId() == R.layout.w_apps || v.getLayoutId() == R.layout.w_clip || v.getLayoutId() == R.layout.w_sync) m.notifyAppWidgetViewDataChanged(id, R.id.list);
    }

    private static void all(Context c, Class<?>... which) {
        AppWidgetManager m = AppWidgetManager.getInstance(c);
        for (Class<?> k : which) for (int id : ids(c, k)) draw(c, m, k, id);
    }

    /** The hub's menu changed, or the sign-in ended. */
    static void menu(Context c) { all(c, Apps.class); AllShortcutsWidget.refresh(c); }
    static void clip(Context c) { all(c, Clip.class); }
    static void sync(Context c) { all(c, Sync.class); }
    static void figures(Context c) { all(c, Server.class, Pihole.class); }

    /** Signed out: the last figures go too. */
    static void forget(Context c) {
        sp(c).edit().remove("glance").apply();
        menu(c);
        figures(c);
    }

    static RemoteViews server(Context c, boolean tall) {
        RemoteViews v = new RemoteViews(c.getPackageName(), tall ? R.layout.w_server : R.layout.w_server_small);
        JSONObject g = glance(c), s = g.optJSONObject("server");
        String no = trouble(c, g, s);
        v.setOnClickPendingIntent(android.R.id.background, open(c, "#/server"));
        v.setOnClickPendingIntent(R.id.again, send(c, Server.class, REFRESH));
        v.setImageViewResource(R.id.again, busy ? R.drawable.ic_more : R.drawable.ic_sync);
        if (no != null) {
            v.setTextViewText(R.id.title, "Server");
            v.setTextViewText(R.id.foot, no);
            v.setInt(R.id.dot, "setColorFilter", c.getColor(R.color.dim));
            if (tall) v.setViewVisibility(R.id.bars, View.GONE);
            return v;
        }
        String level = s.optString("level");
        v.setTextViewText(R.id.title, s.optString("text"));
        v.setInt(R.id.dot, "setColorFilter", c.getColor(level.equals("bad") ? R.color.danger : level.equals("warn") ? R.color.gold : R.color.ok));
        double total = s.optDouble("total", 0);
        int cpu = percent(s.optDouble("cpu", -1)), mem = percent(s.optDouble("mem", -1)), sto = percent(total > 0 ? s.optDouble("used", 0) * 100 / total : -1);
        List<String> foot = new ArrayList<>();
        String old = old(g);
        if (old != null) foot.add(old);
        int alerts = s.optInt("alerts");
        if (tall) {
            v.setViewVisibility(R.id.bars, View.VISIBLE);
            bar(v, R.id.cpu_row, R.id.cpu_bar, R.id.cpu_text, cpu);
            bar(v, R.id.mem_row, R.id.mem_bar, R.id.mem_text, mem);
            bar(v, R.id.sto_row, R.id.sto_bar, R.id.sto_text, sto);
            if (alerts > 0) foot.add(alerts + (alerts == 1 ? " alert" : " alerts"));
            if (s.has("containers")) foot.add(s.optInt("running") + " of " + s.optInt("containers") + " containers running");
            if (s.has("hot")) foot.add(Math.round(s.optDouble("hot")) + "° disks");
            JSONObject t = g.optJSONObject("torrents");
            if (t != null && t.optLong("down") > 50_000) foot.add("↓ " + Ui.size(t.optLong("down")) + "/s");
        } else {
            if (alerts > 0) foot.add(alerts + (alerts == 1 ? " alert" : " alerts"));
            if (cpu >= 0) foot.add("CPU " + cpu + "%");
            if (mem >= 0) foot.add("memory " + mem + "%");
            if (sto >= 0) foot.add("storage " + sto + "%");
        }
        v.setTextViewText(R.id.foot, String.join(" · ", foot));
        return v;
    }

    private static int percent(double d) { return d < 0 || Double.isNaN(d) ? -1 : (int) Math.min(100, Math.round(d)); }

    private static void bar(RemoteViews v, int row, int bar, int text, int n) {
        v.setViewVisibility(row, n < 0 ? View.GONE : View.VISIBLE);
        v.setProgressBar(bar, 100, Math.max(0, n), false);
        v.setTextViewText(text, n + "%");
    }

    static RemoteViews pihole(Context c) {
        RemoteViews v = new RemoteViews(c.getPackageName(), R.layout.w_pihole);
        JSONObject g = glance(c), p = g.optJSONObject("pihole");
        String no = trouble(c, g, p);
        v.setOnClickPendingIntent(android.R.id.background, open(c, Go.find(c, "#/pihole") != null ? "#/pihole" : "#/home"));
        v.setTextViewText(R.id.act, busy ? "…" : no != null ? "Try again" : on(g, p) ? "Pause 5 min" : "Turn on");
        v.setOnClickPendingIntent(R.id.act, send(c, Pihole.class, no != null ? REFRESH : on(g, p) ? PAUSE : RESUME));
        v.setInt(R.id.icon, "setColorFilter", android.graphics.Color.TRANSPARENT);
        v.setTextColor(R.id.title, c.getColor(no != null ? R.color.dim : on(g, p) ? R.color.gold : R.color.danger));
        if (no != null) {
            v.setTextViewText(R.id.title, "Pi-hole");
            v.setTextViewText(R.id.foot, no);
            return v;
        }
        String old = old(g), at = old == null ? "" : old + " · ";
        if (on(g, p)) {
            v.setTextViewText(R.id.title, String.format(Locale.US, "%.1f%% blocked", p.optDouble("percent", 0)));
            v.setTextViewText(R.id.foot, at + String.format(Locale.US, "%,d of %,d lookups, 24 h", p.optLong("blocked"), p.optLong("queries")));
        } else {
            v.setTextViewText(R.id.title, "Not blocking");
            v.setTextViewText(R.id.foot, at + (p.has("timer") ? "On again at " + when(until(g, p)) : "Until you turn it on again"));
        }
        return v;
    }

    private static long until(JSONObject g, JSONObject p) { return g.optLong("at") + (long) (p.optDouble("timer", 0) * 1000); }

    /** Whether Pi-hole blocks now: a pause that has run out since the hub was asked is over. */
    private static boolean on(JSONObject g, JSONObject p) {
        boolean on = p.optBoolean("on");
        return p.has("timer") && System.currentTimeMillis() > until(g, p) ? !on : on;
    }

    private static RemoteViews grid(Context c, int id) {
        RemoteViews v = list(c, R.layout.w_apps, "apps", id);
        v.setPendingIntentTemplate(R.id.list, template(c));
        v.setOnClickPendingIntent(R.id.empty, open(c, "#/home"));
        return v;
    }

    static boolean clipOn(Context c) { return ClipClient.signedIn(c) && ClipClient.on(c); }

    private static RemoteViews clip(Context c, int id) {
        RemoteViews v = list(c, R.layout.w_clip, "clip", id);
        boolean in = ClipClient.signedIn(c);
        v.setTextViewText(R.id.empty, !in ? "Tap to sign in to clipboard sync" : !ClipClient.on(c) ? "Clipboard sync is off" : "Nothing copied yet");
        v.setOnClickPendingIntent(R.id.empty, open(c, "do:clip"));
        v.setOnClickPendingIntent(R.id.head, open(c, "do:clip"));
        v.setOnClickPendingIntent(R.id.send, open(c, "do:send"));
        v.setPendingIntentTemplate(R.id.list, PendingIntent.getBroadcast(c, 0, new Intent(c, Clip.class).setAction(COPY), mutable()));
        return v;
    }

    private static RemoteViews syncs(Context c, int id) {
        RemoteViews v = list(c, R.layout.w_sync, "sync", id);
        v.setOnClickPendingIntent(R.id.empty, open(c, "do:folders"));
        v.setOnClickPendingIntent(R.id.head, open(c, "do:folders"));
        v.setOnClickPendingIntent(R.id.sync, open(c, "do:sync"));
        v.setPendingIntentTemplate(R.id.list, template(c));
        return v;
    }

    @SuppressWarnings("deprecation") // what replaced it needs a newer Android than many phones have
    private static RemoteViews list(Context c, int layout, String kind, int id) {
        RemoteViews v = new RemoteViews(c.getPackageName(), layout);
        v.setRemoteAdapter(R.id.list, WidgetList.of(c, kind, id));
        v.setEmptyView(R.id.list, R.id.empty);
        return v;
    }

    // ---------- taps ----------

    private static PendingIntent open(Context c, String key) {
        return PendingIntent.getActivity(c, key.hashCode(), DoActivity.of(c, key), PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    private static PendingIntent send(Context c, Class<?> k, String action) {
        return PendingIntent.getBroadcast(c, 0, new Intent(c, k).setAction(action), PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    /** For a list, whose lines add what they stand for: it has to be open to that, and can only ever reach DoActivity. */
    private static PendingIntent template(Context c) {
        return PendingIntent.getActivity(c, 1, new Intent(c, DoActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_NO_ANIMATION), mutable());
    }

    private static int mutable() { return PendingIntent.FLAG_UPDATE_CURRENT | (Build.VERSION.SDK_INT >= 31 ? PendingIntent.FLAG_MUTABLE : 0); }

    /** Copies one of the hub's recent items, which this app has in memory. */
    private static void copy(Context c, String id) {
        JSONObject it = null;
        synchronized (ClipService.items) { for (JSONObject x : ClipService.items) if (x.optString("id").equals(id)) it = x; }
        if (it == null || !clipOn(c)) { say(c, "That copy isn't there any more"); clip(c); return; }
        if (it.optString("kind").equals("image")) {
            try { ClipActions.copyImage(c, id).send(); } catch (PendingIntent.CanceledException ignored) { }
            return;
        }
        boolean code = it.optString("kind").equals("otp");
        ClipService.setClip(c, it.optString(code ? "code" : "text"), code);
        if (Build.VERSION.SDK_INT < 33) say(c, code ? "Code copied" : "Copied"); // newer ones say so themselves
    }

    // ---------- which apps ----------

    static List<String> picks(Context c, int id) {
        List<String> out = new ArrayList<>();
        try {
            JSONArray a = new JSONArray(sp(c).getString("pick:" + id, "[]"));
            for (int i = 0; i < a.length(); i++) out.add(a.getString(i));
        } catch (JSONException ignored) { }
        return out;
    }

    static void pick(Context c, int id, List<String> keys) {
        sp(c).edit().putString("pick:" + id, new JSONArray(keys).toString()).apply();
        draw(c, AppWidgetManager.getInstance(c), Apps.class, id);
    }

    static List<Go.Target> apps(Context c, int id) {
        List<String> on = picks(c, id);
        List<Go.Target> out = new ArrayList<>();
        for (Go.Target t : Go.all(c)) if (on.isEmpty() ? t.kind == Go.Kind.APP : Go.among(on, t)) out.add(t);
        return out;
    }

    // ---------- the figures ----------

    /** What the hub said last: {at, why, server, pihole, torrents}; `why` says what went wrong since. */
    static JSONObject glance(Context c) {
        try { return new JSONObject(sp(c).getString("glance", "{}")); } catch (JSONException e) { return new JSONObject(); }
    }

    /** What to say instead of figures, or null when there are some. */
    private static String trouble(Context c, JSONObject g, JSONObject part) {
        if (Hub.addresses(c).isEmpty()) return "Tap to connect to your hub";
        String why = g.optString("why");
        if (why.equals("out")) return "Tap to sign in to your hub";
        if (why.equals("old")) return "Update the hub container to see this";
        if (part == null) return busy ? "Asking your hub" : why.equals("away") ? "Your hub isn't answering" : "Tap the button to ask your hub";
        String e = part.optString("error");
        return e.isEmpty() ? null : e.substring(0, 1).toUpperCase(Locale.ROOT) + e.substring(1);
    }

    private static String old(JSONObject g) {
        long at = g.optLong("at");
        return g.optString("why").equals("away") || System.currentTimeMillis() - at > OLD ? "At " + when(at) : null;
    }

    /** A time today, or the day before that. */
    static String when(long t) {
        boolean today = new SimpleDateFormat("yyyyMMdd", Locale.US).format(new Date(t)).equals(new SimpleDateFormat("yyyyMMdd", Locale.US).format(new Date()));
        return new SimpleDateFormat(today ? "HH:mm" : "d MMM HH:mm", Locale.US).format(new Date(t));
    }

    /** Which figures the widgets on the home screen need. */
    static String parts(Context c) {
        List<String> out = new ArrayList<>();
        if (ids(c, Server.class).length > 0) { out.add("server"); out.add("torrents"); }
        if (ids(c, Pihole.class).length > 0) out.add("pihole");
        return String.join(",", out);
    }

    /** The addresses a widget may ask: https ones always, plain http ones only when you're there. */
    static List<String> addresses(List<String> all, boolean asked) {
        List<String> out = new ArrayList<>();
        for (String a : all) {
            String o = HubUrl.origin(a);
            if (o != null && (asked || o.startsWith("https://"))) out.add(a);
        }
        return out;
    }

    private static boolean signedIn(String base) {
        String k = CookieManager.getInstance().getCookie(base);
        return k != null && k.contains("s71_session=");
    }

    private static final Object ONE = new Object();
    private static volatile long asked;

    /** Asks again unless that was done in the last `minutes`. For moments that pass by often. */
    static void refreshIfOld(Context c, int minutes, boolean here) {
        Context app = c.getApplicationContext();
        long t = System.currentTimeMillis();
        if (t - asked < minutes * 60_000L && t >= asked || parts(app).isEmpty()) return;
        asked = t;
        Ui.IO.execute(() -> { refresh(app, here); figures(app); });
    }

    /** Asks the hub for the figures. `here`: you tapped, or were just using the app. Not on the main thread. */
    static void refresh(Context c, boolean here) {
        String parts = parts(c);
        if (parts.isEmpty()) return;
        synchronized (ONE) {
            asked = System.currentTimeMillis();
            List<String> all = Hub.addresses(c), may = addresses(all, here);
            JSONObject got = null;
            String why = "";
            try {
                boolean in = false;
                for (String a : all) in |= signedIn(a);
                if (!in) why = "out";
                for (String a : may) {
                    if (got != null || !signedIn(a)) continue;
                    try { got = Hub.call(a, "GET", "/api/glance?parts=" + parts + (here ? "&fresh=1" : ""), null); why = ""; }
                    catch (ClipClient.SignedOut e) { why = "out"; }
                    catch (Hub.Missing e) { why = "old"; }
                    catch (IOException e) { if (why.isEmpty()) why = "away"; }
                }
            } catch (RuntimeException e) { return; } // the phone's web view is being updated
            if (got == null && why.isEmpty()) return; // nothing it may ask from here: the figures stay, with their time
            try {
                JSONObject g = got != null ? got.put("at", System.currentTimeMillis()) : glance(c); // the phone's own clock
                sp(c).edit().putString("glance", g.put("why", why).toString()).apply();
                JSONObject p = got == null ? null : got.optJSONObject("pihole");
                if (p != null && p.has("timer")) GlanceWorker.after(c, (long) p.optDouble("timer") + 5);
            } catch (JSONException ignored) { }
        }
    }

    /** Pauses Pi-hole's blocking for five minutes, or turns it on. */
    private static void block(Context c, boolean on) throws IOException {
        IOException last = new IOException("Sign in to your hub first");
        for (String a : addresses(Hub.addresses(c), true)) {
            if (!signedIn(a)) continue;
            try {
                JSONObject body = new JSONObject().put("on", on);
                Hub.call(a, "POST", "/api/pihole/blocking", on ? body : body.put("minutes", 5));
                return;
            } catch (IOException e) { last = e; } catch (JSONException ignored) { }
        }
        throw last;
    }
}
