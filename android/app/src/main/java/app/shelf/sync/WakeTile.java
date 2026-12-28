package app.shelf.sync;

import android.app.PendingIntent;
import android.content.Intent;
import android.service.quicksettings.Tile;
import android.service.quicksettings.TileService;

import androidx.core.service.quicksettings.PendingIntentActivityWrapper;
import androidx.core.service.quicksettings.TileServiceCompat;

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

    private void go() {
        Intent i = new Intent(this, WakeActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        TileServiceCompat.startActivityAndCollapse(this,
                new PendingIntentActivityWrapper(this, 0, i, PendingIntent.FLAG_UPDATE_CURRENT, false));
    }
}
