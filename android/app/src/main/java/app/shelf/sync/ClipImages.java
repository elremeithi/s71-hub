package app.shelf.sync;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.graphics.Bitmap;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileNotFoundException;
import java.io.IOException;

/**
 * Pictures from the hub, kept in the app's cache while they are recent, and handed to the app
 * you paste into through this provider (the clipboard grants that app read access, nobody else).
 */
public class ClipImages extends ContentProvider {
    static final String AUTHORITY = "app.shelf.sync.clipimages";

    static File dir(Context c) {
        File d = new File(c.getCacheDir(), "clip");
        d.mkdirs();
        return d;
    }

    static boolean validId(String id) { return id != null && id.matches("[0-9a-f]{16}"); }

    static Uri uri(String id) { return Uri.parse("content://" + AUTHORITY + "/" + id); }

    /** The picture's file, downloaded from the hub if it isn't here yet. Old ones are cleared. */
    static File fetch(Context c, String id) throws IOException {
        if (!validId(id)) throw new IOException("bad picture id");
        File f = new File(dir(c), id);
        if (f.length() > 0) return f;
        byte[] b = ClipClient.of(c).image(id);
        ClipService.saveBytes(f, b);
        prune(c);
        return f;
    }

    /** Keeps the cache to the newest 30 pictures, none older than a week. */
    static void prune(Context c) {
        File[] fs = dir(c).listFiles();
        if (fs == null) return;
        java.util.Arrays.sort(fs, (a, b) -> Long.compare(b.lastModified(), a.lastModified()));
        long week = System.currentTimeMillis() - 7L * 86400_000;
        for (int i = 0; i < fs.length; i++) {
            if (i >= 30 || fs[i].lastModified() < week) fs[i].delete();
        }
    }

    static Bitmap preview(File f) {
        try { return ClipService.decode(f, 1024); } catch (Throwable t) { return null; }
    }

    static String type(File f) {
        try (FileInputStream in = new FileInputStream(f)) {
            byte[] h = new byte[12];
            int n = in.read(h);
            if (n >= 8 && (h[0] & 0xff) == 0x89 && h[1] == 'P') return "image/png";
            if (n >= 3 && (h[0] & 0xff) == 0xFF && (h[1] & 0xff) == 0xD8) return "image/jpeg";
            if (n >= 4 && h[0] == 'G' && h[1] == 'I' && h[2] == 'F') return "image/gif";
            if (n >= 12 && h[0] == 'R' && h[8] == 'W' && h[9] == 'E') return "image/webp";
            if (n >= 2 && h[0] == 'B' && h[1] == 'M') return "image/bmp";
        } catch (IOException ignored) { }
        return "image/png";
    }

    static String extension(String type) {
        switch (type) {
            case "image/jpeg": return ".jpg";
            case "image/gif": return ".gif";
            case "image/webp": return ".webp";
            case "image/bmp": return ".bmp";
            default: return ".png";
        }
    }

    private File file(Uri u) throws FileNotFoundException {
        String id = u.getLastPathSegment();
        if (!validId(id)) throw new FileNotFoundException();
        File f = new File(dir(getContext()), id);
        if (!f.exists()) throw new FileNotFoundException();
        return f;
    }

    @Override public boolean onCreate() { return true; }

    @Override
    public String getType(Uri u) {
        try { return type(file(u)); } catch (FileNotFoundException e) { return null; }
    }

    @Override
    public ParcelFileDescriptor openFile(Uri u, String mode) throws FileNotFoundException {
        if (!"r".equals(mode)) throw new SecurityException("read only");
        return ParcelFileDescriptor.open(file(u), ParcelFileDescriptor.MODE_READ_ONLY);
    }

    @Override
    public Cursor query(Uri u, String[] projection, String selection, String[] args, String sort) {
        File f;
        try { f = file(u); } catch (FileNotFoundException e) { return null; }
        MatrixCursor c = new MatrixCursor(new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE});
        c.addRow(new Object[]{"clipboard-" + f.getName() + extension(type(f)), f.length()});
        return c;
    }

    @Override public Uri insert(Uri u, ContentValues v) { throw new UnsupportedOperationException(); }
    @Override public int delete(Uri u, String s, String[] a) { throw new UnsupportedOperationException(); }
    @Override public int update(Uri u, ContentValues v, String s, String[] a) { throw new UnsupportedOperationException(); }
}
