package app.shelf.sync;

import android.app.Notification;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.util.Log;

import androidx.annotation.NonNull;
import androidx.work.Constraints;
import androidx.work.Data;
import androidx.work.ExistingPeriodicWorkPolicy;
import androidx.work.ExistingWorkPolicy;
import androidx.work.ForegroundInfo;
import androidx.work.NetworkType;
import androidx.work.OneTimeWorkRequest;
import androidx.work.OutOfQuotaPolicy;
import androidx.work.PeriodicWorkRequest;
import androidx.work.WorkManager;
import androidx.work.Worker;
import androidx.work.WorkerParameters;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.RandomAccessFile;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.concurrent.TimeUnit;

/** Sends this phone's apps to RaidPilot, or installs the chosen ones from there, also while the screen is closed. */
public class AppsWorker extends Worker {
    private static final int NOTIFY = 7120, NOTIFY_DONE = 7121;

    /** What it's doing, for the screen. */
    static final class Live {
        volatile boolean install;
        volatile String app = "";
        volatile int at, of;
        volatile long done, total; // bytes of all of them together
    }

    static volatile Live live;

    public AppsWorker(@NonNull Context c, @NonNull WorkerParameters p) { super(c, p); }

    // ---------- starting it ----------

    static void backup(Context c) { start(c, "backup"); }

    static void install(Context c, List<String> ids) {
        PhoneApps.sp(c).edit().putString("install", String.join(",", ids)).commit();
        start(c, "install");
    }

