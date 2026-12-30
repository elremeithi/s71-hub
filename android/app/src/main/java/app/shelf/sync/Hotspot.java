package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.os.Build;
import android.os.SystemClock;
import android.provider.Settings;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Keeps this phone on a hotspot, such as an iPhone's: when the connection drops it looks for the
 * hotspot at once and then every few minutes or hours, as chosen, and joins it when it's there.
 * There can be several names; the ones that are ticked are tried from the top. An iPhone lets go
 * of a phone that sends nothing for 90 seconds, so while it's connected a few bytes go out now and
 * then (HotspotService). It's all done through Shizuku, with networks the phone knows already.
 */
final class Hotspot {
    private Hotspot() { }

    static final String TAG = "ShelfHotspot";
    /** The choices for how often, and for how long; 0 is until it's switched off. In minutes. */
    static final int[] EVERY = {1, 2, 5, 10, 15, 30, 60, 120, 240, 360, 720}, LASTS = {0, 60, 120, 240, 480, 720, 1440};
    static final int USUAL = 5, LONGEST = 24 * 60;

    // ---------- what's chosen ----------

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("hotspot", Context.MODE_PRIVATE); }

    static boolean on(Context c) { return sp(c).getBoolean("on", false); }

    static int every(Context c) { return Math.max(1, Math.min(LONGEST, sp(c).getInt("every", USUAL))); }

    static int lasts(Context c) { return Math.max(0, sp(c).getInt("lasts", 0)); }

    /** When it switches itself off, or 0. */
    static long until(Context c) { return sp(c).getLong("until", 0); }

    /** Whether it leaves another Wi-Fi for the hotspot. */
    static boolean leaves(Context c) { return sp(c).getBoolean("leaves", false); }

    static final class Name {
        final String ssid;
        final boolean use;
        Name(String ssid, boolean use) { this.ssid = ssid; this.use = use; }
    }

    static List<Name> names(Context c) { return read(sp(c).getString("names", "[]")); }

    static List<Name> read(String json) {
        List<Name> l = new ArrayList<>();
        try {
            JSONArray a = new JSONArray(json);
            for (int i = 0; i < a.length(); i++) l.add(new Name(a.getJSONObject(i).getString("ssid"), a.getJSONObject(i).optBoolean("use", true)));
        } catch (JSONException ignored) { }
        return l;
    }

    static String write(List<Name> l) {
        JSONArray a = new JSONArray();
        try {
            for (Name n : l) a.put(new JSONObject().put("ssid", n.ssid).put("use", n.use));
        } catch (JSONException ignored) { }
        return a.toString();
    }

    private static void keep(Context c, List<Name> l) { sp(c).edit().putString("names", write(l)).commit(); }

    /** The names to try, from the top. */
    static List<String> wanted(Context c) {
        List<String> l = new ArrayList<>();
        for (Name n : names(c)) if (n.use) l.add(n.ssid);
        return l;
    }

    private static List<String> unticked(Context c) {
        List<String> l = new ArrayList<>();
        for (Name n : names(c)) if (!n.use) l.add(n.ssid);
        return l;
    }

    static final int ADDED = 0, THERE = 1, EMPTY = 2, LONG = 3;

    static int add(Context c, String ssid) {
        ssid = ssid.trim();
        if (ssid.isEmpty()) return EMPTY;
        if (ssid.getBytes(java.nio.charset.StandardCharsets.UTF_8).length > 32) return LONG; // no Wi-Fi name is longer
        List<Name> l = names(c);
        for (Name n : l) if (same(n.ssid, ssid)) return THERE;
        l.add(new Name(ssid, true));
        keep(c, l);
        changed(c);
        return ADDED;
    }

    static void use(Context c, String ssid, boolean use) {
        List<Name> l = names(c);
        l.replaceAll(n -> n.ssid.equals(ssid) ? new Name(ssid, use) : n);
        keep(c, l);
        changed(c);
    }

    static void first(Context c, String ssid) {
        List<Name> l = names(c);
        for (int i = 1; i < l.size(); i++) if (l.get(i).ssid.equals(ssid)) { l.add(0, l.remove(i)); break; }
        keep(c, l);
        changed(c);
    }

    static void remove(Context c, String ssid) {
        List<Name> l = names(c);
        l.removeIf(n -> n.ssid.equals(ssid));
        keep(c, l);
        changed(c);
    }

    static void set(Context c, boolean on) {
        SharedPreferences.Editor e = sp(c).edit().putBoolean("on", on).remove("why");
        e.putLong("until", on && lasts(c) > 0 ? System.currentTimeMillis() + lasts(c) * 60_000L : 0).commit();
        changed(c);
    }

    static void setEvery(Context c, int minutes) {
        sp(c).edit().putInt("every", Math.max(1, Math.min(LONGEST, minutes))).commit();
        changed(c);
    }

    static void setLasts(Context c, int minutes) {
        sp(c).edit().putInt("lasts", minutes).putLong("until", on(c) && minutes > 0 ? System.currentTimeMillis() + minutes * 60_000L : 0).commit();
        changed(c);
    }

    static void setLeaves(Context c, boolean leaves) {
        sp(c).edit().putBoolean("leaves", leaves).commit();
        changed(c);
    }

    private static void changed(Context c) { HotspotService.sync(c); }

    /** "5 minutes", "1 hour", "1 hour 30 minutes". */
    static String time(int minutes) {
        int h = minutes / 60, m = minutes % 60;
        String hs = h == 0 ? "" : h == 1 ? "1 hour" : h + " hours", ms = m == 0 ? "" : m == 1 ? "1 minute" : m + " minutes";
        return hs.isEmpty() ? ms.isEmpty() ? "0 minutes" : ms : ms.isEmpty() ? hs : hs + " " + ms;
    }

    static String everySays(int minutes) { return minutes == 1 ? "Every minute" : minutes == 60 ? "Every hour" : "Every " + time(minutes); }

    static String lastsSays(int minutes) { return minutes == 0 ? "Until I switch it off" : "For " + time(minutes); }

    // ---------- what Android answers ----------

    /** An iPhone writes "Example’s iPhone" with a curly apostrophe, which nobody types. */
    static boolean same(String a, String b) { return plain(a).equals(plain(b)); }

    private static String plain(String s) { return s.trim().replace('\u2019', '\'').replace('\u2018', '\'').replace('\u00a0', ' '); }

    /** The network this phone is on, "" for none, null when Wi-Fi is off. */
    static String connected(String status) {
        if (status.contains("Wifi is disabled")) return null;
        Matcher m = Pattern.compile("(?m)^Wifi is connected to (.*)$").matcher(status);
        return m.find() ? bare(m.group(1).trim()) : "";
    }

    private static String bare(String s) { return s.length() >= 2 && s.startsWith("\"") && s.endsWith("\"") ? s.substring(1, s.length() - 1) : s; }

    /** The networks this phone knows: name and number. "0            Example Phone                    wpa2-psk^" */
    static Map<String, Integer> known(String list) {
        Map<String, Integer> out = new java.util.LinkedHashMap<>();
        Pattern p = Pattern.compile("^(\\d+)\\s+(\\S.*?)\\s+(\\S+)\\s*$");
        for (String l : list.split("\n")) {
            Matcher m = p.matcher(l);
            if (m.find()) out.putIfAbsent(bare(m.group(2)), Integer.parseInt(m.group(1)));
        }
        return out;
    }

    /** The networks around, with how long ago each was seen, in seconds. */
    static Map<String, Double> around(String list) {
        Map<String, Double> out = new HashMap<>();
        // BSSID, frequency, signal (with one part for each antenna), age, name, what it can do
        Pattern p = Pattern.compile("^\\s*(?:[0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}\\s+\\d+\\s+-?\\d+(?:\\(.*?\\))?\\s+(\\S+)\\s{1,4}(.*?)(?:\\s{2,}\\[\\S*)?\\s*$");
        for (String l : list.split("\n")) {
            Matcher m = p.matcher(l);
            if (!m.find() || m.group(2).trim().isEmpty()) continue;
            double age;
            try { age = Double.parseDouble(m.group(1).replace(">", "")); } catch (NumberFormatException e) { age = 1000; }
            out.merge(m.group(2).trim(), age, Math::min);
        }
        return out;
    }

    private static String find(Iterable<String> in, String name) {
        for (String s : in) if (same(s, name)) return s;
        return null;
    }

    // ---------- one try ----------

    enum End { LOCATION, CONNECTED, OTHER_WIFI, NOT_THERE, UNKNOWN, FAILED, AIRPLANE, NO_NAMES, NO_SHIZUKU, OLD }

    static final class Result {
        final End end;
        final String name; // the hotspot, or the other Wi-Fi
        Result(End end, String name) { this.end = end; this.name = name == null ? "" : name; }
    }

    /** What a try needs of the phone; a test brings its own. */
    interface Phone extends Awake.Shell {
        void sleep(long ms) throws InterruptedException;
        String join(int id) throws Exception;
    }

    /** Looks where the phone is, and joins the first of the names that's around. Takes up to a minute. */
    static Result attempt(Phone p, List<String> names, List<String> unticked, boolean leaves, boolean onlyLook) throws Exception {
        if (names.isEmpty()) return new Result(End.NO_NAMES, "");
        String now = connected(p.run("cmd wifi status"));
        if (now != null && find(names, now) != null) return new Result(End.CONNECTED, now);
        // From one of your hotspots to another it goes in any case: that's what the ticks are for.
        if (now != null && !now.isEmpty() && !leaves && find(unticked, now) == null) return new Result(End.OTHER_WIFI, now);
        if (onlyLook) return new Result(End.NOT_THERE, "");
        if (now == null) {
            p.run("cmd wifi set-wifi-enabled enabled");
            p.sleep(4000);
        }
        // Look around twice: a hotspot that has just woken up is easily missed.
        Map<String, Integer> known = known(p.run("cmd wifi list-networks"));
        List<String> seen = new ArrayList<>();
        for (int look = 0; look < 2 && seen.isEmpty(); look++) {
            p.run("cmd wifi start-scan");
            p.sleep(5000);
            Map<String, Double> around = around(p.run("cmd wifi list-scan-results"));
            for (String n : names) {
                String s = find(around.keySet(), n);
                if (s != null && around.get(s) < 30) seen.add(s);
            }
        }
        String strange = "", stuck = "";
        for (String s : seen) {
            String k = find(known.keySet(), s);
            if (k == null) { strange = s; continue; }
            if (waits(p, names, 0)) break; // Android was quicker
            p.join(known.get(k));
            if (waits(p, names, 6)) return new Result(End.CONNECTED, s);
            stuck = s;
        }
        if (!stuck.isEmpty()) {
            // Android gives up on a network for a while after a few failures. Wi-Fi off and on makes it forget that.
            if (now == null || now.isEmpty()) {
                p.run("cmd wifi set-wifi-enabled disabled");
                p.sleep(2000);
                p.run("cmd wifi set-wifi-enabled enabled");
                p.sleep(3000);
                Integer id = known.get(find(known.keySet(), stuck));
                if (id != null) p.join(id);
                if (waits(p, names, 6)) return new Result(End.CONNECTED, stuck);
            }
            return new Result(End.FAILED, stuck);
        }
        // Android may have joined it by itself in the meantime.
        now = connected(p.run("cmd wifi status"));
        if (now != null && find(names, now) != null) return new Result(End.CONNECTED, now);
        if (!strange.isEmpty()) return new Result(End.UNKNOWN, strange);
        return now != null && !now.isEmpty() ? new Result(End.OTHER_WIFI, now) : new Result(End.NOT_THERE, "");
    }

    private static boolean waits(Phone p, List<String> names, int times) throws Exception {
        for (int i = 0; ; i++) {
            String now = connected(p.run("cmd wifi status"));
            if (now != null && find(names, now) != null) return true;
            if (i >= times) return false;
            p.sleep(2500);
        }
    }

    // ---------- on this phone ----------

    static Phone phone(Context c) {
        return new Phone() {
            @Override public String run(String cmd) throws Exception { return Awake.shell(cmd); }
            @Override public void sleep(long ms) { SystemClock.sleep(ms); }
            @Override public String join(int id) throws Exception {
                String said = Awake.shell("CLASSPATH='" + c.getPackageCodePath() + "' app_process /system/bin " + WifiJoin.class.getName() + " " + id).trim();
                Log.i(TAG, "join: " + said);
                return said;
            }
        };
    }

    /** One try on this phone. Never two at once. */
    static synchronized Result attempt(Context c, boolean onlyLook) {
        Result r;
        if (Build.VERSION.SDK_INT < 30) r = new Result(End.OLD, "");
        else if (!ClipWatch.shizukuAllowed()) r = new Result(End.NO_SHIZUKU, "");
        else if (Settings.Global.getInt(c.getContentResolver(), Settings.Global.AIRPLANE_MODE_ON, 0) != 0 && !wifiOn(c)) r = new Result(End.AIRPLANE, "");
        else {
            try {
                Phone base=phone(c);
                if (WifiPlaceService.enabled(c,"map")) {
                    String ssid=connected(base.run("cmd wifi status"));
                    return ssid!=null && wanted(c).contains(ssid) && WifiPlaceService.permits(c,ssid)
                            ? new Result(End.CONNECTED,ssid) : new Result(End.LOCATION,"");
                }
                if(!WifiPlaceService.permits(c,null)) return new Result(End.LOCATION,"");
                Phone guarded=new Phone(){
                    public String run(String cmd) throws Exception {
                        if(!WifiPlaceService.permits(c,null) ||
                                (cmd.startsWith("cmd wifi set-wifi-enabled") && WifiPlaceService.managed(c)))
                            throw new InterruptedException();
                        return base.run(cmd);
                    }
                    public String join(int id) throws Exception {
                        if(!WifiPlaceService.permits(c,null) || !on(c)) throw new InterruptedException();
                        return base.join(id);
                    }
                    public void sleep(long ms) throws InterruptedException {base.sleep(ms);}
                };
                r = attempt(guarded, wanted(c), unticked(c), leaves(c), onlyLook);
            } catch (Exception e) {
                Log.w(TAG, "try: " + e);
                r = new Result(End.FAILED, "");
            }
        }
        Log.i(TAG, "try: " + r.end + (onlyLook ? " (only looked)" : ""));
        return r;
    }

    private static boolean wifiOn(Context c) {
        android.net.wifi.WifiManager w = c.getSystemService(android.net.wifi.WifiManager.class);
        return w != null && w.isWifiEnabled();
    }

    /** What the last look or try found, in words. */
    static String says(Result r) {
        switch (r.end) {
            case LOCATION: return "Waiting for location rules or mapped Wi-Fi";
            case CONNECTED: return "Connected to " + r.name;
            case OTHER_WIFI: return "On another Wi-Fi (" + r.name + ")";
            case NOT_THERE: return "Not connected: the hotspot isn't in reach, or the iPhone doesn't show it now";
            case UNKNOWN: return r.name + " is there, but this phone doesn't know its password yet: join it once in the Wi-Fi settings";
            case FAILED: return r.name.isEmpty() ? "Android didn't answer" : r.name + " is there, but it didn't let this phone in";
            case AIRPLANE: return "Waiting: the phone is in airplane mode";
            case NO_NAMES: return "Add the hotspot's name";
            case NO_SHIZUKU: return "Waiting for Shizuku: start it, and allow RaidPilot";
            default: return "It needs Android 11 or later";
        }
    }

    static String clock(Context c, long t) { return android.text.format.DateFormat.getTimeFormat(c).format(new java.util.Date(t)); }
}
