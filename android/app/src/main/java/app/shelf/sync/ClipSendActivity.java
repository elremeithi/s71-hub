package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.database.Cursor;
import android.provider.OpenableColumns;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.widget.Toast;

import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.OutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * A see-through screen that sends something on and closes: Share → "RaidPilot" (to the clipboard
 * of your other devices, Documents, Notes, a Shelf folder, Flowchat or DialDeck), or the Quick Settings tile (whatever is on the
 * clipboard; Android lets only the app in front read it, so it reads once it has the focus).
 */
public class ClipSendActivity extends Activity {
    /** Opened by ClipWatch after a copy: say nothing unless sending fails. */
    static final String EXTRA_QUIET = "quiet";
    private boolean done, quiet;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        if (!ClipClient.signedIn(this)) {
            Toast.makeText(this, "Sign in to the hub first: RaidPilot → menu → Clipboard sync", Toast.LENGTH_LONG).show();
            startActivity(new Intent(this, ClipActivity.class));
            finish();
            return;
        }
        Intent in = getIntent();
        quiet = in.getBooleanExtra(EXTRA_QUIET, false);
        // If the focus never comes (another window holds it), don't stay open.
        if (quiet) getWindow().getDecorView().postDelayed(() -> { if (!done) { done = true; finish(); } }, 3000);
        if (Intent.ACTION_SEND.equals(in.getAction()) || Intent.ACTION_SEND_MULTIPLE.equals(in.getAction())) {
            done = true;
            share(in);
        }
    }

    // ---------------- Share → RaidPilot: four places it can go ----------------

    private String sType = "", sText, sSubject, sName;
    private Uri sUri;
    private long sSize = -1;
    private List<Uri> many = new ArrayList<>(); // several files at once

    private void share(Intent in) {
        sType = in.getType() == null ? "" : in.getType();
        if (Intent.ACTION_SEND_MULTIPLE.equals(in.getAction())) {
            ArrayList<Uri> l = in.getParcelableArrayListExtra(Intent.EXTRA_STREAM);
            if (l != null) for (Uri u : l) if (u != null) many.add(u);
            sUri = many.isEmpty() ? null : many.get(0);
            if (many.size() < 2) many.clear();
        } else sUri = in.getParcelableExtra(Intent.EXTRA_STREAM);
        CharSequence t = in.getCharSequenceExtra(Intent.EXTRA_TEXT);
        sText = t == null || t.toString().trim().isEmpty() ? null : t.toString();
        sSubject = in.getStringExtra(Intent.EXTRA_SUBJECT);
        if (sUri == null && sText == null) { finishWith("Nothing to share"); return; }
        if (sUri != null) about(sUri);
        Ui.IO.execute(() -> {
            JSONObject tg = null;
            try { tg = ClipClient.of(this).shareTargets(); } catch (Exception ignored) { } // an older hub: offer them all
            JSONObject targets = tg;
            runOnUiThread(() -> chooser(targets));
        });
    }

    /** The name, size and kind of a shared file. */
    private void about(Uri u) {
        sName = null;
        sSize = -1;
        try (Cursor c = getContentResolver().query(u, new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE}, null, null, null)) {
            if (c != null && c.moveToFirst()) {
                sName = c.getString(0);
                if (!c.isNull(1)) sSize = c.getLong(1);
            }
        } catch (Exception ignored) { }
        if (sName == null || sName.isEmpty()) sName = u.getLastPathSegment();
        String r = getContentResolver().getType(u);
        if (r != null) sType = r;
    }

    /**
     * The file, which is read from several places at once, and again after a break. One that comes from
     * another app as a stream, or doesn't say its true size, is copied first.
     */
    private Transfer.Source source(Uri u) throws IOException {
        try (android.os.ParcelFileDescriptor f = getContentResolver().openFileDescriptor(u, "r")) {
            if (f != null && f.getStatSize() > 0) {
                sSize = f.getStatSize();
                return () -> {
                    InputStream in = getContentResolver().openInputStream(u);
                    if (in == null) throw new IOException("can't open the file");
                    return in;
                };
            }
        } catch (Exception e) { /* only as a stream */ }
        File dir = new File(getCacheDir(), "send");
        if (!dir.mkdirs() && !dir.isDirectory()) throw new IOException("there's no room on this phone");
        File[] l = dir.listFiles();
        if (l != null) for (File x : l) if (System.currentTimeMillis() - x.lastModified() > 24 * 3600_000L) x.delete();
        File f = File.createTempFile("send", null, dir);
        copy = f;
        try (InputStream in = getContentResolver().openInputStream(u); OutputStream o = new FileOutputStream(f)) {
            if (in == null) throw new IOException("can't open the file");
            byte[] b = new byte[256 << 10];
            for (int n; (n = in.read(b)) > 0; ) o.write(b, 0, n);
        }
        sSize = f.length();
        return () -> new FileInputStream(f);
    }

    private File copy; // of the file that's being sent, when it had to be copied

    private void sent() {
        if (copy != null) copy.delete();
        copy = null;
    }

    /** What sends the file that sName, sSize and sType tell about. */
    private interface Send { void go(Transfer.Source in) throws Exception; }

    /** Sends every shared file, one after the other; done says what to show. */
    private void each(Send s, Runnable done) {
        List<Uri> all = many.isEmpty() ? java.util.Collections.singletonList(sUri) : many;
        String note = many.isEmpty() ? "Sending…" : "Sending " + many.size() + " files…";
        Toast.makeText(getApplicationContext(), note, Toast.LENGTH_SHORT).show();
        Ui.IO.execute(() -> {
            int n = 0;
            for (Uri u : all) {
                about(u);
                try {
                    s.go(source(u));
                    n++;
                } catch (Exception e) {
                    finishWith((all.size() == 1 ? "Not saved: " : n + " of " + all.size() + " saved. " + sName + ": ") + e.getMessage());
                    return;
                } finally { sent(); }
            }
            done.run();
        });
    }

    private void toDocuments() {
        int[] had = {0};
        each(in -> {
            String name = sName == null ? "Paper" : sName;
            if (!name.contains(".")) { // Documents goes by the ending
                String x = android.webkit.MimeTypeMap.getSingleton().getExtensionFromMimeType(sType);
                if (x != null) name += "." + x;
            }
            if (!ClipClient.of(this).addDocument(name, in, sSize, sType)) had[0]++;
        }, () -> finishWith(many.isEmpty() ? had[0] > 0 ? "It's in Documents already" : "Added to Documents" : (many.size() - had[0]) + " added to Documents" + (had[0] > 0 ? ", " + had[0] + " already there" : "")));
    }

    private void toNotes(boolean add) {
        Ui.IO.execute(() -> {
            try {
                ClipClient.of(this).shareNote(sSubject, sText, add);
                finishWith(add ? "Added to the note Shared" : "Saved as a new note");
            } catch (Exception e) { finishWith("Not saved: " + e.getMessage()); }
        });
    }

    private String link() {
        if (sText == null) return null;
        Matcher m = Pattern.compile("(https?://[^\\s<>\"']+)", Pattern.CASE_INSENSITIVE).matcher(sText);
        return m.find() ? m.group(1) : null;
    }

    private void chooser(JSONObject targets) {
        List<String> labels = new ArrayList<>();
        List<Runnable> acts = new ArrayList<>();
        boolean image = many.isEmpty() && sUri != null && sType.startsWith("image/");
        MapPlaces.Place place = sUri == null ? MapPlaces.shared(sText, sSubject) : null;
        if (place != null || sUri == null && MapPlaces.link(sText) != null) {
            labels.add("Places: add it to the list");
            acts.add(this::toPlaces);
        }
        if (place != null) {
            labels.add("Timeline: use this name for the place");
            acts.add(() -> toTimeline(place));
        }
        if (sUri != null && many.isEmpty() && MapPlaces.isFile(sName)) {
            labels.add("Timeline: use the names of its places");
            acts.add(this::fileToTimeline);
        }
        if (sUri == null || image) {
            labels.add(image ? "Clipboard: copy the picture to my other devices" : "Clipboard: copy to my other devices");
            acts.add(() -> { if (image) sendImage(sUri, "share"); else sendText(sText, "share"); });
        }
        if (sUri != null && targets != null && targets.optBoolean("documents")) {
            labels.add("Documents: keep it with your papers");
            acts.add(this::toDocuments);
        }
        if (sUri == null && targets != null && targets.optBoolean("notes")) {
            labels.add("Notes: a new note");
            acts.add(() -> toNotes(false));
            labels.add("Notes: add to the note Shared");
            acts.add(() -> toNotes(true));
        }
        if (targets == null || targets.optBoolean("shelf")) {
            labels.add("Shelf: save into a folder…");
            acts.add(() -> pickFolder(""));
        }
        if (many.isEmpty() && (targets == null || targets.optBoolean("flowchat"))) {
            labels.add("Flowchat: send to the chat");
            acts.add(this::toFlowchat);
        }
        if (link() != null) {
            labels.add("DialDeck: add as a speed dial");
            acts.add(this::toDialDeck);
        }
        if (link() != null) for (Hub.Item it : Hub.menu(this)) if (it.id.equals("browser")) {
            labels.add("Sandboxed Browser: open the link on the server");
            acts.add(() -> { // the hub's page shows the link and asks first
                startActivity(BrowseActivity.at(this, "#/browser").putExtra("isolate", link()));
                finish();
            });
        }
        Ui.closable(new AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert)
                .setTitle(!many.isEmpty() ? "Share " + many.size() + " files" : sUri != null ? "Share " + (sName == null ? "the file" : sName) : "Share to RaidPilot")
                .setItems(labels.toArray(new String[0]), (d, i) -> acts.get(i).run())
                .setNegativeButton("Cancel", (d, i) -> finish())
                .setOnCancelListener(d -> finish())
                .show());
    }

    // ---------------- to the list of places ----------------

    private void toPlaces() {
        Ui.IO.execute(() -> {
            try {
                JSONObject at = ClipClient.of(this).placeRead(sText);
                runOnUiThread(() -> namePlace(at));
            } catch (Exception e) { finishWith("Not added: " + e.getMessage()); }
        });
    }

    private void namePlace(JSONObject at) {
        android.widget.EditText name = new android.widget.EditText(this);
        String n = at.optString("name");
        if (n.isEmpty() && sSubject != null) n = sSubject;
        name.setText(n);
        name.setHint("Name");
        name.setSingleLine();
        android.widget.FrameLayout box = new android.widget.FrameLayout(this);
        box.setPadding(Ui.dp(this, 20), 0, Ui.dp(this, 20), 0);
        box.addView(name);
        String look = at.optString("search");
        AlertDialog.Builder b = new AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert).setTitle("Add to Places").setView(box)
                .setPositiveButton("Add", (d, i) -> {
                    String s = name.getText().toString().trim();
                    if (s.isEmpty()) { finishWith("Not added: it has no name"); return; }
                    Ui.IO.execute(() -> {
                        try {
                            JSONObject p = new JSONObject().put("name", s);
                            if (at.has("lat")) p.put("lat", at.optDouble("lat")).put("lon", at.optDouble("lon")); else p.put("address", look);
                            ClipClient.of(this).placeAdd(p);
                            finishWith(s + " is in the list on all your phones");
                        } catch (Exception e) { finishWith("Not added: " + e.getMessage()); }
                    });
                }).setNegativeButton("Cancel", (d, i) -> finish()).setOnCancelListener(d -> finish());
        if (!at.has("lat")) b.setMessage("The link has a name but no position. The map app looks for \"" + look + "\" when you start.");
        Ui.closable(b.show());
    }

    // ---------------- to the Timeline: what a map app calls a place ----------------

    private void toTimeline(MapPlaces.Place p) {
        if (p.located() && !p.name.isEmpty() && p.sure) { sendPlaces(java.util.Collections.singletonList(p)); return; }
        android.widget.EditText name = new android.widget.EditText(this);
        name.setText(p.name);
        name.setHint("Name");
        name.setSingleLine();
        android.widget.FrameLayout box = new android.widget.FrameLayout(this);
        int q = Ui.dp(this, 20);
        box.setPadding(q, 0, q, 0);
        box.addView(name);
        android.location.Location here = p.located() ? null : TimelineService.lastKnown(this);
        String url = MapPlaces.link(sText);
        boolean ask = !p.located() && url != null && (url.contains("google.") || url.contains("goo.gl"));
        AlertDialog.Builder b = new AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert)
                .setTitle("Name for the Timeline").setView(box)
                .setNegativeButton("Cancel", (d, i) -> finish()).setOnCancelListener(d -> finish());
        if (p.located()) b.setPositiveButton("Save", (d, i) -> sendPlaces(one(name, p.lat, p.lon)));
        else {
            b.setMessage("The link doesn't say where this is." + (ask ? " Google can, or say that you're there now." : here != null ? " Are you there now?" : ""));
            if (ask) b.setPositiveButton("Ask Google", (d, i) -> Ui.IO.execute(() -> {
                try {
                    double[] at = MapPlaces.ask(url);
                    if (at == null) finishWith("Not sent: Google didn't say where it is. Share it again when you're there");
                    else runOnUiThread(() -> sendPlaces(one(name, at[0], at[1])));
                } catch (Exception e) { finishWith("Not sent: Google can't be reached"); }
            }));
            if (here != null) b.setNeutralButton("I'm there now", (d, i) -> sendPlaces(one(name, here.getLatitude(), here.getLongitude())));
        }
        Ui.closable(b.show());
    }

    private static List<MapPlaces.Place> one(android.widget.EditText name, double lat, double lon) {
        return java.util.Collections.singletonList(new MapPlaces.Place(MapPlaces.clean(name.getText().toString()), lat, lon));
    }

    private void fileToTimeline() {
        Ui.IO.execute(() -> {
            try (InputStream in = getContentResolver().openInputStream(sUri)) {
                if (in == null) throw new IOException("can't open the file");
                List<MapPlaces.Place> ps = MapPlaces.file(new String(ClipClient.readAll(in, ClipClient.MAX_IMAGE), StandardCharsets.UTF_8));
                if (ps.isEmpty()) { finishWith("Not sent: there are no places with a name in it"); return; }
                runOnUiThread(() -> sendPlaces(ps));
            } catch (Exception e) {
                finishWith("Not sent: " + e.getMessage());
            }
        });
    }

    private void sendPlaces(List<MapPlaces.Place> ps) {
        if (ps.size() == 1 && ps.get(0).name.isEmpty()) { finishWith("Not sent: it has no name"); return; }
        String from = appName();
        Ui.IO.execute(() -> {
            try {
                ClipClient.of(this).timelinePlaces(ps, from);
                finishWith(ps.size() == 1 ? "The Timeline knows " + ps.get(0).name : ps.size() + " names sent to the Timeline");
            } catch (Exception e) {
                finishWith("Not sent: " + e.getMessage());
            }
        });
    }

    /** The app it was shared from, by its name. */
    private String appName() {
        Uri r = getReferrer();
        try {
            if (r != null && "android-app".equals(r.getScheme())) return getPackageManager().getApplicationLabel(getPackageManager().getApplicationInfo(r.getHost(), 0)).toString();
        } catch (Exception ignored) { }
        return "your phone";
    }

    /** Folders one level at a time: tap one to open it, then "Save here". */
    private void pickFolder(String path) {
        Ui.IO.execute(() -> {
            try {
                List<String> fs = ClipClient.of(this).shelfFolders(path);
                runOnUiThread(() -> {
                    List<String> items = new ArrayList<>();
                    if (!path.isEmpty()) items.add("⬆  Up");
                    for (String f : fs) items.add("📁  " + f);
                    AlertDialog.Builder b = new AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert)
                            .setTitle("Shelf / " + path)
                            .setItems(items.toArray(new String[0]), (d, i) -> {
                                if (!path.isEmpty() && i == 0) pickFolder(path.contains("/") ? path.substring(0, path.lastIndexOf('/')) : "");
                                else pickFolder((path.isEmpty() ? "" : path + "/") + fs.get(path.isEmpty() ? i : i - 1));
                            })
                            .setPositiveButton("Save here", (d, i) -> toShelf(path))
                            .setNegativeButton("Cancel", (d, i) -> finish())
                            .setOnCancelListener(d -> finish());
                    if (fs.isEmpty()) b.setMessage(path.isEmpty() ? "Shelf has no folders yet: it's saved at the top." : "No folders inside.");
                    Ui.closable(b.show());
                });
            } catch (Exception e) {
                finishWith("Shelf: " + e.getMessage());
            }
        });
    }

    private String textName() {
        String base = sSubject != null && !sSubject.trim().isEmpty() ? sSubject : sText;
        base = base.trim().split("\\R", 2)[0];
        if (base.length() > 40) base = base.substring(0, 40).trim();
        return (base.isEmpty() ? "Shared text" : base) + ".txt";
    }

    private void toShelf(String dir) {
        if (!many.isEmpty()) {
            each(in -> ClipClient.of(this).saveToShelf(dir, sName == null ? "shared" : sName, in, sSize, sType), () -> finishWith(many.size() + " files saved in Shelf" + (dir.isEmpty() ? "" : ": " + dir)));
            return;
        }
        Toast.makeText(getApplicationContext(), "Saving into Shelf…", Toast.LENGTH_SHORT).show();
        Ui.IO.execute(() -> {
            try {
                String saved;
                if (sUri != null) {
                    Transfer.Source f = source(sUri);
                    saved = ClipClient.of(this).saveToShelf(dir, sName == null ? "shared" : sName, f, sSize, sType);
                } else {
                    byte[] b = sText.getBytes(StandardCharsets.UTF_8);
                    saved = ClipClient.of(this).saveToShelf(dir, textName(), Transfer.of(b), b.length, "text/plain");
                }
                finishWith("Saved in Shelf: " + (dir.isEmpty() ? "" : dir + "/") + saved);
            } catch (Exception e) {
                finishWith("Not saved: " + e.getMessage());
            } finally { sent(); }
        });
    }

    private void toFlowchat() {
        Ui.IO.execute(() -> {
            try {
                if (sUri != null) {
                    Transfer.Source f = source(sUri);
                    ClipClient.of(this).flowchatFile(sName == null ? "file" : sName, f, sSize, sType);
                } else ClipClient.of(this).flowchatText(sText);
                finishWith("Sent to Flowchat");
            } catch (Exception e) {
                finishWith("Not sent: " + e.getMessage());
            } finally { sent(); }
        });
    }

    /** DialDeck keeps its dials end-to-end encrypted, so the link goes to the DialDeck app, never to the server. */
    private void toDialDeck() {
        Intent i = new Intent(Intent.ACTION_SEND).setType("text/plain").setPackage("net.dialdeck.app")
                .putExtra(Intent.EXTRA_TEXT, sText);
        if (sSubject != null) i.putExtra(Intent.EXTRA_SUBJECT, sSubject);
        try {
            startActivity(i);
            finish();
        } catch (ActivityNotFoundException e) {
            finishWith("Install the DialDeck app first (the hub's DialDeck page has it)");
        }
    }

    @Override
    public void onWindowFocusChanged(boolean focus) {
        super.onWindowFocusChanged(focus);
        if (!focus || done) return;
        done = true;
        ClipboardManager cm = getSystemService(ClipboardManager.class);
        ClipData cd = cm.getPrimaryClip();
        if (cd == null || cd.getItemCount() == 0) { finishWith("The clipboard is empty"); return; }
        // Even a delayed clipboard watcher event must not upload a private scan.
        if (quiet && cd.getDescription().getExtras() != null
                && cd.getDescription().getExtras().getBoolean(QrScanner.LOCAL_CLIP)) { finish(); return; }
        // At most one picture (or one text) is synced: a copy of several items is left alone.
        if (cd.getItemCount() > 1) { finishWith("Several items are copied: only one picture or text is sent"); return; }
        ClipData.Item it = cd.getItemAt(0);
        Uri u = it.getUri();
        String type = u == null ? null : getContentResolver().getType(u);
        if (u != null && type != null && type.startsWith("image/")) {
            if (("image:" + u.getLastPathSegment()).equals(ClipService.applied)) { finishWith("That came from your other device"); return; }
            sendImage(u, "copy");
            if (quiet) finish(); // it's read; sending carries on without the screen in the way
            return;
        }
        CharSequence t = it.coerceToText(this);
        if (t == null || t.toString().trim().isEmpty()) { finishWith("The clipboard holds nothing to send"); return; }
        if (t.toString().equals(ClipService.applied)) { finishWith("That came from your other device"); return; }
        sendText(t.toString(), "copy");
        if (quiet) finish();
    }

    private void sendText(String text, String source) {
        if (Otp.blocked(text, ClipClient.block(this))) { finishWith("Not sent: it matches a never-sync rule"); return; }
        Ui.IO.execute(() -> {
            try {
                JSONObject out = ClipClient.of(this).send(text, source, null);
                String skipped = out.optString("skipped");
                JSONObject item = out.optJSONObject("item");
                finishWith(!skipped.isEmpty() && !"already sent".equals(skipped) ? "Not sent: " + skipped
                        : item != null && "otp".equals(item.optString("kind")) ? "Code sent to your PC" : "Sent to your PC");
            } catch (Exception e) {
                finishWith("Not sent: " + e.getMessage());
            }
        });
    }

    private void sendImage(Uri u, String source) {
        if (ClipClient.imagesOff(this)) { finishWith("Picture sync is turned off on the hub"); return; }
        Ui.IO.execute(() -> {
            try (InputStream in = getContentResolver().openInputStream(u)) {
                if (in == null) throw new Exception("can't open the picture");
                byte[] b = ClipClient.readAll(in, ClipClient.MAX_IMAGE);
                JSONObject out = ClipClient.of(this).sendImage(b, source);
                String skipped = out.optString("skipped");
                finishWith(!skipped.isEmpty() && !"already sent".equals(skipped) ? "Not sent: " + skipped : "Picture sent to your PC");
            } catch (Exception e) {
                finishWith("Not sent: " + e.getMessage());
            }
        });
    }

    private void finishWith(String msg) {
        runOnUiThread(() -> {
            if (!quiet || msg.startsWith("Not sent")) Toast.makeText(getApplicationContext(), msg, Toast.LENGTH_SHORT).show();
            finish();
        });
    }
}
