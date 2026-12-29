package app.shelf.sync;

import android.app.AlarmManager;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.os.BatteryManager;
import android.os.SystemClock;
import android.os.UserManager;

import androidx.annotation.NonNull;
import androidx.work.ExistingWorkPolicy;
import androidx.work.OneTimeWorkRequest;
import androidx.work.WorkManager;
import androidx.work.Worker;
import androidx.work.WorkerParameters;

import java.time.ZonedDateTime;

/** App owns the battery listener. Android can also start us at a scheduled boundary or after reboot. */
public final class PowerAutomation extends BroadcastReceiver {
    private static final String CHECK = "app.shelf.sync.power.CHECK";
    private static final String BOUNDARY = "app.shelf.sync.power.BOUNDARY";
    private static final IntentFilter BATTERY = new IntentFilter(Intent.ACTION_BATTERY_CHANGED);
    private boolean watching;

    @Override public void onReceive(Context context, Intent intent) {
        App app = (App) context.getApplicationContext();
        String action = intent.getAction();
        if (Intent.ACTION_BATTERY_CHANGED.equals(action) || CHECK.equals(action) || BOUNDARY.equals(action)) {
            app.power.check(app, new PowerPlan(Power.sp(app)), false,
                    Intent.ACTION_BATTERY_CHANGED.equals(action) ? intent : null, BOUNDARY.equals(action));
        } else {
            app.power.start(app);
        }
    }

    void start(App app) {
        // The alarm clock can start the process before credential-protected preferences are available.
        if (!app.getSystemService(UserManager.class).isUserUnlocked()) return;
        PowerPlan plan = new PowerPlan(Power.sp(app));
        if (plan.enabled()) configure(app, plan, false);
    }

    void configure(App app, PowerPlan plan, boolean save) {
        if (watching != plan.watchesBattery()) {
            if (watching) app.unregisterReceiver(this);
            else app.registerReceiver(this, BATTERY);
            watching = plan.watchesBattery();
        }
        AlarmManager alarms = app.getSystemService(AlarmManager.class);
        PendingIntent check = alarm(app, CHECK);
        if (watching) {
            // Catch up if Android stopped the process. This alarm never wakes a sleeping phone.
            long interval = AlarmManager.INTERVAL_FIFTEEN_MINUTES;
            alarms.setInexactRepeating(AlarmManager.ELAPSED_REALTIME, SystemClock.elapsedRealtime() + interval, interval, check);
        } else {
            alarms.cancel(check);
        }
        check(app, plan, save, null, true);
    }

    private void check(App app, PowerPlan plan, boolean save, Intent sample, boolean schedule) {
        if (plan.watchesBattery() && sample == null) sample = app.registerReceiver(null, BATTERY);
        int charge = percent(sample);
        boolean plugged = sample != null && sample.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) != 0;
        PowerPlan.State state = plan.evaluate(ZonedDateTime.now(), charge, plugged);
        Power.automatic(app, state.mode, save ? plan : null);
        if (schedule) schedule(app, state.next);
    }

    static int percent(Intent sample) {
        if (sample == null || !sample.getBooleanExtra(BatteryManager.EXTRA_PRESENT, true)) return -1;
        int level = sample.getIntExtra(BatteryManager.EXTRA_LEVEL, -1);
        int scale = sample.getIntExtra(BatteryManager.EXTRA_SCALE, 0);
        return level < 0 || scale <= 0 || level > scale ? -1 : (int) (100L * level / scale);
    }

    // A receiver can lose its process as soon as it returns. Persist the replan and coalesce rapid changes.
    static void replan(Context c) {
        WorkManager.getInstance(c).enqueueUniqueWork("power-plan", ExistingWorkPolicy.REPLACE,
                new OneTimeWorkRequest.Builder(Replan.class).build());
    }

    public static final class Replan extends Worker {
        public Replan(@NonNull Context c, @NonNull WorkerParameters p) { super(c, p); }

        @NonNull @Override public Result doWork() {
            Scheduler.scheduleAll(getApplicationContext());
            GlanceWorker.plan(getApplicationContext());
            PhoneSync.plan(getApplicationContext());
            return Result.success();
        }
    }

    private static PendingIntent alarm(Context c, String action) {
        return PendingIntent.getBroadcast(c, 0, new Intent(c, PowerAutomation.class).setAction(action), PendingIntent.FLAG_IMMUTABLE);
    }

    private static void schedule(Context c, long next) {
        AlarmManager alarms = c.getSystemService(AlarmManager.class);
        PendingIntent boundary = alarm(c, BOUNDARY);
        if (next == Long.MAX_VALUE) {
            alarms.cancel(boundary);
            return;
        }
        if (AlarmClock.exact(c)) {
            try {
                alarms.setExactAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, next, boundary);
                return;
            } catch (SecurityException ignored) { /* Access changed while setting the alarm. */ }
        }
        alarms.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, next, boundary);
    }
}
