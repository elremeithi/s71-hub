package app.shelf.sync;

import android.Manifest;
import android.app.Activity;
import android.app.DownloadManager;
import android.content.ContentValues;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.MediaStore;
import android.util.Base64;
import android.webkit.CookieManager;
import android.webkit.MimeTypeMap;
import android.webkit.URLUtil;
import android.webkit.WebMessage;
import android.webkit.WebMessagePort;
import android.webkit.WebView;
import android.widget.Toast;

import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.util.UUID;

/** Files that pages hand out go to the phone's Downloads folder. */
final class WebSave {
    private WebSave() {}

    static void start(Activity a, WebView w, String url, String disposition, String mime) {
        if (Build.VERSION.SDK_INT < 29 && a.checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) != PackageManager.PERMISSION_GRANTED) {
            a.requestPermissions(new String[]{Manifest.permission.WRITE_EXTERNAL_STORAGE}, 3);
            say(a, "Allow this, then tap the download again");
            return;
        }
        if (url.startsWith("blob:") || url.startsWith("data:")) { made(a, w, url); return; }
        try {
            DownloadManager.Request r = new DownloadManager.Request(Uri.parse(url));
            String cookie = CookieManager.getInstance().getCookie(url); // the sign-in for that address, and no other
            if (cookie != null) r.addRequestHeader("Cookie", cookie);
            String name = HubUrl.named(disposition, url);
            if (name == null) name = HubUrl.fileName(URLUtil.guessFileName(url, disposition, mime));
            r.setTitle(name);
            r.setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED);
            r.setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, name);
            a.getSystemService(DownloadManager.class).enqueue(r);
            say(a, "Downloading " + name);
        } catch (Exception e) {
            say(a, "Download failed: " + e.getMessage());
        }
    }

    /**
     * A file the page made itself (a settings file, say) exists only inside the page, so the page
     * hands it over: once, through a message port that this download opened and that closes after.
     */
    private static void made(Activity a, WebView w, String url) {
        WebMessagePort[] port = w.createWebMessageChannel();
        port[0].setWebMessageCallback(new WebMessagePort.WebMessageCallback() {
            @Override
            public void onMessage(WebMessagePort p, WebMessage m) {
                p.close();
                Ui.IO.execute(() -> {
                    String said;
                    try {
                        JSONObject j = new JSONObject(m.getData());
                        String d = j.optString("data"), type = d.replaceFirst("^data:([^;,]*)(?s:.*)$", "$1");
                        if (!d.startsWith("data:")) throw new IOException(j.optString("error", "the page didn't hand it over"));
                        String name = j.optString("name"), ext = MimeTypeMap.getSingleton().getExtensionFromMimeType(type);
                        if (name.isEmpty()) name = "RaidPilot file" + (ext == null ? "" : "." + ext);
                        name = HubUrl.fileName(name);
                        write(a, name, type, Base64.decode(d.substring(d.indexOf(',') + 1), Base64.DEFAULT));
                        said = "Saved to Downloads: " + name;
                    } catch (Exception e) { said = "Download failed: " + e.getMessage(); }
                    String s = said;
                    a.runOnUiThread(() -> say(a, s));
                });
            }
        });
        String word = UUID.randomUUID().toString();
        String js = "(function(u,k){function h(e){if(e.data!==k||!e.ports[0])return;removeEventListener('message',h);var p=e.ports[0],n='';"
                + "document.querySelectorAll('a[download]').forEach(function(a){if(a.href===u)n=a.download});"
                + "fetch(u).then(function(r){return r.blob()}).then(function(b){if(b.size>5e7)throw Error('the file is too big');"
                + "var f=new FileReader();f.onload=function(){p.postMessage(JSON.stringify({name:n,data:f.result}))};f.readAsDataURL(b)})"
                + ".catch(function(x){p.postMessage(JSON.stringify({error:x.message}))})}addEventListener('message',h)})("
                + JSONObject.quote(url) + "," + JSONObject.quote(word) + ")";
        Uri page = Uri.parse(w instanceof HubWeb ? ((HubWeb) w).base : String.valueOf(w.getUrl()));
        // Only a page still at the hub's own address gets the message.
        w.evaluateJavascript(js, v -> w.postWebMessage(new WebMessage(word, new WebMessagePort[]{port[1]}), Uri.parse(page.getScheme() + "://" + page.getAuthority())));
    }

    private static void write(Activity a, String name, String type, byte[] b) throws IOException {
        if (Build.VERSION.SDK_INT < 29) {
            File dir = Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS), f = new File(dir, name);
            for (int i = 2; f.exists(); i++) f = new File(dir, name.replaceFirst("(\\.[^.]*)?$", " (" + i + ")$1"));
            try (FileOutputStream o = new FileOutputStream(f)) { o.write(b); }
            return;
        }
        ContentValues v = new ContentValues();
        v.put(MediaStore.Downloads.DISPLAY_NAME, name);
        v.put(MediaStore.Downloads.MIME_TYPE, type.contains("/") && !type.equals("text/plain") ? type : "application/octet-stream"); // Android adds .txt to a text/plain file
        Uri u = a.getContentResolver().insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, v);
        if (u == null) throw new IOException("Android didn't make the file");
        try (OutputStream o = a.getContentResolver().openOutputStream(u)) { o.write(b); }
    }

    private static void say(Activity a, String s) { Toast.makeText(a, s, Toast.LENGTH_LONG).show(); }
}
