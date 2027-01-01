package app.shelf.sync;

import android.content.Context;
import org.json.JSONArray;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/** Presentation only: group the existing leaf keys, never create routes or enable services. */
final class DrawerGroups {
    private DrawerGroups() {}
    enum Group {
        MAPS("Maps", "Saved places, history and recording", R.drawable.hub_places),
        FILES("Files & sync", "Files, transfers and local folders", R.drawable.hub_shelf),
        COMMS("Communications", "Messages, clipboard and notifications", R.drawable.ic_clip),
        WORK("Workspace", "Documents, notes and calendar", R.drawable.ic_scan),
        MEDIA("Media", "Photos, downloads and playback", R.drawable.ic_cast),
        DEVICES("Devices & network", "Phones, computers and connectivity", R.drawable.ic_apps),
        SECURITY("Security", "Privacy, credentials and protection", R.drawable.ic_shield),
        AUTOMATION("Automation", "Routines and button actions", R.drawable.ic_routines),
        UTILITIES("Utilities", "Everyday tools, clock and QR", R.drawable.ic_calculator),
        SERVER("Server", "Administration, backup and logs", R.drawable.hub_power),
        OTHER("Other tools", "Additional installed apps and open windows", R.drawable.hub_app),
        SETTINGS("Settings", "Account, app, navigation and widgets", R.drawable.hub_settings);
        final String label, detail;
        final int icon;
        Group(String label,String detail,int icon){this.label=label;this.detail=detail;this.icon=icon;}
    }
    static Group group(String key) {
        if (key==null) return Group.SETTINGS; // explicit footer actions only
        if (key.startsWith("srv:")) return Group.FILES;
        if (key.startsWith("win:")) return Group.OTHER;
        return switch(key.replaceFirst("^(#/|app:)","")) {
            case "places","timeline","do:places","do:record" -> Group.MAPS;
            case "shelf","syncking","fastdav","drop","do:folders","do:sync" -> Group.FILES;
            case "mail","flowchat","clipboard","sms","do:send","do:clip","do:sms","do:notices" -> Group.COMMS;
            case "documents","office","pdfcraft","notes","calendars","do:scan" -> Group.WORK;
            case "immich","arrdeck","torrents","podcasts","downloadcenter","do:tv" -> Group.MEDIA;
            case "homenet","pihole","nginx","pctools","do:battery","do:awake","do:apps","do:wake","do:pair" -> Group.DEVICES;
            case "vaultwarden","firewall","phoneprivacy","apkclean","browser","do:privacy","do:malware","do:codes" -> Group.SECURITY;
            case "do:buttons","do:routines" -> Group.AUTOMATION;
            case "assistant","dialdeck","links","marketnews","do:ticker","do:ticker-settings","do:qr","do:qr-settings","do:brightness","do:calculator","do:alarms","do:prayer","do:qibla" -> Group.UTILITIES;
            case "server","backup","public","logs","guides","do:unlock","do:trouble" -> Group.SERVER;
            case "settings","do:settings","do:widgets","do:connect" -> Group.SETTINGS;
            default -> Group.OTHER;
        };
    }
    static String section(Group group,String key) {
        if(group==Group.MAPS) return "do:record".equals(key) ? "Recording controls" : "Explore";
        if(group==Group.FILES) return key != null && key.startsWith("srv:") ? "Shelf servers" :
            "do:folders".equals(key)||"do:sync".equals(key) ? "This phone" : "Files and transfers";
        if(group==Group.DEVICES) return key != null && key.startsWith("do:") ? "This phone & actions" : "Network and computers";
        if(group==Group.SECURITY) return key != null && key.startsWith("do:") ? "Phone security" : "Services and protection";
        if(group==Group.UTILITIES && key!=null) {
            if(List.of("do:alarms","do:qibla","do:prayer").contains(key))return "Clock and prayer";
            if(List.of("do:qr","do:qr-settings").contains(key))return "Scan and settings";
            if(List.of("do:ticker","do:ticker-settings","marketnews","#/marketnews").contains(key))return "Markets";
            return "Tools";
        }
        if(group==Group.SETTINGS) return key != null && key.startsWith("do:") ? "This phone" : "App & account";
        return group==Group.SERVER ? "Administration" : group==Group.OTHER ? "Applications" : group.label;
    }
    static boolean direct(String key,String name) {
        return "#/home".equals(key)||"#/search".equals(key)||"do:alerts".equals(key)||"do:connect".equals(key);
    }
    static boolean matches(String name,String key,Group group,String query) {
        String alias = "browser".equals(key==null?"":key.replaceFirst("^(#/|app:)","")) ?
            " isolated browser sandboxed browser " : "";
        if ("do:alarms".equals(key)) alias+=" world clock timer stopwatch";
        if ("do:prayer".equals(key)) alias+=" hijri calendar islamic calendar uae hijri";
        String hay=(name+" "+group.label+" "+(key==null?"":key)+" "+(key==null?"":section(group,key))+" "+alias).toLowerCase(Locale.ROOT);
        for(String word:query.toLowerCase(Locale.ROOT).trim().split("\\s+")) if(!hay.contains(word))return false;
        return true;
    }
    private static final String PREF="drawer-presentation-v1", KEY="favorites";
    static final int MAX_FAVORITES=96;
    static final int DRAWER_PREVIEW=6;
    static boolean stable(String key){
        return key!=null && !RetiredPartScan.key(key) && key.matches("(?:#/|app:|do:)[a-z0-9_-]{1,40}") &&
                !List.of("do:connect","do:signin","do:send","do:sync","do:wake","do:unlock","#/home","#/search","do:alerts").contains(key);
    }
    static List<String> clean(List<String> source){
        ArrayList<String> out=new ArrayList<>();
        for(String key:source){
            if(!stable(key)||out.stream().anyMatch(x->LauncherShortcuts.same(x,key)))continue;
            out.add(key);
            if(out.size()==MAX_FAVORITES)break;
        }
        return out;
    }
    static List<String> favorites(Context c){
        ArrayList<String> list=new ArrayList<>();
        try{
            JSONArray a=new JSONArray(c.getSharedPreferences(PREF,Context.MODE_PRIVATE).getString(KEY,"[]"));
            for(int i=0;i<Math.min(a.length(),128);i++)list.add(a.optString(i,""));
        }catch(Exception bad){/* malformed device-local preferences */}
        return clean(list);
    }
    static boolean favorite(Context c,String key){
        return favorites(c).stream().anyMatch(x->LauncherShortcuts.same(x,key));
    }
    /** Only a currently eligible leaf can be added; unavailable entries remain prefs, not visible routes. */
    static boolean toggle(BrowseActivity a,String key){
        List<String> all=favorites(a);
        if(!stable(key))return false;
        if(!all.removeIf(x->LauncherShortcuts.same(x,key))){
            if(all.size()>=MAX_FAVORITES || !MenuPins.ready(a,key))return false;
            all.add(key);
        }
        save(a,all);
        return true;
    }
    static void save(Context c,List<String> keys){
        c.getSharedPreferences(PREF,Context.MODE_PRIVATE).edit().putString(KEY,new JSONArray(clean(keys)).toString()).apply();
    }
    static final int DEFAULT_COLUMNS=3, DEFAULT_ROWS=3;
    static int gridColumns(Context c){
        return boundGrid(c,"favoriteGridColumns",DEFAULT_COLUMNS,6);
    }
    static int gridRows(Context c){
        return boundGrid(c,"favoriteGridRows",DEFAULT_ROWS,8);
    }
    private static int boundGrid(Context c,String key,int fallback,int max){
        try{return Math.max(1,Math.min(max,c.getSharedPreferences(PREF,Context.MODE_PRIVATE).getInt(key,fallback)));}
        catch(ClassCastException malformed){return fallback;}
    }
    static void saveGrid(Context c,int columns,int rows){
        c.getSharedPreferences(PREF,Context.MODE_PRIVATE).edit()
            .putInt("favoriteGridColumns",Math.max(1,Math.min(6,columns)))
            .putInt("favoriteGridRows",Math.max(1,Math.min(8,rows))).apply();
    }
    static boolean favoritesFirst(Context c){
        return c.getSharedPreferences(PREF,Context.MODE_PRIVATE).getBoolean("favoritesFirst",true);
    }
    static void chooseDefault(BrowseActivity a){
        new android.app.AlertDialog.Builder(a).setTitle("Default page on launch")
            .setSingleChoiceItems(new String[]{"Favorites","Dashboard"},favoritesFirst(a)?0:1,(d,i)->{
                a.getSharedPreferences(PREF,Context.MODE_PRIVATE).edit().putBoolean("favoritesFirst",i==0).apply();
                d.dismiss();
                android.widget.Toast.makeText(a,"Saved for next launch",android.widget.Toast.LENGTH_SHORT).show();
            }).setNegativeButton("Cancel",null).show();
    }
}
