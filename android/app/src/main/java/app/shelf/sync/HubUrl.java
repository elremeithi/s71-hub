package app.shelf.sync;

import java.net.IDN;
import java.net.URI;
import java.net.URLDecoder;
import java.util.Locale;
import java.util.Map;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Reading web addresses: which ones belong to the owner's hub and may open inside the app.
 * Plain Java, so the rules are tested without a phone (HubUrlTest). When an address can't be
 * read for certain, it's treated as somebody else's.
 */
final class HubUrl {
    private HubUrl() {}

    private static final Pattern HTTP = Pattern.compile("^(https?)://([^/?#]*)", Pattern.CASE_INSENSITIVE);

    /** "https://hub.example.com:443" for a web address, or null when it isn't one or looks forged. */
    static String origin(String url) {
        if (url == null) return null;
        Matcher m = HTTP.matcher(url);
        if (!m.find()) return null;
        String scheme = m.group(1).toLowerCase(Locale.ROOT), host = m.group(2);
        // user@host and back\slashes are how "https://hub.example.com@evil.example" is made to look right
        if (host.isEmpty() || !host.matches("[^@\\\\%\\s\\p{Cntrl}]+")) return null;
        int port = scheme.equals("https") ? 443 : 80;
        int colon = host.lastIndexOf(':');
        if (colon > host.lastIndexOf(']')) {
            String p = host.substring(colon + 1);
            if (!p.matches("\\d{0,5}")) return null;
            if (!p.isEmpty()) port = Integer.parseInt(p);
            host = host.substring(0, colon);
        }
        if (host.isEmpty() || port < 1 || port > 65535) return null;
        if (host.startsWith("[") ? !host.matches("\\[[0-9A-Fa-f:.]+\\]") : host.indexOf(':') >= 0) return null;
        try {
            if (!host.startsWith("[")) host = IDN.toASCII(host);
        } catch (IllegalArgumentException e) {
            return null;
        }
        return scheme + "://" + host.toLowerCase(Locale.ROOT) + ":" + port;
    }

    /** Whether url is on the same server as base and, when base has a path (…/app/shelf), under it. */
    static boolean inside(String base, String url) {
        String a = origin(base), b = origin(url);
        if (a == null || !a.equals(b)) return false;
        String under = path(base).replaceAll("/+$", ""), p = path(url);
        return under.isEmpty() || p.equals(under) || p.startsWith(under + "/");
    }

    /** Whether that's the hub's own page of this name ("https://hub.example.com/#/places"), and not an app in it or another site. */
    static boolean isPage(String base, String url, String name) {
        if (url == null || !inside(base, url) || !path(url).replaceAll("/+$", "").equals(path(base).replaceAll("/+$", ""))) return false;
        int i = url.indexOf('#');
        return i > 0 && url.substring(i).matches("#/" + name + "([/?].*)?");
    }

    /** Only the enrolled hub's own top-level page may ask to review a remote sign-in. */
    static boolean reviewPage(String enrolled, String url) {
        return inside(enrolled, url) && path(url).replaceAll("/+$", "").equals(path(enrolled).replaceAll("/+$", ""));
    }

    /** The path of a web address: "/" when it has none. */
    static String path(String url) {
        Matcher m = HTTP.matcher(url == null ? "" : url);
        if (!m.find()) return "/";
        String rest = url.substring(m.end());
        for (char c : new char[]{'#', '?'}) if (rest.indexOf(c) >= 0) rest = rest.substring(0, rest.indexOf(c));
        return rest.isEmpty() ? "/" : rest;
    }

    /** The hub page an address shows: "#/settings" for https://hub/#/settings/gateway, "#/home" for the plain page. */
    static String page(String url) {
        int i = url == null ? -1 : url.indexOf('#');
        String h = i < 0 ? "" : url.substring(i + 1).replaceAll("^/+", "");
        String[] s = h.split("/");
        if (s[0].isEmpty()) return "#/home";
        return s[0].equals("app") && s.length > 1 ? "app:" + s[1] : "#/" + s[0];
    }