    private static void start(Context c, String what) {
        WorkManager.getInstance(c).enqueueUniqueWork("apps", ExistingWorkPolicy.KEEP, new OneTimeWorkRequest.Builder(AppsWorker.class)
                .setConstraints(new Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
                .setExpedited(OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST)
                .setInputData(new Data.Builder().putString("what", what).build()).build());
    }

    static void stop(Context c) { WorkManager.getInstance(c).cancelUniqueWork("apps"); }

    /** Once a day by itself, on Wi-Fi and while charging. */
    static void plan(Context c) {
        WorkManager wm = WorkManager.getInstance(c);
        if (!PhoneApps.auto(c)) { wm.cancelUniqueWork("apps-auto"); return; }
        wm.enqueueUniquePeriodicWork("apps-auto", ExistingPeriodicWorkPolicy.KEEP, new PeriodicWorkRequest.Builder(AppsWorker.class, 24, TimeUnit.HOURS)
                .setConstraints(new Constraints.Builder().setRequiredNetworkType(NetworkType.UNMETERED).setRequiresCharging(true).build())
                .setInputData(new Data.Builder().putString("what", "backup").putBoolean("auto", true).build()).build());
    }

    // ---------- doing it ----------

    @NonNull
    @Override
    public Result doWork() {
        Context c = getApplicationContext();
        boolean install = "install".equals(getInputData().getString("what")), auto = getInputData().getBoolean("auto", false);
        synchronized (AppsWorker.class) {
            if (live != null) return Result.success();
            live = new Live();
            live.install = install;
        }
        try { setForegroundAsync(getForegroundInfo()).get(); } catch (Exception ignored) { } // Android can refuse at a start from the background; it still runs
        List<String> bad = new ArrayList<>();
        int good = 0;
        try {
            if (!ClipClient.allows(c, "apps")) throw new IOException("Sign in to RaidPilot first: menu → Clipboard sync");
            good = install ? installAll(c, bad) : backupAll(c, bad);
        } catch (Exception e) {
            Log.w("apps", String.valueOf(e));
            if (!isStopped()) bad.add(e instanceof ClipClient.SignedOut || e.getMessage() == null ? "This phone was signed out of RaidPilot" : e.getMessage());
        } finally {
            boolean stopped = isStopped();
            live = null;
            pruneParts(new File(c.getCacheDir(), "apps"));
            if (good > 0 || !bad.isEmpty() || !auto) {
                try {
                    PhoneApps.sp(c).edit().putString("last", new JSONObject().put("install", install).put("good", good).put("at", System.currentTimeMillis()).put("stopped", stopped).put("bad", new JSONArray(bad)).toString()).apply();
                } catch (org.json.JSONException ignored) { }
                if (!stopped && (!auto || !bad.isEmpty())) said(c, install, good, bad);
            }
        }
        return Result.success();
    }

    private int backupAll(Context c, List<String> bad) throws Exception {
        ClipClient hub = ClipClient.of(c);
        Set<String> skip = PhoneApps.skipped(c);
        List<PhoneApps.App> mine = PhoneApps.mine(c);
        mine.removeIf(a -> skip.contains(a.pkg));
        if (mine.isEmpty()) throw new IOException("There are no apps ticked");
        JSONArray l = hub.phoneAppsReport(PhoneApps.report(c, mine)).optJSONArray("need");
        Set<String> need = new HashSet<>();
        for (int i = 0; l != null && i < l.length(); i++) need.add(l.optString(i));
        mine.removeIf(a -> !need.contains(a.id));
        Live v = live;
        v.of = mine.size();
        for (PhoneApps.App a : mine) v.total += a.size();
        int good = 0;
        long before = 0;
        for (PhoneApps.App a : mine) {
            if (isStopped()) break;
            v.at++;
            v.app = a.label;
            v.done = before;
            show();
            try {
                send(c, hub, a, before);
                good++;
            } catch (ClipClient.SignedOut e) {
                throw e;
            } catch (ClipClient.Refused e) {
                if (e.status == 507 || e.status == 404) throw e; // no room, or switched off: the same for the rest
                bad.add(a.label + ": " + e.getMessage());
            } catch (IOException e) {
                if (isStopped()) break;
                bad.add(a.label + ": " + e.getMessage());
            }
            before += a.size();
        }
        return good;
    }

    private void send(Context c, ClipClient hub, PhoneApps.App a, long before) throws Exception {
        JSONObject r = hub.phoneAppsBegin(new JSONObject().put("app", PhoneApps.json(a)).put("from", PhoneApps.phoneName()).put("icon", PhoneApps.icon(c, a.pkg)));
        JSONObject at = r.optJSONObject("at");
        String id = r.optString("id");
        int piece = (int) Math.max(1 << 16, Math.min(8 << 20, r.optLong("piece", 8 << 20)));
        long sent = 0;
        for (PhoneApps.Part p : a.parts) {
            long n = at == null ? 0 : at.optLong(p.name);
            long base = before + sent;
            if (hub.phoneAppsFile(id, p, n, d -> { live.done = base + d; show(); }, this::isStopped)) { sent += p.size; continue; }
            int tries = 0;
            byte[] buf = new byte[(int) Math.min(piece, Math.max(1, p.size))];
            try (RandomAccessFile f = new RandomAccessFile(p.path, "r")) {
                while (n < p.size) {
                    if (isStopped()) throw new IOException("stopped");
                    f.seek(n);
                    int k = (int) Math.min(piece, p.size - n);
                    f.readFully(buf, 0, k);
                    try {
                        n = hub.phoneAppsPiece(id, p.name, n, buf, k);
                        tries = 0;
                    } catch (ClipClient.SignedOut e) {
                        throw e;
                    } catch (ClipClient.Refused e) {
                        if (e.status == 413 && piece > 1 << 18) { piece >>= 1; continue; } // a proxy in front of RaidPilot that takes less at once
                        if (e.status < 500 || e.status == 507 || ++tries > 6) throw e;
                        Thread.sleep(1000L << tries);
                    } catch (IOException e) { // the connection dropped: on from where the hub has it
                        if (++tries > 6) throw e;
                        Thread.sleep(1000L << tries);
                    }
                    live.done = before + sent + n;
                    show();
                }
            }
            sent += p.size;
        }
        hub.phoneAppsDone(id);
    }

    private int installAll(Context c, List<String> bad) throws Exception {
        if (!ClipWatch.shizukuAllowed()) throw new IOException("Shizuku isn't running, or hasn't allowed RaidPilot");
        ClipClient hub = ClipClient.of(c);
        List<String> ids = List.of(PhoneApps.sp(c).getString("install", "").split(","));
        List<PhoneApps.App> l = PhoneApps.backup(hub.phoneApps());
        l.removeIf(a -> !ids.contains(a.id));
        Live v = live;
        v.of = l.size();
        for (PhoneApps.App a : l) v.total += a.size();
        int good = 0;
        long before = 0;
        File dir = new File(c.getCacheDir(), "apps");
        for (PhoneApps.App a : l) {
            if (isStopped()) break;
            v.at++;
            v.app = a.label;
            v.done = before;
            show();
            pruneParts(dir);
            try {
                if (!dir.mkdirs() && !dir.isDirectory()) throw new IOException("there's no room on this phone");
                if (dir.getUsableSpace() < a.size() * 2 + (200L << 20)) throw new IOException("there's no room on this phone");
                List<File> files = new ArrayList<>();
                List<String> names = new ArrayList<>();
                long got = before;
                for (int i = 0; i < a.parts.size(); i++) {
                    PhoneApps.Part p = a.parts.get(i);
                    if (!p.sha256.matches("[a-f0-9]{64}")) throw new IOException("Missing APK checksum");
                    File f = new File(dir, p.sha256 + ".apk");
                    fetch(hub, a, i, p, f, got);
                    got += p.size;
                    files.add(f);
                    names.add(i + ".apk");
                }
                PhoneApps.check(c, files.get(0), a);
                PhoneApps.install(files, names, (d, t) -> { if (isStopped()) throw new IOException("stopped"); });
                for (File file : files) file.delete();
                good++;
            } catch (ClipClient.SignedOut e) {
                throw e;
            } catch (Exception e) {
                if (isStopped()) break;
                bad.add(a.label + ": " + e.getMessage());
            }
            before += a.size();
        }
        return good;
    }

    private void fetch(ClipClient hub, PhoneApps.App a, int part, PhoneApps.Part p, File to, long before) throws Exception {
        for (int tries = 0; ; tries++) {
            try {
                String sum = hub.phoneAppsFetch(a.id, part, to, p.size, n -> {
                    if (isStopped()) throw new IOException("stopped");
                    live.done = before + n;
                    show();
                });
                if (sum.equals(p.sha256) && to.length() == p.size) return;
                if (!to.delete()) throw new ClipClient.Refused(0, "the file didn't arrive as it was sent");
                throw new IOException("the file didn't arrive as it was sent");
            } catch (ClipClient.SignedOut | ClipClient.Refused e) {
                throw e;
            } catch (IOException e) {
                if (isStopped() || tries >= 4) throw e;
                Thread.sleep(1500L << tries);
            }
        }
    }

    private static void pruneParts(File dir) {
        File[] l = dir.listFiles();
        long cutoff = System.currentTimeMillis() - 24L * 3600_000;
        if (l != null) for (File f : l) {
            if (f.lastModified() < cutoff || !f.getName().matches("[a-f0-9]{64}\\.apk")) f.delete();
        }
    }

    // ---------- saying it ----------

    private long shown;

    private void show() {
        long now = System.currentTimeMillis();
        if (now - shown < 900) return;
        shown = now;
        try { setForegroundAsync(getForegroundInfo()); } catch (Exception ignored) { }
    }

    @NonNull
    @Override
    public ForegroundInfo getForegroundInfo() {
        Context c = getApplicationContext();
        SyncWorker.channels(c);
        Live v = live;
        boolean install = v != null && v.install;
        Notification.Builder b = new BackgroundNotice(c, SyncWorker.CH_PROGRESS).setSmallIcon(R.drawable.ic_notify)
                .setContentTitle(install ? "Installing apps" : "Backing up apps").setContentText(v == null || v.of == 0 ? "Looking what's there" : v.at + " of " + v.of + ": " + v.app)
                .setContentIntent(open(c));
        if (v != null && v.total > 0) b.setProgress(1000, (int) (v.done * 1000 / v.total), false); else b.setProgress(0, 0, true);
        return Build.VERSION.SDK_INT >= 29 ? new ForegroundInfo(NOTIFY, b.build(), ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC) : new ForegroundInfo(NOTIFY, b.build());
    }

    private static PendingIntent open(Context c) { return PendingIntent.getActivity(c, 73, new Intent(c, AppsActivity.class), PendingIntent.FLAG_IMMUTABLE); }

    static String sum(boolean install, int good, int bad) {
        String s = good == 0 && bad == 0 ? install ? "Nothing was installed" : "Everything was there already" : good == 1 ? install ? "1 app installed" : "1 app sent" : good + (install ? " apps installed" : " apps sent");
        return s + (bad == 0 ? "" : ", " + bad + " not");
    }

    private static void said(Context c, boolean install, int good, List<String> bad) {
        SyncWorker.channels(c);
        try {
            c.getSystemService(NotificationManager.class).notify(NOTIFY_DONE, new Notification.Builder(c, SyncWorker.CH_RESULT).setSmallIcon(R.drawable.ic_notify)
                    .setContentTitle(sum(install, good, bad.size())).setContentText(bad.isEmpty() ? "" : bad.get(0)).setStyle(new Notification.BigTextStyle().bigText(String.join("\n", bad)))
                    .setAutoCancel(true).setContentIntent(open(c)).build());
        } catch (SecurityException ignored) { }
    }
}
