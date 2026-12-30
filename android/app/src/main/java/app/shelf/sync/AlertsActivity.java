package app.shelf.sync;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.Switch;
import android.widget.TextView;

import org.json.JSONObject;

import java.util.List;

/** Alerts: whether RaidPilot's notices show on this phone, and the last ones. */
public class AlertsActivity extends Activity {
    private LinearLayout page;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Alerts");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
    }

    @Override public boolean onNavigateUp() { finish(); return true; }
    @Override public void onRequestPermissionsResult(int code, String[] perms, int[] res) { super.onRequestPermissionsResult(code, perms, res); draw(); }

    @Override
    protected void onResume() {
        super.onResume();
        draw();
        look();
    }

    private void look() {
        if (Alerts.wanted(this)) Ui.IO.execute(() -> { Alerts.check(this); runOnUiThread(() -> { if (!isDestroyed()) draw(); }); });
    }

    private void draw() {
        page = Ui.page(this);
        Critical.panel(this, page, this::draw);
        Ui.add(page, Ui.text(this, "RaidPilot tells this phone when the power goes, a backup fails, an unknown device joins your network, a paper runs out, or the nightly check finds something.", 15, R.color.dim, false), 8);
        if (!ClipClient.allows(this, "clipboard")) {
            Button in = Ui.button(this, "Connect to RaidPilot", true);
            in.setOnClickListener(v -> startActivity(new Intent(this, ClipActivity.class)));
            Ui.add(page, in, 16);
            return;
        }
        toggle("on", "Show RaidPilot's alerts", ClipClient.on(this) && "Connected".equals(ClipService.state)
                ? "Connected. New notices trigger a refresh."
                : "Periodic checks requested every 15 minutes. Android may delay them. Open Alerts to refresh.");
        if (Alerts.on(this)) toggle("small", "The small ones too", "Such as: the power is back, or a new device joined your network.");
        if (Alerts.on(this) && Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            Ui.add(page, Ui.text(this, "Android doesn't let RaidPilot show notifications.", 14, R.color.danger, false), 12);
            Button ok = Ui.button(this, "Allow notifications", true);
            ok.setOnClickListener(v -> {
                if (shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS) || !Alerts.sp(this).getBoolean("asked", false)) requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 1);
                else startActivity(new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, getPackageName()));
                Alerts.sp(this).edit().putBoolean("asked", true).apply();
            });
            Ui.add(page, ok, 8);
        }
        if (!Alerts.on(this)) return;

        TextView h = Ui.text(this, "The last 30 days", 13, R.color.dim, true);
        if (Build.VERSION.SDK_INT >= 28) h.setAccessibilityHeading(true);
        Ui.add(page, h, 22);
        String t = Alerts.trouble(this);
        if (!t.isEmpty()) Ui.add(page, Ui.text(this, t, 14, R.color.danger, false), 8);
        List<JSONObject> l = Alerts.list(this);
        if (l.isEmpty() && t.isEmpty()) Ui.add(page, Ui.text(this, "Nothing yet. That's good news.", 15, R.color.text, false), 8);
        for (JSONObject x : l) {
            LinearLayout c = Ui.card(this);
            c.addView(Ui.text(this, x.optString("title"), 16, x.optString("level").equals("ALERT") ? R.color.danger : R.color.text, true));
            Ui.add(c, Ui.text(this, x.optString("text"), 14, R.color.dim, false), 4);
            Ui.add(c, Ui.text(this, Ui.ago(x.optLong("at")), 13, R.color.dim, false), 6);
            c.setOnClickListener(v -> startActivity(BrowseActivity.at(this, Alerts.page(x))));
            Ui.add(page, c, 10);
        }
    }

    private void toggle(String key, String title, String desc) {
        LinearLayout row = Ui.row(this), txt = Ui.column(this);
        txt.addView(Ui.text(this, title, 16, R.color.text, false));
        txt.addView(Ui.text(this, desc, 13, R.color.dim, false));
        row.addView(txt, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(Alerts.sp(this).getBoolean(key, true));
        sw.setContentDescription(title);
        sw.setOnCheckedChangeListener((v, on) -> {
            android.content.SharedPreferences.Editor e = Alerts.sp(this).edit().putBoolean(key, on);
            if (key.equals("on") && on) e.remove("seen"); // the ones from while it was off aren't news
            e.apply();
            if (key.equals("small")) PhoneSync.changed(this);
            Keeper.plan(this);
            draw();
            if (on) look();
        });
        row.addView(sw);
        row.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        Ui.add(page, row, 12);
    }
}
