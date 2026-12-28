package app.shelf.sync;

import android.app.PendingIntent;
import android.content.Intent;
import android.os.Build;
import android.service.quicksettings.Tile;
import android.service.quicksettings.TileService;

import androidx.core.service.quicksettings.PendingIntentActivityWrapper;
import androidx.core.service.quicksettings.TileServiceCompat;

/**
 * The "Send clipboard" tile in Quick Settings. Android only lets the app in front read the
 * clipboard, so the tile opens a see-through screen for a moment that reads and sends it.
 */
public class ClipTile extends TileService {
    @Override
    public void onStartListening() {
        Tile t = getQsTile();
        if (t == null) return;
        boolean ready = ClipClient.signedIn(this) && ClipClient.on(this);
        t.setState(ready ? Tile.STATE_ACTIVE : Tile.STATE_INACTIVE);
        t.setLabel("Send clipboard");
        if (Build.VERSION.SDK_INT >= 29) t.setSubtitle(ready ? "to your PC" : "Sign in in the app");
        t.updateTile();
    }

    @Override
    public void onClick() {
        Intent i = new Intent(this, ClipActivity.class);
        if (ClipClient.signedIn(this) && ClipClient.on(this)) i = new Intent(this, ClipSendActivity.class);
        i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        TileServiceCompat.startActivityAndCollapse(this,
                new PendingIntentActivityWrapper(this, 0, i, PendingIntent.FLAG_UPDATE_CURRENT, false));
    }
}
