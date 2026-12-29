package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Color;
import android.graphics.drawable.BitmapDrawable;
import android.graphics.drawable.Drawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.format.Formatter;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import rikka.shizuku.Shizuku;

/** Phone apps: send this phone's apps to RaidPilot, and install the ones you tick on another phone. */
public class AppsActivity extends Activity {
    private static final int SHIZUKU_REQ = 44;
    private static final String SHIZUKU = "moe.shizuku.privileged.api";
    private final Handler ui = new Handler(Looper.getMainLooper());

    private boolean installing; // which side is showing
    private List<PhoneApps.App> mine, backup; // null: not known yet
    private JSONArray phones = new JSONArray();
    private String trouble = "", find = "", from = "";
    private final Set<String> ticked = new TreeSet<>(); // ids, to install
    private boolean chosen; // you ticked something yourself
    private final Map<String, Drawable> icons = new HashMap<>();
    private ExecutorService pictures;

    private LinearLayout page, list;
    private Button go;
    private TextView doing;
    private ProgressBar bar;

    private final Shizuku.OnRequestPermissionResultListener shizukuResult = (code, answer) -> {
        if (code == SHIZUKU_REQ) runOnUiThread(() -> { if (answer == PackageManager.PERMISSION_GRANTED) install(); else Toast.makeText(this, "Shizuku didn't allow it", Toast.LENGTH_LONG).show(); });
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Phone apps");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        if (b != null) installing = b.getBoolean("installing");
        pictures = Executors.newFixedThreadPool(3);
        try { Shizuku.addRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
    }

    @Override
    protected void onDestroy() {
        try { Shizuku.removeRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
        pictures.shutdownNow();
        super.onDestroy();
    }

    @Override protected void onSaveInstanceState(Bundle b) { super.onSaveInstanceState(b); b.putBoolean("installing", installing); }
    @Override public boolean onNavigateUp() { finish(); return true; }

    @Override
    protected void onResume() {
        super.onResume();
        draw();
        load();
        ui.post(watch);
    }

    @Override protected void onPause() { ui.removeCallbacks(watch); super.onPause(); }

    /** Follows what's going on in the background. */
    private boolean busy;
    private final Runnable watch = new Runnable() {
        @Override public void run() {
            AppsWorker.Live v = AppsWorker.live;
            if (busy != (v != null)) {
                busy = v != null;
                draw();
                if (!busy) load();
            }
            if (v != null && doing != null) {
                doing.setText(v.of == 0 ? "Looking what's there…" : v.app + "\n" + v.at + " of " + v.of + ", " + size(v.done) + " of " + size(v.total));
                bar.setIndeterminate(v.total == 0);
                if (v.total > 0) bar.setProgress((int) (v.done * 1000 / v.total));
            }
            ui.postDelayed(this, 700);
        }
    };

    private String size(long n) { return Formatter.formatShortFileSize(this, n); }

    private void load() {
        Ui.IO.execute(() -> {
            List<PhoneApps.App> m = PhoneApps.mine(this), b = null;
            JSONArray ph = new JSONArray();
            String wrong = "";
            if (ClipClient.allows(this, "apps")) {
                try {
                    JSONObject v = ClipClient.of(this).phoneApps();
                    b = PhoneApps.backup(v);
                    if (v.optJSONArray("phones") != null) ph = v.optJSONArray("phones");
                    wrong = v.optString("problem");
                } catch (ClipClient.SignedOut e) {
                    wrong = "This phone was signed out of RaidPilot. Sign in again under Clipboard sync.";
                } catch (Exception e) {
                    wrong = e instanceof ClipClient.Refused ? e.getMessage() : "RaidPilot can't be reached now.";
                }
            }
            List<PhoneApps.App> bk = b;
            JSONArray p = ph;
            String w = wrong;
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                mine = m;
                if (bk != null) { backup = bk; phones = p; }
                trouble = w;
                if (!chosen) tickNew();
                draw();
            });
        });
    }

    // ---------- the page ----------

