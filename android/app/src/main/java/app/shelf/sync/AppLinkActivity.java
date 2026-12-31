package app.shelf.sync;

import android.app.Activity;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.widget.Toast;

import java.net.URI;

/** Untrusted inbound links. Only navigate in the already configured HTTPS hub. */
public final class AppLinkActivity extends Activity {
    private static final String HUB = "hub.s71nas.com", DASH = "raidpilot.s71nas.com";
    private static final String DASH_PATH = "/app/raidpilot/";

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        Intent source = getIntent();
        if (RetiredPartScan.intent(this,source)) { RetiredPartScan.tell(this); finish(); return; }
        if (destination(source) != null) {
            // Rebuild the intent. No incoming extras, flags, URI grants or ClipData.
            startActivity(new Intent(this, BrowseActivity.class)
                    .setAction(Intent.ACTION_VIEW).setData(Uri.parse(source.getDataString()))
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
        } else {
            Toast.makeText(this, "Unsupported RaidPilot link", Toast.LENGTH_SHORT).show();
        }
        finish();
    }

    static String target(Intent i, String base) {
        String path = destination(i);
        if (path == null) return null;
        if (("https://" + HUB).equalsIgnoreCase(base)) return path;
        // The dedicated dashboard listener mounts its UI at / and uses /.s71/login.
        if (("https://" + DASH).equalsIgnoreCase(base) && path.startsWith(DASH_PATH))
            return path.substring(DASH_PATH.length() - 1);
        return null;
    }

    static String signInPath(String base) {
        return ("https://" + DASH).equalsIgnoreCase(base) ? "/.s71/login" : "/login";
    }

    private static String destination(Intent i) {
        if (i == null || !Intent.ACTION_VIEW.equals(i.getAction())) return null;
        String raw = i.getDataString();
        if (raw == null || raw.length() > 2048) return null;
        try {
            URI u = new URI(raw);
            String scheme = u.getScheme(), host = u.getHost();
            if (!("https".equalsIgnoreCase(scheme) || "http".equalsIgnoreCase(scheme))
                    || !(HUB.equalsIgnoreCase(host) || DASH.equalsIgnoreCase(host))
                    || !host.equalsIgnoreCase(u.getRawAuthority())) return null;
            String path = u.getRawPath();
            if (path.isEmpty()) path = "/";
            if (!path.equals("/") && !path.equals(DASH_PATH)) return null;
            String q = u.getRawQuery(), f = u.getRawFragment();
            // Only inert page state. No nested URLs, encoded separators, actions,
            // auth material, callback parameters or ambiguous double-decoding.
            if (q != null && !q.isEmpty()) {
                for (String part : q.split("&", -1)) {
                    if (!part.matches("(?:q|page|view|sort|filter|tab|lang)=(?:[A-Za-z0-9_+.-]|%20){1,120}")) return null;
                }
            }
            String route = f == null ? "" : f.startsWith("/") ? f.substring(1) : f;
            boolean dashboard = route.matches("(?:dashboard|docker|storage|vms|activity|more(?:/(?:logs|plugins|servers|settings))?)");
            if (path.equals(DASH_PATH)) {
                if (!dashboard && !route.isEmpty() && !route.equals("home")) return null;
            } else if (dashboard || DASH.equalsIgnoreCase(host) && (route.isEmpty() || route.equals("home"))) {
                path = DASH_PATH;
            } else if (!route.isEmpty() && !route.matches("home|homenet(?:/(?:internet|devices|ups))?|pihole(?:/(?:phones|settings))?|logs(?:/[a-z0-9_-]{1,40})?|settings(?:/(?:assistant|checkup|gateway|signin-apps|syncserver|calendars|people))?|search(?:/(?:[A-Za-z0-9_+.-]|%20){1,120})?"
                    + "|app/raidpilot|guides|pdfcraft|documents|sms|clipboard|backup|server|calendars|office|places"
                    + "|timeline|phoneapps|firewall|torrents|links|podcasts|phoneprivacy|browser|mail|arrdeck")) {
                return null;
            }
            return path + (q == null ? "" : "?" + q) + (f == null ? "" : "#" + f);
        } catch (Exception ignored) {
            return null;
        }
    }
}
