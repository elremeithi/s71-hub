package app.shelf.sync;

import android.Manifest;
import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.provider.MediaStore;
import android.webkit.MimeTypeMap;
import android.webkit.WebChromeClient;

import androidx.core.content.FileProvider;

import java.io.File;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;

/** Picking files for a page that asks for some, or taking a photo when it takes pictures. */
final class WebPick {
    static final int REQ = 32;
    private final Activity a;
    private File photo;      // where the camera app writes
    private Runnable waiting; // for Android's own question about the camera

    WebPick(Activity a) { this.a = a; }

    /** Opens the camera when the page asks for a new photo, else a choice of apps, with the camera among them for pictures. */
    boolean open(WebChromeClient.FileChooserParams p, String title, int code) {
        photo = null;
        boolean ok = a.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED, now = p.isCaptureEnabled();
        if (pictures(p) && now && !ok) {
            waiting = () -> { if (!start(p, title, code, a.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED)) a.startActivityForResult(new Intent(a, DoActivity.class), code); };
            a.requestPermissions(new String[]{Manifest.permission.CAMERA}, REQ);
            return true;
        }
        return start(p, title, code, ok);
    }

    /** Android's question was answered. */
    void allowed() {
        Runnable r = waiting;
        waiting = null;
        if (r != null) r.run();
    }

    private boolean start(WebChromeClient.FileChooserParams p, String title, int code, boolean camera) {
        try {
            Intent cam = camera && pictures(p) ? camera() : null;
            if (cam != null && p.isCaptureEnabled()) try { a.startActivityForResult(cam, code); return true; } catch (ActivityNotFoundException ignored) { cam = null; }
            Intent i = Intent.createChooser(ask(p), title);
            if (cam != null) i.putExtra(Intent.EXTRA_INITIAL_INTENTS, new Intent[]{cam});
            a.startActivityForResult(i, code);
            return true;
        } catch (Exception e) { return false; }
    }

    private static boolean pictures(WebChromeClient.FileChooserParams p) {
        for (String t : p.getAcceptTypes()) if (t.contains("image/")) return true;
        return false;
    }

    private Intent camera() {
        File dir = new File(a.getCacheDir(), "photos");
        File[] old = dir.listFiles();
        if (old != null) for (File f : old) if (System.currentTimeMillis() - f.lastModified() > 6 * 3600_000L) f.delete();
        if (!dir.isDirectory() && !dir.mkdirs()) return null;
        photo = new File(dir, "Photo " + new SimpleDateFormat("yyyy-MM-dd HH.mm.ss", Locale.ROOT).format(new Date()) + ".jpg");
        Uri u = uri();
        Intent i = new Intent(MediaStore.ACTION_IMAGE_CAPTURE).putExtra(MediaStore.EXTRA_OUTPUT, u).addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION | Intent.FLAG_GRANT_READ_URI_PERMISSION);
        i.setClipData(ClipData.newRawUri("", u)); // so the permission survives the list of apps
        return i;
    }

    private Uri uri() { return FileProvider.getUriForFile(a, a.getPackageName() + ".files", photo); }

    static Intent ask(WebChromeClient.FileChooserParams p) {
        Set<String> types = new LinkedHashSet<>();
        for (String t : p.getAcceptTypes()) for (String x : t.split(",")) {
            x = x.trim();
            if (x.startsWith(".")) x = String.valueOf(MimeTypeMap.getSingleton().getMimeTypeFromExtension(x.substring(1).toLowerCase(Locale.ROOT)));
            if (!x.isEmpty()) types.add(x.contains("/") ? x : "*/*"); // a kind Android has no name for: show every file
        }
        Intent i = new Intent(Intent.ACTION_GET_CONTENT).addCategory(Intent.CATEGORY_OPENABLE).setType(types.size() == 1 ? types.iterator().next() : "*/*")
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, p.getMode() != WebChromeClient.FileChooserParams.MODE_OPEN);
        if (types.size() > 1 && !types.contains("*/*")) i.putExtra(Intent.EXTRA_MIME_TYPES, types.toArray(new String[0]));
        return i;
    }

    /** What was picked, or null for nothing. */
    Uri[] picked(int res, Intent data) {
        List<Uri> out = new ArrayList<>();
        if (res == Activity.RESULT_OK && data != null) {
            if (data.getClipData() != null) for (int i = 0; i < data.getClipData().getItemCount(); i++) out.add(data.getClipData().getItemAt(i).getUri());
            else if (data.getData() != null) out.add(data.getData());
        }
        // The app that answers picks the address: it mustn't point at this app's own files.
        out.removeIf(u -> u == null || !"content".equals(u.getScheme()) || String.valueOf(u.getAuthority()).contains(a.getPackageName()));
        if (out.isEmpty() && res == Activity.RESULT_OK && photo != null && photo.length() > 0) out.add(uri());
        photo = null;
        return out.isEmpty() ? null : out.toArray(new Uri[0]);
    }
}
