package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Handler;
import android.os.Looper;
import android.widget.Toast;

import androidx.annotation.NonNull;
import androidx.work.*;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.Date;
import java.util.concurrent.FutureTask;
import java.util.concurrent.TimeUnit;

/** Portable settings only. The subscription and its merge baseline belong to one HTTPS sign-in. */
public final class PhoneSync extends Worker {
    private static final String NAME = "phone-settings";
    private static final Object LOCK = new Object();

    public PhoneSync(@NonNull Context c, @NonNull WorkerParameters params) { super(c, params); }

    private static SharedPreferences prefs(Context c) { return c.getSharedPreferences(NAME, 0); }

    private static boolean enabled(Context c) {
        String account = prefs(c).getString("account", "");
        return !account.isEmpty() && account.equals(SmsWorker.account(c));
    }

    static void toggle(Context c, boolean on) {
        WorkManager wm = WorkManager.getInstance(c);
        SharedPreferences.Editor e = prefs(c).edit().clear();
        if (on && ClipClient.allows(c, "settings") && !SmsWorker.account(c).isEmpty()) {
            e.putString("account", SmsWorker.account(c)).apply();
            plan(c);
            changed(c);
        } else {
            e.apply();
            wm.cancelUniqueWork(NAME);
            wm.cancelUniqueWork(NAME + "-now");
        }
    }

    static void plan(Context c) {
        if (!enabled(c)) return;
        WorkManager.getInstance(c).enqueueUniquePeriodicWork(NAME, ExistingPeriodicWorkPolicy.UPDATE,
                new PeriodicWorkRequest.Builder(PhoneSync.class, WorkPolicy.hours(Power.level(c)), TimeUnit.HOURS)
                        .setConstraints(SmsWorker.network()).build());
    }

    static void changed(Context c) {
        if (enabled(c)) WorkManager.getInstance(c).enqueueUniqueWork(NAME + "-now", ExistingWorkPolicy.REPLACE,
                new OneTimeWorkRequest.Builder(PhoneSync.class).setConstraints(SmsWorker.network()).build());
    }

    static JSONObject snapshot(Context c) throws JSONException {
        JSONObject values = new JSONObject();
        PowerPlan plan = new PowerPlan(Power.sp(c));
        for (PowerPlan.Rule r : new PowerPlan.Rule[]{plan.saving, plan.superSaving}) {
            values.put(r.key + "scheduled", r.scheduled ? 1 : 0).put(r.key + "days", r.days)
                    .put(r.key + "start", r.start).put(r.key + "end", r.end)
                    .put(r.key + "battery", r.battery ? 1 : 0).put(r.key + "percent", r.percent);
        }
        return values.put("notifyAll", ClipClient.notifyAll(c) ? 1 : 0)
                .put("small", Alerts.sp(c).getBoolean("small", true) ? 1 : 0);
    }

    private static int number(JSONObject v, String key, int min, int max) throws JSONException {
        int n = v.getInt(key);
        if (n < min || n > max) throw new JSONException("Invalid phone setting");
        return n;
    }

    static boolean same(JSONObject a, JSONObject b) {
        if (a.length() != b.length()) return false;
        for (java.util.Iterator<String> i = a.keys(); i.hasNext();) {
            String k = i.next();
            if (!a.optString(k).equals(b.optString(k))) return false;
        }
        return true;
    }

    static void apply(App app, JSONObject v) throws JSONException {
        if (v.length() != 14) throw new JSONException("Incomplete settings");
        PowerPlan plan = new PowerPlan(Power.sp(app));
        boolean powerChanged = false;
        JSONObject old = snapshot(app);
        for (PowerPlan.Rule r : new PowerPlan.Rule[]{plan.saving, plan.superSaving}) {
            r.scheduled = number(v, r.key + "scheduled", 0, 1) == 1;
            r.days = number(v, r.key + "days", 0, 127);
            r.start = number(v, r.key + "start", 0, 1439);
            r.end = number(v, r.key + "end", 0, 1439);
            r.battery = number(v, r.key + "battery", 0, 1) == 1;
            r.percent = number(v, r.key + "percent", 1, 100);
            for (String field : new String[]{"scheduled", "days", "start", "end", "battery", "percent"})
                powerChanged |= v.getInt(r.key + field) != old.getInt(r.key + field);
        }
        if (plan.error() != null) throw new JSONException("Invalid schedule");
        boolean notify = number(v, "notifyAll", 0, 1) == 1;
        boolean small = number(v, "small", 0, 1) == 1;
        if (powerChanged) app.power.configure(app, plan, true);
        ClipClient.sp(app).edit().putBoolean("notifyAll", notify).apply();
        Alerts.sp(app).edit().putBoolean("small", small).apply();
    }

