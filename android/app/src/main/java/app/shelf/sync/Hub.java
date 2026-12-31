package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.webkit.CookieManager;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

/**
 * The hub as this app shows it: its addresses, its menu, and small requests made as the web
 * view's own sign-in (its cookie). The phone's other sign-in, the token that clipboard sync uses,
 * is good for less and stays out of here: it never reaches a page, and never becomes a sign-in.
 */
final class Hub {
    private Hub() {}

    /** One line of the hub's menu. */
    static final class Item {
        String id, name, path, state = "";
        /** Apps get a web view of their own; the hub's own pages share one, by their #/name. */
        String key() { return path.isEmpty() ? "#/" + id : "app:" + id; }
    }

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("hubapp", Context.MODE_PRIVATE); }

    // ---------- addresses ----------

    /**
     * The addresses to open the hub at, the usual one first. Empty without a hub. Until they're
     * set under Hub addresses, they're the ones the app's other parts use: clipboard sync, a Shelf
     * server behind the hub, and the address at home for unlocking the server.
     */
    static List<String> addresses(Context c) {
        List<String> all = new ArrayList<>(), out = new ArrayList<>();
        all.add(sp(c).getString("url", ""));
        if (all.get(0).isEmpty()) {
            all.add(ClipClient.hub(c));
            for (Prefs.Server s : Prefs.servers(c)) if (s.url.contains("/app/")) all.add(ClipClient.hubFromShelf(s.url));
            all.sort((x, y) -> Boolean.compare(y.startsWith("https://"), x.startsWith("https://"))); // https first, else as they come
        }
        all.add(Unlocker.alt(c));
        List<String> seen = new ArrayList<>();
        for (String u : all) {
            String o = HubUrl.origin(u);
            if (o == null || seen.contains(o)) continue;
            seen.add(o);
            out.add(u);
        }
        return out;
    }

    static String usual(Context c) { List<String> a = addresses(c); return a.isEmpty() ? "" : a.get(0); }

    static void saveAddresses(Context c, String usual, String home) {
        sp(c).edit().putString("url", usual).apply();
        Unlocker.sp(c).edit().putString("unlockAlt", home).apply();
        AllShortcutsWidget.refresh(c);
    }

    /** Whether a saved Shelf server is this hub's own Shelf, which is in the hub's menu already. */
    static boolean isHubShelf(Context c, Prefs.Server s) {
        for (String a : addresses(c)) if (HubUrl.inside(a, s.url) && HubUrl.path(s.url).startsWith("/app/shelf")) return true;
        return false;
    }

    // ---------- requests as the web view ----------

    /** The hub has no such page: it's older than this app, or it isn't a hub. */
    static final class Missing extends IOException { Missing(String s) { super(s); } }

    static JSONObject call(String base, String method, String path, JSONObject body) throws IOException {
        HttpURLConnection con = (HttpURLConnection) new URL(base + path).openConnection();
        try {
            con.setRequestMethod(method);
            con.setInstanceFollowRedirects(false); // the cookie goes to this address only
            con.setConnectTimeout(6_000);
            con.setReadTimeout(15_000);
            con.setRequestProperty("X-S71", "1");
            String cookie = CookieManager.getInstance().getCookie(base);
            if (cookie != null) con.setRequestProperty("Cookie", cookie);
            if (body != null) {
                byte[] b = body.toString().getBytes(StandardCharsets.UTF_8);
                con.setDoOutput(true);
                con.setRequestProperty("Content-Type", "application/json");
                con.setFixedLengthStreamingMode(b.length);
                try (OutputStream o = con.getOutputStream()) { o.write(b); }
            }
            int st = con.getResponseCode();
            if (st == 401) throw new ClipClient.SignedOut();
            InputStream in = st >= 400 ? con.getErrorStream() : con.getInputStream();
            JSONObject out;
            try { out = new JSONObject(in == null ? "{}" : new String(ClipClient.readAll(in, 4 << 20), StandardCharsets.UTF_8)); }
            catch (org.json.JSONException e) { throw st == 404 ? new Missing("This address is not a RaidPilot hub, or the hub is too old for this app") : new IOException("This address is not a RaidPilot hub"); }
            if (st != 200) throw new IOException(out.optString("error", "The hub answered HTTP " + st));
            return out;
        } finally {
            con.disconnect();
        }
    }

    /** Checks that the hub answers at this address. */
    static void check(String base) throws IOException {
        if (!call(base, "GET", "/api/config", null).has("ways")) throw new IOException("This address is not a RaidPilot hub, or the hub is too old for this app");
    }

    /** Signs the web view out: on the hub, then here. */
    static void signOut(String base) {
        try { call(base, "POST", "/api/logout", null); } catch (Exception ignored) { } // gone already, or offline: forget it here anyway
        CookieManager cm = CookieManager.getInstance();
        cm.setCookie(base, "s71_session=; Max-Age=0; path=/");
        cm.flush();
    }

    // ---------- the menu, kept for the next start ----------

    static boolean saveMe(Context c, JSONObject me) {
        try {
            JSONArray menu = me.optJSONArray("menu"), visible = new JSONArray();
            for(int i=0; menu!=null && i<menu.length(); i++) {
                JSONObject item=menu.optJSONObject(i);
                if(item!=null && !RetiredPartScan.key(item.optString("id")) && !RetiredPartScan.key(item.optString("path"))) visible.put(item);
            }
            JSONObject keep = new JSONObject().put("user", me.optString("user")).put("menu", menu==null ? null : visible)
                    .put("menuMode", me.optJSONObject("menuMode"))
                    .put("person",me.optBoolean("person"))
                    .put("clipAllowed",me.optJSONObject("clip")!=null && me.optJSONObject("clip").optBoolean("enabled"))
                    .put("assistant", me.optJSONObject("assistant") != null && me.optJSONObject("assistant").optBoolean("on"));
            JSONObject st = new JSONObject();
            JSONArray apps = me.optJSONArray("apps");
            for (int i = 0; apps != null && i < apps.length(); i++) {
                JSONObject app=apps.getJSONObject(i);
                if (!RetiredPartScan.key(app.optString("id"))) st.put(app.optString("id"),app.optString("state"));
            }
            String fresh=keep.put("state",st).toString();
            boolean changed=!fresh.equals(sp(c).getString("me",""));
            sp(c).edit().putString("me",fresh).apply();
            if(changed) AllShortcutsWidget.refresh(c);
            return true;
        } catch (org.json.JSONException ignored) { return false; }
    }

    /** The new order shows at once; the hub's own answer follows. */
    static void saveOrder(Context c, List<Item> order) {
        try {
            JSONArray a = new JSONArray();
            for (Item it : order) a.put(new JSONObject().put("id", it.id).put("name", it.name).put("path", it.path));
            sp(c).edit().putString("me", me(c).put("menu", a).toString()).apply();
        } catch (org.json.JSONException ignored) { }
    }

    static JSONObject me(Context c) {
        try { return new JSONObject(sp(c).getString("me", "{}")); } catch (org.json.JSONException e) { return new JSONObject(); }
    }

    // Compatibility with an older hub defaults to the owner's existing local choice.
    static boolean capability(Context c,String name) {
        if (RetiredPartScan.key(name)) return false;
        JSONObject mode=me(c).optJSONObject("menuMode");
        JSONArray hidden=mode==null?null:mode.optJSONArray("hidden");
        for(int i=0;hidden!=null && i<hidden.length();i++)
            if(name.equals(hidden.optString(i))) return false;
        return true;
    }

    static List<Item> menu(Context c) {
        List<Item> out = new ArrayList<>();
        JSONObject me = me(c), st = me.optJSONObject("state");
        JSONArray a = me.optJSONArray("menu");
        for (int i = 0; a != null && i < a.length(); i++) {
            JSONObject j = a.optJSONObject(i);
            if (j == null || !j.optString("id").matches("[a-z0-9_-]{1,40}")) continue;
            Item it = new Item();
            it.id = j.optString("id");
            // Older phone menus can include Search as an app. It now has a fixed spot above Dashboard.
            if (it.id.equals("search") || RetiredPartScan.key(it.id)) continue;
            it.name = it.id.equals("browser") ? "Sandboxed Browser" : j.optString("name").isEmpty() ? it.id : j.optString("name");
            it.path = j.optString("path");
            if (RetiredPartScan.key(it.path)) continue;
            if (!it.path.isEmpty() && !it.path.startsWith("/app/")) continue;
            if (st != null) it.state = st.optString(it.id);
            out.add(it);
        }
        return out;
    }

    /** The hub's icon for a menu entry; an app newer than this one gets the plain square. */
    static int icon(Context c, String id) {
        int brand = BrandIcons.forService(id);
        if (brand != 0) return brand;
        int r = c.getResources().getIdentifier("hub_" + id.replace('-', '_'), "drawable", c.getPackageName());
        return r == 0 ? R.drawable.hub_app : r;
    }

    // ---------- shortcuts on the app's icon ----------

    /** Counts an opened app and keeps the four most used as shortcuts (hold the app's icon). */
    static void used(Context c, String key) {
        RetiredPartScan.disablePins(c);
        if (RetiredPartScan.key(key)) return;
        List<Item> all = menu(c);
        SharedPreferences sp = sp(c);
        if (key != null) sp.edit().putInt("n:" + key, sp.getInt("n:" + key, 0) + 1).apply();
        all.sort((x, y) -> sp.getInt("n:" + y.key(), 0) - sp.getInt("n:" + x.key(), 0)); // ties keep the menu's order
        List<ShortcutInfo> list = new ArrayList<>();
        StringBuilder sig = new StringBuilder("brand-icons-v1\n"); // another word here draws every icon again
        int limit = 4;
        try {
            limit = c.getSystemService(ShortcutManager.class).getMaxShortcutCountPerActivity();
        } catch (RuntimeException ignored) { }
        if (QrScanner.enabled(c) && limit > 0) {
            sig.append(Go.QR.key).append('\n');
            list.add(Go.info(c, Go.QR, 0));
        }
        int apps = Math.min(4, Math.max(0, limit - list.size()));
        for (Item it : all.subList(0, Math.min(apps, all.size()))) {
            Go.Target t = Go.of(c, it);
            sig.append(t.key).append(t.name).append('\n');
            list.add(Go.info(c, t, list.size()));
        }
        if (sig.toString().equals(sp.getString("shortcuts", ""))) return;
        try {
            if (c.getSystemService(ShortcutManager.class).setDynamicShortcuts(list)) sp.edit().putString("shortcuts", sig.toString()).apply();
        } catch (Exception ignored) { } // some launchers have none
    }

    /** Forgets the menu and its shortcuts: signed out, or another hub. The ones on the home screen stay, and ask to sign in. */
    static void forget(Context c) {
        sp(c).edit().remove("me").remove("shortcuts").apply();
        used(c, null); // Keep the local scanner available after sign-out.
        Widgets.forget(c);
    }
}
