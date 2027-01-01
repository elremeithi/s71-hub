package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.graphics.drawable.Icon;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;

/** Shared, enabled-only catalogue for the installer and All Shortcuts widget.
 * Only stable destinations are stored. Never store URLs, passwords, a temporary window or an
 * arbitrary command. Menu destinations use the same checks as a long press in the drawer. */
final class LauncherShortcuts {
    private LauncherShortcuts() {}
    static final String EXTRA = "launcherShortcut";
    static final String PREFIX = "menu-v1-";

    private static Go.Target phone(String key, String name, int icon) {
        return new Go.Target(key, name, icon, Go.Kind.PHONE);
    }
    private static Go.Target page(String key, String name, int icon) {
        return new Go.Target(key, name, icon, Go.Kind.PAGE);
    }

    static List<Go.Target> all(Context c) {
        LinkedHashMap<String,Go.Target> out = new LinkedHashMap<>();
        // Keep the existing catalogue, but authorize its targets as we do the drawer.
        // Put hub apps first in the same order as the owner's menu.
        boolean places = false;
        for (Hub.Item item : Hub.menu(c)) {
            Go.Target t = new Go.Target(item.key(), item.name, Hub.icon(c,item.id),Go.Kind.APP);
            add(c,out,t);
            if (item.id.equals("places")) places = true;
        }
        add(c,out,phone(FavoritesPage.KEY,"Favorites",R.drawable.ic_apps));
        add(c,out,Go.SEARCH);
        add(c,out,page("#/home","Dashboard",R.drawable.hub_home));
        add(c,out,page("#/clipboard","Clipboard",R.drawable.hub_clip));
        add(c,out,page("#/assistant","Assistant",R.drawable.hub_ai));
        add(c,out,page("#/backup","Backup & restore",R.drawable.hub_backup));
        add(c,out,page("#/public","Public page",R.drawable.hub_globe));
        add(c,out,page("#/server","Server",R.drawable.hub_power));
        add(c,out,page("#/firewall","Firewall",R.drawable.hub_shield));
        add(c,out,page("#/logs","Logs",R.drawable.hub_logs));
        add(c,out,page("#/guides","Setup guides",R.drawable.hub_guides));
        add(c,out,page("#/settings","Settings",R.drawable.hub_settings));

        if(Hub.usual(c).isEmpty()) add(c,out,phone("do:connect","Connect to RaidPilot",R.drawable.hub_link));
        else if (Hub.me(c).optString("user").isEmpty())
            add(c,out,phone("do:signin","Sign in to RaidPilot",R.drawable.hub_key));
        if(CryptoTicker.enabled(c)) add(c,out,phone("do:ticker","Crypto ticker",R.drawable.ic_market));
        else add(c,out,phone("do:ticker-settings","Crypto ticker settings",R.drawable.hub_settings));
        add(c,out,Go.QR);
        add(c,out,phone("do:qr-settings","QR Scanner settings",R.drawable.hub_settings));
        add(c,out,phone("do:send","Send clipboard",R.drawable.ic_send));
        add(c,out,phone("do:scan","Scan a paper",R.drawable.ic_scan));
        add(c,out,phone("do:buttons","Button Actions",R.drawable.hub_settings));
        add(c,out,phone("do:brightness","Smart brightness",R.drawable.ic_brightness));
        add(c,out,phone("do:calculator","Calculator",R.drawable.ic_calculator));
        add(c,out,phone("do:routines","Phone automations",R.drawable.ic_routines));
        add(c,out,phone("do:alarms","Alarms",R.drawable.ic_alarm));
        add(c,out,phone("do:prayer","Prayer times & Athan",R.drawable.ic_prayer));
        add(c,out,phone("do:qibla","Qibla finder",R.drawable.ic_qibla));
        add(c,out,phone("do:alerts","Alerts",R.drawable.ic_bell));
        add(c,out,phone("do:wake","Wake a PC",R.drawable.ic_wake));
        add(c,out,phone("do:sync","Sync now",R.drawable.ic_sync));
        add(c,out,phone("do:folders","Sync folders",R.drawable.hub_shelf));
        add(c,out,phone("do:clip","Clipboard sync",R.drawable.ic_clip));
        add(c,out,phone("do:pair","Pair phone",R.drawable.hub_key));
        add(c,out,phone("do:settings","Sync phone settings",R.drawable.ic_sync));
        add(c,out,phone("do:sms","SMS Sync settings",R.drawable.ic_code));
        add(c,out,phone("do:notices","Notifications & toasts",R.drawable.ic_bell));
        add(c,out,phone("do:codes","One-time codes",R.drawable.ic_code));
        add(c,out,phone("do:battery","Battery monitor",R.drawable.ic_battery));
        add(c,out,phone("do:awake","Keep apps awake",R.drawable.ic_awake));
        add(c,out,phone("do:apps","Phone apps",R.drawable.ic_apps));
        add(c,out,phone("do:record","Timeline recording",R.drawable.hub_timeline));
        add(c,out,phone("do:tv","Play on a TV",R.drawable.ic_cast));
        add(c,out,phone("do:unlock","Unlock the server",R.drawable.ic_key));
        add(c,out,phone("do:privacy","Privacy check",R.drawable.ic_eye));
        add(c,out,phone("do:malware","Malware check",R.drawable.ic_shield));
        add(c,out,phone("do:trouble","Troubleshooter",R.drawable.ic_trouble));
        add(c,out,phone("do:widgets","Widgets and shortcuts",R.drawable.ic_widgets));
        if(!places) add(c,out,phone("do:places","Places",R.drawable.hub_places));
        for(Prefs.Server s:Prefs.servers(c)) {
            // Never put a hostname, account or private URL in a home screen label.
            add(c,out,new Go.Target("srv:"+s.id,"Shelf server "+s.id,R.drawable.hub_shelf,Go.Kind.APP));
        }
        return new ArrayList<>(out.values());
    }

