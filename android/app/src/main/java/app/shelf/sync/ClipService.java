package app.shelf.sync;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.content.pm.ServiceInfo;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PersistableBundle;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.util.ArrayList;
import java.util.List;

/**
 * Keeps the phone connected to the hub's clipboard stream while clipboard sync is on, so text,
 * pictures and one-time codes from the PC arrive at once. It runs as a foreground service with a
 * quiet notification (Android stops background connections otherwise).
 */
public class ClipService extends Service {
    static final String TAG = "ShelfClip";
    static final String CH_SERVICE = "clip_service", CH_CODES = "clip_codes", CH_ITEMS = "clip_items";
    static final int ID_SERVICE = 7101;

    /** What the window shows: the hub's recent items and the connection state. */
    static final List<JSONObject> items = new ArrayList<>();
    static volatile String state = "Not connected";
    static final java.util.Set<Runnable> observers = new java.util.concurrent.CopyOnWriteArraySet<>();
    static void changed() {
        for (Runnable observer : observers) observer.run();
    }
    private static void statusChanged(String message) {
        state = message;
        changed();
    }
    static volatile String you = "";

    private Thread worker;
    private volatile ClipClient line;     // the live connection
    private volatile boolean slow, again; // whether it saves power; made anew for a changed answer
    private final Handler main = new Handler(Looper.getMainLooper());

    // ---------- starting and stopping ----------

    static void sync(Context c) {
        Widgets.clip(c);
        Intent i = new Intent(c, ClipService.class);
        if (ClipClient.signedIn(c) && ClipClient.on(c)) {
            try {
                c.startForegroundService(i);
            } catch (Exception e) {
                Log.w(TAG, "cannot start clipboard sync now: " + e);
            }
        } else {
            c.stopService(i);
            statusChanged(ClipClient.signedIn(c) ? "Off" : "Not signed in");
        }
    }

    @Override public IBinder onBind(Intent i) { return null; }

    @Override
    public void onCreate() {
        super.onCreate();
        channels(this);
        Power.sp(this).registerOnSharedPreferenceChangeListener(powerChanged);
        // The phone was unlocked: a good moment for fresh figures on the widgets.
        registerReceiver(unlocked, new IntentFilter(Intent.ACTION_USER_PRESENT));
    }

    private final BroadcastReceiver unlocked = new BroadcastReceiver() {
        @Override public void onReceive(Context c, Intent i) { int old = Power.FIGURES_OLD[Power.level(c)]; if (old > 0) Widgets.refreshIfOld(c, old, false); Codes.check(c); }
    };

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        Notification n = new BackgroundNotice(this, CH_SERVICE)
                .setSmallIcon(R.drawable.ic_clip)
                .setContentTitle("Clipboard sync is on")
                .setContentText("Copies and codes from your other devices arrive here")
                .setContentIntent(PendingIntent.getActivity(this, 0, new Intent(this, ClipActivity.class), PendingIntent.FLAG_IMMUTABLE))
                .build();
        if (Build.VERSION.SDK_INT >= 34) startForeground(ID_SERVICE, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
        else startForeground(ID_SERVICE, n);
        if (!ClipClient.signedIn(this) || !ClipClient.on(this)) {
            stopSelf();
            return START_NOT_STICKY;
        }
        Codes.check(this); // Android sometimes drops the code listener after an update
        Keeper.plan(this);
        if (worker == null || !worker.isAlive()) {
            worker = new Thread(this::run, "clip-stream");
            worker.start();
        }
        applyPower();
        return START_STICKY;
    }

    private final SharedPreferences.OnSharedPreferenceChangeListener powerChanged = Power.listener(this::applyPower);

    private void applyPower() {
        if (slow != (Power.level(this) != Power.OFF)) {
            again = true;
            ClipClient l = line;
            if (l != null) Ui.URGENT.execute(l::hangUp);
        }
        ClipWatch.start(this);
    }

    @Override
    public void onDestroy() {
        if (worker != null) worker.interrupt();
        ClipWatch.stop(this);
        Power.sp(this).unregisterOnSharedPreferenceChangeListener(powerChanged);
        unregisterReceiver(unlocked);
        statusChanged("Off");
        super.onDestroy();
    }

