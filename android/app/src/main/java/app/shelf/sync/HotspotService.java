package app.shelf.sync;

import android.app.AlarmManager;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.RouteInfo;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;

import java.io.IOException;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Stays while "Keep the hotspot connected" is on. Android tells it when the Wi-Fi goes, so it tries
 * again at once, twice more in the first minute, and then as often as chosen. While it's connected
 * a few bytes go out every 45 seconds: an iPhone lets go of a phone that is quiet for 90.
 */
public class HotspotService extends Service {
    static final String CH = "hotspot_service";
    static final int ID = 7301;
    private static final long AFTER_DROP = 3_000;
    private static final long[] SOON = {20_000, 60_000};

    static volatile boolean running, trying;
    static volatile Hotspot.Result last;
    static volatile long next, since; // the next try, and since when it's connected

    private final Handler main = new Handler(Looper.getMainLooper());
    private final ExecutorService work = Executors.newSingleThreadExecutor();
    private final AlarmManager.OnAlarmListener tick = this::tick;
    private AlarmManager alarms;
    private ConnectivityManager net;
    private ConnectivityManager.NetworkCallback cb;
    // A callback generation, not just a network ID. Never reuse a prior result after handoff.
    static final class Link {
        final Network network;
        Link(Network network) { this.network = network; }
    }
    private volatile Link wifi;
    private Link checked;
    private volatile boolean stopped;
    private boolean again;
    private int soon = SOON.length;
    private long looked;

    static void sync(Context ctx) {
        Context c = ctx.getApplicationContext();
        Intent i = new Intent(c, HotspotService.class);
        if (Hotspot.on(c) && Build.VERSION.SDK_INT >= 30) {
            try { c.startForegroundService(i); } catch (Exception e) { Log.w(Hotspot.TAG, "cannot start now: " + e); }
        } else {
            c.stopService(i);
        }
        Keeper.plan(c);
    }

    /** What the screens say about it now. */
    static String line(Context c) {
        if (!Hotspot.on(c)) return Hotspot.sp(c).getString("why", "Off");
        Hotspot.Result r = last;
        if (!running || r == null) return trying || running ? "Looking for the hotspot…" : "Starting…";
        String s = Hotspot.says(r);
        if (r.end == Hotspot.End.CONNECTED) return s + (since > 0 ? " since " + Hotspot.clock(c, since) : "") + ".";
        if (trying) return s + ". Trying now…";
        return s + "." + (r.end == Hotspot.End.NO_NAMES ? "" : " Next try at " + Hotspot.clock(c, next) + ".");
    }

    @Override public IBinder onBind(Intent i) { return null; }

