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
        String flag=switch (key) {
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

    static boolean ask(BrowseActivity a,String key,String name,int icon) {
        if (!ready(a,key)) { unavailable(a); return true; }
        // Server labels may be hostnames or user-entered URLs. Keep only a local numeric reference.
        String label=key.startsWith("srv:") ? "Server "+key.substring(4) : name;
        Go.Kind kind=key.startsWith("do:") ? Go.Kind.PHONE : key.startsWith("#/") ? Go.Kind.PAGE : Go.Kind.APP;
        Go.Target target=new Go.Target(key,label,icon,kind);
        new AlertDialog.Builder(a).setTitle("Add to home screen?")
            .setMessage("Create a shortcut for "+label+"?")
            .setNegativeButton("Cancel",null)
            .setPositiveButton("Add",(dialog,item)->{
                if (!ready(a,key)) { unavailable(a); return; }
                if (key.equals(Go.QR.key)) { Go.pin(a,Go.QR); return; }
                boolean ok=false;
                try {
                    ShortcutManager sm=a.getSystemService(ShortcutManager.class);
                    ok=sm!=null && sm.isRequestPinShortcutSupported() && sm.requestPinShortcut(info(a,target),null);
                } catch (RuntimeException unsupported) { /* Unsupported or restricted launcher. */ }
                if (!ok) Toast.makeText(a,"This launcher can't add shortcuts. Try the RaidPilot widget.",Toast.LENGTH_LONG).show();
            }).show();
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
