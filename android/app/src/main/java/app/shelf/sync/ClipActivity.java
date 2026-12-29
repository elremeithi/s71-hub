package app.shelf.sync;

import android.Manifest;
import android.app.Activity;
import android.app.StatusBarManager;
import android.content.ComponentName;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.drawable.Icon;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.PowerManager;
import android.provider.Settings;
import android.text.InputType;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.SearchView;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/** Clipboard sync with RaidPilot: sign-in, this phone's choices, and recent items. */
public class ClipActivity extends Activity {
    private LinearLayout page;
    private TextView status;
    private LinearLayout recent;
    private TextView recentHint;
    private String recentQuery = "";
    private final Handler h = new Handler(Looper.getMainLooper());
    private String shown = "";
    private boolean needCode;

    private final java.util.Map<String, LinearLayout> cards = new java.util.HashMap<>();
    private final Runnable tick = new Runnable() {
        @Override public void run() {
            if (status != null) status.setText(ClipService.state);
            drawRecent(false);
        }
    };

    private final Runnable update = () -> {
        h.removeCallbacks(tick);
        h.post(tick);
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Clipboard sync");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED)
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 1);
        rikka.shizuku.Shizuku.addRequestPermissionResultListener(shizukuResult);
        draw();
    }

    @Override
    protected void onDestroy() {
        rikka.shizuku.Shizuku.removeRequestPermissionResultListener(shizukuResult);
        super.onDestroy();
    }

    private final rikka.shizuku.Shizuku.OnRequestPermissionResultListener shizukuResult = (code, result) -> {
        if (code != ClipWatch.REQUEST) return;
        if (result == PackageManager.PERMISSION_GRANTED) Ui.IO.execute(() -> { ClipWatch.grantOverlay(this); runOnUiThread(() -> instantSwitch(true)); });
        else runOnUiThread(() -> { Toast.makeText(this, "Shizuku didn't allow it, so copies are sent with the tile or Share as before", Toast.LENGTH_LONG).show(); draw(); });
    };

    /** Turns instant sending on once Shizuku and the overlay are allowed. */
    private void instantOn() {
        ClipClient.sp(this).edit().putBoolean("instant", true).apply();
        ClipWatch.stop(this);
        ClipService.sync(this);
        ClipWatch.start(this);
        draw();
    }

    private void instantSwitch(boolean on) {
        if (!on) {
            ClipClient.sp(this).edit().putBoolean("instant", false).apply();
            ClipWatch.stop(this);
            draw();
            return;
        }
        if (!ClipWatch.shizukuRunning()) {
            Toast.makeText(this, "Start Shizuku first, then turn this on", Toast.LENGTH_LONG).show();
            Intent i = getPackageManager().getLaunchIntentForPackage("moe.shizuku.privileged.api");
            if (i != null) startActivity(i);
            draw();
            return;
        }
        if (!ClipWatch.shizukuAllowed()) {
            rikka.shizuku.Shizuku.requestPermission(ClipWatch.REQUEST); // the answer comes to shizukuResult
            return;
        }
        Ui.IO.execute(() -> {
            boolean overlay = ClipWatch.grantOverlay(this);
            runOnUiThread(() -> {
                if (overlay) { instantOn(); return; }
                Toast.makeText(this, "Allow \"Display over other apps\" for RaidPilot, then come back", Toast.LENGTH_LONG).show();
                ClipClient.sp(this).edit().putBoolean("instant", true).apply();
                startActivity(new Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION, Uri.parse("package:" + getPackageName())));
            });
        });
    }

    @Override
    public boolean onNavigateUp() { finish(); return true; }

    @Override
    public void onRequestPermissionsResult(int code, String[] perms, int[] res) {
        super.onRequestPermissionsResult(code, perms, res);
        if (code == 2) draw();
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (ClipWatch.wanted(this) && ClipWatch.shizukuAllowed() && ClipWatch.overlayAllowed(this)) ClipWatch.start(this);
        draw(); // notification access, battery or the overlay may have changed in Settings
        ClipService.observers.add(update);
        update.run();
    }

    @Override
    protected void onPause() {
        ClipService.observers.remove(update);
        super.onPause();
        h.removeCallbacks(tick);
    }

    private void draw() {
        page = Ui.page(this);
        recent = null;
        cards.clear();
        status = null;
        shown = "";
        if (ClipClient.signedIn(this)) drawSignedIn();
        else {
            recentQuery = "";
            recentHint = null;
            drawSignIn();
        }
    }

    // ---------- sign-in ----------

    private void drawSignIn() {
        Button link = Ui.button(this, "Pair phone", true);
        link.setOnClickListener(v -> startActivity(new Intent(this, PhonePairActivity.class)));
        Ui.add(page, link, 10);
        Ui.add(page, Ui.text(this, "Copy on your PC, paste on your phone, and the other way round. One-time codes from your messages pop up on your PC with a Copy button.", 15, R.color.dim, false), 8);
        Prefs.Server s = Prefs.current(this);
        String hubGuess = !ClipClient.hub(this).isEmpty() ? ClipClient.hub(this) : !Hub.usual(this).isEmpty() || s == null ? Hub.usual(this) : ClipClient.hubFromShelf(s.url);
        EditText hub = Ui.input(this, "hub.example.com", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        hub.setText(hubGuess);
        EditText user = Ui.input(this, "Hub user");
        user.setText(s != null && !s.user.isEmpty() ? s.user : "admin");
        EditText pass = Ui.input(this, "Hub password", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        if (s != null) pass.setText(s.pass); // Shelf through the hub signs in with the same user
        EditText code = Ui.input(this, "Code from your authenticator app", InputType.TYPE_CLASS_NUMBER);
        EditText device = Ui.input(this, "Show this phone as");
        device.setText(ClipClient.sp(this).getString("device", Build.MANUFACTURER.substring(0, 1).toUpperCase() + Build.MANUFACTURER.substring(1) + " " + Build.MODEL + " (RaidPilot app)"));
        Ui.add(page, Ui.text(this, "RaidPilot address", 13, R.color.dim, true), 20);
        Ui.add(page, hub, 6);
        Ui.add(page, Ui.text(this, "Hub sign-in", 13, R.color.dim, true), 18);
        Ui.add(page, user, 6);
        Ui.add(page, pass, 8);
        TextView codeLabel = Ui.text(this, "Two-step sign-in is on", 13, R.color.dim, true);
        Ui.add(page, codeLabel, 18);
        Ui.add(page, code, 6);
        codeLabel.setVisibility(needCode ? View.VISIBLE : View.GONE);
        code.setVisibility(needCode ? View.VISIBLE : View.GONE);
        Ui.add(page, Ui.text(this, "Show this phone as", 13, R.color.dim, true), 18);
        Ui.add(page, device, 6);
        TextView err = Ui.text(this, "", 14, R.color.danger, false);
        Ui.add(page, err, 12);
        Button go = Ui.button(this, "Sign in", true);
        Ui.add(page, go, 12);
        if (Unlocker.setUp(this)) { // the panic button signs every device out
            Button unlock = Ui.button(this, "Unlock the server", false);
            unlock.setOnClickListener(v -> startActivity(new Intent(this, UnlockActivity.class)));
            Ui.add(page, unlock, 10);
        }
        Ui.add(page, Ui.text(this, "This phone gets its own sign-in, listed under Settings → Signed-in devices on the hub, where you can sign it out at any time.", 13, R.color.dim, false), 18);
        go.setOnClickListener(v -> {
            go.setEnabled(false);
            go.setText("Signing in…");
            err.setText("");
            String hu = hub.getText().toString(), us = user.getText().toString().trim(), pw = pass.getText().toString(),
                    co = code.getText().toString().trim(), dev = device.getText().toString().trim();
            Ui.IO.execute(() -> {
                String fail = null;
                try {
                    String url = ClipClient.normalize(hu);
                    String tok = ClipClient.login(url, us, pw, co, dev.isEmpty() ? Build.MODEL : dev);
                    ClipClient.sp(this).edit().remove("grants").putString("hub", url).putString("token", tok).putString("device", dev).putBoolean("on", true).apply();
                } catch (ClipClient.NeedCode e) {
                    if (!needCode) { needCode = true; runOnUiThread(() -> { codeLabel.setVisibility(View.VISIBLE); code.setVisibility(View.VISIBLE); code.requestFocus(); go.setEnabled(true); go.setText("Sign in"); }); return; }
                    fail = e.getMessage();
                } catch (Exception e) {
                    fail = e.getMessage() == null ? e.toString() : e.getMessage();
                }
                String f = fail;
                runOnUiThread(() -> {
                    if (f != null) { err.setText(f); go.setEnabled(true); go.setText("Sign in"); return; }
                    needCode = false;
                    ClipService.sync(this);
                    draw();
                });
            });
        });
    }

    // ---------- signed in ----------

    private void drawSignedIn() {
        LinearLayout top = Ui.card(this);
        top.addView(Ui.text(this, "Signed in to " + Uri.parse(ClipClient.hub(this)).getHost() + " as " + ClipClient.sp(this).getString("device", "this phone"), 14, R.color.dim, false));
        status = Ui.text(this, ClipService.state, 16, R.color.text, true);
        Ui.add(top, status, 6);
        Ui.add(page, top, 8);

        LinearLayout send = Ui.row(this);
        Button now = Ui.button(this, "Send my clipboard", true);
        now.setOnClickListener(v -> startActivity(new Intent(this, ClipSendActivity.class)));
        send.addView(now, Ui.weight(this, 0));
        Ui.add(page, send, 12);
        Ui.add(page, Ui.text(this, ClipWatch.wanted(this) && ClipWatch.shizukuAllowed()
                ? "What you copy is sent at once (below). The button, the \"Send clipboard\" tile and Share → Send to my PC still work too."
                : "Android lets apps read the clipboard only while they're open. To send something you copied, tap above, use the \"Send clipboard\" tile in Quick Settings, or Share → Send to my PC. Screenshots too. Or turn on sending at once, below.", 13, R.color.dim, false), 8);

        LinearLayout inst = Ui.row(this);
        LinearLayout itxt = Ui.column(this);
        itxt.addView(Ui.text(this, "Send what I copy right away", 16, R.color.text, false));
        itxt.addView(Ui.text(this, "Copy on this phone and paste on your PC at once, with no tap. Uses Shizuku: it notices the copy, and a see-through screen opens for a blink to read it. " + ClipWatch.state(this) + ".", 13, R.color.dim, false));
        inst.addView(itxt, Ui.weight(this, 0));
        Switch isw = new Switch(this);
        isw.setChecked(ClipWatch.wanted(this));
        isw.setContentDescription("Send what I copy right away");
        isw.setOnCheckedChangeListener((v, on) -> instantSwitch(on));
        inst.addView(isw);
        inst.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        Ui.add(page, inst, 8);
        if (Build.VERSION.SDK_INT >= 33) {
            Button tile = Ui.button(this, "Add the Quick Settings tile", false);
            tile.setOnClickListener(v -> getSystemService(StatusBarManager.class).requestAddTileService(new ComponentName(this, ClipTile.class),
                    "Send clipboard", Icon.createWithResource(this, R.drawable.ic_clip), getMainExecutor(), r -> { }));
            Ui.add(page, tile, 8);
        }

        Ui.add(page, Ui.text(this, "This phone", 13, R.color.dim, true), 22);
        toggle("on", true, "Clipboard sync", "Off: nothing is sent or received, and the background connection stops.");
        toggle("receive", true, "Receive from my other devices", "Text and pictures copied on your PC go on this phone's clipboard, ready to paste.");
        toggle("notifyAll", false, "Notify for everything", "Off: only codes pop up; text and pictures arrive quietly.");

        Button codes = Ui.button(this, "One-time codes", false);
        codes.setOnClickListener(v -> startActivity(new Intent(this, CodesActivity.class)));
        Ui.add(page, codes, 8);
        Ui.add(page, Ui.text(this, Codes.wanted(this) && !Codes.ready(this) ? "Codes from messages: something is missing (" + Codes.missing(this) + ")." : CodesActivity.sum(this), 13, R.color.dim, false), 6);

        PowerManager pm = getSystemService(PowerManager.class);
        if (!pm.isIgnoringBatteryOptimizations(getPackageName())) {
            LinearLayout warn = Ui.card(this);
            warn.addView(Ui.text(this, "Android may pause the connection to save battery, so copies from your PC arrive late. Let this app run in the background to keep it instant.", 14, R.color.text, false));
            Button allow = Ui.button(this, "Let it run in the background", false);
            allow.setOnClickListener(v -> {
                try {
                    startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:" + getPackageName())));
                } catch (Exception e) {
                    startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));
                }
            });
            Ui.add(warn, allow, 10);
            Ui.add(page, warn, 12);
        }

        Ui.add(page, Ui.text(this, "Timeline", 13, R.color.dim, true), 22);
        LinearLayout tl = Ui.row(this);
        LinearLayout tlt = Ui.column(this);
        tlt.addView(Ui.text(this, "Timeline", 16, R.color.text, false));
        tlt.addView(Ui.text(this, "Your own location history on the hub, instead of Google Timeline. " + (TimelineService.on(this) ? TimelineService.state + "." : "Off."), 13, R.color.dim, false));
        tl.addView(tlt, Ui.weight(this, 0));
        Switch tsw = new Switch(this);
        tsw.setChecked(TimelineService.on(this));
        tsw.setContentDescription("Timeline");
        tsw.setOnCheckedChangeListener((v, on) -> {
            if (on) { startActivity(new Intent(this, TimelineActivity.class).putExtra("turnOn", true)); return; } // asks for location access there
            TimelineService.sp(this).edit().putBoolean("on", false).apply();
            TimelineService.sync(this);
            draw();
        });
        tl.addView(tsw);
        tl.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        Ui.add(page, tl, 4);
        Button tlb = Ui.button(this, "Timeline settings", false);
        tlb.setOnClickListener(v -> startActivity(new Intent(this, TimelineActivity.class)));
        Ui.add(page, tlb, 6);

        Ui.add(page, Ui.text(this, "Panic button", 13, R.color.dim, true), 22);
        Button unlock = Ui.button(this, Unlocker.setUp(this) ? "Unlock the server from this phone" : "Set up unlocking from this phone", false);
        unlock.setOnClickListener(v -> startActivity(new Intent(this, UnlockActivity.class)));
        Ui.add(page, unlock, 8);
        Ui.add(page, Ui.text(this, Unlocker.setUp(this) ? "Set up: after the panic button, this phone can unlock the server from anywhere." : "After the hub's panic button, the server unlocks only from home, unless a phone is set up to unlock it.", 13, R.color.dim, false), 6);

        Ui.add(page, Ui.text(this, "Recent", 13, R.color.dim, true), 22);
        SearchView search = new SearchView(this);
        search.setIconifiedByDefault(false);
        // The first editable field is near the bottom. Don't scroll down and start typing on entry.
        page.setFocusableInTouchMode(true);
        page.requestFocus();
        search.setQueryHint("Search by text or device");
        search.setBackground(Ui.rounded(this, R.color.panel, R.color.line, 10));
        search.setSaveFromParentEnabled(false); // includes the query editor inside the SearchView
        search.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
        search.setImeOptions(EditorInfo.IME_ACTION_SEARCH | EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
        search.setQuery(recentQuery, false);
        search.setOnQueryTextListener(new SearchView.OnQueryTextListener() {
            @Override public boolean onQueryTextSubmit(String q) { search.clearFocus(); return true; }
            @Override public boolean onQueryTextChange(String q) {
                recentQuery = q;
                filterRecent();
                return true;
            }
        });
        Ui.add(page, search, 8);
        recentHint = Ui.text(this, "", 14, R.color.dim, false);
        recentHint.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        Ui.add(page, recentHint, 8);
        recent = Ui.column(this);
        Ui.add(page, recent, 6);
        drawRecent(true);

        Button out = Ui.button(this, "Sign out of the hub", false);
        out.setOnClickListener(v -> {
            ClipClient c = ClipClient.of(this);
            Ui.IO.execute(() -> { try { c.logout(); } catch (Exception ignored) { } });
            PhoneSync.toggle(this, false);
            ClipClient.sp(this).edit().remove("grants").remove("token").apply();
            ClipService.sync(this);
            synchronized (ClipService.items) { ClipService.items.clear(); }
            cards.clear();
            draw();
        });
        Ui.add(page, out, 24);
    }

    static boolean listenerAllowed(android.content.Context c) {
        if (Build.VERSION.SDK_INT >= 27) return c.getSystemService(android.app.NotificationManager.class).isNotificationListenerAccessGranted(new ComponentName(c, CodeListener.class));
        String flat = Settings.Secure.getString(c.getContentResolver(), "enabled_notification_listeners");
        return flat != null && flat.contains(new ComponentName(c, CodeListener.class).flattenToString());
    }

    private void toggle(String key, boolean def, String title, String desc) {
        LinearLayout row = Ui.row(this);
        LinearLayout txt = Ui.column(this);
        txt.addView(Ui.text(this, title, 16, R.color.text, false));
        txt.addView(Ui.text(this, desc, 13, R.color.dim, false));
        row.addView(txt, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(ClipClient.sp(this).getBoolean(key, def));
        sw.setContentDescription(title);
        sw.setOnCheckedChangeListener((v, on) -> {
            ClipClient.sp(this).edit().putBoolean(key, on).apply();
            if (key.equals("notifyAll")) PhoneSync.changed(this);
            if (key.equals("on")) ClipService.sync(this);
        });
        row.addView(sw);
        row.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        Ui.add(page, row, 4);
    }

    /** The hub's recent items, redrawn only when they change. */
    private void drawRecent(boolean force) {
        if (recent == null) return;
        List<JSONObject> list;
        synchronized (ClipService.items) { list = new ArrayList<>(ClipService.items); }
        StringBuilder key = new StringBuilder();
        if (list.isEmpty()) key.append(ClipService.state);
        for (JSONObject it : list) key.append(it.optString("id")).append(',');
        if (!force && key.toString().equals(shown)) return;
        shown = key.toString();
        if (force) cards.clear();
        java.util.Set<String> active = new java.util.HashSet<>();
        for (JSONObject item : list) active.add(item.optString("id"));
        cards.entrySet().removeIf(entry -> {
            if (active.contains(entry.getKey())) return false;
            recent.removeView(entry.getValue());
            return true;
        });
        int index = 0;
        long now = System.currentTimeMillis();
        for (JSONObject it : list) {
            String kind = it.optString("kind"), id = it.optString("id");
            LinearLayout cached = cards.get(id);
            if (cached != null) {
                if (recent.indexOfChild(cached) != index) {
                    recent.removeView(cached);
                    recent.addView(cached, index);
                }
                index++;
                continue;
            }
            LinearLayout card = Ui.card(this);
            cards.put(id, card);
            if ("otp".equals(kind)) card.addView(Ui.text(this, ClipService.spaced(it.optString("code")), 24, R.color.text, true));
            if ("image".equals(kind)) {
                ImageView iv = new ImageView(this);
                iv.setAdjustViewBounds(true);
                iv.setMaxHeight(Ui.dp(this, 220));
                card.addView(iv, new LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT));
                Ui.FILES.execute(() -> {
                    try {
                        android.graphics.Bitmap bmp = ClipImages.preview(ClipImages.fetch(this, id));
                        if (bmp != null) runOnUiThread(() -> iv.setImageBitmap(bmp));
                    } catch (Exception ignored) { }
                });
            }
            String text = it.optString("text");
            // Match the Windows app, including text beyond the shortened preview.
            card.setTag((text + " " + it.optString("from")).toLowerCase(Locale.ROOT));
            TextView t = Ui.text(this, text.length() > 300 ? text.substring(0, 300) + "…" : text, "otp".equals(kind) || "image".equals(kind) ? 13 : 15,
                    "otp".equals(kind) || "image".equals(kind) ? R.color.dim : R.color.text, false);
            Ui.add(card, t, 4);
            boolean mine = it.optString("fromId").equals(ClipService.you);
            Ui.add(card, Ui.text(this, (mine ? "From this phone" : "From " + it.optString("from")) + " · " + Ui.ago(parse(it.optString("at"), now)), 12, R.color.dim, false), 4);
            LinearLayout acts = Ui.row(this);
            Button copy = Ui.button(this, "otp".equals(kind) ? "Copy code" : "image".equals(kind) ? "Copy picture" : "Copy", "otp".equals(kind));
            copy.setOnClickListener(v -> {
                if ("image".equals(kind)) {
                    Ui.IO.execute(() -> {
                        try {
                            ClipImages.fetch(this, id);
                            runOnUiThread(() -> { ClipService.setImage(this, id); toast("Picture copied"); });
                        } catch (Exception e) { runOnUiThread(() -> toast(e.getMessage())); }
                    });
                    return;
                }
                ClipService.setClip(this, "otp".equals(kind) ? it.optString("code") : text, "otp".equals(kind));
                toast("Copied");
            });
            acts.addView(copy, Ui.weight(this, 0));
            if ("image".equals(kind) && Build.VERSION.SDK_INT >= 29) {
                Button save = Ui.button(this, "Save", false);
                save.setOnClickListener(v -> Ui.IO.execute(() -> {
                    try {
                        ClipActions.saveToPictures(this, ClipImages.fetch(this, id));
                        runOnUiThread(() -> toast("Saved to Pictures/RaidPilot"));
                    } catch (Exception e) { runOnUiThread(() -> toast(e.getMessage())); }
                }));
                acts.addView(save, Ui.weight(this, 8));
            }
            Ui.add(card, acts, 10);
            recent.addView(card, index++, Ui.fill(this, 8));
        }
        filterRecent();
    }

    /** Keep the original cards and their picture previews while typing. */
    private void filterRecent() {
        if (recent == null) return;
        String q = recentQuery.trim().toLowerCase(Locale.ROOT);
        boolean any = false;
        for (int i = 0; i < recent.getChildCount(); i++) {
            View card = recent.getChildAt(i);
            boolean hit = ((String) card.getTag()).contains(q);
            card.setVisibility(hit ? View.VISIBLE : View.GONE);
            any |= hit;
        }
        recentHint.setVisibility(any ? View.GONE : View.VISIBLE);
        if (!any) recentHint.setText(recent.getChildCount() > 0 ? "Nothing matches."
                : ClipService.state.equals("Connected") ? "Nothing yet. Copy something on your PC." : "Shown once connected.");
    }

    private void toast(String m) {
        if (Build.VERSION.SDK_INT < 33 || !"Copied".equals(m) && !"Picture copied".equals(m)) Toast.makeText(this, m, Toast.LENGTH_SHORT).show();
    }

    private static long parse(String iso, long fallback) {
        try {
            return java.time.OffsetDateTime.parse(iso).toInstant().toEpochMilli();
        } catch (Exception e) {
            return fallback;
        }
    }
}
