package app.shelf.sync;

import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.graphics.drawable.Drawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

import rikka.shizuku.Shizuku;

/** Keep apps awake: tick the apps that Android shouldn't put to sleep. */
public class AwakeActivity extends Activity {
    private static final int SHIZUKU_REQ = 43;
    private static final String SHIZUKU = "moe.shizuku.privileged.api";

    private static final class App {
        String pkg, name;
        Drawable icon;
    }

    private List<App> apps = new ArrayList<>();
    private boolean loaded;
    private String find = "", after = "";
    private LinearLayout list;

    private final Shizuku.OnRequestPermissionResultListener shizukuResult = (code, answer) -> {
        if (code != SHIZUKU_REQ) return;
        String pkg = after;
        after = "";
        if (ClipWatch.shizukuAllowed() && !pkg.isEmpty()) set(pkg, true);
        else runOnUiThread(this::draw);
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Keep apps awake");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        try { Shizuku.addRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
        load();
    }

    @Override
    protected void onDestroy() {
        try { Shizuku.removeRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
        super.onDestroy();
    }

    @Override public boolean onNavigateUp() { finish(); return true; }

    @Override
    protected void onResume() {
        super.onResume();
        draw();
        look();
    }

    private void look() {
        if (!ClipWatch.shizukuAllowed()) return;
        Ui.IO.execute(() -> {
            try { Awake.check(this); } catch (Exception ignored) { }
            runOnUiThread(this::draw);
        });
    }

    /** Every app that can be opened, and Google Play services, which bring most apps their messages. */
    private void load() {
        Ui.IO.execute(() -> {
            PackageManager pm = getPackageManager();
            Map<String, App> m = new LinkedHashMap<>();
            for (ResolveInfo r : pm.queryIntentActivities(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0)) {
                String pkg = r.activityInfo.packageName;
                if (!m.containsKey(pkg)) m.put(pkg, app(pm, pkg));
            }
            if (Awake.installed(this, Awake.GMS)) m.put(Awake.GMS, app(pm, Awake.GMS));
            for (String pkg : Awake.chosen(this)) if (!m.containsKey(pkg) && Awake.installed(this, pkg)) m.put(pkg, app(pm, pkg));
            List<App> l = new ArrayList<>(m.values());
            l.sort((a, b) -> a.name.compareToIgnoreCase(b.name));
            runOnUiThread(() -> { apps = l; loaded = true; draw(); });
        });
    }

    private static App app(PackageManager pm, String pkg) {
        App a = new App();
        a.pkg = pkg;
        try {
            a.name = pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString();
            a.icon = pm.getApplicationIcon(pkg);
        } catch (PackageManager.NameNotFoundException e) {
            a.name = pkg;
        }
        return a;
    }

    private void draw() {
        if (isDestroyed()) return;
        LinearLayout page = Ui.page(this);
        Ui.add(page, Ui.text(this, "Android puts apps to sleep that you haven't opened for a while, and their messages come late or not at all. Tick the ones that should stay awake. RaidPilot looks again every quarter of an hour, and puts it back when the phone changed it. Everything here goes on during Saving and Super saving too.", 15, R.color.dim, false), 8);
        Set<String> chosen = Awake.chosen(this);

        if (!ClipWatch.shizukuAllowed()) {
            LinearLayout w = Ui.card(this);
            boolean there = getPackageManager().getLaunchIntentForPackage(SHIZUKU) != null, runs = ClipWatch.shizukuRunning();
            w.addView(Ui.text(this, runs ? "It needs Shizuku's permission: you're asked when you tick an app." : there ? "It needs Shizuku, which isn't running. Start it, then come back." : "It needs Shizuku: install and start it first.", 14, R.color.text, false));
            if (!runs) {
                Button b = Ui.button(this, there ? "Open Shizuku" : "Get Shizuku", true);
                b.setOnClickListener(v -> openShizuku());
                Ui.add(w, b, 12);
            }
            Ui.add(page, w, 16);
        }

        LinearLayout h = Ui.card(this), hr = Ui.row(this), ht = Ui.column(this);
        ht.addView(Ui.text(this, "Keep the iPhone's hotspot connected", 17, R.color.text, true));
        TextView hs = Ui.text(this, HotspotService.line(this), 14, R.color.dim, false);
        ht.addView(hs);
        hr.addView(ht, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(Hotspot.on(this));
        sw.setContentDescription("Keep the iPhone's hotspot connected");
        sw.setOnCheckedChangeListener((v, on) -> {
            if (on && (Hotspot.wanted(this).isEmpty() || !ClipWatch.shizukuAllowed())) { sw.setChecked(false); startActivity(new Intent(this, HotspotActivity.class)); return; } // its name first
            if (on != Hotspot.on(this)) { Hotspot.set(this, on); hs.setText(HotspotService.line(this)); }
        });
        hr.addView(sw);
        h.addView(hr);
        Button hb = Ui.button(this, "Names, how often and how long", false);
        hb.setOnClickListener(v -> startActivity(new Intent(this, HotspotActivity.class)));
        Ui.add(h, hb, 12);
        Ui.add(page, h, 16);

        LinearLayout g = Ui.card(this);
        g.addView(Ui.text(this, "Keep WireGuard on", 17, R.color.text, true));
        g.addView(Ui.text(this, WireguardService.line(this), 14, R.color.dim, false));
        Button gb = Ui.button(this, "WireGuard: tunnel, key and times", false);
        gb.setOnClickListener(v -> startActivity(new Intent(this, WireguardActivity.class)));
        Ui.add(g, gb, 12);
        Ui.add(page, g, 12);

        long woke = Awake.sp(this).getLong("wokeAt", 0), looked = Awake.sp(this).getLong("checkedAt", 0);
        if (!chosen.isEmpty()) {
            LinearLayout c = Ui.card(this);
            c.addView(Ui.text(this, chosen.size() == 1 ? "1 app is kept awake" : chosen.size() + " apps are kept awake", 17, R.color.text, true));
            String[] w = Awake.sp(this).getString("woke", "").split("\n");
            Ui.add(c, Ui.text(this, (looked == 0 ? "Not looked yet." : "Looked " + Ui.ago(looked) + ".")
                    + (woke > 0 && w.length > 1 ? " Put back " + Ui.ago(woke) + ": " + app(getPackageManager(), w[0]).name + " (" + w[1] + ")." : ""), 14, R.color.dim, false), 6);
            Ui.add(page, c, 16);
        }
        String maker = Build.MANUFACTURER.toLowerCase(Locale.ROOT), also = maker.contains("samsung")
                ? "On a Samsung, do this too: Settings → Battery → Background usage limits → Never sleeping apps, and add the same apps. Samsung keeps that list to itself."
                : maker.matches("xiaomi|redmi|poco|oppo|realme|oneplus|vivo|huawei|honor") ? "This maker's Android has a list of its own as well: in Settings → Apps, open the app and allow \"Autostart\" and unlimited battery use." : "";
        if (!also.isEmpty()) Ui.add(page, Ui.text(this, also, 13, R.color.dim, false), 12);
        if (Awake.installed(this, Awake.GMS) && !chosen.isEmpty() && !chosen.contains(Awake.GMS) && !getSystemService(android.os.PowerManager.class).isIgnoringBatteryOptimizations(Awake.GMS))
            Ui.add(page, Ui.text(this, "Google Play services bring most apps their messages, and battery saving is allowed to put them to sleep on this phone (GrapheneOS does that). Tick them too.", 13, R.color.warn, false), 12);

        EditText q = Ui.input(this, "Find an app");
        q.setText(find);
        q.addTextChangedListener(new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int a, int b, int c) { }
            @Override public void onTextChanged(CharSequence s, int a, int b, int c) { }
            @Override public void afterTextChanged(android.text.Editable s) { find = s.toString(); rows(); }
        });
        Ui.add(page, q, 18);
        list = Ui.column(this);
        Ui.add(page, list, 6);
        rows();
    }