    private void run() {
        long wait = 2000;
        while (!Thread.currentThread().isInterrupted()) {
            long start = System.currentTimeMillis();
            statusChanged("Connecting…");
            try {
                again = false;
                slow = Power.level(this) != Power.OFF;
                line = ClipClient.of(this);
                line.stream(slow, this::onEvent);
                if (again) continue; // power saving was switched
                statusChanged("Connection dropped, trying again");
            } catch (ClipClient.SignedOut e) {
                ClipClient.sp(this).edit().remove("token").apply();
                statusChanged("Signed out by the hub");
                Widgets.clip(this);
                if (lockedNow()) {
                    statusChanged("The server is locked");
                    post(CH_ITEMS, 7103, new Notification.Builder(this, CH_ITEMS).setSmallIcon(R.drawable.ic_clip)
                            .setContentTitle("The server is locked").setContentText("The panic button was pressed. Tap to unlock it from this phone.")
                            .setContentIntent(PendingIntent.getActivity(this, 3, new Intent(this, UnlockActivity.class), PendingIntent.FLAG_IMMUTABLE))
                            .setAutoCancel(true).build());
                    stopSelf();
                    return;
                }
                post(CH_ITEMS, 7102, new Notification.Builder(this, CH_ITEMS).setSmallIcon(R.drawable.ic_clip)
                        .setContentTitle("Clipboard sync stopped").setContentText("This phone was signed out of the hub. Open RaidPilot to sign in again, under Clipboard sync.")
                        .setContentIntent(PendingIntent.getActivity(this, 1, new Intent(this, ClipActivity.class), PendingIntent.FLAG_IMMUTABLE))
                        .setAutoCancel(true).build());
                stopSelf();
                return;
            } catch (Exception e) {
                if (again) continue;
                statusChanged("Can't reach the hub: " + e.getMessage());
                // can't reach the hub itself: listen for its prompts through the relay meanwhile
                if (Relay.on(this) && Unlocker.setUp(this)) {
                    long t0 = System.currentTimeMillis();
                    try {
                        showNew(Prompts.waitRelay(this));
                        statusChanged("Can't reach the hub; listening through the relay");
                        long el = System.currentTimeMillis() - t0;
                        if (el < 10_000) Thread.sleep(10_000 - el); // a waiting prompt answers at once
                        continue;
                    } catch (InterruptedException ie) {
                        return;
                    } catch (Exception ignored) { }
                }
            }
            if (Thread.currentThread().isInterrupted()) return;
            if (System.currentTimeMillis() - start > 60_000) wait = 2000;
            try { Thread.sleep(wait); } catch (InterruptedException e) { return; }
            wait = Math.min(wait * 2, 60_000);
        }
    }

    // ---------- events ----------

    private void onEvent(String name, JSONObject d, JSONArray list) {
        switch (name) {
            case "hello":
                ClipClient.saveRules(this, d.optJSONObject("rules"));
                you = d.optString("you");
                synchronized (items) {
                    items.clear();
                    JSONArray a = d.optJSONArray("items");
                    for (int i = 0; a != null && i < a.length(); i++) items.add(a.optJSONObject(i));
                }
                statusChanged("Connected");
                if (d.has("relay")) Relay.setUrl(this, d.optString("relay"));
                if (Unlocker.setUp(this)) Ui.URGENT.execute(this::fetchPrompts); // any that came while it was away
                Ui.URGENT.execute(() -> Alerts.check(this));
                break;
            case "notice":
                Ui.URGENT.execute(() -> Alerts.check(this));
                break;
            case "approval":
                showNew(new JSONArray().put(d));
                break;
            case "approval-done":
                Prompts.clear(this, d.optString("id"));
                break;
            case "rules":
                ClipClient.saveRules(this, d);
                break;
            case "delete":
                String id = d.optString("id");
                synchronized (items) { items.removeIf(x -> id.isEmpty() || id.equals(x.optString("id"))); }
                break;
            case "clip":
                synchronized (items) {
                    items.removeIf(x -> d.optString("id").equals(x.optString("id")));
                    items.add(0, d);
                    while (items.size() > 50) items.remove(items.size() - 1);
                }
                if (!d.optString("fromId").equals(you)) onRemote(d);
                break;
            default:
        }
        if (name.equals("hello") || name.equals("clip") || name.equals("delete")) {
            changed();
            Widgets.clip(this);
        }
    }

