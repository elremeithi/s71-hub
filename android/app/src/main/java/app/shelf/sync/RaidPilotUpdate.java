package app.shelf.sync;

import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.net.Uri;
import android.os.Build;
import android.provider.Settings;
import android.widget.Toast;

import androidx.core.content.FileProvider;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.security.MessageDigest;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** User-initiated updates also work when the hub is offline or still on an older image. */
final class RaidPilotUpdate {
    static final int INSTALL_ACCESS = 71;
    private static final String RELEASE = "https://api.github.com/repos/elremeithi/s71-hub/releases/tags/android-latest";
    private static final String DOWNLOAD = "https://github.com/elremeithi/s71-hub/releases/download/android-latest/";
    private static final Pattern NAME = Pattern.compile("raidpilot-android-([1-9][0-9]{0,9})-([0-9]+(?:\\.[0-9]+){1,2})\\.apk");
    private static final int LIMIT = 128 * 1024 * 1024;
    private final BrowseActivity a;
    private volatile AlertDialog progress;
    private Release pending;

    RaidPilotUpdate(BrowseActivity activity) { a = activity; }

    static final class Release {
        final String name, version, digest;
        final long code, size;

        Release(Matcher m, JSONObject asset) {
            name = m.group();
            version = m.group(2);
            code = Long.parseLong(m.group(1));
            size = asset.optLong("size");
            digest = asset.optString("digest", "");
        }
    }

    static Release latest(JSONObject channel) throws IOException {
        if (!"android-latest".equals(channel.optString("tag_name")) || channel.optBoolean("draft")
                || channel.optBoolean("prerelease")) throw new IOException("No public Android release.");
        JSONArray assets = channel.optJSONArray("assets");
        Release best = null;
        for (int i = 0; assets != null && i < assets.length(); i++) {
            JSONObject asset = assets.optJSONObject(i);
            if (asset == null || !"uploaded".equals(asset.optString("state"))) continue;
            Matcher m = NAME.matcher(asset.optString("name"));
            if (!m.matches()) continue;
            Release r = new Release(m, asset);
            if (r.code <= 26 || r.code > Integer.MAX_VALUE || r.size <= 0 || r.size > LIMIT) continue;
            if (best == null || r.code > best.code) best = r;
        }
        if (best == null) throw new IOException("No RaidPilot APK available.");
        return best;
    }

    private static HttpURLConnection open(String url) throws IOException {
        HttpURLConnection c = (HttpURLConnection) new URL(url).openConnection();
        c.setConnectTimeout(15000);
        c.setReadTimeout(30000);
        c.setUseCaches(false);
        c.setRequestProperty("User-Agent", "RaidPilot-Android");
        try {
            int status = c.getResponseCode();
            if (status != 200 || !"https".equals(c.getURL().getProtocol()))
                throw new IOException("GitHub returned HTTP " + status + ". Try again later.");
            return c;
        } catch (IOException e) { c.disconnect(); throw e; }
    }

