package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.text.InputType;
import android.view.WindowManager;
import android.webkit.CookieManager;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.LinearLayout;

import com.google.zxing.integration.android.IntentIntegrator;
import com.google.zxing.integration.android.IntentResult;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;

/** Initial setup using a server QR or the web sign-in already on this phone. */
public final class PhonePairActivity extends Activity {
    private final Handler handler = new Handler(Looper.getMainLooper());
    private LinearLayout page;

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        setTitle("Pair phone");
        page = Ui.page(this);
        choose();
        if (state == null && getIntent().getBooleanExtra("scan", false) && available()) scan();
    }

    private boolean available() {
        return !ClipClient.signedIn(this) && Unlocker.keyId(this).isEmpty();
    }

    private void choose() {
        page.removeAllViews();
        if (!available()) {
            note("This phone is already connected. To change accounts, first remove any server unlock key and sign out under Clipboard. Existing folder connections stay separate.");
            action("Open Clipboard", true, () -> { startActivity(new Intent(this, ClipActivity.class)); finish(); });
            return;
        }
        note("On your hub open Pair an Android phone. Choose your services and scan the code with this phone.");
        action("Scan pairing QR", true, this::scan);
        String base = Hub.usual(this);
        if (base.startsWith("https://") && CookieManager.getInstance().getCookie(base) != null)
            action("Use my RaidPilot sign-in", false, () -> select(base));
    }

    private void scan() {
        new IntentIntegrator(this).setDesiredBarcodeFormats(IntentIntegrator.QR_CODE)
                .setBeepEnabled(false).setOrientationLocked(false).setPrompt("Scan the code on your RaidPilot hub").initiateScan();
    }

    @Override protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        IntentResult scan = IntentIntegrator.parseActivityResult(requestCode, resultCode, data);
        if (scan == null) { super.onActivityResult(requestCode, resultCode, data); return; }
        if (scan.getContents() == null) return;
        try {
            PhonePair pair = new PhonePair(scan.getContents());
            if (!available() || !Hub.usual(this).isEmpty() && !HubUrl.inside(Hub.usual(this), pair.origin)) {
                error("That code belongs to another hub. Check Hub addresses before pairing.");
                return;
            }
            page.removeAllViews();
            note("Check that this is your hub before connecting.");
            heading(pair.origin);
            note("This phone will sign in to your web pages and request background access for");
            for (String grant : pair.grants) note("•  " + PhonePair.LABELS.get(PhonePair.OPTIONS.indexOf(grant)));
            action("Request pairing", true, () -> {
                page.removeAllViews();
                note("Contacting your hub…");
                poll(pair, null, SystemClock.elapsedRealtime() + 120000);
            });
            action("Cancel", false, this::finish);
        } catch (Exception e) { error("Scan a pairing code from RaidPilot’s setup page."); }
    }

    private void poll(PhonePair pair, String ticket, long until) {
        if (closed()) return;
        if (SystemClock.elapsedRealtime() >= until) { error("Pairing timed out. Create a new code."); return; }
        Ui.IO.execute(() -> {
            try {
                JSONObject out = pair.claim(ticket, Build.MODEL);
                runOnUiThread(() -> {
                    if (closed()) return;
                    if (ticket == null) {
                        page.removeAllViews();
                        note("Check this text on " + pair.origin + " and approve there only if it matches.");
                        heading(out.optString("match"));
                        action("Cancel", false, this::finish);
                        handler.postDelayed(() -> poll(pair, out.optString("ticket"), until), 1500);
                    } else if (out.optBoolean("waiting")) {
                        handler.postDelayed(() -> poll(pair, ticket, until), 1600);
                    } else if (available()) {
                        CookieManager.getInstance().setCookie(pair.origin, out.optString("cookie"), ok -> {
                            if (closed()) return;
                            if (ok) save(pair.origin, out, pair.grants);
                            else error("Could not save this web sign-in. Pair again.");
                        });
                    }
                });
            } catch (Exception e) {
                runOnUiThread(() -> error("Pairing ended. Check the connection and any security prompts, then create a fresh code."));
            }
        });
    }

    private void select(String base) {
        page.removeAllViews();
        note("Finding phone services…");
        Ui.IO.execute(() -> {
            try {
                JSONObject result = Hub.call(PhonePair.origin(base), "POST", "/api/phone-pair", new JSONObject().put("action", "options"));
                List<String> options = PhonePair.grants(result.getJSONArray("grants"));
                runOnUiThread(() -> { if (!closed()) select(base, result.optString("user"), options); });
            } catch (Exception e) {
                runOnUiThread(() -> error("Sign in to the updated hub first or scan a code from its setup page."));
            }
        });
    }

    private void select(String base, String user, List<String> options) {
        page.removeAllViews();
        heading(base);
        note("Signed in as " + user);
        note("Choose background access for this phone. Select only the services you use. SMS and location still need permission on this phone.");
        List<CheckBox> checks = new ArrayList<>();
        for (String option : options) {
            CheckBox box = new CheckBox(this);
            box.setText(PhonePair.LABELS.get(PhonePair.OPTIONS.indexOf(option)));
            box.setTextColor(Ui.color(this, R.color.text));
            Ui.add(page, box, 5);
            checks.add(box);
        }
        action("Connect selected services", true, () -> {
            List<String> grants = new ArrayList<>();
            for (int i = 0; i < checks.size(); i++) if (checks.get(i).isChecked()) grants.add(options.get(i));
            if (grants.isEmpty()) { note("Select at least one service."); return; }
            connect(base, grants, "");
        });
    }

    private void connect(String base, List<String> grants, String code) {
        page.removeAllViews();
        note("Checking your sign-in…");
        Ui.IO.execute(() -> {
            try {
                JSONObject out = Hub.call(PhonePair.origin(base), "POST", "/api/phone-pair",
                        new JSONObject().put("action", "local").put("device", Build.MODEL)
                                .put("grants", new JSONArray(grants)).put("code", code));
                if (!out.has("verify")) PhonePair.verify(out, grants);
                runOnUiThread(() -> {
                    if (closed()) return;
                    if (!out.has("verify")) { save(base, out, grants); return; }
                    boolean totp = "totp".equals(out.optString("verify"));
                    EditText field = Ui.input(this, totp ? "Authenticator code" : "Password", totp
                            ? InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_VARIATION_PASSWORD
                            : InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
                    field.setSaveEnabled(false);
                    new AlertDialog.Builder(this).setTitle("Verify your sign-in").setMessage(base).setView(field)
                            .setPositiveButton("Verify", (d, w) -> connect(base, grants, field.getText().toString()))
                            .setNegativeButton("Cancel", (d, w) -> choose()).setOnCancelListener(d -> choose()).show();
                });
            } catch (Exception e) {
                runOnUiThread(() -> error("Check your web sign-in, verification and security prompts. Pairing needs an updated RaidPilot hub."));
            }
        });
    }

    private void save(String base, JSONObject out, List<String> grants) {
        if (!available()) { error("The phone’s sign-in changed. Check your account."); return; }
        String home = HubUrl.inside(Hub.usual(this), base) ? Unlocker.alt(this) : "";
        Hub.forget(this);
        Hub.saveAddresses(this, base, home);
        TimelineService.sp(this).edit().putBoolean("on", false).apply();
        ClipClient.sp(this).edit().putString("hub", base).putString("token", out.optString("token"))
                .putString("device", out.optString("device")).putStringSet("grants", new HashSet<>(grants))
                .putBoolean("on", grants.contains("clipboard")).apply();
        PhoneSync.toggle(this, grants.contains("settings"));
        if (grants.contains("clipboard")) ClipService.sync(this);
        page.removeAllViews();
        heading("Paired with " + base);
        note("Signed in as " + out.optString("user") + ". Review Android permissions before starting each service.");
        if (grants.contains("sms")) open("Set up SMS Sync", SmsSettings.class);
        if (grants.contains("timeline")) open("Set up Timeline", TimelineActivity.class);
        if (grants.contains("clipboard")) open("Clipboard and notifications", ClipActivity.class);
        if (grants.contains("apps")) open("Set up app backups", AppsActivity.class);
        if (out.has("folders")) {
            Prefs.Server server = new Prefs.Server();
            server.url = base + "/app/shelf";
            server.name = "RaidPilot · " + out.optString("user");
            server.token = out.optString("folders");
            long id = Prefs.save(this, server);
            action("Choose folders", false, () -> {
                Prefs.setCurrent(this, id);
                startActivity(new Intent(this, MainActivity.class));
            });
        } else if (grants.contains("folders")) note("Folder sync is unavailable on this hub.");
        action("Open RaidPilot", true, () -> startActivity(new Intent(this, BrowseActivity.class)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK)));
    }

    private void open(String label, Class<?> activity) {
        action(label, false, () -> startActivity(new Intent(this, activity)));
    }

    private void action(String label, boolean primary, Runnable call) {
        Button button = Ui.button(this, label, primary);
        button.setOnClickListener(v -> call.run());
        Ui.add(page, button, 14);
    }

    private void heading(String text) { Ui.add(page, Ui.text(this, text, 20, R.color.text, true), 15); }
    private void note(String text) { Ui.add(page, Ui.text(this, text, 15, R.color.dim, false), 10); }
    private void error(String text) {
        if (closed()) return;
        page.removeAllViews();
        Ui.add(page, Ui.text(this, text, 15, R.color.danger, false), 12);
        action("Try again", true, this::choose);
    }
    private boolean closed() { return isDestroyed() || isFinishing(); }
    @Override protected void onDestroy() {
        handler.removeCallbacksAndMessages(null);
        super.onDestroy();
    }
}