    /** Something copied on another device. */
    private void onRemote(JSONObject it) {
        String from = it.optString("from", "another device");
        String kind = it.optString("kind");
        String id = it.optString("id");
        if ("otp".equals(kind)) {
            String code = it.optString("code");
            if (ClipClient.autoCopyCodes(this) && ClipClient.receive(this)) {
                main.post(() -> setClip(this, code, true));
            }
            // The code itself is the title, large, with Copy code: a "code delivered" notification.
            Notification.Builder b = new Notification.Builder(this, CH_CODES)
                    .setSmallIcon(R.drawable.ic_key)
                    .setContentTitle(spaced(code))
                    .setContentText("One-time code from " + from + (ClipClient.autoCopyCodes(this) ? " · copied" : ""))
                    .setStyle(new Notification.BigTextStyle().bigText(it.optString("text")))
                    .setCategory(Notification.CATEGORY_MESSAGE)
                    .setTimeoutAfter(10 * 60_000)
                    .setAutoCancel(true)
                    .addAction(new Notification.Action.Builder(null, "Copy code", ClipActions.copy(this, id, code, true)).build());
            post(CH_CODES, notifyId(id), b.build());
            CodePop.show(this, code, from, it.optString("text"), ClipClient.autoCopyCodes(this) && ClipClient.receive(this), notifyId(id));
            return;
        }
        if ("image".equals(kind)) {
            if (ClipClient.imagesOff(this)) return;
            onRemoteImage(it, from, id);
            return;
        }
        String text = it.optString("text");
        boolean put = ClipClient.receive(this);
        if (put) main.post(() -> setClip(this, text, false));
        if (ClipClient.notifyAll(this) || !put) {
            post(CH_ITEMS, notifyId(id), new Notification.Builder(this, CH_ITEMS)
                    .setSmallIcon(R.drawable.ic_clip)
                    .setContentTitle(put ? "Copied from " + from : "Copied on " + from)
                    .setContentText(text)
                    .setStyle(new Notification.BigTextStyle().bigText(text.length() > 600 ? text.substring(0, 600) + "…" : text))
                    .setAutoCancel(true)
                    .addAction(new Notification.Action.Builder(null, "Copy", ClipActions.copy(this, id, text, false)).build())
                    .build());
        }
    }

    private void onRemoteImage(JSONObject it, String from, String id) {
        if (Power.level(this) == Power.SUPER) { // only fetched when you tap
            Notification.Builder b = new Notification.Builder(this, CH_ITEMS).setSmallIcon(R.drawable.ic_clip)
                    .setContentTitle("Picture copied on " + from).setContentText("Super saving is on: it's fetched when you tap Copy picture")
                    .setAutoCancel(true)
                    .addAction(new Notification.Action.Builder(null, "Copy picture", ClipActions.copyImage(this, id)).build());
            if (Build.VERSION.SDK_INT >= 29) b.addAction(new Notification.Action.Builder(null, "Save", ClipActions.save(this, id)).build());
            post(CH_ITEMS, notifyId(id), b.build());
            return;
        }
        File f;
        try {
            f = ClipImages.fetch(this, id);
        } catch (Exception e) {
            Log.w(TAG, "picture " + id + ": " + e);
            return;
        }
        boolean put = ClipClient.receive(this);
        if (put) main.post(() -> setImage(this, id));
        if (ClipClient.notifyAll(this) || !put) {
            Notification.Builder b = new Notification.Builder(this, CH_ITEMS)
                    .setSmallIcon(R.drawable.ic_clip)
                    .setContentTitle((put ? "Picture from " : "Picture copied on ") + from)
                    .setContentText(it.optString("text"))
                    .setAutoCancel(true)
                    .addAction(new Notification.Action.Builder(null, "Copy picture", ClipActions.copyImage(this, id)).build());
            if (Build.VERSION.SDK_INT >= 29) b.addAction(new Notification.Action.Builder(null, "Save", ClipActions.save(this, id)).build());
            Bitmap bmp = ClipImages.preview(f);
            if (bmp != null) b.setLargeIcon(bmp).setStyle(new Notification.BigPictureStyle().bigPicture(bmp));
            post(CH_ITEMS, notifyId(id), b.build());
        }
    }

