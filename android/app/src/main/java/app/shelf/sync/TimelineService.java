package app.shelf.sync;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.hardware.Sensor;
import android.hardware.SensorManager;
import android.hardware.TriggerEvent;
import android.hardware.TriggerEventListener;
import android.location.Location;
import android.location.LocationListener;
import android.location.LocationManager;
import android.net.ConnectivityManager;
import android.net.Network;
import android.os.BatteryManager;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Log;

import java.util.List;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * Records where the phone is for the hub's Timeline (instead of Google Timeline) and sends the
 * points to the hub in batches. It runs as a foreground service with a quiet notification.
 *
 * Only Android's own LocationManager is used (GPS, and the network provider where the phone has
 * one), never Google Play services. To save battery it has two speeds: while moving, a point
 * about every minute from GPS; once the phone has stayed put for 5 minutes, GPS goes off and only
 * the network provider (Wi-Fi and cell towers) is asked, every 5 minutes, until the phone moves
 * again. Low and High (Detail) change that, and power saving (Power) makes it slower. Positions
 * other apps get anyway are taken too, for free: while a map app leads the way it asks GPS every
 * second, so the drive is recorded closely, with the app's name (MapApps). Points wait on the phone (TimelineStore) when it's offline and go when it's back.
 */
public class TimelineService extends Service implements LocationListener {
    static final String TAG = "ShelfTimeline";
    static final String CH = "timeline_service";
    static final int ID = 7201;

    // While a map app leads the way: a point in 10 seconds, and one at each turn.
    static final long CLOSE_MS = 10_000, TURN_MS = 3_000;
    private static final long OTHER_MS = 30_000, ASK_MS = 2 * 60_000;
    private static final long SET_OFF_MS = 2 * 60_000; // GPS looks this long whether a move that was felt leads anywhere
    private static final float DRIVING = 3, TURNED = 20; // metres a second, degrees
    private static final int BATCH = 1000;

    static volatile String state = "Off";
    private static volatile boolean foreground;

    private final Handler main = new Handler(Looper.getMainLooper());
    private static final AtomicBoolean uploading = new AtomicBoolean(); // one upload at a time, or a batch could be dropped twice
    private LocationManager lm;
    private boolean moving, running;
    private int saves, detail;               // the levels of power saving, and of how closely
    private Detail.Plan plan;
    private Location anchor, last, heard;
    private String via = "";                 // the map app that leads the way
    private int asked;
    private long viaAt, askAt, followedAt;   // when that was last known, when to ask next, the last position of a drive it follows
    private long lastMoveAt, nextUpload, sentAt, backoff = 60_000, awayNext;
    private PlaceAsk.Stay stay;              // where the phone is staying, to ask which place that is
    private ConnectivityManager.NetworkCallback netCb;