    private void draw() {
        page = Ui.page(this);
        doing = null;
        LinearLayout tabs = Ui.row(this);
        for (int i = 0; i < 2; i++) {
            boolean in = i == 1;
            Button b = Ui.button(this, in ? "Install" : "Back up", installing == in);
            b.setOnClickListener(v -> { installing = in; find = ""; draw(); });
            b.setContentDescription((in ? "Install" : "Back up") + (installing == in ? ", showing" : ""));
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, -2, 1);
            if (in) lp.leftMargin = Ui.dp(this, 8);
            tabs.addView(b, lp);
        }
        Ui.add(page, tabs, 8);
        Ui.add(page, Ui.text(this, installing ? "Puts the apps from RaidPilot's backup on this phone, all or the ones you tick."
                : "Sends the apps you installed to RaidPilot, so you can put them on another phone in one go. Only the apps: accounts, settings and messages stay here.", 15, R.color.dim, false), 14);

        if (!ClipClient.allows(this, "apps")) {
            LinearLayout w = Ui.card(this);
            w.addView(Ui.text(this, "Connect this phone to RaidPilot first.", 15, R.color.text, false));
            Button b = Ui.button(this, "Connect", true);
            b.setOnClickListener(v -> startActivity(new Intent(this, ClipActivity.class)));
            Ui.add(w, b, 12);
            Ui.add(page, w, 16);
            return;
        }
        if (!trouble.isEmpty()) {
            LinearLayout w = Ui.card(this);
            w.addView(Ui.text(this, trouble, 14, R.color.danger, false));
            Button b = Ui.button(this, "Try again", false);
            b.setOnClickListener(v -> { trouble = ""; draw(); load(); });
            Ui.add(w, b, 10);
            Ui.add(page, w, 16);
        }
        AppsWorker.Live v = AppsWorker.live;
        if (v != null) running(v); else last();
        if (mine == null || backup == null && trouble.isEmpty()) { Ui.add(page, Ui.text(this, "Looking at your apps…", 14, R.color.dim, false), 18); return; }
        if (backup == null) return;
        if (installing) drawInstall(v != null); else drawBackup(v != null);
    }

    private void running(AppsWorker.Live v) {
        LinearLayout c = Ui.card(this);
        c.addView(Ui.text(this, v.install ? "Installing" : "Backing up", 17, R.color.text, true));
        Ui.add(c, doing = Ui.text(this, "", 14, R.color.dim, false), 6);
        bar = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        bar.setMax(1000);
        Ui.add(c, bar, 8);
        Ui.add(c, Ui.text(this, "It goes on when you leave this page.", 13, R.color.dim, false), 6);
        Button b = Ui.button(this, "Stop", false);
        b.setOnClickListener(x -> AppsWorker.stop(this));
        Ui.add(c, b, 10);
        Ui.add(page, c, 16);
    }

    /** How the last run ended. */
    private void last() {
        JSONObject l;
        try { l = new JSONObject(PhoneApps.sp(this).getString("last", "")); } catch (org.json.JSONException e) { return; }
        if (l.optBoolean("install") != installing) return;
        JSONArray bad = l.optJSONArray("bad");
        int n = bad == null ? 0 : bad.length();
        LinearLayout c = Ui.card(this);
        c.addView(Ui.text(this, (l.optBoolean("stopped") ? "Stopped. " : "") + AppsWorker.sum(installing, l.optInt("good"), n), 16, R.color.text, true));
        Ui.add(c, Ui.text(this, Ui.ago(l.optLong("at")), 13, R.color.dim, false), 2);
        for (int i = 0; i < Math.min(n, 20); i++) Ui.add(c, Ui.text(this, bad.optString(i), 14, R.color.warn, false), 8);
        if (n > 20) Ui.add(c, Ui.text(this, "and " + (n - 20) + " more", 14, R.color.warn, false), 8);
        Ui.add(page, c, 16);
    }

    // ---------- back up ----------

    private void drawBackup(boolean busy) {
        Set<String> there = new TreeSet<>(), skip = PhoneApps.skipped(this);
        for (PhoneApps.App a : backup) if (!a.gone) there.add(a.id);
        int on = 0, left = 0;
        long bytes = 0;
        for (PhoneApps.App a : mine) {
            if (skip.contains(a.pkg)) continue;
            on++;
            if (!there.contains(a.id)) { left++; bytes += a.size(); }
        }
        go = Ui.button(this, on == 0 ? "Tick an app" : left == 0 ? "All ticked apps are backed up" : "Back up " + left + (left == 1 ? " app" : " apps") + " (" + size(bytes) + ")", true);
        go.setEnabled(!busy && left > 0);
        go.setAlpha(go.isEnabled() ? 1 : .5f);
        go.setOnClickListener(v -> { AppsWorker.backup(this); Toast.makeText(this, "Backing up. It goes on when you leave this page.", Toast.LENGTH_SHORT).show(); });
        Ui.add(page, go, 16);

        LinearLayout row = Ui.row(this), t = Ui.column(this);
        t.addView(Ui.text(this, "Back up by itself", 16, R.color.text, false));
        t.addView(Ui.text(this, "New apps and updates, once a day, on Wi-Fi while charging.", 13, R.color.dim, false));
        row.addView(t, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(PhoneApps.auto(this));
        sw.setContentDescription("Back up by itself");
        sw.setOnCheckedChangeListener((v, yes) -> { PhoneApps.sp(this).edit().putBoolean("auto", yes).apply(); AppsWorker.plan(this); });
        row.addView(sw);
        Ui.add(page, row, 16);

        search();
        all(on < mine.size(), yes -> {
            Set<String> s = new TreeSet<>();
            if (!yes) for (PhoneApps.App a : mine) s.add(a.pkg);
            skip(s);
        });
        list = Ui.column(this);
        Ui.add(page, list, 4);
        rows();
    }

    private void skip(Set<String> s) { PhoneApps.sp(this).edit().putStringSet("skip", s).apply(); draw(); }

    // ---------- install ----------

    /** The apps to choose from: the newest version of each, of the phone that's picked. */
    private List<PhoneApps.App> offered() {
        Set<String> of = null;
        for (int i = 0; i < phones.length(); i++) {
            JSONObject p = phones.optJSONObject(i);
            if (p == null || from.isEmpty() || !p.optString("id").equals(from)) continue;
            of = new TreeSet<>();
            JSONArray l = p.optJSONArray("apps");
            for (int k = 0; l != null && k < l.length(); k++) of.add(l.optString(k));
        }
        Map<String, PhoneApps.App> m = new LinkedHashMap<>();
        for (PhoneApps.App a : backup) {
            if (of != null && !of.contains(a.id) || a.pkg.equals(getPackageName())) continue;
            PhoneApps.App old = m.get(a.pkg);
            boolean fits = PhoneApps.why(a, Build.VERSION.SDK_INT, Build.SUPPORTED_ABIS).isEmpty(), oldFits = old != null && PhoneApps.why(old, Build.VERSION.SDK_INT, Build.SUPPORTED_ABIS).isEmpty();
            if (old == null || fits && !oldFits || fits == oldFits && a.code > old.code) m.put(a.pkg, a);
        }
        return new ArrayList<>(m.values());
    }

    private PhoneApps.Fit fit(PhoneApps.App a) {
        PhoneApps.App here = null;
        for (PhoneApps.App x : mine) if (x.pkg.equals(a.pkg)) here = x;
        if (here == null) {
            try { // one that came with the phone, or that can't be read
                android.content.pm.PackageInfo p = getPackageManager().getPackageInfo(a.pkg, Build.VERSION.SDK_INT >= 28 ? PackageManager.GET_SIGNING_CERTIFICATES : PackageManager.GET_SIGNATURES);
                here = new PhoneApps.App();
                here.code = Build.VERSION.SDK_INT >= 28 ? p.getLongVersionCode() : p.versionCode;
                here.signer = PhoneApps.signer(p);
            } catch (PackageManager.NameNotFoundException ignored) { }
        }
        return PhoneApps.fit(a, here, Build.VERSION.SDK_INT, Build.SUPPORTED_ABIS);
    }

    /** Ticks what this phone doesn't have, or has an older version of. */
    private void tickNew() {
        ticked.clear();
        if (backup == null || mine == null) return;
        for (PhoneApps.App a : offered()) {
            PhoneApps.Fit f = fit(a);
            if (f == PhoneApps.Fit.NEW || f == PhoneApps.Fit.UPDATE) ticked.add(a.id);
        }
    }

    private void drawInstall(boolean busy) {
        List<PhoneApps.App> l = offered();
        if (backup.isEmpty()) {
            Ui.add(page, Ui.text(this, "There's nothing in the backup yet. On your other phone, open the RaidPilot app, then menu → Phone apps → Back up.", 15, R.color.text, false), 18);
            return;
        }
        if (phones.length() > 1) {
            String name = "All phones";
            for (int i = 0; i < phones.length(); i++) if (phones.optJSONObject(i).optString("id").equals(from)) name = phones.optJSONObject(i).optString("name");
            Button b = Ui.button(this, "From: " + name, false);
            b.setOnClickListener(v -> pickPhone());
            Ui.add(page, b, 14);
        }
        int n = 0, can = 0;
        long bytes = 0;
        for (PhoneApps.App a : l) {
            PhoneApps.Fit f = fit(a);
            if (f == PhoneApps.Fit.NEW || f == PhoneApps.Fit.UPDATE) can++;
            if (ticked.contains(a.id)) { n++; bytes += a.size(); }
        }
        go = Ui.button(this, n == 0 ? can == 0 ? "This phone has them all" : "Tick an app" : "Install " + n + (n == 1 ? " app" : " apps") + " (" + size(bytes) + ")", true);
        go.setEnabled(!busy && n > 0);
        go.setAlpha(go.isEnabled() ? 1 : .5f);
        go.setOnClickListener(v -> install());
        Ui.add(page, go, 16);
        if (!ClipWatch.shizukuRunning()) {
            boolean there = getPackageManager().getLaunchIntentForPackage(SHIZUKU) != null;
            Ui.add(page, Ui.text(this, "Installing needs Shizuku, " + (there ? "which isn't running. Start it, then come back." : "which isn't on this phone. Install it and start it first."), 14, R.color.warn, false), 10);
            Button b = Ui.button(this, there ? "Open Shizuku" : "Get Shizuku", false);
            b.setOnClickListener(v -> openShizuku());
            Ui.add(page, b, 8);
        }
        search();
        if (can > 0) all(n < can, yes -> { chosen = true; if (yes) tickNew(); else ticked.clear(); draw(); });
        list = Ui.column(this);
        Ui.add(page, list, 4);
        rows();
    }

    private void pickPhone() {
        List<String> names = new ArrayList<>(List.of("All phones")), ids = new ArrayList<>(List.of(""));
        for (int i = 0; i < phones.length(); i++) {
            JSONObject p = phones.optJSONObject(i);
            names.add(p.optString("name") + " (" + (p.optJSONArray("apps") == null ? 0 : p.optJSONArray("apps").length()) + " apps)");
            ids.add(p.optString("id"));
        }
        Ui.closable(new AlertDialog.Builder(this).setTitle("Which phone's apps?").setItems(names.toArray(new String[0]), (d, i) -> { from = ids.get(i); chosen = false; tickNew(); draw(); }).show());
    }

    private void install() {
        if (!ClipWatch.shizukuRunning()) { openShizuku(); return; }
        if (!ClipWatch.shizukuAllowed()) { Shizuku.requestPermission(SHIZUKU_REQ); return; } // the answer comes to shizukuResult
        List<String> ids = new ArrayList<>();
        for (PhoneApps.App a : offered()) if (ticked.contains(a.id)) ids.add(a.id);
        if (ids.isEmpty()) return;
        chosen = false;
        AppsWorker.install(this, ids);
        Toast.makeText(this, "Installing. It goes on when you leave this page.", Toast.LENGTH_SHORT).show();
    }

    private void openShizuku() {
        Intent i = getPackageManager().getLaunchIntentForPackage(SHIZUKU);
        try { startActivity(i != null ? i : new Intent(Intent.ACTION_VIEW, Uri.parse("https://shizuku.rikka.app/download/"))); } catch (Exception e) { Toast.makeText(this, "Look for Shizuku at shizuku.rikka.app", Toast.LENGTH_LONG).show(); }
    }

    // ---------- the list ----------

    private interface All { void on(boolean yes); }

    private void all(boolean tick, All what) {
        Button b = Ui.button(this, tick ? "Tick all" : "Tick none", false);
        b.setOnClickListener(v -> what.on(tick));
        Ui.add(page, b, 10);
    }

    private void search() {
        EditText q = Ui.input(this, "Find an app");
        q.setText(find);
        q.addTextChangedListener(new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int a, int b, int c) { }
            @Override public void onTextChanged(CharSequence s, int a, int b, int c) { }
            @Override public void afterTextChanged(android.text.Editable s) { find = s.toString(); if (list != null) rows(); }
        });
        Ui.add(page, q, 18);
    }

    private boolean found(PhoneApps.App a) {
        String f = find.trim().toLowerCase(Locale.ROOT);
        return f.isEmpty() || a.label.toLowerCase(Locale.ROOT).contains(f) || a.pkg.contains(f);
    }

    private void rows() {
        list.removeAllViews();
        if (!installing) {
            Set<String> there = new TreeSet<>(), skip = PhoneApps.skipped(this);
            for (PhoneApps.App a : backup) if (!a.gone) there.add(a.id);
            for (PhoneApps.App a : mine) {
                if (!found(a)) continue;
                boolean on = !skip.contains(a.pkg);
                row(a, a.version + " · " + size(a.size()) + (there.contains(a.id) ? " · backed up" : on ? " · not backed up yet" : ""), on, there.contains(a.id) ? R.color.ok : R.color.dim, () -> {
                    if (on) skip.add(a.pkg); else skip.remove(a.pkg);
                    skip(skip);
                });
            }
            return;
        }
        List<Runnable> rest = new ArrayList<>();
        for (PhoneApps.App a : offered()) {
            if (!found(a)) continue;
            PhoneApps.Fit f = fit(a);
            String about = a.version + " · " + size(a.size());
            Runnable tick = () -> { chosen = true; if (!ticked.remove(a.id)) ticked.add(a.id); draw(); };
            if (f == PhoneApps.Fit.NEW || f == PhoneApps.Fit.UPDATE) row(a, about + (f == PhoneApps.Fit.UPDATE ? " · newer than here" : ""), ticked.contains(a.id), R.color.dim, tick);
            else if (f == PhoneApps.Fit.OTHER_MAKER) rest.add(() -> row(a, about + " · the one here was signed by somebody else: remove that first", ticked.contains(a.id), R.color.warn, tick));
            else rest.add(() -> row(a, about + " · " + (f == PhoneApps.Fit.SAME ? "on this phone" : f == PhoneApps.Fit.NEWER ? "this phone has a newer one" : PhoneApps.why(a, Build.VERSION.SDK_INT, Build.SUPPORTED_ABIS)), null, f == PhoneApps.Fit.NO ? R.color.warn : R.color.ok, null));
        }
        if (!rest.isEmpty()) list.addView(Ui.text(this, "Not to install", 13, R.color.dim, true), Ui.fill(this, 18));
        for (Runnable r : rest) r.run();
        if (list.getChildCount() == 0) list.addView(Ui.text(this, "No app like that.", 14, R.color.dim, false), Ui.fill(this, 10));
    }

    private void row(PhoneApps.App a, String about, Boolean on, int color, Runnable tap) {
        LinearLayout r = Ui.row(this), t = Ui.column(this);
        r.setMinimumHeight(Ui.dp(this, 56));
        r.setGravity(Gravity.CENTER_VERTICAL);
        ImageView ic = new ImageView(this);
        picture(a, ic);
        r.addView(ic, new LinearLayout.LayoutParams(Ui.dp(this, 36), Ui.dp(this, 36)));
        t.addView(Ui.text(this, a.label, 16, R.color.text, false));
        t.addView(Ui.text(this, about, 13, color, false));
        r.addView(t, Ui.weight(this, 14));
        if (on != null) {
            CheckBox cb = new CheckBox(this);
            cb.setChecked(on);
            cb.setClickable(false);
            cb.setFocusable(false);
            cb.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            r.addView(cb);
            r.setFocusable(true);
            r.setOnClickListener(v -> tap.run());
        }
        r.setContentDescription(a.label + ", " + about + (on == null ? "" : on ? ", ticked" : ", not ticked"));
        list.addView(r, Ui.fill(this, 2));
    }

    /** The app's own icon: from this phone, or from the backup. */
    private void picture(PhoneApps.App a, ImageView v) {
        Drawable d = icons.get(a.pkg);
        if (d != null) { v.setImageDrawable(d); return; }
        v.setImageResource(R.drawable.ic_apps);
        v.setColorFilter(Color.GRAY);
        if (pictures.isShutdown()) return;
        pictures.execute(() -> {
            Drawable got = null;
            try {
                got = getPackageManager().getApplicationIcon(a.pkg);
            } catch (PackageManager.NameNotFoundException e) {
                try {
                    if (a.icon) { byte[] b = ClipClient.of(this).phoneAppsIcon(a.pkg); Bitmap m = BitmapFactory.decodeByteArray(b, 0, b.length); if (m != null) got = new BitmapDrawable(getResources(), m); }
                } catch (Exception ignored) { }
            }
            Drawable g = got;
            if (g != null) runOnUiThread(() -> { icons.put(a.pkg, g); v.clearColorFilter(); v.setImageDrawable(g); });
        });
    }
}
