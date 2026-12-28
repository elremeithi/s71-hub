package app.shelf.sync;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

/** Keep WireGuard on: WG Tunnel's key, which tunnel, how often to look, and for how long (Wireguard). */
public class WireguardActivity extends Activity {
    private final Handler main = new Handler(Looper.getMainLooper());
    private TextView status;
    private Button again;

    private final Runnable clock = new Runnable() {
        @Override public void run() {
            if (status != null) status.setText(WireguardService.line(WireguardActivity.this));
            if (again != null) again.setEnabled(!WireguardService.trying);
            main.postDelayed(this, 1000);
        }
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Keep WireGuard on");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
    }

    @Override public boolean onNavigateUp() { finish(); return true; }

    @Override
    protected void onResume() {
        super.onResume();
        draw();
        if (Wireguard.on(this) && !WireguardService.running) WireguardService.sync(this);
        main.post(clock);
    }

    @Override
    protected void onPause() {
        main.removeCallbacks(clock);
        if (Wireguard.on(this) && changed) WireguardService.sync(this);
        changed = false;
        super.onPause();
    }

    private boolean changed;

    private void draw() {
        LinearLayout page = Ui.page(this);
        Ui.add(page, Ui.text(this, "For tunnels in the app WG Tunnel. When the tunnel goes off, RaidPilot starts it again. When it's on but nothing comes through, RaidPilot switches it off and on.", 15, R.color.dim, false), 8);
        boolean on = Wireguard.on(this), there = Awake.installed(this, Wireguard.APP);

        LinearLayout c = Ui.card(this);
        row(c, "Keep it on", "", on, v -> {
            if (v && Wireguard.key(this).isEmpty()) { Toast.makeText(this, "First the remote key, from WG Tunnel", Toast.LENGTH_LONG).show(); return false; }
            Wireguard.set(this, v);
            return true;
        });
        status = Ui.text(this, WireguardService.line(this), 14, R.color.dim, false);
        Ui.add(c, status, 6);
        again = null;
        if (on) {
            again = Ui.button(this, "Restart the tunnel now", false);
            again.setOnClickListener(v -> { WireguardService.restart(this); Toast.makeText(this, "Off and on…", Toast.LENGTH_SHORT).show(); });
            Ui.add(c, again, 12);
        }
        Ui.add(page, c, 16);

        head(page, "In WG Tunnel");
        Ui.add(page, Ui.text(this, "Open its Settings → Android integrations and switch on Remote control. Tap Remote key to copy it, and paste it here.", 14, R.color.text, false), 6);
        Button o = Ui.button(this, there ? "Open WG Tunnel" : "Get WG Tunnel", false);
        o.setOnClickListener(v -> { try { startActivity(Wireguard.open(this)); } catch (Exception ignored) { } });
        Ui.add(page, o, 10);
        field(page, "key", "Remote key", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        field(page, "tunnel", "Tunnel's name (empty: the default one)", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);

        head(page, "When");
        choice(page, "How often to look", Hotspot.everySays(Wireguard.every(this)), v -> Choose.often(this, Wireguard.every(this), m -> { Wireguard.sp(this).edit().putInt("every", m).commit(); WireguardService.sync(this); draw(); }));
        choice(page, "For how long", Hotspot.lastsSays(Wireguard.lasts(this)), v -> Choose.lasts(this, Wireguard.lasts(this), m -> { Wireguard.setLasts(this, m); draw(); }));
        row(page, "I use auto-tunnel", "On: WG Tunnel decides when the tunnel is on, for example not at home. RaidPilot keeps auto-tunnel going, and restarts the tunnel only when it's stuck.", Wireguard.auto(this), v -> { Wireguard.sp(this).edit().putBoolean("auto", v).commit(); WireguardService.sync(this); return true; });

        head(page, "Is it stuck?");
        Ui.add(page, Ui.text(this, "An address that must answer through the tunnel. Empty: RaidPilot's own. If switching off and on doesn't help twice, it tries that once an hour.", 13, R.color.dim, false), 4);
        field(page, "check", "Such as 10.0.0.1 or 10.0.0.1:8080", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
    }

    private void head(LinearLayout page, String s) { Ui.add(page, Ui.text(this, s, 17, R.color.text, true), 26); }

    private void field(LinearLayout page, String key, String hint, int type) {
        EditText e = Ui.input(this, hint, type);
        e.setText(Wireguard.sp(this).getString(key, ""));
        e.addTextChangedListener(new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int a, int b, int d) { }
            @Override public void onTextChanged(CharSequence s, int a, int b, int d) { }
            @Override public void afterTextChanged(android.text.Editable s) {
                Wireguard.sp(WireguardActivity.this).edit().putString(key, s.toString().trim()).apply();
                changed = true;
                if (key.equals("check")) e.setError(s.toString().trim().isEmpty() || Wireguard.address(s.toString()) != null ? null : "An address, such as 10.0.0.1:8080");
            }
        });
        Ui.add(page, e, 10);
    }

    private interface Turn { boolean to(boolean on); }

    private void row(LinearLayout into, String title, String says, boolean is, Turn turn) {
        LinearLayout r = Ui.row(this), t = Ui.column(this);
        t.addView(Ui.text(this, title, 16, R.color.text, false));
        if (!says.isEmpty()) t.addView(Ui.text(this, says, 13, R.color.dim, false));
        r.addView(t, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(is);
        sw.setContentDescription(title);
        sw.setOnCheckedChangeListener((v, on) -> { if (on == is) return; if (turn.to(on)) draw(); else sw.setChecked(is); });
        r.addView(sw);
        t.setOnClickListener(v -> sw.toggle());
        r.setMinimumHeight(Ui.dp(this, 48));
        Ui.add(into, r, into.getChildCount() == 0 ? 0 : 14);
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
}