    // ---------- settings ----------

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("timeline", Context.MODE_PRIVATE); }

    static boolean on(Context c) { return sp(c).getBoolean("on", false); }

    static boolean allowed(Context c) {
        return c.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED
                || c.checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED;
    }

    static boolean fine(Context c) { return c.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED; }

    /** "Allow all the time": needed to start again by itself after a restart (Android 10 and later). */
    static boolean background(Context c) {
        return Build.VERSION.SDK_INT < 29 || c.checkSelfPermission(Manifest.permission.ACCESS_BACKGROUND_LOCATION) == PackageManager.PERMISSION_GRANTED;
    }

    /** Where the phone was last, if that's known and a few minutes old at most. */
    static android.location.Location lastKnown(Context c) {
        if (!allowed(c)) return null;
        LocationManager lm = c.getSystemService(LocationManager.class);
        android.location.Location best = null;
        for (String p : lm.getProviders(true)) {
            try {
                android.location.Location l = lm.getLastKnownLocation(p);
                if (l == null || System.currentTimeMillis() - l.getTime() > 5 * 60_000 || l.getAccuracy() > 100) continue;
                if (best == null || l.getAccuracy() < best.getAccuracy()) best = l;
            } catch (SecurityException ignored) { }
        }
        return best;
    }

    /** Starts or stops recording, as the switch and the permissions say. */
    static void sync(Context c) { sync(c,false); }

    static void sync(Context c,boolean fromBackground) {
        Intent i = new Intent(c, TimelineService.class);
        TimelineBoundary.plan(c);
        c.getSystemService(NotificationManager.class).cancel(TimelineBoundary.REMINDER);
        String blocked = TimelineBoundary.blocked(c,System.currentTimeMillis());
        if (blocked == null) {
            if (fromBackground && !foreground && !background(c)) {
                TimelineBoundary.waiting(c);
                return;
            }
            if (!state.startsWith("Recording")) state="Waiting for Android to start location recording";
            try {
                c.startForegroundService(i);
            } catch (Exception e) {
                Log.w(TAG, "cannot start the timeline now: " + e);
                TimelineBoundary.waiting(c);
            }
        } else {
            c.stopService(i);
            state = blocked;
        }
    }

    // ---------- the service ----------

    @Override public IBinder onBind(Intent i) { return null; }

    static void channel(Context c) {
        NotificationChannel ch = new NotificationChannel(CH, "Timeline recording", NotificationManager.IMPORTANCE_LOW);
        ch.setShowBadge(false);
        c.getSystemService(NotificationManager.class).createNotificationChannel(ch);
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        channel(this);
        TimelineBoundary.plan(this);
        String blocked=TimelineBoundary.blocked(this,System.currentTimeMillis());
        if (blocked!=null) {state=blocked; stopSelf(); return START_NOT_STICKY;}
        Notification n = new BackgroundNotice(this, CH)
                .setSmallIcon(R.drawable.hub_timeline)
                .setContentTitle("Timeline recording")
                .addAction(new Notification.Action.Builder(null,"Pause",TimelineBoundary.action(this,TimelineBoundary.PAUSE)).build())
                .addAction(new Notification.Action.Builder(null,"Stop",TimelineBoundary.action(this,TimelineBoundary.STOP)).build())
                .setContentText("Recording where you go, for your hub only")
                .setContentIntent(PendingIntent.getActivity(this, 0, new Intent(this, TimelineActivity.class), PendingIntent.FLAG_IMMUTABLE))
                .build();
        try {
            if (Build.VERSION.SDK_INT >= 29) startForeground(ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION);
            else startForeground(ID, n);
        } catch (Exception e) { // no location access, or started from the background without "all the time"
            Log.w(TAG, "start: " + e);
            TimelineBoundary.waiting(this);
            stopSelf();
            return START_NOT_STICKY;
        }
        if (!on(this) || !ClipClient.allows(this, "timeline") || !allowed(this)) {
            stopSelf();
            return START_NOT_STICKY;
        }
        foreground=true;
        if (!running) {
            running = true;
            Power.sp(this).registerOnSharedPreferenceChangeListener(powerChanged);
            lm = getSystemService(LocationManager.class);
            lastMoveAt = SystemClock.elapsedRealtime();
            levels();
            setMoving(true);
            watchNetwork();
            main.postDelayed(tick, 60_000);
            upload();
        } else applyPower();
        return START_STICKY;
    }

    private final SharedPreferences.OnSharedPreferenceChangeListener powerChanged = Power.listener(this::applyPower);

    private void applyPower() {
        if (running && (saves != Power.level(this) || detail != Detail.level(this) || dense != useNavigation())) {
            levels();
            if (plan.disabled) { stopSelf(); return; }
            nextUpload = Math.min(nextUpload, SystemClock.elapsedRealtime() + Power.UPLOAD_EVERY[saves]);
            setMoving(moving);
        }
    }

    private boolean useNavigation() {
        return Detail.level(this) != Detail.LOW && Power.level(this) == Power.OFF && Detail.navigation(this);
    }

    private void levels() {
        dense = useNavigation();
        heard = null;
        via = "";
        driving = false;
        saves = Power.level(this);
        detail = Detail.level(this);
        plan = new Detail.Plan(detail, saves);
    }

    @Override
    public void onDestroy() {
        Power.sp(this).unregisterOnSharedPreferenceChangeListener(powerChanged);
        running = false;
        foreground=false;
        feel(false);
        main.removeCallbacks(tick);
        if (lm != null) { lm.removeUpdates(this); lm.removeUpdates(others); lm.removeUpdates(look); }
        if (netCb != null) {
            try { getSystemService(ConnectivityManager.class).unregisterNetworkCallback(netCb); } catch (Exception ignored) { }
        }
        String reason=TimelineBoundary.blocked(this,System.currentTimeMillis());
        state=reason==null ? "Waiting for Android · open Timeline recording" : reason;
        upload(); // what's left, if the hub answers
        super.onDestroy();
    }

    /** Once a minute: drop to the slow speed when still, and send what's waiting when it's time. */
    private final Runnable tick = new Runnable() {
        @Override public void run() {
            if (!running) return;
            String reason=TimelineBoundary.blocked(TimelineService.this,System.currentTimeMillis());
            if (reason!=null) { state=reason; stopSelf(); return; }
            if (moving && SystemClock.elapsedRealtime() - lastMoveAt > plan.stillAfter) setMoving(false);
            if (SystemClock.elapsedRealtime() >= nextUpload) upload();
            Away.look(TimelineService.this, System.currentTimeMillis());
            if (Away.waiting(TimelineService.this) > 0 && SystemClock.elapsedRealtime() >= awayNext) {
                awayNext = SystemClock.elapsedRealtime() + 5 * 60_000;
                Away.send(TimelineService.this);
            }
            askPlace();
            main.postDelayed(this, 60_000);
        }
    };

    private boolean driving, dense;
    private void setMoving(boolean m) {
        moving = m;
        lm.removeUpdates(this);
        lm.removeUpdates(others);
        lm.removeUpdates(look);
        if (plan.disabled || TimelineBoundary.blocked(this,System.currentTimeMillis()) != null) {
            feel(false);
            stopSelf();
            return;
        }
        boolean gps = lm.isProviderEnabled(LocationManager.GPS_PROVIDER) && fine(this);
        boolean net = lm.getAllProviders().contains(LocationManager.NETWORK_PROVIDER) && lm.isProviderEnabled(LocationManager.NETWORK_PROVIDER);
        boolean fast = m && (net || saves != Power.SUPER); // GPS alone never goes fast in super saving
        android.os.BatteryManager battery = getSystemService(android.os.BatteryManager.class);
        long preferred = fast ? plan.movingMs : plan.stillMs;
        long ms = detail == Detail.MEDIUM
                ? WorkPolicy.location(preferred, fast, driving, saves, battery != null && battery.isCharging())
                : preferred;
        float metres = fast ? plan.movingM : plan.stillM;
        feel(!m && plan.close);
        try {
            // GPS on the way; while still only on a phone without network location (no Google or microG)
            if (gps && plan.requestGps(net, m, saves)) lm.requestLocationUpdates(LocationManager.GPS_PROVIDER, ms, metres, this, Looper.getMainLooper());
            if (net) lm.requestLocationUpdates(LocationManager.NETWORK_PROVIDER, Math.max(ms, 30_000), metres, this, Looper.getMainLooper());
            lm.requestLocationUpdates(LocationManager.PASSIVE_PROVIDER, dense ? 0 : ms, dense ? 0 : metres, others, Looper.getMainLooper());
        } catch (SecurityException e) {
            state = "Can't record: allow location access for RaidPilot";
            return;
        }
        if (!gps && !net) state = "Location is off on this phone";
        else state = (m ? "Recording (moving)" : "Recording (still: saving battery)") + " · " + Detail.NAMES[detail] + (saves == Power.OFF ? "" : ". " + Power.NAMES[saves] + " is on");
    }

    /**
     * Feels when the phone sets off, for High: a small sensor of its own notices walking or a car, and hardly
     * uses anything. Without it a trip starts where the next look for a position finds the phone somewhere else.
     */
    private void feel(boolean on) {
        SensorManager sm = getSystemService(SensorManager.class);
        Sensor s = sm == null ? null : sm.getDefaultSensor(Sensor.TYPE_SIGNIFICANT_MOTION);
        if (s == null) return;
        sm.cancelTriggerSensor(setOff, s);
        if (on) sm.requestTriggerSensor(setOff, s);
    }

    private final TriggerEventListener setOff = new TriggerEventListener() {
        @Override public void onTrigger(TriggerEvent e) {
            if (!running || moving || !plan.close) return;
            lastMoveAt = SystemClock.elapsedRealtime() - plan.stillAfter + SET_OFF_MS;
            setMoving(true);
        }
    };

    /** Positions another app asked for. This app's own come here too, and are told apart by their time. */
    private final LocationListener others = new LocationListener() {
        @Override public void onLocationChanged(Location l) { overheard(l); }
        @Override public void onProviderEnabled(String p) { }
        @Override public void onProviderDisabled(String p) { }
        @Override public void onStatusChanged(String p, int s, Bundle b) { }
    };

    private void overheard(Location l) {
        if (l == null || !running || !TimelineBoundary.accepts(this,l.getTime(),System.currentTimeMillis())) return;
        if (!dense || !useNavigation()) {
            onLocationChanged(l);
            return;
        }
        Location before = heard;
        heard = l;
        long gap = last == null ? Long.MAX_VALUE : l.getTime() - last.getTime();
        if (gap <= 0) return;
        // closer together than this app asks for by itself
        boolean close = before != null && l.getTime() - before.getTime() <= (plan.close ? 3_000 : CLOSE_MS);
        if (close && l.hasAccuracy() && l.getAccuracy() <= 50 && l.hasSpeed() && l.getSpeed() >= DRIVING) {
            long now = SystemClock.elapsedRealtime();
            if (now - followedAt > 5 * 60_000) { via = ""; askAt = now; asked = 0; } // another drive, maybe with another app
            followedAt = now;
            if (now >= askAt) { askAt = now + (via.isEmpty() && asked++ < 4 ? 20_000 : ASK_MS); whoLeads(); }
            if (gap >= CLOSE_MS || gap >= TURN_MS && turned(last, l)) keep(l);
        } else if (last == null || gap >= OTHER_MS && last.distanceTo(l) >= Power.MOVING_M[Power.OFF]) {
            onLocationChanged(l);
        }
    }

    // ---------- which place is this? ----------

    /** Once a minute: when the phone has been at one spot for a while, look exactly where, then ask (PlaceAsk). */
    private void askPlace() {
        PlaceAsk.Stay s = stay;
        if (plan.low || plan.disabled || Detail.level(this)==Detail.LOW || saves == Power.SUPER) return; // that takes GPS: your hub picks a name by itself
        long now = System.currentTimeMillis(), after = PlaceAsk.after(this);
        boolean away = Away.on(this); // looks exactly where, for the name the hub picks, and asks nothing
        if (s == null || s.done || now < s.next || now - s.from < after || !away && !PlaceAsk.on(this)) return;
        if (!away && (PlaceAsk.night(now, java.util.TimeZone.getDefault()) || !PlaceAsk.allowed(this) || PlaceAsk.quiet(this, s.lat, s.lon, now))) { s.done = true; return; }
        if (s.looks == 0 || s.to - s.from < after / 2) { // no word yet that the phone is still here
            if (s.looks++ >= 3) { s.done = true; return; }
            s.next = now + (s.looks == 1 ? 50_000 : 5 * 60_000);
            lookOnce();
            return;
        }
        if (away || s.tries++ >= 4) { s.done = true; return; }
        s.next = now + s.tries * 5 * 60_000L;
        Context c = getApplicationContext();
        Ui.IO.execute(() -> {
            try {
                boolean done = PlaceAsk.ask(c, s, now);
                main.post(() -> s.done = done);
            } catch (Exception e) { // tried again in a few minutes
                Log.i(TAG, "which place: " + e.getMessage());
            }
        });
    }

    private final LocationListener look = new LocationListener() {
        @Override public void onLocationChanged(Location l) { TimelineService.this.onLocationChanged(l); }
        @Override public void onProviderEnabled(String p) { }
        @Override public void onProviderDisabled(String p) { }
        @Override public void onStatusChanged(String p, int s, Bundle b) { }
    };

    /** The exact position for up to 45 seconds: while the phone lies still, hardly any arrives by itself. */
    private void lookOnce() {
        if (!running || plan.low || Detail.level(this)==Detail.LOW ||
                TimelineBoundary.blocked(this,System.currentTimeMillis())!=null) return;
        try {
            for (String p : new String[]{LocationManager.GPS_PROVIDER, LocationManager.NETWORK_PROVIDER})
                if (lm.getAllProviders().contains(p) && lm.isProviderEnabled(p) && (fine(this) || p.equals(LocationManager.NETWORK_PROVIDER)))
                    lm.requestLocationUpdates(p, 5_000, 0, look, Looper.getMainLooper());
        } catch (SecurityException ignored) { }
        main.postDelayed(() -> lm.removeUpdates(look), 45_000);
    }

    private void stayed(Location l, float acc, float speed) {
        if (!Float.isNaN(speed) && speed >= DRIVING && acc <= 50) stay = null; // on the way
        else if (stay == null) { if (acc <= 200) stay = new PlaceAsk.Stay(l.getTime(), l.getLatitude(), l.getLongitude(), acc); }
        else if (!stay.take(l.getTime(), l.getLatitude(), l.getLongitude(), acc)) stay = new PlaceAsk.Stay(l.getTime(), l.getLatitude(), l.getLongitude(), acc);
    }

    static boolean turned(Location a, Location b) {
        if (!a.hasBearing() || !b.hasBearing()) return false;
        float d = Math.abs(a.getBearing() - b.getBearing()) % 360;
        return Math.min(d, 360 - d) >= TURNED;
    }

    private void whoLeads() {
        Ui.IO.execute(() -> {
            String name = MapApps.now();
            main.post(() -> {
                if (!running || !dense || name.isEmpty()) return; // it may have only just started: the next time
                via = name;
                viaAt = SystemClock.elapsedRealtime();
            });
        });
    }

    /** The map app that leads the way at this moment, or "". */
    private String leads() {
        long now = SystemClock.elapsedRealtime();
        return dense && now - followedAt < 60_000 && now - viaAt < 2 * ASK_MS + 60_000 ? via : "";
    }

    @Override
    public void onLocationChanged(Location l) {
        if (l == null || !running || !TimelineBoundary.accepts(this,l.getTime(),System.currentTimeMillis())) return;
        float acc = l.hasAccuracy() ? l.getAccuracy() : 1000;
        if (acc > 2000 || detail != Detail.level(this)) return;
        // not the same moment twice (GPS and passive), and what else isn't worth a point
        if (last != null && !plan.takes(l.getTime() - last.getTime(), last.distanceTo(l), acc, last.getAccuracy(), l.hasSpeed() && l.getSpeed() >= DRIVING && turned(last, l))) return;
        keep(l);
    }

    private void keep(Location l) {
        long t = l.getTime();
        if (detail != Detail.level(this) || !Detail.interval(this,t)) return;
        if (!dense && last != null && !plan.close) {
            long gap = t-last.getTime();
            long minimum = moving ? plan.movingMs : plan.stillMs;
            if (moving && detail==Detail.MEDIUM && driving && saves==Power.OFF) minimum=30_000;
            if (gap < minimum || last.distanceTo(l) < (moving ? plan.movingM : plan.stillM)) return;
        }
        float acc = l.hasAccuracy() ? l.getAccuracy() : 1000;
        float speed = l.hasSpeed() ? l.getSpeed() : Float.NaN;
        if (acc <= 200) {
            float d = anchor == null ? Float.MAX_VALUE : anchor.distanceTo(l);
            if (d > Math.max(50, acc) || (!Float.isNaN(speed) && speed > 1.5f)) {
                lastMoveAt = SystemClock.elapsedRealtime();
                anchor = l;
                if (!moving && (d > 150 || (!Float.isNaN(speed) && speed > 1.5f))) setMoving(true);
            }
        }
        if (moving && detail == Detail.MEDIUM && saves == Power.OFF && l.hasSpeed() && acc <= 75) {
            boolean nowDriving = speed >= DRIVING || driving && speed >= DRIVING / 2f;
            if (nowDriving != driving) {
                driving = nowDriving;
                setMoving(true);
            }
        }
        last = l;
        stayed(l, acc, speed);
        if (!TimelineStore.record(this, t, TimelineStore.line(t, l.getLatitude(), l.getLongitude(), acc, speed,
                l.hasAltitude() ? l.getAltitude() : Double.NaN, battery(), leads(), false))) return;
        if (TimelineStore.size(this) >= 200 && SystemClock.elapsedRealtime() >= nextUpload) upload();
    }

    // Older Androids call these; without them a provider switched off would crash the service there.
    @Override public void onProviderEnabled(String p) { if (running) setMoving(moving); }
    @Override public void onProviderDisabled(String p) { if (running) setMoving(moving); }
    @Override public void onStatusChanged(String p, int s, Bundle b) { }

    private int battery() {
        try {
            int v = getSystemService(BatteryManager.class).getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY);
            return v >= 0 && v <= 100 ? v : -1;
        } catch (Exception e) {
            return -1;
        }
    }

    /** Sends at once when the phone gets a connection back. */
    private void watchNetwork() {
        netCb = new ConnectivityManager.NetworkCallback() {
            @Override public void onAvailable(Network n) {
                main.post(() -> {
                    backoff = 60_000;
                    if (saves != Power.OFF && SystemClock.elapsedRealtime() - sentAt < Power.UPLOAD_EVERY[saves]) return;
                    nextUpload = 0;
                    if (TimelineStore.size(TimelineService.this) > 0) upload();
                });
            }
        };
        try { getSystemService(ConnectivityManager.class).registerDefaultNetworkCallback(netCb); } catch (Exception e) { netCb = null; }
    }

    // ---------- sending ----------

    /** Sends everything waiting, a batch at a time; on failure tries again later, waiting longer each time. */
    void upload() { upload(getApplicationContext(), this); }

    private static void upload(Context c, TimelineService svc) {
        if (!uploading.compareAndSet(false, true)) return;
        Ui.IO.execute(() -> {
            String err = null;
            try {
                if (!ClipClient.allows(c, "timeline")) { err = "Not signed in to the hub"; return; }
                ClipClient cl = ClipClient.of(c);
                for (int guard = 0; guard < 200; guard++) {
                    List<String> batch = TimelineStore.peek(c, BATCH);
                    if (batch.isEmpty()) break;
                    long asked = System.currentTimeMillis();
                    org.json.JSONObject r = cl.timelinePoints(batch);
                    if (r.has("away")) Away.fromHub(c, r.optBoolean("away"), asked); // a hub from before vacation mode doesn't say
                    TimelineStore.drop(c, batch.size());
                    sp(c).edit().putLong("lastUpload", System.currentTimeMillis()).remove("lastError").apply();
                }
                if (PlaceAsk.waiting(c) > 0) PlaceAsk.sendNow(c); // answers given without a connection
                if (Away.waiting(c) > 0) Away.sendNow(c);
            } catch (ClipClient.SignedOut e) {
                err = "This phone was signed out of the hub";
            } catch (Exception e) {
                err = e.getMessage() == null ? "Can't reach the hub" : e.getMessage();
            } finally {
                final String fe = err;
                if (fe != null) sp(c).edit().putString("lastError", fe).apply();
                uploading.set(false);
                if (svc != null) {
                    svc.main.post(() -> {
                        long now = SystemClock.elapsedRealtime();
                        if (fe == null) { svc.backoff = 60_000; svc.sentAt = now; svc.nextUpload = now + Power.UPLOAD_EVERY[svc.saves]; }
                        else { svc.nextUpload = now + svc.backoff; svc.backoff = Math.min(svc.backoff * 2, 60 * 60_000); }
                    });
                }
            }
        });
    }

    /** "Send now" on the Timeline screen. */
    static void uploadNow(Context c) { upload(c.getApplicationContext(), null); }
}
