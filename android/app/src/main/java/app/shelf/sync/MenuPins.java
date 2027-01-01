package app.shelf.sync;

import android.app.AlertDialog;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.graphics.drawable.Icon;
import android.widget.Toast;
import org.json.JSONObject;

/** Only stable destinations. No URLs, account details, temporary windows or action arguments. */
final class MenuPins {
    private MenuPins() {}
    static final String EXTRA="menuDestination";
    static final String UNAVAILABLE="Shortcut unavailable. Check sign-in, connection and menu settings.";

    static boolean local(Context c,String key) {
        if(key==null || RetiredPartScan.key(key))return false;
        String flag=switch (key) {
            case FavoritesPage.KEY -> "";
            case "do:ticker" -> CryptoTicker.enabled(c) ? "ticker" : null;
            case "do:ticker-settings" -> "ticker";
            case "do:qr" -> QrScanner.enabled(c) ? "qr" : null;
            case "do:qr-settings" -> "qr";
            case "do:folders" -> "sync";
            case "do:record" -> "timeline";
            case "do:tv" -> "cast";
            case "do:brightness","do:calculator","do:prayer","do:qibla","do:routines","do:alarms","do:clip","do:settings","do:sms","do:notices","do:codes","do:battery",
                 "do:awake","do:apps","do:privacy","do:malware","do:widgets" -> key.substring(3);
            case "do:buttons","do:alerts","do:pair","do:unlock","do:trouble","do:connect" -> "";
            default -> null;
        };
        if (flag!=null) return flag.isEmpty() || Hub.capability(c,"phone-"+flag);
        if (key.matches("srv:[1-9][0-9]{0,18}"))
            for (Prefs.Server s:Prefs.servers(c)) if (key.equals("srv:"+s.id) && !Hub.isHubShelf(c,s)) return true;
        return false;
    }

    static boolean remote(String key) {
        if (key == null || RetiredPartScan.key(key)) return false;
        return key.matches("(?:#/|app:)[a-z0-9_-]{1,40}") || key.equals("do:wake") || key.equals("do:scan");
    }

    // Called with the cached menu when pinning and a fresh authenticated /api/me on launch.
    static boolean allowed(Context c,String key) {
        JSONObject me=Hub.me(c);
        if (!remote(key) || Hub.usual(c).isEmpty() || me.optString("user").isEmpty()) return false;
        boolean owner=!me.optBoolean("person");
        String id=key.equals("do:wake") ? "homenet" : key.equals("do:scan") ? "documents" : key.substring(key.startsWith("#/") ? 2 : 4);
        if (!Hub.capability(c,id)) return false;
        switch (key) {
            case "#/home": case "#/settings": case "#/search": case "#/marketnews": return true;
            case "#/server": case "#/firewall": case "#/backup": case "#/public": case "#/logs": case "#/guides": return owner;
            case "#/clipboard": return owner || me.optBoolean("clipAllowed");
            case "#/assistant": return owner && me.optBoolean("assistant");
        }
        for (Hub.Item item:Hub.menu(c)) {
            if (key.equals("do:wake") && item.id.equals("homenet")) return owner;
            if (!key.equals(item.key()) && !(key.equals("do:scan") && item.id.equals("documents") && item.key().equals("#/documents"))) continue;
            if (item.path.isEmpty()) return true;
            if (id.equals("notes") && item.path.equals("/app/flowchat/notes/")) {
                JSONObject states=me.optJSONObject("state");
                return states!=null && states.optString("flowchat").equals("running");
            }
            return item.state.equals("running") && (item.path.equals("/app/"+id+"/")
                    || id.equals("fastdav") && item.path.equals("/app/fastdav/.fastdav/"));
        }
        return false;
    }

    static boolean ready(BrowseActivity a,String key) {
        return local(a,key) || !a.signedOut && !a.base.isEmpty() && allowed(a,key);
    }

