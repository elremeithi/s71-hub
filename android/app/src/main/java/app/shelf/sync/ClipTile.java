package app.shelf.sync;

import android.app.PendingIntent;
import android.content.Intent;
import android.os.Build;
import android.service.quicksettings.Tile;
import android.service.quicksettings.TileService;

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
    @SuppressWarnings("deprecation")
    public void onClick() {
        Intent i = new Intent(this, ClipActivity.class);
        if (ClipClient.signedIn(this) && ClipClient.on(this)) i = new Intent(this, ClipSendActivity.class);
        i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        if (Build.VERSION.SDK_INT >= 34) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 0, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT));
        } else {
            startActivityAndCollapse(i);
        }
    }
}
