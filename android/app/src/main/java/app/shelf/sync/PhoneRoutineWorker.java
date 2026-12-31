package app.shelf.sync;

import android.content.Context;
import androidx.work.*;

/** Best-effort work, no exact alarms or foreground tracking service. */
public final class PhoneRoutineWorker extends Worker {
    public PhoneRoutineWorker(Context c,WorkerParameters p){super(c,p);}
    @Override public Result doWork(){
        Context c=getApplicationContext();
        if(isStopped()||!PhoneRoutines.enabled(c))return Result.success();
        PhoneRoutines.evaluate(c);
        if(!isStopped()&&getInputData().getBoolean("daily",false)){
            // The periodic worker will plan the next daily occurrence; don't replace self mid-run.
        }else if(!isStopped()&&PhoneRoutines.enabled(c)){
            try{PhoneRoutines.planDaily(c,WorkManager.getInstance(c));}catch(RuntimeException ignored){}
        }
        return Result.success();
    }
}
