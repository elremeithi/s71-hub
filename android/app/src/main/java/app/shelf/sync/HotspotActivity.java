package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.view.Gravity;
import android.view.Menu;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.ImageButton;
import android.widget.LinearLayout;
import android.widget.PopupMenu;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;

import rikka.shizuku.Shizuku;

/** Keep the hotspot connected: its names, how often to try, and for how long (Hotspot). */
public class HotspotActivity extends Activity {
    private static final int SHIZUKU_REQ = 44;
    private static final String SHIZUKU = "moe.shizuku.privileged.api";

    private final Handler main = new Handler(Looper.getMainLooper());
    private Map<String, Integer> known;   // the phone's saved networks; null until they're read
    private Map<String, Double> around;
    private TextView status;
    private Button now;
    private String typed = "";

    private final Shizuku.OnRequestPermissionResultListener answered = (code, answer) -> {
        if (code != SHIZUKU_REQ) return;
        runOnUiThread(() -> { if (ClipWatch.shizukuAllowed() && !Hotspot.wanted(this).isEmpty()) Hotspot.set(this, true); draw(); look(); });
    };

    private final Runnable clock = new Runnable() {
        @Override public void run() {
            if (status != null) status.setText(HotspotService.line(HotspotActivity.this));
            if (now != null) now.setEnabled(!HotspotService.trying);
            main.postDelayed(this, 1000);
        }
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Keep the hotspot connected");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        try { Shizuku.addRequestPermissionResultListener(answered); } catch (Throwable ignored) { }
    }

    @Override
    protected void onDestroy() {
        try { Shizuku.removeRequestPermissionResultListener(answered); } catch (Throwable ignored) { }
        super.onDestroy();
    }

    @Override public boolean onNavigateUp() { finish(); return true; }

    @Override
    protected void onResume() {
        super.onResume();
        draw();
        look();
        if (Hotspot.on(this) && !HotspotService.running) HotspotService.sync(this);
        main.post(clock);
    }

    @Override
    protected void onPause() {
        main.removeCallbacks(clock);
        super.onPause();
    }

    /** Which networks the phone knows and sees. */
    private void look() {
        if (!ClipWatch.shizukuAllowed()) return;
        Ui.IO.execute(() -> {
            Map<String, Integer> k = null;
            Map<String, Double> a = null;
            try {
                k = Hotspot.known(Awake.shell("cmd wifi list-networks"));
                a = Hotspot.around(Awake.shell("cmd wifi list-scan-results"));
            } catch (Exception ignored) { }
            Map<String, Integer> kk = k;
            Map<String, Double> aa = a;
            runOnUiThread(() -> { boolean fresh = known == null; known = kk; around = aa; if (fresh && !isDestroyed()) draw(); });
        });
    }

    private boolean knows(String ssid) {
        if (known != null) for (String s : known.keySet()) if (Hotspot.same(s, ssid)) return true;
        return false;
    }

