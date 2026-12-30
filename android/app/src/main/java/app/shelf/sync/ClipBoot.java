package app.shelf.sync;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** Starts clipboard sync, codes, keeping apps awake, keeping the hotspot and Timeline again after the phone restarts or the app is updated. */
public class ClipBoot extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent i) {
        if (ClipClient.signedIn(c) && ClipClient.on(c)) ClipService.sync(c);
        Codes.check(c);
        Keeper.plan(c);
        if (Hotspot.on(c)) HotspotService.sync(c);
        if (Wireguard.on(c)) WireguardService.sync(c);
        AppsWorker.plan(c);
        if (TimelineService.on(c)) TimelineService.sync(c,true); // needs "Allow all the time" from Android 10 on
    }
}