    @Override
    public void onCreate() {
        super.onCreate();
        alarms = getSystemService(AlarmManager.class);
        net = getSystemService(ConnectivityManager.class);
        NotificationChannel ch = new NotificationChannel(CH, "Keeping the hotspot connected", NotificationManager.IMPORTANCE_MIN);
        ch.setShowBadge(false);
        getSystemService(NotificationManager.class).createNotificationChannel(ch);
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (Build.VERSION.SDK_INT >= 34) startForeground(ID, note(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
        else startForeground(ID, note());
        if (intent != null && "off".equals(intent.getAction())) Hotspot.set(this, false);
        if (!Hotspot.on(this)) { stopSelf(); return START_NOT_STICKY; }
        running = true;
        if (cb == null) {
            cb = new ConnectivityManager.NetworkCallback() {
                @Override public void onAvailable(Network n) { wifi = new Link(n); main.post(() -> plan(AFTER_DROP)); }
                @Override public void onLost(Network n) {
                    Link current = wifi;
                    if (current == null || !n.equals(current.network)) return;
                    wifi = null;
                    main.post(() -> { if (since > 0) { since = 0; soon = 0; } plan(AFTER_DROP); });
                }
            };
            net.registerNetworkCallback(new NetworkRequest.Builder().addTransportType(NetworkCapabilities.TRANSPORT_WIFI).build(), cb); // a VPN over Wi-Fi isn't one of these
        }
        go();
        return START_STICKY;
    }

    @Override
    public void onDestroy() {
        stopped = true;
        wifi = checked = null;
        running = false;
        trying = false;
        since = 0;
        next = 0;
        last = null;
        alarms.cancel(tick);
        if (cb != null) try { net.unregisterNetworkCallback(cb); } catch (RuntimeException ignored) { }
        cb = null;
        main.removeCallbacksAndMessages(null);
        work.shutdownNow();
        super.onDestroy();
    }

    // ---------- when ----------

    /** Wakes the phone for it, also while it sleeps: this app is out of battery saving (spare). */
    private void plan(long in) {
        if (!running) return;
        long stopAt = Hotspot.until(this);
        if (stopAt > 0) in = Math.min(in, Math.max(0, stopAt - System.currentTimeMillis()));
        next = System.currentTimeMillis() + in;
        alarms.cancel(tick);
        alarms.setExact(AlarmManager.ELAPSED_REALTIME_WAKEUP, SystemClock.elapsedRealtime() + in, "hotspot", tick, main);
        show();
    }

    private void planHeartbeat() {
        long remaining = Hotspot.every(this) * 60_000L - (SystemClock.elapsedRealtime() - looked);
        plan(WorkPolicy.heartbeat(System.currentTimeMillis() - since, Power.level(this), remaining));
    }

    private void tick() {
        if (!running) return;
        long until = Hotspot.until(this);
        if (until > 0 && System.currentTimeMillis() >= until) {
            Hotspot.sp(this).edit().putBoolean("on", false).putLong("until", 0).putString("why", "Off: it ran for " + Hotspot.time(Hotspot.lasts(this)) + ", as you chose").commit();
            stopForeground(STOP_FOREGROUND_REMOVE);
            stopSelf();
            return;
        }
        // Connected and quiet: a sign of life is enough, with a real look as often as chosen.
        Link link = checked;
        if (since > 0 && link != null && link == wifi && SystemClock.elapsedRealtime() - looked < Hotspot.every(this) * 60_000L) {
            PowerManager.WakeLock awake = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "RaidPilot:hotspot");
            awake.acquire(5_000);
            Hotspot.Result result = last;
            work.execute(() -> { try { beat(link, result); } finally { if (awake.isHeld()) awake.release(); } });
            planHeartbeat();
            return;
        }
        go();
    }

    private void go() {
        if (trying) { again = true; return; }
        trying = true;
        show();
        PowerManager.WakeLock awake = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "RaidPilot:hotspot");
        awake.acquire(3 * 60_000);
        work.execute(() -> {
            Hotspot.Result r;
            Link link = wifi;
            try {
                spare();
                r = Hotspot.attempt(this, false);
                if (r.end == Hotspot.End.CONNECTED) beat(link, r);
            } finally {
                if (awake.isHeld()) awake.release();
            }
            main.post(() -> done(link, r));
        });
    }

    private void done(Link link, Hotspot.Result r) {
        if (stopped) return;
        checked = link;
        trying = false;
        if (!running) return;
        looked = SystemClock.elapsedRealtime();
        last = r;
        if (r.end == Hotspot.End.CONNECTED) {
            if (since == 0) since = System.currentTimeMillis();
            soon = 0;
        } else since = 0;
        if (again) { again = false; go(); return; }
        if (r.end == Hotspot.End.CONNECTED && link != wifi) plan(AFTER_DROP);
        else if (r.end == Hotspot.End.CONNECTED) planHeartbeat();
        else plan(r.end == Hotspot.End.NOT_THERE && soon < SOON.length ? SOON[soon++] : Hotspot.every(this) * 60_000L);
    }

    /** Takes this app out of battery saving, or Android would hold its alarms and its traffic back at night. */
    private void spare() {
        try { Awake.spare(this); } catch (Exception e) { Log.w(Hotspot.TAG, "battery saving: " + e); }
    }

    // ---------- a sign of life ----------

