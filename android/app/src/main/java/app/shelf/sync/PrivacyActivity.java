package app.shelf.sync;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.util.Log;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.Toast;

import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.TimeUnit;

import rikka.shizuku.Shizuku;

/** Privacy check: asks Android, through Shizuku, what Google's apps may do here, and sends that to the hub (PrivacyAudit). */
public class PrivacyActivity extends Activity {
    private static final int SHIZUKU_REQ = 41;
    private static final String SHIZUKU = "moe.shizuku.privileged.api";

    private static volatile int done, of; // a check goes on while the screen is turned
    private static volatile String problem = "";
    private static volatile JSONObject result;
    private static volatile PrivacyActivity shown;

    private ProgressBar bar;

    private final Shizuku.OnRequestPermissionResultListener shizukuResult = (code, answer) -> {
        if (code != SHIZUKU_REQ) return;
        draw();
        if (ClipWatch.shizukuAllowed()) start();
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Privacy check");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        try { Shizuku.addRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
    }

    @Override protected void onResume() { super.onResume(); shown = this; draw(); }
    @Override protected void onPause() { shown = null; super.onPause(); }

    @Override
    protected void onDestroy() {
        try { Shizuku.removeRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
        super.onDestroy();
    }

    @Override public boolean onNavigateUp() { finish(); return true; }

    private static void show() {
        PrivacyActivity a = shown;
        if (a != null) a.runOnUiThread(a::draw);
    }

    private void draw() {
        LinearLayout page = Ui.page(this);
        Ui.add(page, Ui.text(this, "What can Google get from this phone? This looks at every app of Google's: what it may do, who allowed it, when it last did it and how much it sent. "
                + "RaidPilot then shows it next to a phone with Google's own Android, and next to GrapheneOS.", 15, R.color.dim, false), 8);

        if (of > 0) {
            bar = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
            bar.setMax(of);
            bar.setProgress(done);
            Ui.add(page, bar, 22);
            Ui.add(page, Ui.text(this, "Asking Android. This takes about a minute.", 14, R.color.dim, false), 6);
            return;
        }
        bar = null;
        JSONObject r = result;
        if (r != null) {
            LinearLayout c = Ui.card(this);
            int fixed = r.optInt("fixed"), given = r.optInt("given"), kinds = r.optInt("kinds"), changes = r.optInt("changes");
            c.addView(Ui.text(this, fixed == 0 ? "Google has nothing here that you can't take back" : "Google can get " + fixed + " of " + kinds + " kinds of data, and you can't switch that off", 17, R.color.text, true));
            Ui.add(c, Ui.text(this, r.optInt("apps") + " apps of Google's. " + given + (given == 1 ? " more kind of data is" : " more kinds of data are") + " allowed, and you can take that back. In 7 days its apps sent "
                    + Ui.size(r.optLong("sent")) + ", " + Ui.size(r.optLong("sentAlone")) + " of it while they weren't on the screen."
                    + (r.optBoolean("again") ? changes == 0 ? " Nothing changed since the last check." : " " + changes + (changes == 1 ? " thing" : " things") + " changed since the last check." : ""), 14, R.color.dim, false), 8);
            Button see = Ui.button(this, "See the report", true);
            see.setOnClickListener(v -> startActivity(BrowseActivity.at(this, "#/phoneprivacy")));
            Ui.add(c, see, 14);
            Ui.add(page, c, 18);
        }
        if (!problem.isEmpty()) Ui.add(page, Ui.text(this, problem, 14, R.color.danger, false), 16);

        boolean hub = ClipClient.allows(this, "privacy"), ready = ClipWatch.shizukuAllowed();
        Button go = Ui.button(this, !hub ? "Connect to RaidPilot first" : !ready ? "Allow Shizuku and check" : r == null ? "Check this phone" : "Check again", r == null);
        go.setOnClickListener(v -> tap());
        Ui.add(page, go, 18);
        Ui.add(page, Ui.text(this, "It needs Shizuku, because Android doesn't tell an app what other apps do. It only reads: nothing on the phone is changed.\n\n"
                + "Only facts about Google's apps go to RaidPilot. Names of your accounts, Wi-Fi networks and other apps stay on the phone, and so does everything in them.", 13, R.color.dim, false), 14);
    }

    private void tap() {
        if (!ClipClient.allows(this, "privacy")) { startActivity(new Intent(this, ClipActivity.class)); return; }
        if (!ClipWatch.shizukuRunning()) {
            Intent i = getPackageManager().getLaunchIntentForPackage(SHIZUKU);
            Toast.makeText(this, i != null ? "Start Shizuku, then come back" : "Install Shizuku first", Toast.LENGTH_LONG).show();
            try { startActivity(i != null ? i : new Intent(Intent.ACTION_VIEW, Uri.parse("https://shizuku.rikka.app/download/"))); } catch (Exception ignored) { }
            return;
        }
        if (!ClipWatch.shizukuAllowed()) { Shizuku.requestPermission(SHIZUKU_REQ); return; } // the answer comes to shizukuResult
        start();
    }

    private void start() {
        if (of > 0) return;
        done = 0;
        of = 100;
        problem = "";
        draw();
        Context c = getApplicationContext();
        Ui.IO.execute(() -> {
            try {
                JSONObject facts = PrivacyAudit.run(PrivacyActivity::ask, p -> name(c, p), System.currentTimeMillis(), (d, n) -> {
                    done = d;
                    of = n;
                    PrivacyActivity a = shown;
                    if (a != null) a.runOnUiThread(() -> { if (a.bar != null) { a.bar.setMax(n); a.bar.setProgress(d); } });
                });
                result = ClipClient.of(c).privacy(facts.put("install", PhoneApps.installId(c)));
            } catch (ClipClient.SignedOut e) {
                problem = "RaidPilot signed this phone out. Sign in again under Clipboard sync.";
            } catch (ClipClient.Refused e) {
                problem = e.status == 404 || String.valueOf(e.getMessage()).contains("an app can't do this") ? "Your RaidPilot doesn't have Phone privacy yet, or it's switched off there (Settings → Services). Update S71-Hub, then check again."
                        : e.status == 403 ? "Only the owner's phone can send this to RaidPilot." : "RaidPilot said: " + e.getMessage();
            } catch (Exception e) {
                Log.w("privacy", "check: " + e);
                problem = "That didn't work: " + (e.getMessage() == null ? e.toString() : e.getMessage());
            }
            of = 0;
            show();
        });
    }

    private static String name(Context c, String pkg) {
        try { return c.getPackageManager().getApplicationLabel(c.getPackageManager().getApplicationInfo(pkg, 0)).toString(); } catch (Exception e) { return ""; }
    }

    /** Android's own shell, through Shizuku, line by line: some answers are long. */
    static void ask(String cmd, PrivacyAudit.Line line) throws Exception {
        Process p = ClipWatch.newProcess(new String[]{"sh", "-c", "(" + cmd + ") 2>/dev/null"});
        Thread kill = new Thread(() -> {
            try { TimeUnit.SECONDS.sleep(60); p.destroy(); } catch (InterruptedException ignored) { }
        });
        kill.start();
        try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream(), StandardCharsets.UTF_8), 1 << 16)) {
            for (String s; (s = r.readLine()) != null; ) line.on(s);
        } finally {
            kill.interrupt();
        }
    }
}