    private static final java.util.WeakHashMap<BrowseActivity,java.lang.ref.WeakReference<AlertDialog>> openDialogs=new java.util.WeakHashMap<>();
    private static boolean alreadyPinned(Context c,Go.Target target) {
        ShortcutManager sm=c.getSystemService(ShortcutManager.class);
        return sm!=null && LauncherShortcuts.pinned(sm.getPinnedShortcuts(),target);
    }
    static boolean ask(BrowseActivity a,String key,String name,int icon) {
        if (!ready(a,key)) { unavailable(a); return true; }
        // Server labels may be hostnames or user-entered URLs. Keep only a local numeric reference.
        String label=key.startsWith("srv:") ? "Server "+key.substring(4) : name;
        Go.Kind kind=FavoritesPage.KEY.equals(key)||key.startsWith("do:") ? Go.Kind.PHONE : key.startsWith("#/") ? Go.Kind.PAGE : Go.Kind.APP;
        Go.Target target=new Go.Target(key,label,icon,kind);
        try {
            if(alreadyPinned(a,target)){
                Toast.makeText(a,"Already pinned on a launcher",Toast.LENGTH_SHORT).show();return true;
            }
        } catch(RuntimeException ignored) { }
        java.lang.ref.WeakReference<AlertDialog> held=openDialogs.get(a);
        AlertDialog existing=held==null?null:held.get();
        if(existing!=null&&existing.isShowing())return true;
        AlertDialog prompt=new AlertDialog.Builder(a).setTitle("Add to home screen?")
            .setMessage("Create a launcher shortcut for "+label+"? This is separate from your RaidPilot favorites.")
            .setNegativeButton("Cancel",null)
            .setPositiveButton("Add",(dialog,item)->{
                if (!ready(a,key)) { unavailable(a); return; }
                boolean ok=false;
                try {
                    ShortcutManager sm=a.getSystemService(ShortcutManager.class);
                    if(alreadyPinned(a,target)){
                        Toast.makeText(a,"Already pinned on a launcher",Toast.LENGTH_SHORT).show();return;
                    }
                    if(sm!=null&&sm.isRequestPinShortcutSupported())
                        ok=sm.requestPinShortcut(key.equals(Go.QR.key)?Go.info(a,Go.QR,0):info(a,target),null);
                } catch (RuntimeException unsupported) { /* Unsupported or restricted launcher. */ }
                // True means the launcher accepted the request, not that the user approved it.
                if (!ok) Toast.makeText(a,"This launcher can't add shortcuts. Try the RaidPilot widget.",Toast.LENGTH_LONG).show();
            }).create();
        openDialogs.put(a,new java.lang.ref.WeakReference<>(prompt));
        prompt.setOnDismissListener(d->{java.lang.ref.WeakReference<AlertDialog> current=openDialogs.get(a);if(current!=null&&current.get()==prompt)openDialogs.remove(a);});
        prompt.show();
        return true;
    }

    static ShortcutInfo info(Context c,Go.Target t) {
        if (!(local(c,t.key)||allowed(c,t.key))) throw new IllegalArgumentException("Unavailable destination");
        Intent i=remote(t.key) ? BrowseActivity.at(c,"") : DoActivity.of(c,"");
        i.removeExtra("go");
        i.putExtra(EXTRA,t.key);
        return new ShortcutInfo.Builder(c,"menu-v1-"+t.key).setShortLabel(t.name)
            .setIcon(Icon.createWithAdaptiveBitmap(Go.picture(c,t))).setIntent(i).build();
    }

    static void openLocal(Context c,String key) {
        if (RetiredPartScan.key(key)) { RetiredPartScan.tell(c); return; }
        if (!local(c,key)) { unavailable(c); return; }
        switch (key) {
            case FavoritesPage.KEY:
                if(c instanceof BrowseActivity a)a.open(FavoritesPage.KEY,true);
                else c.startActivity(BrowseActivity.at(c,FavoritesPage.KEY));
                break;
            case "do:connect": c.startActivity(new Intent(c,HubActivity.class)); break;
            case "do:battery": c.startActivity(new Intent(c,BatteryActivity.class)); break;
            case "do:ticker": case "do:ticker-settings": c.startActivity(new Intent(c,TickerActivity.class)); break;
            case "do:sms": c.startActivity(new Intent(c,SmsSettings.class)); break;
            case "do:pair": c.startActivity(new Intent(c,PhonePairActivity.class)); break;
            case "do:widgets": c.startActivity(new Intent(c,AddActivity.class)); break;
            case "do:qr-settings": case "do:settings":
                c.startActivity(BrowseActivity.at(c,"").putExtra(EXTRA,key)); break;
            default: Go.run(c,key);
        }
    }

    static void unavailable(Context c) { Toast.makeText(c,UNAVAILABLE,Toast.LENGTH_LONG).show(); }
}
