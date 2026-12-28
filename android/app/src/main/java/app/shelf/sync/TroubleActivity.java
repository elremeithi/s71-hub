package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.net.Uri;
import android.os.Bundle;
import android.provider.Settings;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import androidx.core.content.FileProvider;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.TreeMap;

import rikka.shizuku.Shizuku;

/** Troubleshooter: say what's wrong, and get one text file for Claude or ChatGPT. The work is in {@link Trouble}. */
public class TroubleActivity extends Activity {
    private static final int SHIZUKU_REQ = 47, SAVE_REQ = 48;
    private static final String SHIZUKU = "moe.shizuku.privileged.api";
    private static final String[] SPANS = {"Last 10 minutes", "Last hour", "Last 6 hours", "Last 24 hours"};
    private static final long[] MINUTES = {10, 60, 360, 1440};

    /** The work goes on when the screen is turned or left. */
    private static final class Job { int percent; String what = "Starting", error = ""; Trouble.Result done; }
    private static volatile Job job;
    private static volatile TroubleActivity shown;

    private ProgressBar bar;
    private TextView doing;

    private final Shizuku.OnRequestPermissionResultListener shizukuResult = (code, answer) -> { if (code == SHIZUKU_REQ) runOnUiThread(this::draw); };

    static SharedPreferences sp(Context c) { return c.getSharedPreferences("trouble", Context.MODE_PRIVATE); }
    private static File file(Context c) { return new File(new File(c.getCacheDir(), "trouble"), "phone-problem.txt"); }

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Troubleshooter");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        try { Shizuku.addRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
    }

    @Override protected void onResume() { super.onResume(); shown = this; draw(); }
    @Override protected void onPause() { if (shown == this) shown = null; super.onPause(); }
    @Override protected void onDestroy() { try { Shizuku.removeRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { } super.onDestroy(); }
    @Override public boolean onNavigateUp() { finish(); return true; }

    private Trouble.Kind kind() { try { return Trouble.Kind.valueOf(sp(this).getString("kind", "APP")); } catch (Exception e) { return Trouble.Kind.APP; } }

    private void draw() {
        if (isDestroyed()) return;
        SharedPreferences p = sp(this);
        LinearLayout page = Ui.page(this);
        bar = null;
        Ui.add(page, Ui.text(this, "Something on this phone doesn't work? RaidPilot reads the phone's own logs, and makes one text file of what belongs to the problem. Give that file to Claude or ChatGPT.", 15, R.color.dim, false), 8);

        if (!ClipWatch.shizukuAllowed()) {
            LinearLayout w = Ui.card(this);
            boolean there = getPackageManager().getLaunchIntentForPackage(SHIZUKU) != null, runs = ClipWatch.shizukuRunning();
            w.addView(Ui.text(this, runs ? "It needs Shizuku's permission to read the logs." : there ? "It needs Shizuku, which isn't running. Start it, then come back." : "It needs Shizuku: install and start it first.", 14, R.color.text, false));
            Button b = Ui.button(this, runs ? "Allow" : there ? "Open Shizuku" : "Get Shizuku", true);
            b.setOnClickListener(v -> {
                if (runs) { try { Shizuku.requestPermission(SHIZUKU_REQ); } catch (Throwable t) { Toast.makeText(this, "Shizuku: " + t.getMessage(), Toast.LENGTH_LONG).show(); } return; }
                Intent i = getPackageManager().getLaunchIntentForPackage(SHIZUKU);
                try { startActivity(i != null ? i : new Intent(Intent.ACTION_VIEW, Uri.parse("https://shizuku.rikka.app/download/"))); } catch (Exception e) { startActivity(new Intent(Settings.ACTION_SETTINGS)); }
            });
            Ui.add(w, b, 12);
            Ui.add(page, w, 16);
            return;
        }

        Job j = job;
        if (j != null && j.done == null && j.error.isEmpty()) { // at work
            LinearLayout c = Ui.card(this);
            c.addView(Ui.text(this, "Collecting", 17, R.color.text, true));
            bar = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
            bar.setProgress(j.percent);
            Ui.add(c, bar, 12);
            doing = Ui.text(this, j.what, 14, R.color.dim, false);
            Ui.add(c, doing, 6);
            Ui.add(page, c, 16);
            return;
        }
        if (j != null && !j.error.isEmpty()) Ui.add(page, Ui.text(this, "It didn't work: " + j.error, 15, R.color.danger, false), 16);

        long rec = p.getLong("rec", 0);
        if (rec > 0) {
            LinearLayout c = Ui.card(this);
            c.addView(Ui.text(this, "Now make it happen", 17, R.color.text, true));
            Ui.add(c, Ui.text(this, "Recording since " + Trouble.time(rec, "HH:mm") + ". Do what goes wrong, then come back here.", 14, R.color.dim, false), 4);
            Button done = Ui.button(this, "It happened: make the file", true);
            done.setOnClickListener(v -> start(rec));
            Ui.add(c, done, 14);
            Button stop = Ui.button(this, "Stop without a file", false);
            stop.setOnClickListener(v -> { p.edit().remove("rec").apply(); Ui.IO.execute(() -> sizeBack(this)); draw(); });
            Ui.add(c, stop, 8);
            Ui.add(page, c, 16);
            return;
        }

        if (file(this).exists() && (j == null || j.done != null)) result(page, j == null ? null : j.done);

        LinearLayout c = Ui.card(this);
        c.addView(Ui.text(this, "What's wrong?", 17, R.color.text, true));
        Trouble.Kind k = kind();
        Button kb = Ui.button(this, k.name, false);
        kb.setOnClickListener(v -> {
            Trouble.Kind[] all = Trouble.Kind.values();
            String[] names = new String[all.length];
            for (int i = 0; i < names.length; i++) names[i] = all[i].name;
            Ui.closable(new AlertDialog.Builder(this).setTitle("What's wrong?").setSingleChoiceItems(names, k.ordinal(), (d, i) -> { p.edit().putString("kind", all[i].name()).apply(); d.dismiss(); draw(); }).show());
        });
        Ui.add(c, kb, 8);
        String app = p.getString("app", ""), pkg = p.getString("pkg", "");
        Button ab = Ui.button(this, pkg.isEmpty() ? "Which app? (if it's about one)" : "App: " + app, false);
        ab.setOnClickListener(v -> pickApp());
        Ui.add(c, ab, 8);
        EditText words = Ui.input(this, "In your words: what happens, and what should happen?", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES);
        words.setMinLines(2);
        words.setText(p.getString("words", ""));
        words.addTextChangedListener(new TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int a, int b, int n) { }
            @Override public void onTextChanged(CharSequence s, int a, int b, int n) { }
            @Override public void afterTextChanged(Editable e) { p.edit().putString("words", e.toString()).apply(); }
        });
        Ui.add(c, words, 12);
        Ui.add(page, c, 16);

        LinearLayout t = Ui.card(this);
        t.addView(Ui.text(this, "When did it happen?", 17, R.color.text, true));
        int span = Math.min(Math.max(p.getInt("span", 1), 0), SPANS.length - 1);
        Button sb = Ui.button(this, SPANS[span], false);
        sb.setOnClickListener(v -> Ui.closable(new AlertDialog.Builder(this).setTitle("When did it happen?").setSingleChoiceItems(SPANS, span, (d, i) -> { p.edit().putInt("span", i).apply(); d.dismiss(); draw(); }).show()));
        Ui.add(t, sb, 8);
        LinearLayout r = Ui.row(this), rt = Ui.column(this);
        rt.addView(Ui.text(this, "Everything, for Claude Code or Codex", 15, R.color.text, false));
        rt.addView(Ui.text(this, "Off: a shorter file that fits into a chat.", 13, R.color.dim, false));
        r.addView(rt, Ui.weight(this, 0));
        Switch full = new Switch(this);
        full.setChecked(p.getBoolean("full", false));
        full.setContentDescription("Everything, for Claude Code or Codex");
        full.setOnCheckedChangeListener((v, on) -> p.edit().putBoolean("full", on).apply());
        r.addView(full);
        Ui.add(t, r, 14);
        Button go = Ui.button(this, "Make the file", true);
        go.setOnClickListener(v -> start(System.currentTimeMillis() - MINUTES[Math.min(p.getInt("span", 1), MINUTES.length - 1)] * 60_000));
        Ui.add(t, go, 16);
        Button again = Ui.button(this, "I can make it happen: record it", false);
        again.setOnClickListener(v -> record());
        Ui.add(t, again, 8);
        Ui.add(t, Ui.text(this, "Android throws old lines away, often after an hour or less. Recording works best.", 13, R.color.dim, false), 8);
        Ui.add(page, t, 16);

        Ui.add(page, Ui.text(this, "RaidPilot only reads, and changes nothing that's wrong or right on the phone. It takes out e-mail addresses, phone numbers, places, network names, keys and what notifications say. It can miss something, so have a look at the file before you give it to somebody. Nothing is sent by itself.", 13, R.color.dim, false), 16);
    }

    private void result(LinearLayout page, Trouble.Result r) {
        File f = file(this);
        LinearLayout c = Ui.card(this);
        c.addView(Ui.text(this, "Your file is ready", 17, R.color.text, true));
        Ui.add(c, Ui.text(this, Ui.size(f.length()) + ", made " + Ui.ago(f.lastModified()) + (r == null ? "" : ". " + r.hidden + " private things taken out."), 14, R.color.dim, false), 4);
        Button share = Ui.button(this, "Give it to Claude, ChatGPT…", true);
        share.setOnClickListener(v -> {
            Intent i = new Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_STREAM, uri()).putExtra(Intent.EXTRA_SUBJECT, "A problem on my phone").addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            i.setClipData(ClipData.newRawUri("", uri())); // or the chooser's picture of it isn't allowed to read
            startActivity(Intent.createChooser(i, "Give it to"));
        });
        Ui.add(c, share, 14);
        Button save = Ui.button(this, "Save it", false);
        save.setOnClickListener(v -> {
            try { startActivityForResult(new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("text/plain").putExtra(Intent.EXTRA_TITLE, "phone-problem-" + Trouble.time(f.lastModified(), "yyyy-MM-dd-HHmm") + ".txt"), SAVE_REQ); } catch (Exception e) { Toast.makeText(this, "This phone has no app to save files with", Toast.LENGTH_LONG).show(); }
        });
        Ui.add(c, save, 8);
        Button look = Ui.button(this, "Look at it", false);
        look.setOnClickListener(v -> {
            try { startActivity(new Intent(Intent.ACTION_VIEW).setDataAndType(uri(), "text/plain").addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)); } catch (Exception e) { Toast.makeText(this, "This phone has no app that shows text files", Toast.LENGTH_LONG).show(); }
        });
        Ui.add(c, look, 8);
        Button del = Ui.button(this, "Delete it", false);
        del.setOnClickListener(v -> { f.delete(); job = null; draw(); });
        Ui.add(c, del, 8);
        Ui.add(page, c, 16);
    }

    private Uri uri() { return FileProvider.getUriForFile(this, getPackageName() + ".files", file(this)); }

    @Override
    protected void onActivityResult(int req, int code, Intent data) {
        if (req != SAVE_REQ || code != RESULT_OK || data == null || data.getData() == null) return;
        Uri to = data.getData();
        Ui.IO.execute(() -> {
            String say = "Saved";
            try (InputStream in = new FileInputStream(file(this)); OutputStream out = getContentResolver().openOutputStream(to)) {
                byte[] b = new byte[1 << 16];
                for (int n; (n = in.read(b)) > 0; ) out.write(b, 0, n);
            } catch (Exception e) { say = "Not saved: " + e.getMessage(); }
            String s = say;
            runOnUiThread(() -> Toast.makeText(this, s, Toast.LENGTH_LONG).show());
        });
    }

    private void pickApp() {
        Ui.IO.execute(() -> {
            PackageManager pm = getPackageManager();
            TreeMap<String, String> m = new TreeMap<>(String.CASE_INSENSITIVE_ORDER);
            for (ResolveInfo r : pm.queryIntentActivities(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0)) {
                String n = r.loadLabel(pm).toString(), pkg = r.activityInfo.packageName;
                m.put(m.containsKey(n) && !m.get(n).equals(pkg) ? n + " (" + pkg + ")" : n, pkg);
            }
            List<String> names = new ArrayList<>(m.keySet()), pkgs = new ArrayList<>(m.values());
            names.add(0, "No app in particular");
            pkgs.add(0, "");
            runOnUiThread(() -> {
                if (isFinishing() || isDestroyed()) return;
                Ui.closable(new AlertDialog.Builder(this).setTitle("Which app?").setItems(names.toArray(new String[0]), (d, i) -> { sp(this).edit().putString("app", i == 0 ? "" : names.get(i)).putString("pkg", pkgs.get(i)).apply(); draw(); }).show());
            });
        });
    }

    // ---------- recording ----------

    /** From now on, with more room for the log, so that Android doesn't throw the beginning away. */
    private void record() {
        long now = System.currentTimeMillis();
        sp(this).edit().putLong("rec", now).apply();
        file(this).delete();
        job = null;
        draw();
        Ui.IO.execute(() -> {
            try {
                if (sp(this).getString("size", "").isEmpty()) sp(this).edit().putString("size", sizes(Awake.shell("logcat -g -b main,system,crash,events"))).apply();
                Awake.shell("logcat -b main,system,crash,events -G 16M");
            } catch (Exception ignored) { }
        });
    }

    /** "main: ring buffer is 256 KiB (…" for each: "main 256K system 256K". */
    static String sizes(String g) {
        StringBuilder b = new StringBuilder();
        java.util.regex.Matcher m = java.util.regex.Pattern.compile("(?m)^(main|system|crash|events): ring buffer is (\\d+) ?([KMG])i?[Bb]").matcher(g);
        while (m.find()) b.append(b.length() > 0 ? " " : "").append(m.group(1)).append(' ').append(m.group(2)).append(m.group(3));
        return b.toString();
    }

    private static void sizeBack(Context c) {
        String[] s = sp(c).getString("size", "").split(" ");
        for (int i = 0; i + 1 < s.length; i += 2) try { Awake.shell("logcat -b " + s[i] + " -G " + s[i + 1]); } catch (Exception ignored) { }
        sp(c).edit().remove("size").apply();
    }

    // ---------- making the file ----------

    private void start(long from) {
        Context c = getApplicationContext();
        SharedPreferences p = sp(this);
        Trouble.Ask a = new Trouble.Ask();
        a.kind = kind();
        a.pkg = p.getString("pkg", "");
        a.app = p.getString("app", "");
        a.words = p.getString("words", "");
        a.full = p.getBoolean("full", false);
        a.now = System.currentTimeMillis();
        a.from = from;
        for (Prefs.Server s : Prefs.servers(this)) hide(a, s.url);
        for (String s : Hub.addresses(this)) hide(a, s);
        hide(a, ClipClient.hub(this));
        Job j = job = new Job();
        file(this).delete();
        draw();
        Ui.IO.execute(() -> {
            try {
                Trouble.Result r = Trouble.collect(a, (cmd, line) -> PrivacyActivity.ask(cmd, line::on), (n, what) -> { j.percent = n; j.what = what; tell(j); });
                File f = file(c);
                f.getParentFile().mkdirs();
                try (OutputStream o = new FileOutputStream(f)) { o.write(r.text.getBytes(StandardCharsets.UTF_8)); }
                p.edit().remove("rec").apply();
                sizeBack(c);
                j.done = r;
            } catch (Exception e) { j.error = e.getMessage() == null ? e.toString() : e.getMessage(); }
            tell(j);
        });
    }

    private static void hide(Trouble.Ask a, String url) {
        String h = url == null ? null : Uri.parse(url).getHost();
        if (h != null && !h.isEmpty()) a.hide.add(h);
    }

    private static void tell(Job j) {
        TroubleActivity t = shown;
        if (t == null) return;
        t.runOnUiThread(() -> {
            if (j.done != null || !j.error.isEmpty() || t.bar == null) { t.draw(); return; }
            t.bar.setProgress(j.percent);
            t.doing.setText(j.what);
        });
    }
}
