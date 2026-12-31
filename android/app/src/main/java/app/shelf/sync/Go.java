package app.shelf.sync;

import android.content.Context;
import android.content.Intent;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.LinearGradient;
import android.graphics.Paint;
import android.graphics.Shader;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.Icon;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.List;

/**
 * What a shortcut or a widget can open: every app in the hub's menu, the hub's own pages, and
 * what this phone does for the hub. Each has a key (app:shelf, #/settings, do:send), which is
 * all that a shortcut on the home screen remembers.
 */
final class Go {
    private Go() {}

    enum Kind { APP, PAGE, PHONE }

    static final class Target {
        final String key, name;
        final int icon;
        final Kind kind;
        Target(String key, String name, int icon, Kind kind) { this.key = key; this.name = name; this.icon = icon; this.kind = kind; }
        /** The same for an app in every version, so a shortcut keeps working and gets a new icon or name. */
        String id() { return places(key) ? "go-places" : "go-" + key.replaceFirst("^(app:|#/)", "").replace(':', '-'); }
    }

    static final Target QR = new Target("do:qr", "QR Scanner", R.drawable.ic_qr, Kind.PHONE);
    static final Target SEARCH = new Target("#/search", "Search everything", R.drawable.hub_search, Kind.PAGE);

    /** Everything there is, in the menu's order. */
    static List<Target> all(Context c) {
        List<Target> out = new ArrayList<>();
        boolean hub = !Hub.usual(c).isEmpty();
        List<Hub.Item> menu = Hub.menu(c);
        boolean places = false;
        for (Hub.Item it : menu) { out.add(of(c, it)); places |= places(it.key()); }
        if (hub) {
            out.add(SEARCH);
            out.add(new Target("#/home", "Dashboard", R.drawable.hub_home, Kind.PAGE));
            out.add(new Target("#/clipboard", "Clipboard", R.drawable.hub_clip, Kind.PAGE));
            if (Hub.me(c).optBoolean("assistant")) out.add(new Target("#/assistant", "Assistant", R.drawable.hub_ai, Kind.PAGE));
            out.add(new Target("#/server", "Server", R.drawable.hub_power, Kind.PAGE));
            out.add(new Target("#/backup", "Backup", R.drawable.hub_backup, Kind.PAGE));
            out.add(new Target("#/public", "Public page", R.drawable.hub_globe, Kind.PAGE));
            out.add(new Target("#/firewall", "Firewall", R.drawable.hub_shield, Kind.PAGE));
            out.add(new Target("#/logs", "Logs", R.drawable.hub_logs, Kind.PAGE));
            out.add(new Target("#/guides", "Setup guides", R.drawable.hub_guides, Kind.PAGE));
            out.add(new Target("#/settings", "Settings", R.drawable.hub_settings, Kind.PAGE));
        }
        if (QrScanner.enabled(c)) out.add(QR);
        out.add(new Target("do:send", "Send clipboard", R.drawable.ic_send, Kind.PHONE));
        if (has(menu, "documents")) out.add(new Target("do:scan", "Scan a paper", R.drawable.ic_scan, Kind.PHONE));
        if (has(menu, "homenet")) out.add(new Target("do:wake", "Wake a PC", R.drawable.ic_wake, Kind.PHONE));
        out.add(new Target("do:buttons","Button Actions",R.drawable.hub_settings,Kind.PHONE));
        if (Hub.capability(c,"phone-brightness")) out.add(new Target("do:brightness", "Smart brightness", R.drawable.ic_brightness, Kind.PHONE));
        if (Hub.capability(c,"phone-calculator")) out.add(new Target("do:calculator", "Calculator", R.drawable.ic_calculator, Kind.PHONE));
        if(Hub.capability(c,"phone-routines")) out.add(new Target("do:routines","Phone automations",R.drawable.ic_routines,Kind.PHONE));
        out.add(new Target("do:alarms", "Alarms", R.drawable.ic_alarm, Kind.PHONE));
        if (Hub.capability(c,"phone-prayer")) out.add(new Target("do:prayer", "Prayer times & Athan", R.drawable.ic_prayer, Kind.PHONE));
        if (Hub.capability(c,"phone-qibla")) out.add(new Target("do:qibla", "Qibla finder", R.drawable.ic_qibla, Kind.PHONE));
        out.add(new Target("do:alerts", "Alerts", R.drawable.ic_bell, Kind.PHONE));
        out.add(new Target("do:sync", "Sync now", R.drawable.ic_sync, Kind.PHONE));
        out.add(new Target("do:folders", "Sync folders", R.drawable.hub_shelf, Kind.PHONE));
        out.add(new Target("do:clip", "Clipboard sync", R.drawable.ic_clip, Kind.PHONE));
        out.add(new Target("do:tv", "Play on a TV", R.drawable.ic_cast, Kind.PHONE));
        out.add(new Target("do:unlock", "Unlock the server", R.drawable.ic_key, Kind.PHONE));
        if (!places) out.add(new Target("do:places", "Places", R.drawable.hub_places, Kind.PHONE)); // else it's among the apps
        out.add(new Target("do:record", "Timeline recording", R.drawable.hub_timeline, Kind.PHONE));
        out.add(new Target("do:notices", "Notifications & toasts", R.drawable.ic_bell, Kind.PHONE));
        out.add(new Target("do:codes", "One-time codes", R.drawable.ic_code, Kind.PHONE));
        out.add(new Target("do:awake", "Keep apps awake", R.drawable.ic_awake, Kind.PHONE));
        out.add(new Target("do:apps", "Phone apps", R.drawable.ic_apps, Kind.PHONE));
        out.add(new Target("do:privacy", "Privacy check", R.drawable.ic_eye, Kind.PHONE));
        out.add(new Target("do:malware", "Malware check", R.drawable.ic_shield, Kind.PHONE));
        out.add(new Target("do:trouble", "Troubleshooter", R.drawable.ic_trouble, Kind.PHONE));
        return out;
    }