    static String spaced(String code) {
        if (code.length() == 6) return code.substring(0, 3) + " " + code.substring(3);
        if (code.length() == 8) return code.substring(0, 4) + " " + code.substring(4);
        return code;
    }

    static int notifyId(String id) { return 8000 + (id.hashCode() & 0xfff); }

    private void post(String ch, int id, Notification n) {
        NotificationManager nm = getSystemService(NotificationManager.class);
        try { nm.notify(id, n); } catch (SecurityException ignored) { /* notifications not allowed */ }
    }

    // ---------- the clipboard ----------

    /** Text this app last put on the clipboard: the tile and Share don't send it straight back. */
    static volatile String applied = "";

    static void setClip(Context c, String text, boolean sensitive) {
        ClipboardManager cm = c.getSystemService(ClipboardManager.class);
        ClipData cd = ClipData.newPlainText(sensitive ? "One-time code" : "From RaidPilot", text);
        if (sensitive) { // keeps the code out of the clipboard preview and keyboard suggestions
            PersistableBundle extras = new PersistableBundle();
            extras.putBoolean("android.content.extra.IS_SENSITIVE", true);
            cd.getDescription().setExtras(extras);
        }
        applied = text;
        ClipWatch.appliedAt = android.os.SystemClock.elapsedRealtime();
        cm.setPrimaryClip(cd);
    }

    static void setImage(Context c, String id) {
        Uri u = ClipImages.uri(id);
        ClipboardManager cm = c.getSystemService(ClipboardManager.class);
        applied = "image:" + id;
        ClipWatch.appliedAt = android.os.SystemClock.elapsedRealtime();
        cm.setPrimaryClip(ClipData.newUri(c.getContentResolver(), "Picture from RaidPilot", u));
    }

    static void channels(Context c) {
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        NotificationChannel svc = new NotificationChannel(CH_SERVICE, "Clipboard sync running", NotificationManager.IMPORTANCE_MIN);
        svc.setShowBadge(false);
        nm.createNotificationChannel(svc);
        NotificationChannel codes = new NotificationChannel(CH_CODES, "One-time codes from your other devices", NotificationManager.IMPORTANCE_HIGH);
        codes.setDescription("Pops up at once with a Copy code button");
        nm.createNotificationChannel(codes);
        nm.createNotificationChannel(new NotificationChannel(CH_ITEMS, "Copies from your other devices", NotificationManager.IMPORTANCE_LOW));
    }

    static void saveBytes(File f, byte[] b) throws java.io.IOException {
        File tmp = new File(f.getPath() + ".tmp");
        try (FileOutputStream o = new FileOutputStream(tmp)) { o.write(b); }
        if (!tmp.renameTo(f)) throw new java.io.IOException("cannot save " + f);
    }

    static Bitmap decode(File f, int max) {
        BitmapFactory.Options o = new BitmapFactory.Options();
        o.inJustDecodeBounds = true;
        BitmapFactory.decodeFile(f.getPath(), o);
        int s = 1;
        while (o.outWidth / s > max || o.outHeight / s > max) s *= 2;
        BitmapFactory.Options d = new BitmapFactory.Options();
        d.inSampleSize = s;
        return BitmapFactory.decodeFile(f.getPath(), d);
    }

    /** After a sign-out: was it the panic button? Only asked when this phone can unlock. */
    private boolean lockedNow() {
        if (!Unlocker.setUp(this)) return false;
        try { return Unlocker.check(this).active; } catch (Exception e) { return false; }
    }

    private final java.util.Set<String> shownPrompts = java.util.Collections.synchronizedSet(new java.util.HashSet<>());

    private void showNew(JSONArray list) {
        for (int i = 0; list != null && i < list.length(); i++) {
            JSONObject p = list.optJSONObject(i);
            if (p != null && shownPrompts.add(p.optString("id"))) Prompts.show(this, p);
        }
    }

    private void fetchPrompts() {
        try {
            JSONObject out = Unlocker.get(ClipClient.hub(this) + "/api/approvals", ClipClient.token(this));
            showNew(out.optJSONArray("pending"));
        } catch (Exception ignored) { }
    }
}
