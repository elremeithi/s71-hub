package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.net.ConnectivityManager;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.HashSet;
import java.util.Set;

/**
 * The hub's list of places, kept on this phone, so it's there without a connection: the list in
 * places.json, and the files of the places in a folder of their own, by their number.
 */
final class PlaceList {
    private PlaceList() { }

    static final int MOST = 50 << 20;
    /** Files that come along by themselves, on Wi-Fi: up to so much for each, and in all. */
    private static final long EACH = 10 << 20, ALL = 200 << 20;

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("places", Context.MODE_PRIVATE); }

    private static File file(Context c) { return new File(c.getFilesDir(), "places.json"); }

    static File folder(Context c) { return new File(c.getFilesDir(), "places"); }

    /** A file of a place on this phone. Its number is the hub's, and nothing else is taken for one. */
    static File kept(Context c, String id) throws IOException {
        if (!id.matches("[0-9a-f]{12}")) throw new IOException("not a file of a place");
        return new File(folder(c), id);
    }

    /** What this phone has: {"rev": …, "places": […]}. */
    static synchronized JSONObject read(Context c) {
        try (FileInputStream in = new FileInputStream(file(c))) {
            JSONObject o = new JSONObject(new String(ClipClient.readAll(in, 64 << 20), StandardCharsets.UTF_8));
            if (o.optJSONArray("places") != null && o.optString("hub").equals(ClipClient.hub(c))) return o;
        } catch (Exception ignored) { }
        try { return new JSONObject().put("rev", 0).put("places", new JSONArray()); } catch (JSONException e) { throw new IllegalStateException(e); }
    }

    static JSONObject find(Context c, String id) {
        JSONArray l = read(c).optJSONArray("places");
        for (int i = 0; l != null && i < l.length(); i++) if (id.equals(l.optJSONObject(i).optString("id"))) return l.optJSONObject(i);
        return null;
    }

    /** Asks the hub for a newer list; true when there was one. Not on the main thread. */
    static boolean refresh(Context c) throws IOException, JSONException {
        JSONObject had = read(c), got = ClipClient.of(c).places(had.optLong("rev"));
        sp(c).edit().putLong("at", System.currentTimeMillis()).apply();
        if (got.optBoolean("same")) { fetch(c, had.optJSONArray("places")); return false; }
        if (got.optJSONArray("places") == null) throw new IOException("the hub sent no list");
        got.put("hub", ClipClient.hub(c));
        synchronized (PlaceList.class) {
            File f = file(c), t = new File(f.getPath() + ".new");
            try (FileOutputStream o = new FileOutputStream(t)) {
                o.write(got.toString().getBytes(StandardCharsets.UTF_8));
                o.getFD().sync();
            }
            if (!t.renameTo(f)) throw new IOException("the list can't be kept on this phone");
        }
        fetch(c, got.optJSONArray("places"));
        return true;
    }

    /** Brings the files along on Wi-Fi, and drops the ones that are gone from the list. */
    private static void fetch(Context c, JSONArray places) {
        Set<String> want = new HashSet<>();
        long sum = 0;
        ConnectivityManager cm = c.getSystemService(ConnectivityManager.class);
        boolean free = cm != null && !cm.isActiveNetworkMetered();
        for (int i = 0; i < places.length(); i++) {
            JSONObject p = places.optJSONObject(i);
            JSONArray fs = p.optJSONArray("files");
            for (int j = 0; fs != null && j < fs.length(); j++) {
                JSONObject f = fs.optJSONObject(j);
                String id = f.optString("id");
                long size = f.optLong("size");
                want.add(id);
                try {
                    File k = kept(c, id);
                    if (k.length() == size && size > 0) { sum += size; continue; }
                    if (free && size <= EACH && (sum += size) <= ALL) get(c, p.optString("id"), id);
                } catch (IOException ignored) { }
            }
        }
        File[] all = folder(c).listFiles();
        if (all != null) for (File f : all) if (!want.contains(f.getName())) f.delete();
    }

    /** One file, fetched if it isn't here yet. */
    static File get(Context c, String place, String id) throws IOException {
        File k = kept(c, id), part = new File(k.getPath() + ".part");
        if (k.exists()) return k;
        folder(c).mkdirs();
        try {
            ClipClient.of(c).placeFile(place, id, part);
            if (!part.renameTo(k)) throw new IOException("the file can't be kept on this phone");
        } finally {
            part.delete();
        }
        return k;
    }
}