    private static boolean has(List<Hub.Item> menu, String id) { for (Hub.Item it : menu) if (it.id.equals(id)) return true; return false; }

    /** Places has a screen of its own on the phone, which works without a connection too. */
    static boolean ownScreen(Context c, String id) { return id.equals("places") && ClipClient.signedIn(c); }

    /** A line of the hub's menu. */
    static Target of(Context c, Hub.Item it) {
        return new Target(ownScreen(c, it.id) ? "do:places" : it.key(), it.name, Hub.icon(c, it.id), Kind.APP);
    }

    /** Places has two keys: the hub's page, and the phone's own screen once it's signed in. A choice made by one holds for the other. */
    private static boolean places(String key) { return key.equals("#/places") || key.equals("do:places"); }

    static boolean among(List<String> keys, Target t) {
        for (String k : keys) if (k.equals(t.key) || places(k) && places(t.key)) return true;
        return false;
    }

    static Target find(Context c, String key) {
        for (Target t : all(c)) if (among(java.util.Collections.singletonList(key), t)) return t;
        return null;
    }

    static Intent intent(Context c, String key) {
        return key.startsWith("do:") ? DoActivity.of(c, key) : BrowseActivity.at(c, key);
    }

    /** Opens it. Used by DoActivity, the invisible screen behind the widgets and the phone's own shortcuts. */
    static void run(Context c, String key) {
        if (RetiredPartScan.key(key)) { RetiredPartScan.tell(c); return; }
        Intent i;
        switch (key) {
            case "do:send": i = new Intent(c, ClipClient.signedIn(c) ? ClipSendActivity.class : ClipActivity.class); break;
            case "do:qr": i = new Intent(c, QrScanner.class); break;
            case "do:scan": i = BrowseActivity.at(c, "#/documents/scan"); break;
            case "do:wake": i = new Intent(c, WakeActivity.class); break;
            case "do:buttons": i=new Intent(c,ButtonActionsActivity.class);break;
            case "do:brightness": if (!Hub.capability(c,"phone-brightness")) return; i = new Intent(c, SmartBrightnessActivity.class); break;
            case "do:calculator": if (!Hub.capability(c,"phone-calculator")) return; i = new Intent(c, CalculatorActivity.class); break;
            case "do:routines": if(!Hub.capability(c,"phone-routines"))return; i=new Intent(c,PhoneRoutinesActivity.class); break;
            case "do:alarms": i = new Intent(c, AlarmsActivity.class); break;
            case "do:prayer": if (!Hub.capability(c,"phone-prayer")) return; i = new Intent(c, PrayerActivity.class); break;
            case "do:qibla": if (!Hub.capability(c,"phone-qibla")) return; i = new Intent(c, PrayerActivity.class).putExtra(PrayerActivity.QIBLA,true); break;
            case "do:alerts": i = new Intent(c, AlertsActivity.class); break;
            case "do:sync": i = null; syncNow(c); break;
            case "do:folders": i = new Intent(c, Prefs.configured(c) ? MainActivity.class : LoginActivity.class); break;
            case "do:clip": i = new Intent(c, ClipActivity.class); break;
            case "do:tv": i = BrowseActivity.at(c, "").putExtra("tv", true); break;
            case "do:unlock": i = new Intent(c, UnlockActivity.class); break;
            case "do:places": i = new Intent(c, PlacesActivity.class); Hub.used(c, "#/places"); break;
            case "do:record": i = new Intent(c, TimelineActivity.class); break;
            case "do:notices": i = new Intent(c, NoticeActivity.class); break;
            case "do:codes": i = new Intent(c, CodesActivity.class); break;
            case "do:awake": i = new Intent(c, AwakeActivity.class); break;
            case "do:apps": i = new Intent(c, AppsActivity.class); break;
            case "do:privacy": i = new Intent(c, PrivacyActivity.class); break;
            case "do:malware": i = new Intent(c, MalwareActivity.class); break;
            case "do:trouble": i = new Intent(c, TroubleActivity.class); break;
            default: i = key.startsWith("do:") ? null : BrowseActivity.at(c, key);
        }
        if (i != null) c.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
    }

