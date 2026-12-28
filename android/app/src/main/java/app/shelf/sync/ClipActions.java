package app.shelf.sync;

import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.MediaStore;
import android.widget.Toast;

import java.io.File;
import java.io.FileInputStream;
import java.io.InputStream;
import java.io.OutputStream;

/** The buttons on clipboard notifications: Copy, Copy code, Copy picture and Save. */
public class ClipActions extends BroadcastReceiver {
    static final String COPY = "app.shelf.sync.clip.COPY", COPY_IMAGE = "app.shelf.sync.clip.COPY_IMAGE", SAVE = "app.shelf.sync.clip.SAVE";

    static PendingIntent copy(Context c, String id, String text, boolean code) {
        Intent i = new Intent(c, ClipActions.class).setAction(COPY).putExtra("id", id).putExtra("text", text).putExtra("code", code);
        return PendingIntent.getBroadcast(c, ClipService.notifyId(id) * 4, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    static PendingIntent copyImage(Context c, String id) {
        Intent i = new Intent(c, ClipActions.class).setAction(COPY_IMAGE).putExtra("id", id);
        return PendingIntent.getBroadcast(c, ClipService.notifyId(id) * 4 + 1, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    static PendingIntent save(Context c, String id) {
        Intent i = new Intent(c, ClipActions.class).setAction(SAVE).putExtra("id", id);
        return PendingIntent.getBroadcast(c, ClipService.notifyId(id) * 4 + 2, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    @Override
    public void onReceive(Context c, Intent in) {
        String id = in.getStringExtra("id");
        String action = in.getAction();
        if (COPY.equals(action)) {
            ClipService.setClip(c, in.getStringExtra("text"), in.getBooleanExtra("code", false));
            if (Build.VERSION.SDK_INT < 33) Toast.makeText(c, in.getBooleanExtra("code", false) ? "Code copied" : "Copied", Toast.LENGTH_SHORT).show();
            c.getSystemService(NotificationManager.class).cancel(ClipService.notifyId(id));
            return;
        }
        if (!ClipImages.validId(id)) return;
        PendingResult pr = goAsync();
        Ui.IO.execute(() -> {
            String msg;
            try {
                File f = ClipImages.fetch(c, id);
                if (COPY_IMAGE.equals(action)) {
                    ClipService.setImage(c, id);
                    msg = Build.VERSION.SDK_INT < 33 ? "Picture copied" : null;
                } else {
                    saveToPictures(c, f);
                    msg = "Saved to Pictures/RaidPilot";
                }
                c.getSystemService(NotificationManager.class).cancel(ClipService.notifyId(id));
            } catch (Exception e) {
                msg = "Not done: " + e.getMessage();
            }
            String m = msg;
            if (m != null) new android.os.Handler(android.os.Looper.getMainLooper()).post(() -> Toast.makeText(c, m, Toast.LENGTH_SHORT).show());
            pr.finish();
        });
    }

    /** Saves a picture to Pictures/RaidPilot (Android 10 and later, no permission needed). */
    static void saveToPictures(Context c, File f) throws Exception {
        if (Build.VERSION.SDK_INT < 29) throw new Exception("saving needs Android 10 or later");
        String type = ClipImages.type(f);
        ContentValues v = new ContentValues();
        v.put(MediaStore.Images.Media.DISPLAY_NAME, "clipboard-" + new java.text.SimpleDateFormat("yyyyMMdd-HHmmss", java.util.Locale.ROOT).format(new java.util.Date()) + ClipImages.extension(type));
        v.put(MediaStore.Images.Media.MIME_TYPE, type);
        v.put(MediaStore.Images.Media.RELATIVE_PATH, Environment.DIRECTORY_PICTURES + "/RaidPilot");
        ContentResolver cr = c.getContentResolver();
        Uri u = cr.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, v);
        if (u == null) throw new Exception("no room in Pictures");
        try (InputStream i = new FileInputStream(f); OutputStream o = cr.openOutputStream(u)) {
            byte[] buf = new byte[64 << 10];
            int n;
            while ((n = i.read(buf)) > 0) o.write(buf, 0, n);
        }
    }
}