    @NonNull @Override public Result doWork() {
        synchronized (LOCK) {
            App app = (App) getApplicationContext();
            String hub = ClipClient.hub(app), token = ClipClient.token(app);
            String key = SmsWorker.binding(hub, token);
            SharedPreferences p = prefs(app);
            if (key.isEmpty() || !key.equals(p.getString("account", ""))) return Result.success();
            try {
                JSONObject local = snapshot(app), request = new JSONObject().put("values", local);
                String base = p.getString("base", "");
                if (!base.isEmpty()) request.put("base", new JSONObject(base));
                JSONObject result = new ClipClient(hub, token).phoneSettings(request);
                JSONObject values = result.getJSONObject("current").getJSONObject("values");
                FutureTask<Result> commit = new FutureTask<>(() -> {
                    if (isStopped() || !enabled(app) || !key.equals(SmsWorker.account(app))) return Result.success();
                    // A user can make another edit while the request is in flight.
                    if (!same(local, snapshot(app))) return Result.retry();
                    if (!same(local, values)) apply(app, values);
                    p.edit().putString("base", values.toString()).putString("history", result.optString("previous", "[]"))
                            .putString("status", "Last sync · " + new Date()).apply();
                    return Result.success();
                });
                new Handler(Looper.getMainLooper()).post(commit);
                return commit.get();
            } catch (Exception failure) {
                if (key.equals(p.getString("account", ""))) p.edit().putString("status", "Waiting to sync. Check your sign-in and Docker version.").apply();
                return getRunAttemptCount() < 3 ? Result.retry() : Result.failure();
            }
        }
    }

    static void show(Activity a) {
        boolean on = enabled(a);
        String text = "Sync both power schedules, battery rules, clipboard notification preference and small alerts with your other phones. Each phone keeps its permissions, accounts, live power mode and security keys.\n\n"
                + "The first saved change wins a clash. Other versions stay in the last 20 settings backups. Your first sync uses existing hub settings.";
        AlertDialog.Builder d = new AlertDialog.Builder(a).setTitle("Sync phone settings");
        if (on) {
            text += "\n\n" + prefs(a).getString("status", "Waiting for first sync");
            d.setPositiveButton("Sync now", (x, w) -> changed(a))
                    .setNeutralButton("Backups", (x, w) -> backups(a))
                    .setNegativeButton("Turn off", (x, w) -> toggle(a, false));
        } else {
            d.setNegativeButton("Cancel", null);
            if (SmsWorker.account(a).isEmpty() || !ClipClient.allows(a, "settings")) {
                text += "\n\nPair this phone with shared phone settings enabled.";
                d.setPositiveButton("Pair phone", (x, w) -> a.startActivity(new Intent(a, PhonePairActivity.class)));
            } else d.setPositiveButton("Turn on", (x, w) -> toggle(a, true));
        }
        Ui.closable(d.setMessage(text).create());
    }

    private static void backups(Activity a) {
        String key = SmsWorker.account(a);
        JSONArray list;
        try { list = new JSONArray(prefs(a).getString("history", "[]")); }
        catch (JSONException e) { list = new JSONArray(); }
        String[] labels = new String[list.length()];
        JSONObject[] values = new JSONObject[list.length()];
        for (int i = 0; i < labels.length; i++) {
            JSONObject entry = list.optJSONObject(i);
            if (entry == null) return;
            labels[i] = entry.optString("device") + " · " + new Date(entry.optLong("when"));
            values[i] = entry.optJSONObject("values");
        }
        AlertDialog.Builder d = new AlertDialog.Builder(a).setTitle("Settings backups").setNegativeButton("Close", null);
        if (labels.length == 0) d.setMessage("No previous settings yet. Sync changes to save a backup.");
        else d.setItems(labels, (dialog, i) -> Ui.closable(new AlertDialog.Builder(a).setTitle("Restore settings?")
                .setMessage(labels[i] + "\n\nThis will replace the shared preferences on linked phones. Any unsynced edits on this phone will be lost.")
                .setNegativeButton("Cancel", null).setPositiveButton("Restore", (x, w) -> {
                    if (!enabled(a) || !key.equals(SmsWorker.account(a)) || values[i] == null) return;
                    try {
                        apply((App) a.getApplication(), values[i]);
                        changed(a);
                    } catch (JSONException e) {
                        Toast.makeText(a, "Invalid settings backup", Toast.LENGTH_LONG).show();
                    }
                }).create()));
        Ui.closable(d.create());
    }
}