    private static Release query() throws Exception {
        HttpURLConnection c = open(RELEASE);
        try (InputStream in = c.getInputStream()) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[16384];
            for (int n; (n = in.read(buf)) != -1;) {
                if (out.size() + n > 4 * 1024 * 1024) throw new IOException("Release information is too large.");
                out.write(buf, 0, n);
            }
            return latest(new JSONObject(out.toString("UTF-8")));
        } finally { c.disconnect(); }
    }

    private static long code(PackageInfo p) {
        return Build.VERSION.SDK_INT >= 28 ? p.getLongVersionCode() : p.versionCode;
    }

    private static Signature signer(PackageInfo p) {
        Signature[] s = Build.VERSION.SDK_INT >= 28
                ? (p.signingInfo == null ? null : p.signingInfo.getApkContentsSigners()) : p.signatures;
        return s != null && s.length == 1 ? s[0] : null;
    }

    static boolean matches(PackageInfo installed, PackageInfo apk, Release r) {
        return apk != null && installed.packageName.equals(apk.packageName)
                && code(apk) == r.code && code(apk) > code(installed) && r.version.equals(apk.versionName)
                && signer(installed) != null && signer(installed).equals(signer(apk));
    }

    private File download(Release r, AlertDialog task) throws Exception {
        File folder = new File(a.getCacheDir(), "updates");
        if (!folder.isDirectory() && !folder.mkdirs()) throw new IOException("No space for the update.");
        File[] previous = folder.listFiles();
        if (previous != null) for (File f : previous)
            if (f.getName().startsWith("raidpilot-") && f.lastModified() < System.currentTimeMillis() - 3600000L) f.delete();
        File apk = File.createTempFile("raidpilot-", ".apk", folder);
        try {
            // The release can only select a versioned file in this repository, never a URL from a page.
            HttpURLConnection c = open(DOWNLOAD + r.name);
            MessageDigest hash = PhoneApps.sha256();
            try (InputStream in = c.getInputStream(); FileOutputStream out = new FileOutputStream(apk)) {
                byte[] buf = new byte[65536];
                long size = 0;
                for (int n; (n = in.read(buf)) != -1;) {
                    if (progress != task) throw new IOException("Download canceled.");
                    size += n;
                    if (size > r.size) throw new IOException("Unexpected update size.");
                    hash.update(buf, 0, n);
                    out.write(buf, 0, n);
                }
                if (size != r.size || (!r.digest.isEmpty() && !r.digest.equals("sha256:" + PhoneApps.hex(hash.digest()))))
                    throw new IOException("The update download did not verify.");
            } finally { c.disconnect(); }
            PackageManager pm = a.getPackageManager();
            int flags = Build.VERSION.SDK_INT >= 28 ? PackageManager.GET_SIGNING_CERTIFICATES : PackageManager.GET_SIGNATURES;
            if (!matches(pm.getPackageInfo(a.getPackageName(), flags), pm.getPackageArchiveInfo(apk.getPath(), flags), r))
                throw new IOException("The app ID, version or signing key does not match. Keep the installed app.");
            return apk;
        } catch (Exception e) { apk.delete(); throw e; }
    }

    void check() {
        if (progress != null) return;
        work("Checking GitHub for updates…", task -> {
            Release r = query();
            long current = code(a.getPackageManager().getPackageInfo(a.getPackageName(), 0));
            return () -> {
                if (r.code <= current) { tell("RaidPilot " + a.version() + " is up to date."); return; }
                boolean allowed = a.getPackageManager().canRequestPackageInstalls();
                new AlertDialog.Builder(a).setTitle("Update RaidPilot to " + r.version + "?")
                        .setMessage("You have " + a.version() + ". Android will ask you to confirm the update."
                                + (allowed ? "" : " First allow installs from RaidPilot, then return here."))
                        .setNegativeButton("Later", null)
                        .setPositiveButton(allowed ? "Download update" : "Open settings", (d, which) -> {
                            if (allowed) { install(r); return; }
                            pending = r;
                            try {
                                a.startActivityForResult(new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                                        Uri.parse("package:" + a.getPackageName())), INSTALL_ACCESS);
                            } catch (Exception e) { pending = null; tell("Open Android settings and allow installs from RaidPilot."); }
                        }).show();
            };
        });
    }

    void accessResult() {
        Release r = pending;
        pending = null;
        if (r == null) return;
        if (a.getPackageManager().canRequestPackageInstalls()) install(r);
        else tell("Install permission is off. Your app hasn't changed.");
    }

    private void install(Release r) {
        work("Downloading and verifying RaidPilot " + r.version + "…", task -> {
            File apk = download(r, task);
            return () -> {
                try {
                    Uri uri = FileProvider.getUriForFile(a, a.getPackageName() + ".files", apk);
                    a.startActivity(new Intent(Intent.ACTION_INSTALL_PACKAGE, uri)
                            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
                } catch (Exception e) { apk.delete(); tell("Android could not open the package installer."); }
            };
        });
    }

    private interface Task { Runnable run(AlertDialog task) throws Exception; }

    private void work(String message, Task task) {
        AlertDialog dialog = new AlertDialog.Builder(a).setTitle("RaidPilot").setMessage(message)
                .setNegativeButton("Cancel", null).show();
        progress = dialog;
        dialog.setOnDismissListener(d -> { if (progress == dialog) progress = null; });
        Ui.IO.execute(() -> {
            Runnable next;
            try { next = task.run(dialog); }
            catch (Exception e) { next = () -> tell("Update failed. " + e.getMessage()); }
            Runnable done = next;
            a.runOnUiThread(() -> {
                if (a.isDestroyed() || a.isFinishing() || !dialog.isShowing()) return;
                progress = null;
                dialog.dismiss();
                done.run();
            });
        });
    }

    void close() { if (progress != null) progress.dismiss(); progress = null; }
    private void tell(String s) { Toast.makeText(a, s, Toast.LENGTH_LONG).show(); }
}
