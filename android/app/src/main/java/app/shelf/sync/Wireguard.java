package app.shelf.sync;

import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.Uri;
import android.os.SystemClock;
import android.util.Log;

import java.io.IOException;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.net.UnknownHostException;

/**
 * Keeps the WireGuard tunnel of the app WG Tunnel on: starts it when it's off, and switches it off
 * and on when it's on but nothing comes through. It uses that app's own remote control, which wants
 * to be allowed there and has a key.
 */
final class Wireguard {
    private Wireguard() { }

    static final String TAG = "ShelfWireguard", APP = "com.zaneschepke.wireguardautotunnel";
    private static final String RECEIVER = APP + ".core.broadcast.RemoteControlReceiver";

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("wireguard", Context.MODE_PRIVATE); }

    static boolean on(Context c) { return sp(c).getBoolean("on", false); }
    static int every(Context c) { return Math.max(1, Math.min(Hotspot.LONGEST, sp(c).getInt("every", Hotspot.USUAL))); }
    static int lasts(Context c) { return Math.max(0, sp(c).getInt("lasts", 0)); }
    static long until(Context c) { return sp(c).getLong("until", 0); }
    /** The tunnel's name in WG Tunnel; empty for its default one. */
    static String tunnel(Context c) { return sp(c).getString("tunnel", "").trim(); }
    static String key(Context c) { return sp(c).getString("key", "").trim(); }
    /** WG Tunnel's auto-tunnel decides when the tunnel is on; then only that is kept going. */
    static boolean auto(Context c) { return sp(c).getBoolean("auto", false); }
    static String check(Context c) { return sp(c).getString("check", "").trim(); }

    static void set(Context c, boolean on) {
        sp(c).edit().putBoolean("on", on).remove("why").putLong("until", on && lasts(c) > 0 ? System.currentTimeMillis() + lasts(c) * 60_000L : 0).commit();
        WireguardService.sync(c);
    }

    static void setLasts(Context c, int minutes) {
        sp(c).edit().putInt("lasts", minutes).putLong("until", on(c) && minutes > 0 ? System.currentTimeMillis() + minutes * 60_000L : 0).commit();
        WireguardService.sync(c);
    }

    // ---------- an address on the other side ----------

    /** "10.0.0.1", "10.0.0.1:8080", "https://hub.example.com/x", "[fd00::1]:80": host and port, or null. */
    static InetSocketAddress address(String s) {
        s = s.trim();
        if (s.isEmpty()) return null;
        boolean tls = s.startsWith("https://");
        s = s.replaceFirst("^[a-zA-Z]+://", "").replaceFirst("[/?#].*$", "");
        int port = tls ? 443 : 80, colon = s.lastIndexOf(':');
        if (colon > s.lastIndexOf(']') && s.indexOf(':') == colon || s.startsWith("[") && colon > s.indexOf(']')) {
            try { port = Integer.parseInt(s.substring(colon + 1)); } catch (NumberFormatException e) { return null; }
            s = s.substring(0, colon);
        }
        s = s.replace("[", "").replace("]", "");
        return s.isEmpty() || port < 1 || port > 65535 ? null : InetSocketAddress.createUnresolved(s, port);
    }

    /** The address that must answer through the tunnel: the one given, or RaidPilot's own. */
    static InetSocketAddress target(Context c) { return address(check(c).isEmpty() ? ClipClient.hub(c) : check(c)); }

    enum Reach { ANSWERS, SILENT, CANT_TELL }

    /** "Refused" is an answer too: something on the other side said it. */
    static Reach reach(Throwable t) {
        if (t == null) return Reach.ANSWERS;
        if (t instanceof SocketTimeoutException || t instanceof UnknownHostException) return Reach.SILENT;
        String m = String.valueOf(t.getMessage());
        if (m.contains("ECONNREFUSED") || m.contains("Connection refused") || m.contains("ECONNRESET")) return Reach.ANSWERS;
        if (m.contains("ETIMEDOUT") || m.contains("EHOSTUNREACH")) return Reach.SILENT;
        return Reach.CANT_TELL; // not a way through this tunnel, or this app isn't let into it
    }

    private static Reach ask(Network vpn, InetSocketAddress to) {
        Reach r = Reach.CANT_TELL;
        for (int i = 0; i < 3; i++) {
            Throwable t = null;
            try (Socket s = new Socket()) {
                vpn.bindSocket(s);
                InetAddress a = vpn.getByName(to.getHostString());
                s.connect(new InetSocketAddress(a, to.getPort()), 5000);
            } catch (IOException | RuntimeException e) { t = e; }
            r = reach(t);
            if (r != Reach.SILENT) return r;
            SystemClock.sleep(2000);
        }
        return r;
    }

    // ---------- one look ----------

    enum End { ON, STARTED, RESTARTED, SILENT, REFUSED, NO_APP, NO_KEY, OFFLINE, AUTO }

    /** What a look needs of the phone; a test brings its own. */
    interface Phone {
        boolean up();
        boolean online();
        Reach asks();
        void send(String what);
        boolean waits(boolean up);
    }

    /** `patient`: it was restarted in vain already, so it's left alone for now. */
    static End look(Phone p, boolean auto, boolean restart, boolean patient) {
        if (restart) return again(p, End.REFUSED);
        if (!p.up()) {
            if (auto) { p.send("START_AUTO_TUNNEL"); return End.AUTO; }
            if (!p.online()) return End.OFFLINE;
            p.send("START_TUNNEL");
            return p.waits(true) ? End.STARTED : End.REFUSED;
        }
        if (!p.online() || p.asks() != Reach.SILENT) return End.ON;
        if (patient) return End.SILENT;
        End e = again(p, End.REFUSED);
        return e == End.RESTARTED && p.asks() == Reach.SILENT ? End.SILENT : e;
    }

    /** Off and on. */
    private static End again(Phone p, End otherwise) {
        if (p.up()) { p.send("STOP_TUNNEL"); p.waits(false); }
        p.send("START_TUNNEL");
        return p.waits(true) ? End.RESTARTED : otherwise;
    }

    // ---------- on this phone ----------

    static Network vpn(Context c) {
        ConnectivityManager m = c.getSystemService(ConnectivityManager.class);
        for (Network n : m.getAllNetworks()) {
            NetworkCapabilities k = m.getNetworkCapabilities(n);
            if (k != null && k.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) return n;
        }
        return null;
    }

    private static boolean online(Context c) {
        ConnectivityManager m = c.getSystemService(ConnectivityManager.class);
        for (Network n : m.getAllNetworks()) {
            NetworkCapabilities k = m.getNetworkCapabilities(n);
            if (k != null && !k.hasTransport(NetworkCapabilities.TRANSPORT_VPN) && k.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)) return true;
        }
        return false;
    }

    static End look(Context c, boolean restart, boolean patient) {
        if (!Awake.installed(c, APP)) return End.NO_APP;
        if (key(c).isEmpty()) return End.NO_KEY;
        End e = look(new Phone() {
            @Override public boolean up() { return vpn(c) != null; }
            @Override public boolean online() { return Wireguard.online(c); }
            @Override public Reach asks() {
                Network n = vpn(c);
                InetSocketAddress to = target(c);
                Reach r = n == null || to == null ? Reach.CANT_TELL : ask(n, to);
                Log.i(TAG, "through the tunnel: " + r);
                return r;
            }
            @Override public void send(String what) {
                Intent i = new Intent(APP + "." + what).setClassName(APP, RECEIVER).putExtra("key", key(c)).addFlags(Intent.FLAG_INCLUDE_STOPPED_PACKAGES | Intent.FLAG_RECEIVER_FOREGROUND);
                if (what.equals("START_TUNNEL") && !tunnel(c).isEmpty()) i.putExtra("tunnelName", tunnel(c));
                Log.i(TAG, what);
                c.sendBroadcast(i);
            }
            @Override public boolean waits(boolean up) {
                for (int k = 0; k < 40; k++) {
                    if (up() == up) { SystemClock.sleep(1500); return true; }
                    SystemClock.sleep(500);
                }
                return false;
            }
        }, auto(c), restart, patient);
        Log.i(TAG, "look: " + e);
        return e;
    }

    static String says(Context c, End e) {
        InetSocketAddress to = target(c);
        switch (e) {
            case ON: return "The tunnel is on";
            case STARTED: return "The tunnel was off, and is on again";
            case RESTARTED: return "The tunnel was switched off and on";
            case SILENT: return "The tunnel is on, but " + (to == null ? "the other side" : to.getHostString()) + " doesn't answer. Switching it off and on didn't help";
            case REFUSED: return "WG Tunnel didn't start the tunnel. Check there that Remote control is on, and here the key and the name";
            case NO_APP: return "WG Tunnel isn't installed";
            case NO_KEY: return "It needs WG Tunnel's remote key";
            case OFFLINE: return "Waiting: the phone has no internet";
            default: return "Auto-tunnel is on, and WG Tunnel has the tunnel off here";
        }
    }

    static Intent open(Context c) {
        Intent i = c.getPackageManager().getLaunchIntentForPackage(APP);
        return i != null ? i : new Intent(Intent.ACTION_VIEW, Uri.parse("https://github.com/wgtunnel/android/releases"));
    }
}
