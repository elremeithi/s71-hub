package app.shelf.sync;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.graphics.drawable.Drawable;
import android.net.Uri;
import android.widget.Toast;

import org.json.JSONObject;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/** Starts the way to a place in a map app on this phone, and knows which ones are here. */
final class Navigate {
    private Navigate() { }

    static final String VELA = VelaTrips.VELA, WAZE = "com.waze";
    /** The names the hub calls them by, when a place is always to open in one of them. */
    static final Map<String, String[]> NAMES = new LinkedHashMap<>();
    static {
        NAMES.put("vela", new String[]{VELA});
        NAMES.put("ungoogled", new String[]{"org.ungoogled.android.apps.maps", "org.ungoogled.android.apps.maps.microg"});
        NAMES.put("waze", new String[]{WAZE});
        NAMES.put("google", new String[]{"com.google.android.apps.maps"});
        NAMES.put("organic", new String[]{"app.organicmaps", "app.organicmaps.web"});
        NAMES.put("comaps", new String[]{"app.comaps", "app.comaps.google", "app.comaps.fdroid"});
        NAMES.put("osmand", new String[]{"net.osmand.plus", "net.osmand"});
        NAMES.put("here", new String[]{"com.here.app.maps"});
        NAMES.put("magic", new String[]{"com.generalmagic.magicearth"});
    }

    static final class App {
        String pkg, name;
        Drawable icon;
        /** Takes "navigate there", not only "show this place". */
        boolean starts;
    }

    /** Where to: a position, or an address when there is none. */
    static final class To {
        String id = "", name = "", address = "", mode = "", app = "";
        double lat = Double.NaN, lon = Double.NaN;

        boolean located() { return !Double.isNaN(lat) && !Double.isNaN(lon); }
        boolean usable() { return located() ? Math.abs(lat) <= 90 && Math.abs(lon) <= 180 : !address.isEmpty(); }
        String at() { return String.format(Locale.ROOT, "%.6f,%.6f", lat, lon); }
        /** What a map app looks for: the numbers with a plain comma, which all of them read. */
        String what() { return located() ? at() : enc(address); }
    }

    /** Like Uri.encode, which plain tests don't have. */
    static String enc(String s) {
        try { return java.net.URLEncoder.encode(s, "UTF-8").replace("+", "%20"); } catch (java.io.UnsupportedEncodingException e) { return ""; }
    }

    static To of(JSONObject p) {
        To t = new To();
        t.id = p.optString("id");
        t.name = p.optString("name");
        t.address = p.optString("address");
        t.mode = p.optString("mode");
        t.app = p.optString("app");
        t.lat = p.optDouble("lat");
        t.lon = p.optDouble("lon");
        return t;
    }

    /** The link for one app, and whether it really starts there: Waze by its own, most by Google's kind, the rest are shown the place. */
    static String link(To t, String pkg, boolean starts) {
        if (pkg.equals(WAZE)) return "https://waze.com/ul?" + (t.located() ? "ll=" : "q=") + t.what() + "&navigate=yes";
        if (starts) return "google.navigation:q=" + t.what() + "&mode=" + (t.mode.equals("w") || t.mode.equals("b") ? t.mode : "d");
        return t.located() ? "geo:" + t.at() + "?q=" + t.at() + (t.name.isEmpty() ? "" : enc("(" + t.name + ")")) : "geo:0,0?q=" + t.what();
    }

    /** The map apps on this phone, the ones that start by themselves first. */
    static List<App> apps(Context c) {
        PackageManager pm = c.getPackageManager();
        Map<String, App> m = new LinkedHashMap<>();
        for (boolean starts : new boolean[]{true, false}) {
            Intent i = new Intent(Intent.ACTION_VIEW, Uri.parse(starts ? "google.navigation:q=1,1" : "geo:1,1?q=1,1"));
            for (ResolveInfo r : pm.queryIntentActivities(i, 0)) {
                String pkg = r.activityInfo.packageName;
                if (pkg.equals(c.getPackageName()) || m.containsKey(pkg)) continue;
                App a = new App();
                a.pkg = pkg;
                a.name = r.activityInfo.applicationInfo.loadLabel(pm).toString();
                a.icon = r.activityInfo.applicationInfo.loadIcon(pm);
                a.starts = starts || pkg.equals(WAZE);
                m.put(pkg, a);
            }
        }
        List<App> l = new ArrayList<>(m.values());
        String mine = chosen(c);
        l.sort((a, b) -> {
            int x = rank(a, mine) - rank(b, mine);
            return x != 0 ? x : a.name.compareToIgnoreCase(b.name);
        });
        return l;
    }

    private static int rank(App a, String mine) {
        if (a.pkg.equals(mine)) return 0;
        int n = 1;
        for (String[] pkgs : NAMES.values()) {
            for (String p : pkgs) if (p.equals(a.pkg)) return a.starts ? n : 50 + n;
            n++;
        }
        return a.starts ? 40 : 90;
    }

    /** The app this phone starts with, or "" to ask each time. */
    static String chosen(Context c) { return PlaceList.sp(c).getString("app", ""); }

    static void choose(Context c, String pkg) { PlaceList.sp(c).edit().putString("app", pkg).apply(); }

    /** The one to use for a place: its own if it's on this phone, else this phone's, else the only one there is. */
    static App pick(Context c, To t, List<App> apps) {
        String[] own = NAMES.get(t.app);
        if (own != null) for (String p : own) for (App a : apps) if (a.pkg.equals(p)) return a;
        String mine = chosen(c);
        for (App a : apps) if (a.pkg.equals(mine)) return a;
        return apps.size() == 1 ? apps.get(0) : null;
    }

    static boolean start(Context c, To t, App a) {
        if (!t.usable()) { Toast.makeText(c, "This place has no position yet", Toast.LENGTH_LONG).show(); return false; }
        Intent i = new Intent(Intent.ACTION_VIEW, Uri.parse(link(t, a.pkg, a.starts))).setPackage(a.pkg);
        if (!(c instanceof Activity)) i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        try {
            c.startActivity(i);
            return true;
        } catch (Exception e) {
            Toast.makeText(c, a.name + " can't be opened", Toast.LENGTH_LONG).show();
            return false;
        }
    }
}
