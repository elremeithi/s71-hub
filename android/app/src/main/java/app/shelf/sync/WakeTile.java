package app.shelf.sync;

import android.app.PendingIntent;
import android.content.Intent;
import android.os.Build;
import android.service.quicksettings.Tile;
import android.service.quicksettings.TileService;

/** The "Wake PC" tile in Quick Settings. On a locked phone, Android asks to unlock it first. */
public class WakeTile extends TileService {
    @Override
    public void onStartListening() {
        Tile t = getQsTile();
        if (t == null) return;
        t.setState(Tile.STATE_INACTIVE); // a button, not a switch
        t.setLabel("Wake PC");
        t.updateTile();
    }

    @Override public void onClick() { if (isLocked()) unlockAndRun(this::go); else go(); }

    @SuppressWarnings("deprecation")
    private void go() {
        Intent i = new Intent(this, WakeActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        if (Build.VERSION.SDK_INT >= 34) startActivityAndCollapse(PendingIntent.getActivity(this, 0, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT));
        else startActivityAndCollapse(i);
    }
}
