package app.shelf.sync;

import android.content.Context;

import androidx.annotation.NonNull;
import androidx.work.Constraints;
import androidx.work.ExistingPeriodicWorkPolicy;
import androidx.work.ExistingWorkPolicy;
import androidx.work.NetworkType;
import androidx.work.OneTimeWorkRequest;
import androidx.work.PeriodicWorkRequest;
import androidx.work.WorkManager;
import androidx.work.Worker;
import androidx.work.WorkerParameters;

import java.util.concurrent.TimeUnit;

/** Keeps the figures on the Server and Pi-hole widgets fresh, only while there is one. */
public class GlanceWorker extends Worker {
    public GlanceWorker(@NonNull Context c, @NonNull WorkerParameters p) { super(c, p); }

    @NonNull
    @Override
    public Result doWork() {
        Widgets.refresh(getApplicationContext(), false);
        Widgets.figures(getApplicationContext()); // also without news: how old they are changes, and a pause may be over
        return Result.success();
    }

    static void plan(Context c) {
        WorkManager wm = WorkManager.getInstance(c);
        int minutes = Power.FIGURES[Power.level(c)];
        if (minutes == 0 || Widgets.parts(c).isEmpty()) { wm.cancelUniqueWork("glance"); return; }
        wm.enqueueUniquePeriodicWork("glance", ExistingPeriodicWorkPolicy.UPDATE, new PeriodicWorkRequest.Builder(GlanceWorker.class, minutes, TimeUnit.MINUTES)
                .setConstraints(new Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).setRequiresBatteryNotLow(true).build()).build());
    }

    /** Once more when Pi-hole's pause is over. */
    static void after(Context c, long seconds) {
        WorkManager.getInstance(c).enqueueUniqueWork("glance-after", ExistingWorkPolicy.REPLACE,
                new OneTimeWorkRequest.Builder(GlanceWorker.class).setInitialDelay(seconds, TimeUnit.SECONDS).build());
    }
}