    /** One to the hotspot itself, and one that it must pass on, to an address that is nobody's (RFC 5737). */
    private void beat(Link link, Hotspot.Result result) {
        if (link == null || result == null || result.end != Hotspot.End.CONNECTED || stopped) return;
        Network n = link.network;
        if (link != wifi || n == null) return;
        try {
            LinkProperties p = net.getLinkProperties(n);
            if (p == null) return;
            for (RouteInfo r : p.getRoutes()) {
                if (!r.isDefaultRoute() || !(r.getGateway() instanceof Inet4Address) || r.getGateway().isAnyLocalAddress()) continue;
                InetAddress gateway = r.getGateway();
                try (DatagramSocket socket = new DatagramSocket()) {
                    pulse(link, result.name, new Path() {
                        public Link current() { return wifi; }
                        public boolean allowed() {
                            long until = Hotspot.until(HotspotService.this);
                            if (stopped || !running || !Hotspot.on(HotspotService.this)
                                    || (until > 0 && System.currentTimeMillis() >= until)
                                    || !Hotspot.wanted(HotspotService.this).contains(result.name)
                                    || !WifiPlaceService.permits(HotspotService.this, result.name)
                                    || !ClipWatch.shizukuAllowed()) return false;
                            if (!direct(n, net.getActiveNetwork(), net.getNetworkCapabilities(n))) return false;
                            LinkProperties now = net.getLinkProperties(n);
                            return now != null && now.getRoutes().contains(r);
                        }
                        public void bind() throws IOException { n.bindSocket(socket); }
                        public String status() throws Exception {
                            return Hotspot.phone(HotspotService.this).run("cmd wifi status");
                        }
                        public void send(int port) throws IOException {
                            byte[] bytes = port == 53 ? QUESTION : new byte[]{0};
                            InetAddress target = port == 53 ? gateway : InetAddress.getByAddress(new byte[]{(byte)192,0,2,1});
                            socket.send(new DatagramPacket(bytes, bytes.length, target, port));
                        }
                    });
                }
                break;
            }
        } catch (IOException | RuntimeException ignored) { /* No fallback or network details in logs. */ }
    }

    static boolean direct(Network n, Network active, NetworkCapabilities caps) {
        return n != null && n.equals(active) && caps != null
                && caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                && !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
                && !caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)
                && caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN);
    }

    interface Path {
        Link current();
        boolean allowed();
        void bind() throws IOException;
        String status() throws Exception;
        void send(int port) throws IOException;
    }

    // Bind once, then verify a fresh, unambiguous association. Both packets use this same socket.
    static void pulse(Link expected, String name, Path path) {
        try {
            if (expected == null || name == null || name.isEmpty() || name.equals("<unknown ssid>")
                    || expected != path.current() || !path.allowed()) return;
            path.bind();
            String status = path.status();
            String prefix = "Wifi is connected to ";
            if (status == null) return;
            int offset = status.indexOf(prefix);
            if (offset < 0 || offset != status.lastIndexOf(prefix) || !name.equals(Hotspot.connected(status))) return;
            int end = status.indexOf('\n', offset);
            String line = status.substring(offset + prefix.length(), end < 0 ? status.length() : end);
            if (line.endsWith("\r")) line = line.substring(0, line.length()-1);
            if (!line.equals(name) && !line.equals("\"" + name + "\"")) return;
            for (int port : new int[]{53, 9}) {
                if (!path.allowed() || expected != path.current()) return;
                path.send(port);
            }
        } catch (InterruptedException interrupted) {
            Thread.currentThread().interrupt();
        } catch (Exception ignored) { /* Failed bind, lost permission or unreadable SSID. Skip this beat. */ }
    }

    /** What's the address of example.com? */
    static final byte[] QUESTION = {0x53, 0x37, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'c', 'o', 'm', 0, 0, 1, 0, 1};

    // ---------- the notification ----------

    private void show() {
        if (running) getSystemService(NotificationManager.class).notify(ID, note());
    }

    private Notification note() {
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, HotspotActivity.class), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent off = PendingIntent.getForegroundService(this, 1, new Intent(this, HotspotService.class).setAction("off"), PendingIntent.FLAG_IMMUTABLE);
        String line = line(this);
        return new BackgroundNotice(this, CH)
                .setSmallIcon(R.drawable.ic_hotspot)
                .setContentTitle("Keeping the hotspot connected")
                .setContentText(line)
                .setStyle(new Notification.BigTextStyle().bigText(line))
                .setContentIntent(open)
                .addAction(new Notification.Action.Builder(null, "Switch off", off).build())
                .build();
    }
}
