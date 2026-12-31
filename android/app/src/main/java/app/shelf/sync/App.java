package app.shelf.sync;

import android.app.Activity;
import android.app.Application;
import android.os.Bundle;

/** Knows whether one of RaidPilot's own screens is in front. */
public class App extends Application implements Application.ActivityLifecycleCallbacks {
    private static volatile Activity front;
    final PowerAutomation power = new PowerAutomation();
    final BatteryWatch batteryWatch = new BatteryWatch();

    static boolean inFront() { return front != null; }

    @Override
    public void onCreate() {
        super.onCreate();
        registerActivityLifecycleCallbacks(this);
        power.start(this);
        if(getSystemService(android.os.UserManager.class).isUserUnlocked()&&PhoneRoutines.enabled(this)){PhoneRoutines.install(this);PhoneRoutines.schedule(this,false);}
        if (getSystemService(android.os.UserManager.class).isUserUnlocked()) batteryWatch.update(this);
    }

    @Override public void onActivityResumed(Activity a) { front = a; CodePop.close(); }
    @Override public void onActivityPaused(Activity a) { if (front == a) front = null; }
    @Override public void onActivityCreated(Activity a, Bundle b) { }
    @Override public void onActivityStarted(Activity a) { }
    @Override public void onActivityStopped(Activity a) { }
    @Override public void onActivitySaveInstanceState(Activity a, Bundle b) { }
    @Override public void onActivityDestroyed(Activity a) { if (front == a) front = null; }
}
