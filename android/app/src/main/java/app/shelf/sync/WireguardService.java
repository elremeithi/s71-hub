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
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;

import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** Stays while "Keep WireGuard on" is on: looks as often as chosen, and at once when the tunnel goes. */
public class WireguardService extends Service {
    static final String CH = "wireguard_service";
    static final int ID = 7302;
    private static final long PATIENCE = 60 * 60_000L;

    static volatile boolean running, trying;
    static volatile Wireguard.End last;
    static volatile long next;

    private final Handler main = new Handler(Looper.getMainLooper());
    private final ExecutorService work = Executors.newSingleThreadExecutor();
    private final AlarmManager.OnAlarmListener tick = this::tick;
    private AlarmManager alarms;
    private ConnectivityManager net;
    private ConnectivityManager.NetworkCallback cb;
    private boolean spared;
    private int vain;      // restarts in a row that didn't help
    private long vainAt;

    static void sync(Context c) { start(c, null); }

    static void restart(Context c) { start(c, "restart"); }

    private static void start(Context ctx, String action) {
        Context c = ctx.getApplicationContext();
        Intent i = new Intent(c, WireguardService.class).setAction(action);
        if (Wireguard.on(c)) {
            try { c.startForegroundService(i); } catch (Exception e) { Log.w(Wireguard.TAG, "cannot start now: " + e); }
        } else {
            c.stopService(i);
        }
        Keeper.plan(c);
    }

    static String line(Context c) {
        if (!Wireguard.on(c)) return Wireguard.sp(c).getString("why", "Off");
        Wireguard.End e = last;
        if (!running || e == null) return "Looking at the tunnel…";
        return Wireguard.says(c, e) + "." + (trying ? " Looking now…" : " Next look at " + Hotspot.clock(c, next) + ".");
    }

    @Override public IBinder onBind(Intent i) { return null; }

    @Override
    public void onCreate() {
        super.onCreate();
        alarms = getSystemService(AlarmManager.class);
        net = getSystemService(ConnectivityManager.class);
        NotificationChannel ch = new NotificationChannel(CH, "Keeping WireGuard on", NotificationManager.IMPORTANCE_MIN);
        ch.setShowBadge(false);
        getSystemService(NotificationManager.class).createNotificationChannel(ch);
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (Build.VERSION.SDK_INT >= 34) startForeground(ID, note(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
        else startForeground(ID, note());
        String what = intent == null ? "" : String.valueOf(intent.getAction());
        if (what.equals("off")) Wireguard.set(this, false);
        if (!Wireguard.on(this)) { stopSelf(); return START_NOT_STICKY; }
        running = true;
        if (cb == null) {
            cb = new ConnectivityManager.NetworkCallback() {
                @Override public void onLost(Network n) { main.post(() -> { if (trying) lostDuringCheck = true;
                    else plan(Math.min(4000L, Math.max(0L, next - System.currentTimeMillis()))); }); }
            };
            net.registerNetworkCallback(new NetworkRequest.Builder().addTransportType(NetworkCapabilities.TRANSPORT_VPN).removeCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN).build(), cb);
        }
        vain = 0;
        go(what.equals("restart"));
        return START_STICKY;
    }

    @Override
    public void onDestroy() {
        running = trying = false;
        next = 0;
        last = null;
        alarms.cancel(tick);
        if (cb != null) try { net.unregisterNetworkCallback(cb); } catch (RuntimeException ignored) { }
        main.removeCallbacksAndMessages(null);
        work.shutdownNow();
        super.onDestroy();
    }

    private boolean lostDuringCheck;
    private long lastRecovery;
    private void plan(long in) {
        if (!running) return;
        long stopAt = Wireguard.until(this);
        if (stopAt > 0) in = Math.min(in, Math.max(0, stopAt - System.currentTimeMillis()));
        next = System.currentTimeMillis() + in;
        alarms.cancel(tick);
        alarms.setExact(AlarmManager.ELAPSED_REALTIME_WAKEUP, SystemClock.elapsedRealtime() + in, "wireguard", tick, main);
        show();
    }

    private void tick() {
        if (!running) return;
        long until = Wireguard.until(this);
        if (until > 0 && System.currentTimeMillis() >= until) {
            Wireguard.sp(this).edit().putBoolean("on", false).putLong("until", 0).putString("why", "Off: it ran for " + Hotspot.time(Wireguard.lasts(this)) + ", as you chose").commit();
            stopForeground(STOP_FOREGROUND_REMOVE);
            stopSelf();
            return;
        }
        go(false);
    }

    private void go(boolean restart) {
        if (trying && !restart) return;
        trying = true;
        show();
        boolean patient = vain >= 2 && SystemClock.elapsedRealtime() - vainAt < PATIENCE;
        PowerManager.WakeLock awake = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "RaidPilot:wireguard");
        awake.acquire(3 * 60_000);
        work.execute(() -> {
            Wireguard.End e;
            try {
                spare();
                e = Wireguard.look(this, restart, patient);
            } finally {
                if (awake.isHeld()) awake.release();
            }
            main.post(() -> {
                trying = false;
                if (!running) return;
                last = e;
                if (e != Wireguard.End.SILENT) vain = 0;
                else if (!patient) { vain++; vainAt = SystemClock.elapsedRealtime(); }
                // Coalesce VPN callbacks into one recovery check. Bound retries if the tunnel flaps.
                long interval = Wireguard.every(this) * 60_000L;
                long now = SystemClock.elapsedRealtime();
                boolean recover = lostDuringCheck && !patient && (lastRecovery == 0 || now - lastRecovery >= 60_000);
                if (recover) lastRecovery = now;
                plan(recover ? Math.min(4000, interval) : interval);
                lostDuringCheck = false;
            });
        });
    }

    /** Neither this app nor WG Tunnel may be put to sleep. */
    private void spare() {
        if (spared || !ClipWatch.shizukuAllowed()) return;
        try {
            Awake.spare(this);
            if (Awake.installed(this, Wireguard.APP) && !Awake.chosen(this).contains(Wireguard.APP)) Awake.set(this, Wireguard.APP, true);
            spared = true;
        } catch (Exception e) { Log.w(Wireguard.TAG, "battery saving: " + e); }
    }

    private void show() {
        if (running) getSystemService(NotificationManager.class).notify(ID, note());
    }

    private Notification note() {
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, WireguardActivity.class), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent again = PendingIntent.getForegroundService(this, 1, new Intent(this, WireguardService.class).setAction("restart"), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent off = PendingIntent.getForegroundService(this, 2, new Intent(this, WireguardService.class).setAction("off"), PendingIntent.FLAG_IMMUTABLE);
        String line = line(this);
        return new BackgroundNotice(this, CH)
                .setSmallIcon(R.drawable.ic_key)
                .setContentTitle("Keeping WireGuard on")
                .setContentText(line)
                .setStyle(new Notification.BigTextStyle().bigText(line))
                .setContentIntent(open)
                .addAction(new Notification.Action.Builder(null, "Restart the tunnel", again).build())
                .addAction(new Notification.Action.Builder(null, "Stop looking", off).build())
                .build();
    }
}