    private void rows() {
        list.removeAllViews();
        if (!loaded) { list.addView(Ui.text(this, "Looking for your apps…", 14, R.color.dim, false)); return; }
        Set<String> chosen = Awake.chosen(this);
        String f = find.trim().toLowerCase(Locale.ROOT);
        if (f.isEmpty()) {
            group("Kept awake", chosen, true, chosen);
            group("Mail and messages", chosen, false, Awake.USUAL);
        }
        list.addView(Ui.text(this, f.isEmpty() ? "All apps" : "Found", 13, R.color.dim, true), Ui.fill(this, 18));
        for (App a : apps) {
            if (f.isEmpty() ? chosen.contains(a.pkg) || Awake.USUAL.contains(a.pkg) : !a.name.toLowerCase(Locale.ROOT).contains(f) && !a.pkg.contains(f)) continue;
            row(a, chosen.contains(a.pkg));
        }
    }

    private void group(String title, Set<String> chosen, boolean on, java.util.Collection<String> which) {
        boolean first = true;
        for (App a : apps) {
            if (!which.contains(a.pkg) || chosen.contains(a.pkg) != on) continue;
            if (first) list.addView(Ui.text(this, title, 13, R.color.dim, true), Ui.fill(this, 18));
            first = false;
            row(a, on);
        }
    }

