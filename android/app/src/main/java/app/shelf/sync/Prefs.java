package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.net.Uri;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;

/**
 * The saved Shelf servers and which one is open. Stored in the app's private
 * storage, which other apps cannot read. Each sync folder belongs to one
 * server, so switching servers in the browser does not move any sync.
 */
public final class Prefs {
    private Prefs() {}

    public static final class Server {
        public long id;
        public String name = "", url = "", user = "", pass = "", token = "";

        /** The name to show: the one given, or the server's host name. */
        public String label() {
            if (!name.isEmpty()) return name;
            String h = Uri.parse(url).getHost();
            return h == null || h.isEmpty() ? url : h;
        }

        JSONObject json() throws Exception {
            return new JSONObject().put("id", id).put("name", name).put("url", url).put("user", user).put("pass", pass).put("token", token);
        }

        static Server of(JSONObject j) {
            Server s = new Server();
            s.id = j.optLong("id");
            s.name = j.optString("name");
            s.url = j.optString("url");
            s.user = j.optString("user");
            s.pass = j.optString("pass");
            s.token = j.optString("token");
            return s;
        }
    }

    private static SharedPreferences sp(Context c) { return c.getSharedPreferences("server", Context.MODE_PRIVATE); }

    /** Turns the single server of app versions before 1.6 into the first saved server (id 1). */
    private static synchronized void migrate(Context c) {
        SharedPreferences p = sp(c);
        if (p.contains("servers")) return;
        JSONArray list = new JSONArray();
        long current = 0;
        if (!p.getString("url", "").isEmpty()) {
            Server s = new Server();
            s.id = 1;
            s.url = p.getString("url", "");
            s.user = p.getString("user", "");
            s.pass = p.getString("pass", "");
            s.token = p.getString("token", "");
            try { list.put(s.json()); } catch (Exception ignored) {}
            current = 1;
        }
        p.edit().putString("servers", list.toString()).putLong("current", current).putLong("next", 2)
                .remove("url").remove("user").remove("pass").remove("token").apply();
    }

    public static synchronized List<Server> servers(Context c) {
        migrate(c);
        List<Server> out = new ArrayList<>();
        try {
            JSONArray a = new JSONArray(sp(c).getString("servers", "[]"));
            for (int i = 0; i < a.length(); i++) out.add(Server.of(a.getJSONObject(i)));
        } catch (Exception ignored) {}
        return out;
    }

    private static void store(Context c, List<Server> list) {
        JSONArray a = new JSONArray();
        for (Server s : list) try { a.put(s.json()); } catch (Exception ignored) {}
        sp(c).edit().putString("servers", a.toString()).apply();
    }

    public static Server server(Context c, long id) {
        for (Server s : servers(c)) if (s.id == id) return s;
        return null;
    }

    /** The server open in the browser, or null when none is set up. */
    public static Server current(Context c) {
        migrate(c);
        Server s = server(c, sp(c).getLong("current", 0));
        if (s == null) {
            List<Server> all = servers(c);
            if (!all.isEmpty()) { s = all.get(0); setCurrent(c, s.id); }
        }
        return s;
    }

    public static void setCurrent(Context c, long id) { sp(c).edit().putLong("current", id).apply(); }

    public static boolean configured(Context c) { return current(c) != null; }

    public static String url(Context c) { Server s = current(c); return s == null ? "" : s.url; }

    public static String user(Context c) { Server s = current(c); return s == null ? "" : s.user; }

    /** Adds the server (id 0) or updates it, and returns its id. */
    public static synchronized long save(Context c, Server s) {
        List<Server> all = servers(c);
        if (s.id == 0) {
            long next = Math.max(sp(c).getLong("next", 2), 1);
            for (Server o : all) next = Math.max(next, o.id + 1);
            s.id = next;
            all.add(s);
            sp(c).edit().putLong("next", next + 1).apply();
        } else {
            for (int i = 0; i < all.size(); i++) if (all.get(i).id == s.id) all.set(i, s);
        }
        store(c, all);
        AllShortcutsWidget.refresh(c);
        return s.id;
    }

    public static synchronized void remove(Context c, long id) {
        List<Server> all = servers(c);
        all.removeIf(s -> s.id == id);
        store(c, all);
        if (sp(c).getLong("current", 0) == id) setCurrent(c, all.isEmpty() ? 0 : all.get(0).id);
        AllShortcutsWidget.refresh(c);
    }

    private static synchronized void saveToken(Context c, long id, String token) {
        List<Server> all = servers(c);
        for (Server s : all) if (s.id == id) s.token = token == null ? "" : token;
        store(c, all);
    }

    /** A client for the server open in the browser. */
    public static ShelfClient client(Context c) {
        Server s = current(c);
        return client(c, s == null ? 0 : s.id);
    }

    /** A client for one saved server (an empty one if it was removed). */
    public static ShelfClient client(Context c, long id) {
        Server s = server(c, id);
        if (s == null) s = new Server();
        ShelfClient client = new ShelfClient(s.url, s.user, s.pass, s.token);
        Context app = c.getApplicationContext();
        long sid = s.id;
        client.setTokenListener(t -> saveToken(app, sid, t));
        return client;
    }
}
