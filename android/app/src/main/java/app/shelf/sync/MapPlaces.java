package app.shelf.sync;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URL;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Places other map apps know, for the hub's Timeline to name stays with: one shared as text and a
 * link (Google Maps, Vela Maps, Waze, Organic Maps, OsmAnd, OpenStreetMap, geo:), or a file of saved
 * places (Vela's own two, GPX, KML, GeoJSON).
 */
final class MapPlaces {
    /** A name and where it is; lat is NaN while only the name is known. */
    static final class Place {
        final String name;
        final double lat, lon;
        final boolean sure; // whether the name is only that: Waze's comes in a sentence, in the phone's language
        Place(String name, double lat, double lon) { this(name, lat, lon, true); }
        Place(String name, double lat, double lon, boolean sure) { this.name = name; this.lat = lat; this.lon = lon; this.sure = sure; }
        boolean located() { return !Double.isNaN(lat); }
        @Override public String toString() { return name + " " + lat + "," + lon; }
    }

    static final int MOST = 5000; // the hub takes no more at once

    private MapPlaces() { }

    private static final String N = "(-?\\d{1,3}\\.\\d+)";
    private static final Pattern URL_IN = Pattern.compile("(?:https?|geo):[^\\s<>\"']+", Pattern.CASE_INSENSITIVE);
    private static final Pattern[] POINT = {
            Pattern.compile("!3d" + N + "!4d" + N),                                   // Google Maps: the place itself
            Pattern.compile("[?&](?:q|query|ll|latlng|destination|daddr|center)=[^&#]*?" + N + "\\s*,\\s*" + N), // before @, the middle of the screen
            Pattern.compile("[?&]to=ll\\." + N + "\\s*,\\s*" + N),                      // Waze's map on the web
            Pattern.compile("[?&]mlat=" + N + "&mlon=" + N),                          // OpenStreetMap
            Pattern.compile("^geo:" + N + "," + N),
            Pattern.compile("@" + N + "," + N),
    };

    /** The address of a map's place in a shared text, or null. */
    static String link(String text) {
        if (text == null) return null;
        Matcher m = URL_IN.matcher(text);
        while (m.find()) if (isMap(m.group())) return m.group();
        return null;
    }

    static boolean isMap(String url) {
        if (url.toLowerCase(Locale.ROOT).startsWith("geo:")) return true;
        String h, p;
        try { URI u = URI.create(url.replaceAll("[^\\x21-\\x7e]|[|\\\\^`{}\\[\\]]", "_")); h = u.getHost(); p = u.getPath(); } catch (Exception e) { return false; }
        if (h == null) return false;
        h = h.toLowerCase(Locale.ROOT);
        if (p == null) p = "";
        return google(h) && (h.startsWith("maps.") || p.startsWith("/maps")) || h.equals("goo.gl") && p.startsWith("/maps")
                || h.equals("omaps.app") || h.equals("ge0.me") || h.equals("comaps.at") || h.equals("www.openstreetmap.org") || h.equals("openstreetmap.org") || h.equals("osmand.net") && p.startsWith("/map")
                || waze(h) && p.matches("/(?:[\\w-]+/)?(?:ul|live-?map|location)\\b.*");
    }

    private static boolean waze(String host) { return host.equals("waze.com") || host.endsWith(".waze.com"); }

    private static final Pattern WAZE = Pattern.compile("https?://(?:[\\w-]+\\.)?waze\\.com/ul/h([0-9b-hjkmnp-z]{5,12})(?![\\w])");

    /** Waze's short code is a geohash: five bits a letter, longitude and latitude in turn. */
    private static double[] geohash(String code) {
        double[] lat = {-90, 90}, lon = {-180, 180};
        boolean east = true;
        for (char ch : code.toCharArray()) {
            int c = "0123456789bcdefghjkmnpqrstuvwxyz".indexOf(ch);
            for (int bit = 16; bit > 0; bit >>= 1, east = !east) {
                double[] r = east ? lon : lat;
                r[(c & bit) != 0 ? 0 : 1] = (r[0] + r[1]) / 2;
            }
        }
        return new double[]{(lat[0] + lat[1]) / 2, (lon[0] + lon[1]) / 2};
    }

    /** google.com and its countries' names, and the short links of Google Maps. */
    static boolean google(String host) {
        return host.matches("(?:www\\.|maps\\.|consent\\.)?google\\.(?:[a-z]{2,3}|com?\\.[a-z]{2})") || host.equals("maps.app.goo.gl");
    }

    private static String plain(String s) {
        for (int i = 0; i < 3; i++) { // an address inside another is encoded more than once
            String was = s;
            try { s = URLDecoder.decode(s.replaceAll("%(?![0-9a-fA-F]{2})", "%25"), "UTF-8"); } catch (Exception e) { return was; }
            if (s.equals(was)) break;
        }
        return s;
    }

    /** Where an address points, or null when it doesn't say. */
    static double[] point(String url) {
        String s = plain(url);
        for (Pattern p : POINT) {
            Matcher m = p.matcher(s);
            if (!m.find()) continue;
            double[] at = {Double.parseDouble(m.group(1)), Double.parseDouble(m.group(2))};
            if (Math.abs(at[0]) <= 90 && Math.abs(at[1]) <= 180 && (at[0] != 0 || at[1] != 0)) return at;
        }
        Matcher m = Pattern.compile("https?://(?:omaps\\.app|ge0\\.me|comaps\\.at)/([A-Za-z0-9_-]{10})(?:/|$)").matcher(url);
        if (m.find()) return ge0(m.group(1));
        m = WAZE.matcher(url);
        return m.find() ? geohash(m.group(1)) : null;
    }

    /** Organic Maps' short code: how near the map is, then latitude and longitude, three bits of each a letter. */
    private static double[] ge0(String code) {
        final String alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
        long la = 0, lo = 0;
        for (int i = 1; i < 10; i++) {
            int c = alpha.indexOf(code.charAt(i));
            la = la << 3 | (c >> 5 & 1) << 2 | (c >> 3 & 1) << 1 | c >> 1 & 1;
            lo = lo << 3 | (c >> 4 & 1) << 2 | (c >> 2 & 1) << 1 | c & 1;
        }
        la = la << 3 | 4; // the middle of what's left
        lo = lo << 3 | 4;
        double lat = la * 180.0 / ((1L << 30) - 1) - 90, lon = lo * 360.0 / (1L << 30) - 180;
        return new double[]{Math.max(-90, Math.min(90, lat)), lon};
    }

    /** The place a map app shared as text, or null if the text isn't one. */
    static Place shared(String text, String subject) {
        String url = link(text);
        if (url == null) return null;
        String name = "";
        for (String line : text.split("\\R")) {
            String l = line.replaceAll("(?i)(?:https?|geo|om):\\S+", "").trim();
            if (l.isEmpty() || l.matches("[-\\d.,°'\"NSEW ]+")) continue;
            name = l;
            break;
        }
        String s = plain(url);
        if (name.isEmpty() || url.contains("omaps.app/") || url.contains("comaps.at/") || url.contains("ge0.me/")) { // their texts begin with a sentence
            Matcher m = Pattern.compile("^geo:.*\\(([^)]+)\\)|/maps/place/([^/@?]+)|(?:omaps\\.app|ge0\\.me|comaps\\.at)/[A-Za-z0-9_-]{10}/([^?#]+)").matcher(s);
            if (m.find()) name = m.group(1) != null ? m.group(1) : m.group(2) != null ? m.group(2).replace('+', ' ') : m.group(3).replace('_', ' ');
        }
        if (name.isEmpty() && subject != null) name = subject.trim();
        boolean sentence = url.toLowerCase(Locale.ROOT).matches("https?://(?:[\\w-]+\\.)?waze\\.com/.*");
        if (sentence) name = name.replaceFirst("(?i)^.*\\b(?:drive|navigate|directions|go|get) to\\s+", "").replaceFirst("[\\s:،,.-]+$", "");
        name = clean(name);
        double[] at = point(url);
        return at == null ? new Place(name, Double.NaN, Double.NaN) : new Place(name, at[0], at[1], !sentence);
    }

    static String clean(String s) {
        s = s.replaceAll("[\\p{Cntrl}\\u202a-\\u202e\\u2066-\\u2069]+", " ").trim();
        return s.length() > 100 ? s.substring(0, 100).trim() : s;
    }

    /** Follows a short link of Google Maps to the address that says where the place is; asks Google only. */
    static double[] ask(String url) throws IOException {
        for (int i = 0; i < 6; i++) {
            URL u = new URL(url);
            if (!google(u.getHost().toLowerCase(Locale.ROOT)) && !u.getHost().equalsIgnoreCase("goo.gl")) return null;
            HttpURLConnection con = (HttpURLConnection) new URL("https", u.getHost(), u.getFile()).openConnection();
            con.setInstanceFollowRedirects(false);
            con.setConnectTimeout(10_000);
            con.setReadTimeout(15_000);
            try {
                String to = con.getResponseCode() / 100 == 3 ? con.getHeaderField("Location") : null;
                if (to == null) { // the page itself has a small map of the place
                    if (con.getResponseCode() != 200) return null;
                    byte[] b = new byte[400 << 10];
                    int n = 0, r;
                    try (InputStream in = con.getInputStream()) { while (n < b.length && (r = in.read(b, n, b.length - n)) > 0) n += r; }
                    Matcher m = Pattern.compile("staticmap\\?center=" + N + "(?:%2C|,)" + N).matcher(new String(b, 0, n, StandardCharsets.UTF_8));
                    return m.find() ? new double[]{Double.parseDouble(m.group(1)), Double.parseDouble(m.group(2))} : null;
                }
                url = new URL(u, to).toString();
                double[] at = point(url);
                if (at != null) return at;
            } finally {
                con.disconnect();
            }
        }
        return null;
    }

    // ---------- files ----------

    static boolean isFile(String name) { return name != null && name.toLowerCase(Locale.ROOT).matches(".*\\.(json|geojson|gpx|kml)"); }

    /** The places in a file another map app saved. */
    static List<Place> file(String text) {
        List<Place> out = new ArrayList<>();
        String t = text.replaceFirst("^\\uFEFF?\\s+", "");
        if (t.startsWith("\uFEFF")) t = t.substring(1);
        try {
            if (t.startsWith("{")) walk(new JSONObject(t), out, 0);
            else if (t.startsWith("[")) walk(new JSONArray(t), out, 0);
            else if (t.startsWith("<")) xml(t, out);
        } catch (org.json.JSONException | StackOverflowError e) { return new ArrayList<>(); }
        return out;
    }

    /** Anything with a name and a point: Vela's saved places and lists, and GeoJSON. */
    private static void walk(Object o, List<Place> out, int deep) {
        if (out.size() >= MOST || deep > 12) return;
        if (o instanceof JSONArray) {
            JSONArray a = (JSONArray) o;
            for (int i = 0; i < a.length(); i++) walk(a.opt(i), out, deep + 1);
        } else if (o instanceof JSONObject) {
            JSONObject j = (JSONObject) o;
            JSONObject g = j.optJSONObject("geometry"), p = j.optJSONObject("properties");
            if (g != null && "Point".equals(g.optString("type")) && g.optJSONArray("coordinates") != null) {
                JSONArray c = g.optJSONArray("coordinates");
                add(out, p == null ? "" : p.optString("name", p.optString("title")), c.optDouble(1), c.optDouble(0));
                return;
            }
            if (j.has("lat") && (j.has("lng") || j.has("lon"))) {
                add(out, j.optString("name"), j.optDouble("lat"), j.optDouble(j.has("lng") ? "lng" : "lon"));
                return;
            }
            for (java.util.Iterator<String> k = j.keys(); k.hasNext(); ) walk(j.opt(k.next()), out, deep + 1);
        }
    }

    private static void xml(String t, List<Place> out) {
        Matcher w = Pattern.compile("<wpt\\b([^>]*)>(.*?)</wpt>", Pattern.DOTALL).matcher(t);
        while (w.find() && out.size() < MOST) {
            Matcher la = Pattern.compile("\\blat\\s*=\\s*[\"']([-\\d.]+)").matcher(w.group(1)), lo = Pattern.compile("\\blon\\s*=\\s*[\"']([-\\d.]+)").matcher(w.group(1));
            if (la.find() && lo.find()) add(out, nameIn(w.group(2)), number(la.group(1)), number(lo.group(1)));
        }
        Matcher k = Pattern.compile("<Placemark\\b[^>]*>(.*?)</Placemark>", Pattern.DOTALL).matcher(t);
        while (k.find() && out.size() < MOST) {
            Matcher c = Pattern.compile("<Point\\b[^>]*>.*?<coordinates>\\s*([-\\d.]+)\\s*,\\s*([-\\d.]+)", Pattern.DOTALL).matcher(k.group(1));
            if (c.find()) add(out, nameIn(k.group(1)), number(c.group(2)), number(c.group(1)));
        }
    }

    private static double number(String s) { try { return Double.parseDouble(s); } catch (NumberFormatException e) { return Double.NaN; } }

    private static String nameIn(String x) {
        Matcher m = Pattern.compile("<name>\\s*(?:<!\\[CDATA\\[(.*?)]]>|(.*?))\\s*</name>", Pattern.DOTALL).matcher(x);
        if (!m.find()) return "";
        if (m.group(1) != null) return m.group(1);
        return m.group(2).replace("&lt;", "<").replace("&gt;", ">").replace("&quot;", "\"").replace("&apos;", "'").replace("&#39;", "'").replace("&amp;", "&");
    }

    private static void add(List<Place> out, String name, double lat, double lon) {
        name = clean(name);
        if (name.isEmpty() || Double.isNaN(lat) || Double.isNaN(lon) || Math.abs(lat) > 90 || Math.abs(lon) > 180) return;
        out.add(new Place(name, lat, lon));
    }

    /** What the hub takes: {"places": [{name, lat, lon, from}]}. */
    static String body(List<Place> ps, String from) throws org.json.JSONException {
        JSONArray a = new JSONArray();
        for (Place p : ps) if (p.located() && !p.name.isEmpty()) a.put(new JSONObject().put("name", p.name).put("lat", p.lat).put("lon", p.lon).put("from", from));
        return new JSONObject().put("places", a).toString();
    }
}
