package app.shelf.sync;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.text.InputType;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.Switch;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

import rikka.shizuku.Shizuku;

/** One-time codes: what happens with one, a test, the last few, and whose to leave alone. */
public class CodesActivity extends Activity {
    private static final int SHIZUKU_REQ = 7104, SMS_REQ = 7105;
    private static final String SHIZUKU = "moe.shizuku.privileged.api";
    private LinearLayout page;
    private boolean testing, testAfter;
    private String tested = "";
    private boolean testedBad;

    private final Shizuku.OnRequestPermissionResultListener shizukuResult = (code, answer) -> {
        if (code != SHIZUKU_REQ) return;
        if (answer == PackageManager.PERMISSION_GRANTED) allow();
        else runOnUiThread(() -> Toast.makeText(this, "Shizuku didn't allow it", Toast.LENGTH_LONG).show());
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("One-time codes");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        try { Shizuku.addRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
    }

    @Override
    protected void onDestroy() {
        try { Shizuku.removeRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
        super.onDestroy();
    }

    @Override protected void onResume() { super.onResume(); Codes.check(this, () -> runOnUiThread(() -> { if (!isDestroyed()) draw(); })); draw(); }
    @Override public boolean onNavigateUp() { finish(); return true; }
    @Override public void onRequestPermissionsResult(int code, String[] perms, int[] res) { super.onRequestPermissionsResult(code, perms, res); if (code == SMS_REQ) draw(); }

    /** One line about it, for other screens. */
    static String sum(Context c) {
        boolean here = ClipClient.copyCodesHere(c), send = ClipClient.signedIn(c) && ClipClient.on(c) && ClipClient.sendCodes(c);
        return here && send ? "A code is copied on this phone and goes to your PC the moment it arrives." : here ? "A code is copied on this phone the moment it arrives." : send ? "A code goes to your PC the moment it arrives." : "Off.";
    }

    private void draw() {
        page = Ui.page(this);
        Ui.add(page, Ui.text(this, "A code in a text message, an email or an app's notification is copied the moment it arrives, ready to paste. RaidPilot looks for it on this phone, in some 30 languages; code detection only forwards matches. SMS Sync separately uploads all texts if enabled.", 15, R.color.dim, false), 8);

        boolean wanted = Codes.wanted(this), shizuku = ClipWatch.shizukuRunning();
        String missing = Codes.missing(this); // asked once: it can change while this is drawn
        if (missing.isEmpty()) Codes.works(this);
        if (wanted && !missing.isEmpty()) needs(shizuku, missing);
        else if (wanted) {
            LinearLayout c = Ui.card(this);
            c.addView(Ui.text(this, testing ? "Trying it…" : "Everything it needs is allowed", 17, R.color.text, true));
            Ui.add(c, Ui.text(this, tested.isEmpty() ? "The test lets Android's own shell show a notification with a made-up code, so it goes the same way as any other app's." : tested, 14, testedBad ? R.color.danger : R.color.dim, false), 6);
            Button t = Ui.button(this, "Check that it works", tested.isEmpty());
            t.setEnabled(!testing);
            t.setOnClickListener(v -> test());
            Ui.add(c, t, 12);
            Ui.add(page, c, 18);
        }

        title("When a code arrives");
        toggle(ClipClient.sp(this), "copyCodesHere", true, "Copy it on this phone", "Works without a connection too.");
        if (ClipClient.signedIn(this)) {
            toggle(ClipClient.sp(this), "sendCodes", true, "Send it to my other devices", "It pops up on your PC at once.");
            toggle(ClipClient.sp(this), "autoCopyCodes", false, "Copy codes from my other devices straight away", "Codes that arrived on another phone, or that you copied on the PC. Off: they pop up with a Copy code button.");
        } else {
            Button in = Ui.button(this, "Connect to RaidPilot, to get codes on the PC too", false);
            in.setOnClickListener(v -> startActivity(new Intent(this, ClipActivity.class)));
            Ui.add(page, in, 8);
        }
        SharedPreferences sp = Codes.sp(this);
        toggle(sp, "pop", true, "Show the code in the middle of the screen", "While you use other apps, with Copy and Dismiss. Inside RaidPilot codes show as before. A tap beside it or a swipe sends it away too." + (CodePop.on(this) && !ClipWatch.overlayAllowed(this) ? " Needs \"Display over other apps\", which Shizuku allows by itself." : ""));
        toggle(sp, "say", Build.VERSION.SDK_INT < 33, "Say that it was copied", "A short line at the bottom of the screen" + (Build.VERSION.SDK_INT >= 33 ? ", next to what Android shows by itself." : "."));
        toggle(sp, "show", false, "Show a notification with the code", "The code in large, with a button to copy it again. It goes away after 5 minutes.");
        toggle(sp, "dismiss", false, "Remove the message's own notification", "The message itself stays in its app.");
        toggle(sp, "read", false, "Mark the message as read", "Only in apps whose notification has a button for it, as most messaging and mail apps do.");

        title("The last codes");
        recent();

        JSONArray ig = Codes.ignored(this);
        if (ig.length() > 0) {
            title("Left alone");
            for (int i = 0; i < ig.length(); i++) {
                JSONObject o = ig.optJSONObject(i);
                if (o == null) continue;
                int at = i;
                LinearLayout r = Ui.row(this);
                r.addView(Ui.text(this, o.optString("sender").isEmpty() ? o.optString("app") + ", everything" : o.optString("sender") + " in " + o.optString("app"), 15, R.color.text, false), Ui.weight(this, 0));
                Button b = Ui.button(this, "Look again", false);
                b.setOnClickListener(v -> { Codes.listenAgain(this, at); draw(); });
                r.addView(b);
                Ui.add(page, r, 8);
            }
        }

        title("Your own words");
        Ui.add(page, Ui.text(this, "Only if a code isn't found, or something else is taken for one. One word or phrase on each line.", 13, R.color.dim, false), 4);
        words("words", "Words that announce a code", "for example: entry number");
        words("skip", "Leave messages alone that say", "for example: lottery");
        words("cut", "Take this out before looking", "for example: Ref 4829");

        long at = sp.getLong("mendedAt", 0);
        Ui.add(page, Ui.text(this, "Android sometimes stops passing notifications on, and some phones do it to save battery. RaidPilot checks every quarter of an hour, and when you unlock the phone, and puts it back"
                + (shizuku ? "" : " (with Shizuku running)") + "." + (at == 0 ? "" : " It did that " + Ui.ago(at) + ": " + sp.getString("mendedWhy", "").toLowerCase(Locale.ROOT) + "."), 13, R.color.dim, false), 22);
        Button awake = Ui.button(this, "Keep my mail and message apps awake", false);
        awake.setOnClickListener(v -> startActivity(new Intent(this, AwakeActivity.class)));
        Ui.add(page, awake, 10);
        Ui.add(page, Ui.text(this, "A code can only be copied once its app shows the message. If Android puts that app to sleep, the message comes late.", 13, R.color.dim, false), 6);
    }

    private void title(String s) { Ui.add(page, Ui.text(this, s, 13, R.color.dim, true), 24); }

    // ---------- what it needs ----------

    private void needs(boolean shizuku, String missing) {
        LinearLayout w = Ui.card(this);
        w.addView(Ui.text(this, "Something is still missing", 17, R.color.text, true));
        if (shizuku) {
            Ui.add(w, Ui.text(this, "Let Shizuku allow it, in one go: " + missing + ". Only messages with a code are used.", 14, R.color.text, false), 6);
            Button b = Ui.button(this, "Allow with Shizuku", true);
            b.setOnClickListener(v -> allow());
            Ui.add(w, b, 12);
            Ui.add(page, w, 18);
            return;
        }
        if (getPackageManager().getLaunchIntentForPackage(SHIZUKU) != null) {
            Ui.add(w, Ui.text(this, "With Shizuku it's one tap, and codes that Android 15 and later hide in notifications are read too. Start Shizuku, then come back.", 14, R.color.text, false), 6);
            Button b = Ui.button(this, "Open Shizuku", true);
            b.setOnClickListener(v -> startActivity(getPackageManager().getLaunchIntentForPackage(SHIZUKU)));
            Ui.add(w, b, 12);
        }
        if (!Codes.seesTexts(this)) {
            Ui.add(w, Ui.text(this, "For codes in text messages:", 14, R.color.text, false), 14);
            Button b = Ui.button(this, "Allow text messages", false);
            b.setOnClickListener(v -> requestPermissions(new String[]{Manifest.permission.RECEIVE_SMS}, SMS_REQ));
            Ui.add(w, b, 8);
        }
        if (!Codes.seesNotifications(this)) {
            Ui.add(w, Ui.text(this, "For codes in emails and in apps' notifications:", 14, R.color.text, false), 14);
            Button b = Ui.button(this, "Allow notification access", false);
            b.setOnClickListener(v -> startActivity(new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)));
            Ui.add(w, b, 8);
        } else if (!Codes.seesHidden(this)) {
            Ui.add(w, Ui.text(this, "This Android hides codes in notifications from apps. Only Shizuku can allow RaidPilot to see them; codes in text messages work without it.", 14, R.color.text, false), 14);
        }
        Ui.add(w, Ui.text(this, "If Android says the setting is restricted: App info → ⋮ → Allow restricted settings, then try again.", 13, R.color.dim, false), 12);
        Button info = Ui.button(this, "Open App info", false);
        info.setOnClickListener(v -> startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + getPackageName()))));
        Ui.add(w, info, 8);
        Ui.add(page, w, 18);
    }

    private void allow() {
        if (!ClipWatch.shizukuAllowed()) { Shizuku.requestPermission(SHIZUKU_REQ); return; } // the answer comes to shizukuResult
        Ui.IO.execute(() -> {
            String wrong = "";
            try { Codes.allow(this); } catch (Exception e) { wrong = String.valueOf(e.getMessage()); }
            String say = wrong;
            Codes.check(this); // connects to the notifications, if Android hasn't by itself
            boolean test = testAfter && Codes.ready(this);
            testAfter = false;
            runOnUiThread(() -> { if (!say.isEmpty()) Toast.makeText(this, "Shizuku: " + say, Toast.LENGTH_LONG).show(); draw(); if (test) test(); });
        });
    }

    private void test() {
        if (!ClipWatch.shizukuRunning()) {
            tested = "The test needs Shizuku: start it, then try again. Without it, send yourself a text message that says: Your code is 482913";
            testedBad = false;
            draw();
            return;
        }
        if (!ClipWatch.shizukuAllowed()) { testAfter = true; allow(); return; }
        testing = true;
        tested = "";
        draw();
        Ui.IO.execute(() -> {
            String say;
            boolean bad = false;
            try {
                String code = String.valueOf(100_000 + new java.util.Random().nextInt(900_000));
                long ms = Codes.test(this, code);
                if (ms >= 0) say = "It works: the code " + ClipService.spaced(code) + " was found in " + String.format(Locale.ROOT, "%.1f", Math.max(ms, 100) / 1000.0) + " seconds.";
                else {
                    bad = true;
                    say = CodeListener.connected() ? "The notification came, but its code wasn't found. Are notifications of the app \"Shell\" switched off on this phone?" : "Android doesn't pass notifications on. RaidPilot is asking for them again: try once more in half a minute.";
                    Codes.check(this);
                }
            } catch (Exception e) {
                bad = true;
                say = "That didn't work: " + e.getMessage();
            }
            String s = say;
            boolean b = bad;
            runOnUiThread(() -> { testing = false; tested = s; testedBad = b; draw(); });
        });
    }

    // ---------- the last ones ----------

    private void recent() {
        JSONArray a = Codes.recent(this);
        if (a.length() == 0) { Ui.add(page, Ui.text(this, "None yet.", 14, R.color.dim, false), 6); return; }
        for (int i = 0; i < Math.min(a.length(), 10); i++) {
            JSONObject o = a.optJSONObject(i);
            if (o == null) continue;
            String code = o.optString("code"), from = o.optString("sender"), app = o.optString("app"), pkg = o.optString("pkg");
            LinearLayout r = Ui.row(this), t = Ui.column(this);
            t.addView(Ui.text(this, code.isEmpty() ? "••••" + o.optString("end") : ClipService.spaced(code), code.isEmpty() ? 16 : 20, code.isEmpty() ? R.color.dim : R.color.text, true));
            t.addView(Ui.text(this, (from.isEmpty() || from.equals(app) ? app : from + " · " + app) + " · " + Ui.ago(o.optLong("at")), 13, R.color.dim, false));
            r.addView(t, Ui.weight(this, 0));
            if (!code.isEmpty()) {
                Button c = Ui.button(this, "Copy", false);
                c.setOnClickListener(v -> ClipService.setClip(this, code, true));
                r.addView(c);
            }
            Button no = Ui.button(this, "Not a code", false);
            no.setOnClickListener(v -> leaveAlone(pkg, app, from));
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(-2, -2);
            lp.leftMargin = Ui.dp(this, 8);
            r.addView(no, lp);
            Ui.add(page, r, 10);
        }
        Button clear = Ui.button(this, "Clear the list", false);
        clear.setOnClickListener(v -> { Codes.forgetAll(this); draw(); });
        Ui.add(page, clear, 12);
        Ui.add(page, Ui.text(this, "After 15 minutes only a code's last two signs stay here.", 13, R.color.dim, false), 6);
    }

    private void leaveAlone(String pkg, String app, String from) {
        List<String> names = new ArrayList<>();
        List<Runnable> does = new ArrayList<>();
        if (!from.isEmpty()) { names.add("Messages from " + from); does.add(() -> Codes.ignore(this, pkg, app, from)); }
        names.add(pkg.equals("sms") ? "All text messages" : "Everything from " + app);
        does.add(() -> Codes.ignore(this, pkg, app, ""));
        Ui.closable(new AlertDialog.Builder(this).setTitle("Which should RaidPilot leave alone?")
                .setItems(names.toArray(new String[0]), (d, i) -> { does.get(i).run(); draw(); })
                .setNegativeButton("Cancel", null).show());
    }

    // ---------- lines ----------

    private void words(String key, String title, String hint) {
        Ui.add(page, Ui.text(this, title, 14, R.color.text, false), 14);
        EditText e = Ui.input(this, hint, InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE);
        e.setSingleLine(false);
        e.setMinLines(1);
        e.setMaxLines(6);
        e.setText(Codes.sp(this).getString(key, ""));
        e.setContentDescription(title);
        e.setOnFocusChangeListener((v, on) -> { if (!on) save(key, e); });
        e.addTextChangedListener(new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int a, int b, int c) { }
            @Override public void onTextChanged(CharSequence s, int a, int b, int c) { }
            @Override public void afterTextChanged(android.text.Editable s) { save(key, e); }
        });
        Ui.add(page, e, 6);
    }

    private void save(String key, EditText e) { Codes.sp(this).edit().putString(key, e.getText().toString()).apply(); }

    private void toggle(SharedPreferences sp, String key, boolean def, String title, String desc) {
        LinearLayout row = Ui.row(this), txt = Ui.column(this);
        txt.addView(Ui.text(this, title, 16, R.color.text, false));
        txt.addView(Ui.text(this, desc, 13, R.color.dim, false));
        row.addView(txt, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(sp.getBoolean(key, def));
        sw.setContentDescription(title);
        sw.setOnCheckedChangeListener((v, on) -> {
            sp.edit().putBoolean(key, on).apply();
            if (key.equals("show") && on && Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED)
                requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 1);
            if (key.equals("pop") && on && !ClipWatch.overlayAllowed(this)) {
                if (ClipWatch.shizukuAllowed()) Ui.IO.execute(() -> { ClipWatch.grantOverlay(this); runOnUiThread(this::draw); });
                else startActivity(new Intent(android.provider.Settings.ACTION_MANAGE_OVERLAY_PERMISSION, android.net.Uri.parse("package:" + getPackageName())));
            }
            if (key.equals("sendCodes") || key.equals("copyCodesHere")) { Codes.check(this); draw(); }
        });
        row.addView(sw);
        row.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        Ui.add(page, row, 4);
    }
}