    private void row(App a, boolean on) {
        LinearLayout r = Ui.row(this), t = Ui.column(this);
        r.setMinimumHeight(Ui.dp(this, 56));
        ImageView ic = new ImageView(this);
        ic.setImageDrawable(a.icon);
        r.addView(ic, new LinearLayout.LayoutParams(Ui.dp(this, 36), Ui.dp(this, 36)));
        t.addView(Ui.text(this, a.name, 16, R.color.text, false));
        Awake.State st;
        synchronized (Awake.states) { st = Awake.states.get(a.pkg); }
        String say = !on ? "" : st == null ? "Kept awake" : st.problems.isEmpty() ? "Stays awake" : "Still held back: " + String.join(", ", st.problems);
        if (!say.isEmpty()) t.addView(Ui.text(this, say, 13, st != null && !st.problems.isEmpty() ? R.color.warn : R.color.dim, false));
        r.addView(t, Ui.weight(this, 14));
        CheckBox cb = new CheckBox(this);
        cb.setChecked(on);
        cb.setClickable(false);
        cb.setFocusable(false);
        cb.setImportantForAccessibility(android.view.View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        r.addView(cb);
        r.setContentDescription(a.name + (on ? ", kept awake" : ", not kept awake"));
        r.setFocusable(true);
        r.setOnClickListener(v -> set(a.pkg, !on));
        list.addView(r, Ui.fill(this, 2));
    }

    private void set(String pkg, boolean on) {
        if (!ClipWatch.shizukuRunning()) { openShizuku(); return; }
        if (!ClipWatch.shizukuAllowed()) { after = pkg; Shizuku.requestPermission(SHIZUKU_REQ); return; } // the answer comes to shizukuResult
        Ui.IO.execute(() -> {
            String wrong = "";
            try {
                Awake.set(this, pkg, on);
                if (on) Awake.check(this);
            } catch (Exception e) { wrong = String.valueOf(e.getMessage()); }
            String w = wrong;
            runOnUiThread(() -> { if (!w.isEmpty()) Toast.makeText(this, "Shizuku: " + w, Toast.LENGTH_LONG).show(); draw(); });
        });
    }

    private void openShizuku() {
        Intent i = getPackageManager().getLaunchIntentForPackage(SHIZUKU);
        try { startActivity(i != null ? i : new Intent(Intent.ACTION_VIEW, Uri.parse("https://shizuku.rikka.app/download/"))); } catch (Exception e) { startActivity(new Intent(Settings.ACTION_SETTINGS)); }
    }
}