    private static void add(Context c, LinkedHashMap<String,Go.Target> out, Go.Target t) {
        if(allowed(c,t.key)) out.putIfAbsent(t.key,t);
    }

    static boolean allowed(Context c,String key) {
        if(key==null) return false;
        // These existing one-tap shortcuts are kept separate from MenuPins. Sending & sync now
        // must also confirm in-app when launched through the new installer/widget.
        switch(key) {
            case "do:send": return Hub.capability(c,"phone-clip") && Hub.capability(c,"clipboard");
            case "do:sync": return Hub.capability(c,"phone-sync");
            case "do:places": return Hub.capability(c,"places");
            case "do:signin": return !Hub.usual(c).isEmpty() && Hub.me(c).optString("user").isEmpty();
            case "do:connect": return Hub.usual(c).isEmpty();
            // Keep disabled targets out; a separate settings destination stays visible.
            case "do:ticker-settings": return !CryptoTicker.enabled(c) && MenuPins.local(c,key);
            default: return MenuPins.local(c,key) || MenuPins.allowed(c,key);
        }
    }

    static Go.Target find(Context c,String key) {
        if(key!=null) for(Go.Target t:all(c)) if(t.key.equals(key)) return t;
        return null;
    }

    static boolean same(String a,String b) {
        return a!=null && b!=null && (a.equals(b) ||
                ((a.equals("do:places") || a.equals("#/places")) &&
                 (b.equals("do:places") || b.equals("#/places"))));
    }

    static String id(Go.Target t) { return t.key.equals(Go.QR.key) ? Go.QR.id() : PREFIX+t.key; }

    /** Preserve existing QR IDs and drawer IDs, not a new duplicate of either. */
    static ShortcutInfo info(Context c,Go.Target t) {
        if(find(c,t.key)==null) throw new IllegalArgumentException("Unavailable destination");
        if(t.key.equals(Go.QR.key)) return Go.info(c,Go.QR,0);
        if(MenuPins.local(c,t.key)||MenuPins.allowed(c,t.key)) return MenuPins.info(c,t);
        return new ShortcutInfo.Builder(c,id(t)).setShortLabel(t.name)
            .setIcon(Icon.createWithAdaptiveBitmap(Go.picture(c,t)))
            .setIntent(intent(c,t.key)).build();
    }