    /**
     * Syncs the folders that go both ways. The ones that move files off the phone run on their
     * schedule or from their own button only: a tap on the home screen shouldn't take files away.
     */
    static void syncNow(Context c) {
        int n = 0;
        for (Db.Pair p : Db.get(c).pairs()) {
            if (p.mode != SyncEngine.Mode.TWO_WAY) continue;
            if (!SyncWorker.LIVE.containsKey(p.id)) { SyncWorker.PENDING.add(p.id); Scheduler.runNow(c, p.id); }
            n++;
        }
        Toast.makeText(c, n == 0 ? "No two-way sync folders on this phone" : n == 1 ? "Syncing 1 folder" : "Syncing " + n + " folders", Toast.LENGTH_SHORT).show();
        Widgets.sync(c);
    }

    // ---------- shortcuts ----------

    static ShortcutInfo info(Context c, Target t, int rank) {
        return new ShortcutInfo.Builder(c, t.id()).setShortLabel(t.name).setIcon(Icon.createWithAdaptiveBitmap(picture(c, t)))
                .setIntent(intent(c, t.key)).setRank(rank).build();
    }

    /** Asks the launcher to put it on the home screen, which asks you in turn. */
    static void pin(Context c, Target t) {
        boolean ok = false;
        try {
            ShortcutManager sm = c.getSystemService(ShortcutManager.class);
            ok = sm.isRequestPinShortcutSupported() && sm.requestPinShortcut(info(c, t, 0), null);
        } catch (Exception ignored) { }
        if (!ok) Toast.makeText(c, "Your home screen app doesn't take shortcuts from apps", Toast.LENGTH_LONG).show();
    }

    /**
     * The icon, in the colours of Unraid and Plex: the hub's apps in gold on charcoal, the hub's
     * own pages in white on Unraid's gradient, what the phone does in charcoal on gold.
     */
    static Bitmap picture(Context c, Target t) {
        int s = Ui.dp(c, 108), in = s * 28 / 100; // the launcher cuts its shape out of the middle
        Bitmap b = Bitmap.createBitmap(s, s, Bitmap.Config.ARGB_8888);
        Canvas cv = new Canvas(b);
        Paint p = new Paint(Paint.DITHER_FLAG);
        float m = s / 6f; // the part that shows starts here, and so does the gradient
        if (t.kind == Kind.PHONE) p.setColor(c.getColor(R.color.gold));
        else if (t.kind == Kind.PAGE) p.setShader(new LinearGradient(m, m, s - m, s - m, c.getColor(R.color.red), c.getColor(R.color.orange), Shader.TileMode.CLAMP));
        else p.setShader(new LinearGradient(0, m, 0, s - m, c.getColor(R.color.coal_light), c.getColor(R.color.coal), Shader.TileMode.CLAMP));
        cv.drawRect(0, 0, s, s, p);
        Drawable d = c.getDrawable(t.icon).mutate();
        if (!BrandIcons.isLogo(t.icon)) d.setTint(c.getColor(ink(t.kind)));
        d.setBounds(in, in, s - in, s - in);
        d.draw(cv);
        return b;
    }

    static int ink(Kind k) { return k == Kind.APP ? R.color.gold : k == Kind.PAGE ? R.color.text : R.color.coal; }

    /** The same background with round corners, for inside a widget or a list. */
    static int tile(Kind k) { return k == Kind.APP ? R.drawable.w_icon : k == Kind.PAGE ? R.drawable.w_icon_page : R.drawable.w_icon_phone; }
}
