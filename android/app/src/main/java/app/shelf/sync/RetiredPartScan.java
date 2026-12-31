package app.shelf.sync;

import android.content.Context;
import android.content.Intent;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.net.Uri;
import android.widget.Toast;
import java.util.ArrayList;
import java.util.Locale;

/** A retired integration: recognise legacy addresses and shortcuts without retaining their payloads. */
final class RetiredPartScan {
    private RetiredPartScan() {}
    static final String MESSAGE = "PartScan has been retired. Nothing was opened or copied.";
    private static final String HOST = "partscan.s71nas.com";
    private static boolean prefix(String s,String p) { return s.regionMatches(true,0,p,0,p.length()); }
    private static boolean segment(String s,String p) {
        return prefix(s,p) && (s.length()==p.length() || "/?#:".indexOf(s.charAt(p.length()))>=0);
    }
    static boolean key(String raw) {
        if(raw==null) return false;
        String s=raw.trim();
        return segment(s,"partscan") || segment(s,"#/partscan") || segment(s,"#partscan") ||
            segment(s,"#/app/partscan") || segment(s,"#app/partscan") || segment(s,"app:partscan") || segment(s,"do:partscan") ||
            segment(s,"/app/partscan") || segment(s,"/api/partscan") || s.equalsIgnoreCase("phone-partscan") ||
            s.equalsIgnoreCase("do:partscan-pair") || s.equalsIgnoreCase("do:partscan-open");
    }
    static boolean payload(Context c,String raw) {
        if(raw==null) return false;
        String s=raw.trim();
        if(prefix(s,"partscan-pair:") || prefix(s,"partscan:") || prefix(s,"s71hub:partscan-") ||
                (prefix(s,"app:") || prefix(s,"do:") || prefix(s,"#")) && key(s)) return true;
        // An old explicit Android intent URI must never be copied or sent to a browser.
        if(prefix(s,"intent:") && s.toLowerCase(Locale.ROOT).contains(";package=com.s71nas.partscan;")) return true;
        if(!(prefix(s,"https://") || prefix(s,"http://"))) return false;
        try {
            Uri u=Uri.parse(s); String host=u.getHost();
            if(host==null) return false;
            if(HOST.equalsIgnoreCase(host) || (HOST+".").equalsIgnoreCase(host)) return true;
            String path=u.getPath(), fragment=u.getFragment();
            if(!(path!=null && (segment(path,"/app/partscan") || segment(path,"/api/partscan")) ||
                fragment!=null && key("#"+fragment))) return false;
            if(host.equalsIgnoreCase("hub.s71nas.com") || host.equalsIgnoreCase("raidpilot.s71nas.com")) return true;
            if(c!=null) for(String base:Hub.addresses(c)) if(HubUrl.inside(base,s)) return true;
            return false;
        } catch(RuntimeException malformed) { return false; }
    }
    static boolean intent(Context c,Intent i) {
        if(i==null) return false;
        if(payload(c,i.getDataString())) return true;
        // Normal inbound data links ignore extras. Only the local widget data scheme has a route extra.
        if(i.getData()!=null && !"raidpilot-shortcut-widget".equals(i.getData().getScheme())) return false;
        try {
            return key(i.getStringExtra("go")) || key(i.getStringExtra(MenuPins.EXTRA)) ||
                key(i.getStringExtra(LauncherShortcuts.EXTRA)) || payload(c,i.getStringExtra("isolate"));
        } catch(RuntimeException malformed) { return false; }
    }
    static void tell(Context c) { Toast.makeText(c,MESSAGE,Toast.LENGTH_LONG).show(); }
    static void disablePins(Context c) {
        try {
            ShortcutManager m=c.getSystemService(ShortcutManager.class);
            if(m==null) return;
            ArrayList<String> ids=new ArrayList<>();
            for(ShortcutInfo pin:m.getPinnedShortcuts()) {
                String id=pin.getId();
                if("go-partscan".equals(id) || (id.startsWith(LauncherShortcuts.PREFIX) && key(id.substring(LauncherShortcuts.PREFIX.length()))) || intent(c,pin.getIntent())) ids.add(id);
            }
            if(!ids.isEmpty()) m.disableShortcuts(ids,MESSAGE);
        } catch(RuntimeException unsupported) { /* Old pin taps also fail locally. */ }
    }
}