    static Intent intent(Context c,String key) {
        return new Intent(c,ShortcutLaunchActivity.class).setAction(Intent.ACTION_VIEW)
            .putExtra(EXTRA,key).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_NO_ANIMATION);
    }

    /** Compare exact destination, not the display name, to legacy and modern launcher pins.
     * Old Go IDs used to drop the route namespace; inspect the intent first where possible. */
    static boolean pinned(List<ShortcutInfo> pins,Go.Target t) {
        for(ShortcutInfo s:pins) {
            if(id(t).equals(s.getId())) return true;
            Intent in=s.getIntent();
            String k=null;
            if(in!=null) try {
                k=in.getStringExtra(MenuPins.EXTRA);
                if(k==null) k=in.getStringExtra(EXTRA);
                if(k==null) k=in.getStringExtra("go");
            } catch (RuntimeException ignored) { }
            if(same(t.key,k)) return true;
            if(k==null && t.id().equals(s.getId())) return true; // legacy field-only result, fail closed
            if(same(t.key,"do:places") && ("go-places".equals(s.getId())||"menu-v1-#/places".equals(s.getId())||"menu-v1-do:places".equals(s.getId()))) return true;
        }
        return false;
    }

    static boolean supported(Context c) {
        try {
            ShortcutManager m=c.getSystemService(ShortcutManager.class);
            return m!=null && m.isRequestPinShortcutSupported();
        } catch(RuntimeException e) { return false; }
    }

    static List<ShortcutInfo> pinned(Context c) {
        ShortcutManager m=c.getSystemService(ShortcutManager.class);
        if(m==null) throw new IllegalStateException("No shortcut manager");
        return m.getPinnedShortcuts();
    }

    static void pin(Activity a,Go.Target t) {
        Ui.IO.execute(()->{
            List<ShortcutInfo> found=null;
            try { found=pinned(a); } catch(RuntimeException ignored) { }
            final List<ShortcutInfo> pins=found;
            a.runOnUiThread(()->{
                if(a.isFinishing() || a.isDestroyed() || !a.hasWindowFocus()) return;
                try {
                    if(pins!=null && pinned(pins,t)) {
                        Toast.makeText(a,"Already pinned on a launcher",Toast.LENGTH_SHORT).show(); return;
                    }
                    ShortcutManager m=a.getSystemService(ShortcutManager.class);
                    if(pins!=null && supported(a) && m.requestPinShortcut(info(a,t),null)) return;
                } catch(RuntimeException ignored) { }
                Toast.makeText(a,"This launcher can't add shortcuts right now. Try the All Shortcuts widget.",Toast.LENGTH_LONG).show();
            });
        });
    }

    /** Route widget taps, and preserve the existing consent gates for every sensitive action.
     * Rebuild the catalogue at tap time; a disabled, stale or injected key does nothing. */
    static boolean open(Activity a,String key,Runnable finish) {
        if(RetiredPartScan.key(key)) { RetiredPartScan.tell(a); return false; }
        if(find(a,key)==null) { MenuPins.unavailable(a); return false; }
        if(MenuPins.remote(key)) {
            Intent i=BrowseActivity.at(a,"");
            i.removeExtra("go");
            i.putExtra(MenuPins.EXTRA,key);
            a.startActivity(i);
        } else if(key.equals("do:send") || key.equals("do:sync")) {
            String title=key.equals("do:send")?"Send this phone's clipboard?":"Start two-way sync?";
            String message=key.equals("do:send")?"Continue only if you want to share the current clipboard with your own configured hub."
                    :"This starts the two-way folders only. It never starts the move-off-phone folders.";
            new AlertDialog.Builder(a).setTitle(title).setMessage(message)
                .setNegativeButton("Cancel",(d,w)->finish.run())
                .setPositiveButton("Continue",(d,w)-> {
                    if(find(a,key)!=null) Go.run(a,key); else MenuPins.unavailable(a);
                    finish.run();
                }).setOnCancelListener(d->finish.run()).show();
            return true; // caller must remain alive until confirmation/cancel
        } else if(key.equals("do:signin")) {
            a.startActivity(BrowseActivity.at(a,"#/home"));
        } else if(key.equals("do:places")) {
            Go.run(a,key);
        } else {
            MenuPins.openLocal(a,key);
        }
        return false;
    }
}