    /**
     * Whether a link that doesn't open inside may open another app: web addresses in the browser,
     * and after a tap the few kinds that hub pages use (calendars and contacts, mail, phone,
     * torrents). Nothing else: intent: and file: links, say, reach into the phone.
     */
    static boolean leaves(String url, boolean tapped) {
        if (url.matches("(?is)https?://.*")) return true;
        return tapped && url.matches("(?is)(davx5|caldav|mailto|tel|sms|geo|magnet):.*");
    }

    /**
     * The section of the app that a link inside the hub belongs to: "login", "open" (a link for the
     * isolated browser), a page like "#/settings", or an app like "app:shelf". Null: it stays in
     * the section it was tapped in. `apps` has each app's key and path; `here` is this section.
     */
    static String section(String url, String here, Map<String, String> apps) {
        String p = path(url);
        boolean hub = here.equals("hub"), window = here.startsWith("win:");
        if (!hub && p.equals("/login")) return "login";
        if (!hub && p.equals("/open")) return "open";
        if (!hub && p.equals("/")) return page(url);
        String to = null, top = "", own = apps.getOrDefault(here, "");
        for (Map.Entry<String, String> app : apps.entrySet()) { // the closest one: Notes is a page inside Flowchat
            String at = app.getValue().replaceAll("/+$", "");
            if (at.length() > top.length() && (p + "/").startsWith(at + "/")) { to = app.getKey(); top = at; }
        }
        if (to == null || to.equals(here)) return null;
        // From a window only an app's front page moves: a photo opened in a new window stays there. And what a
        // page inside another app gets from that app (a file attached to a note) stays with the page.
        return p.equals(top) || p.equals(top + "/") || !window && !own.startsWith(top + "/") ? to : null;
    }

    private static final Pattern NAME_CODED = Pattern.compile("filename\\*\\s*=\\s*UTF-8'[^']*'([^;\\s]+)", Pattern.CASE_INSENSITIVE);
    private static final Pattern NAME_PLAIN = Pattern.compile("(?:^|[;\\s])filename\\s*=\\s*(?:\"((?:[^\"\\\\]|\\\\.)*)\"|([^\";\\s]+))", Pattern.CASE_INSENSITIVE);

    /**
     * A download's name: from its Content-Disposition, else from its address; null when neither has
     * one. Android's own guess misreads filename*= and changes endings it doesn't expect for the
     * file's type (an .exe became a .bin).
     */
    static String named(String disposition, String url) {
        String d = disposition == null ? "" : disposition;
        Matcher m = NAME_CODED.matcher(d);
        try {
            if (m.find()) return fileName(URLDecoder.decode(m.group(1).replace("+", "%2B"), "UTF-8"));
        } catch (Exception ignored) { /* badly written: the plain name, then */ }
        m = NAME_PLAIN.matcher(d);
        if (m.find()) {
            String n = m.group(1) != null ? m.group(1).replaceAll("\\\\(.)", "$1") : m.group(2);
            if (!n.trim().isEmpty()) return fileName(n);
        }
        try {
            String p = new URI(url).getPath();
            String n = p == null ? "" : p.substring(p.lastIndexOf('/') + 1);
            if (n.matches("(?s).*[^.]\\.[A-Za-z0-9]{1,8}")) return fileName(n);
        } catch (Exception ignored) { /* no name there */ }
        return null;
    }

    /** A name that stays in the Downloads folder. */
    static String fileName(String name) {
        String n = name == null ? "" : name.replaceAll("[\\\\/:*?\"<>|\\p{Cntrl}]+", "_").replaceAll("^[.\\s]+", "").trim();
        if (n.length() > 120) {
            int dot = n.lastIndexOf('.');
            String ext = dot > 0 && n.length() - dot <= 10 ? n.substring(dot) : "";
            n = n.substring(0, 120 - ext.length()) + ext;
        }
        return n.isEmpty() ? "download" : n;
    }
}