    private void draw() {
        if (isDestroyed()) return;
        LinearLayout page = Ui.page(this);
        Ui.add(page, Ui.text(this, "For a phone that gets its internet from another one, such as an iPhone. When the connection drops, RaidPilot looks for the hotspot at once and then as often as you choose, and joins it again.", 15, R.color.dim, false), 8);
        shizuku(page);

        boolean on = Hotspot.on(this);
        LinearLayout c = Ui.card(this);
        row(c, "Keep it connected", "", on, 0, v -> turn(v));
        status = Ui.text(this, HotspotService.line(this), 14, R.color.dim, false);
        Ui.add(c, status, 6);
        now = null;
        if (on) {
            now = Ui.button(this, "Try now", false);
            now.setOnClickListener(v -> { HotspotService.sync(this); Toast.makeText(this, "Looking for the hotspot…", Toast.LENGTH_SHORT).show(); });
            Ui.add(c, now, 12);
        }
        Ui.add(page, c, 16);

        Button places = Ui.button(this, "Wi-Fi by location", false);
        places.setOnClickListener(v -> startActivity(new Intent(this, WifiPlaceActivity.class)));
        Ui.add(page, places, 12);
        head(page, "Hotspots");
        List<Hotspot.Name> names = Hotspot.names(this);
        Ui.add(page, Ui.text(this, names.isEmpty() ? "Add the hotspot's name. On an iPhone it's the phone's own name: Settings → General → About → Name."
                : names.size() == 1 ? "Add more names if you like, and choose here which ones to use." : "The ticked ones are tried from the top. Untick one to keep it for later.", 13, R.color.dim, false), 4);
        for (int i = 0; i < names.size(); i++) name(page, names.get(i), i);

        LinearLayout add = Ui.row(this);
        EditText in = Ui.input(this, names.isEmpty() ? "The hotspot's name" : "Another hotspot's name");
        in.setText(typed);
        in.setImeOptions(EditorInfo.IME_ACTION_DONE);
        in.addTextChangedListener(new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int a, int b, int d) { }
            @Override public void onTextChanged(CharSequence s, int a, int b, int d) { }
            @Override public void afterTextChanged(android.text.Editable s) { typed = s.toString(); }
        });
        in.setOnEditorActionListener((v, a, e) -> { add(typed); return true; });
        add.addView(in, Ui.weight(this, 0));
        Button b = Ui.button(this, "Add", true);
        b.setOnClickListener(v -> add(typed));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.leftMargin = Ui.dp(this, 8);
        add.addView(b, lp);
        Ui.add(page, add, 10);
        if (known != null && !known.isEmpty()) {
            Button pick = Ui.button(this, "Choose from the Wi-Fi this phone knows", false);
            pick.setOnClickListener(v -> pick());
            Ui.add(page, pick, 8);
        }

        head(page, "When");
        choice(page, "How often to try", Hotspot.everySays(Hotspot.every(this)), v -> often());
        choice(page, "For how long", Hotspot.lastsSays(Hotspot.lasts(this)) + (on && Hotspot.until(this) > 0 ? ", so until " + Hotspot.clock(this, Hotspot.until(this)) : ""), v -> lasts());
        row(page, "Leave another Wi-Fi for it", "Off: on your Wi-Fi at home it stays there. On: it changes to the hotspot when that's in reach.", Hotspot.leaves(this), 14, v -> { Hotspot.setLeaves(this, v); return true; });

        head(page, "On the iPhone");
        for (String s : IPHONE) Ui.add(page, Ui.text(this, s, 14, R.color.text, false), 8);
    }

    static final String[] IPHONE = {
            "• Settings → Personal Hotspot → Allow Others to Join: on. That keeps it on, but an iPhone stops showing the hotspot after a while with nobody on it.",
            "• While this phone is connected, RaidPilot sends a few bytes every 45 seconds, because an iPhone lets go of a phone that's quiet for 90 seconds. That uses less than 1 MB a day.",
            "• If the iPhone has stopped showing it, this phone can't wake it. Open Settings → Personal Hotspot on the iPhone for a moment, and this phone joins at its next try.",
            "• Maximize Compatibility on that same page gives a longer reach, a little slower.",
            "• Low Power Mode off. For an iPhone that stays in one place as your hotspot: on a charger, Auto-Lock on Never, with the Personal Hotspot page left open.",
            "• To try: a shortcut with the action Set Personal Hotspot, on, started by an automation, such as when the charger or your car's Bluetooth connects. It may make the iPhone show the hotspot again by itself."
    };

    private void head(LinearLayout page, String s) { Ui.add(page, Ui.text(this, s, 17, R.color.text, true), 26); }

    private interface Turn { boolean to(boolean on); }

    private void row(LinearLayout into, String title, String says, boolean is, float top, Turn turn) {
        LinearLayout r = Ui.row(this), t = Ui.column(this);
        t.addView(Ui.text(this, title, 16, R.color.text, false));
        if (!says.isEmpty()) t.addView(Ui.text(this, says, 13, R.color.dim, false));
        r.addView(t, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(is);
        sw.setContentDescription(title);
        sw.setOnCheckedChangeListener((v, on) -> { if (!turn.to(on)) sw.setChecked(!on); else draw(); });
        r.addView(sw);
        t.setOnClickListener(v -> sw.toggle());
        r.setMinimumHeight(Ui.dp(this, 48));
        Ui.add(into, r, top);
    }

    /** False when it can't be switched on yet. */
    private boolean turn(boolean on) {
        if (on == Hotspot.on(this)) return true;
        if (on && Hotspot.wanted(this).isEmpty()) { Toast.makeText(this, "Add the hotspot's name first", Toast.LENGTH_LONG).show(); return false; }
        if (on && !ClipWatch.shizukuRunning()) { openShizuku(); return false; }
        if (on && !ClipWatch.shizukuAllowed()) { Shizuku.requestPermission(SHIZUKU_REQ); return false; }
        Hotspot.set(this, on);
        return true;
    }

    private void choice(LinearLayout page, String title, String is, View.OnClickListener tap) {
        LinearLayout c = Ui.card(this);
        c.addView(Ui.text(this, title, 13, R.color.dim, false));
        c.addView(Ui.text(this, is, 16, R.color.accent, true));
        c.setContentDescription(title + ": " + is);
        for (int k = 0; k < c.getChildCount(); k++) c.getChildAt(k).setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        c.setFocusable(true);
        c.setOnClickListener(tap);
        Ui.add(page, c, 10);
    }

    // ---------- the names ----------

    private void name(LinearLayout page, Hotspot.Name n, int at) {
        LinearLayout r = Ui.row(this), t = Ui.column(this);
        r.setMinimumHeight(Ui.dp(this, 56));
        CheckBox cb = new CheckBox(this);
        cb.setChecked(n.use);
        cb.setContentDescription(n.ssid + (n.use ? ", used" : ", not used"));
        cb.setOnCheckedChangeListener((v, on) -> { Hotspot.use(this, n.ssid, on); draw(); });
        r.addView(cb);
        t.addView(Ui.text(this, n.ssid, 16, R.color.text, false));
        Hotspot.Result last = HotspotService.last;
        boolean here = last != null && last.end == Hotspot.End.CONNECTED && Hotspot.same(last.name, n.ssid);
        String say = here ? "Connected" : known == null ? "" : knows(n.ssid) ? "This phone knows its password" : "Join it once in the Wi-Fi settings, so this phone knows its password";
        if (!say.isEmpty()) t.addView(Ui.text(this, say, 13, here || known == null || knows(n.ssid) ? R.color.dim : R.color.warn, false));
        t.setOnClickListener(v -> { if (known != null && !here && !knows(n.ssid)) startActivity(new Intent(Settings.ACTION_WIFI_SETTINGS)); else cb.toggle(); });
        r.addView(t, Ui.weight(this, 8));
        ImageButton more = new ImageButton(this);
        more.setImageResource(R.drawable.ic_more);
        more.setImageTintList(android.content.res.ColorStateList.valueOf(Ui.color(this, R.color.dim)));
        more.setBackground(null);
        more.setContentDescription("More for " + n.ssid);
        more.setOnClickListener(v -> {
            PopupMenu m = new PopupMenu(this, more, Gravity.END);
            if (at > 0) m.getMenu().add(Menu.NONE, 1, 0, "Try this one first");
            m.getMenu().add(Menu.NONE, 2, 1, "Remove");
            m.setOnMenuItemClickListener(i -> {
                if (i.getItemId() == 1) Hotspot.first(this, n.ssid); else Hotspot.remove(this, n.ssid);
                draw();
                return true;
            });
            m.show();
        });
        r.addView(more, new LinearLayout.LayoutParams(Ui.dp(this, 48), Ui.dp(this, 48)));
        Ui.add(page, r, 4);
    }

    private void add(String ssid) {
        int r = Hotspot.add(this, ssid);
        if (r == Hotspot.ADDED) { typed = ""; draw(); return; }
        Toast.makeText(this, r == Hotspot.THERE ? "It's on the list already" : r == Hotspot.EMPTY ? "Type the hotspot's name" : "A Wi-Fi name has 32 letters at most", Toast.LENGTH_LONG).show();
    }

    /** The phone's own networks, those around first. */
    private void pick() {
        List<String> l = new ArrayList<>();
        for (String s : known.keySet()) if (around != null && around.containsKey(s)) l.add(s);
        for (String s : known.keySet()) if (!l.contains(s)) l.add(s);
        l.removeIf(s -> { for (Hotspot.Name n : Hotspot.names(this)) if (Hotspot.same(n.ssid, s)) return true; return false; });
        if (l.isEmpty()) { Toast.makeText(this, "They're all on the list", Toast.LENGTH_SHORT).show(); return; }
        String[] a = l.toArray(new String[0]);
        boolean[] ticked = new boolean[a.length];
        Ui.closable(new AlertDialog.Builder(this).setTitle("Which are hotspots?").setMultiChoiceItems(a, ticked, (d, i, on) -> ticked[i] = on)
                .setNegativeButton("Cancel", null)
                .setPositiveButton("Add", (d, w) -> { for (int i = 0; i < a.length; i++) if (ticked[i]) Hotspot.add(this, a[i]); draw(); }).show());
    }

    // ---------- when ----------

    private void often() { Choose.often(this, Hotspot.every(this), m -> { Hotspot.setEvery(this, m); draw(); }); }

    private void lasts() { Choose.lasts(this, Hotspot.lasts(this), m -> { Hotspot.setLasts(this, m); draw(); }); }

    // ---------- Shizuku ----------

    private void shizuku(LinearLayout page) {
        if (ClipWatch.shizukuAllowed()) return;
        boolean runs = ClipWatch.shizukuRunning(), there = getPackageManager().getLaunchIntentForPackage(SHIZUKU) != null;
        LinearLayout w = Ui.card(this);
        w.addView(Ui.text(this, runs ? "It needs Shizuku's permission." : there ? "It needs Shizuku, which isn't running. Start it, then come back." : "It needs Shizuku: install and start it first.", 14, R.color.text, false));
        Button b = Ui.button(this, runs ? "Allow with Shizuku" : there ? "Open Shizuku" : "Get Shizuku", true);
        b.setOnClickListener(v -> { if (runs) Shizuku.requestPermission(SHIZUKU_REQ); else openShizuku(); });
        Ui.add(w, b, 12);
        Ui.add(page, w, 16);
    }

    private void openShizuku() {
        Intent i = getPackageManager().getLaunchIntentForPackage(SHIZUKU);
        try { startActivity(i != null ? i : new Intent(Intent.ACTION_VIEW, Uri.parse("https://shizuku.rikka.app/download/"))); } catch (Exception e) { startActivity(new Intent(Settings.ACTION_SETTINGS)); }
    }
}
