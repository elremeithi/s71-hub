package app.shelf.sync;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.PowerManager;
import android.provider.Settings;
import android.util.Log;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.Switch;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.ScrollView;
import android.widget.AutoCompleteTextView;
import android.widget.ArrayAdapter;
import android.app.AlertDialog;
import android.content.SharedPreferences;
import java.time.ZoneId;
import java.util.TreeSet;
import android.widget.TextView;
import android.widget.Toast;

import rikka.shizuku.Shizuku;

/**
 * Timeline: the switch, what it's doing, and the permissions it needs. Location access is asked
 * in Android's two steps (while using the app, then "Allow all the time" so it starts again by
 * itself after a restart). With Shizuku, one tap grants both and lets this app run in the
 * background, without the trip through Settings.
 */
public class TimelineActivity extends Activity {
    static final int REQ_FG = 21, REQ_BG = 22, SHIZUKU_REQ = 7102, VELA_REQ = 7103;

    private LinearLayout page;
    private TextView status;
    private final Handler h = new Handler(Looper.getMainLooper());
    private final Runnable tick = new Runnable() {
        @Override public void run() {
            if (status != null) {
                if (wasOn!=TimelineService.on(TimelineActivity.this) ||
                        wasPaused!=TimelineService.sp(TimelineActivity.this).getBoolean("paused",false)) draw();
                else status.setText(statusText());
            }
            h.postDelayed(this, 3000);
        }
    };

    private final Shizuku.OnRequestPermissionResultListener shizukuResult = (code, result) -> {
        if (code == VELA_REQ) { runOnUiThread(this::draw); return; }
        if (code != SHIZUKU_REQ) return;
        if (result == PackageManager.PERMISSION_GRANTED) Ui.IO.execute(this::grantWithShizuku);
        else runOnUiThread(() -> Toast.makeText(this, "Shizuku didn't allow it; use the buttons below instead", Toast.LENGTH_LONG).show());
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Timeline");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        try { Shizuku.addRequestPermissionResultListener(shizukuResult); } catch (Throwable ignored) { }
        if (b == null && getIntent().getBooleanExtra("turnOn", false)) turnOn();
        draw();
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
        TimelineService.sync(this); // permissions may have changed in Settings
        draw();
        h.post(tick);
    }

    @Override
    protected void onPause() {
        super.onPause();
        h.removeCallbacks(tick);
    }

    // ---------- turning it on ----------

    private void turnOn() {
        TimelineService.sp(this).edit().putBoolean("on", true).putBoolean("paused",false)
                .putLong("since",System.currentTimeMillis()).apply();
        if (!TimelineService.allowed(this)) {
            TimelineService.sync(this);
            requestPermissions(new String[]{Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION}, REQ_FG);
            return;
        }
        TimelineService.sync(this);
        draw();
    }

    /** Step two: "Allow all the time". Android 11 and later show it as a page in Settings. */
    private void askBackground() {
        if (Build.VERSION.SDK_INT < 29) return;
        if (Build.VERSION.SDK_INT >= 30)
            Toast.makeText(this, "Pick \"Allow all the time\", then come back", Toast.LENGTH_LONG).show();
        requestPermissions(new String[]{Manifest.permission.ACCESS_BACKGROUND_LOCATION}, REQ_BG);
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] perms, int[] res) {
        super.onRequestPermissionsResult(code, perms, res);
        if (code == REQ_FG) TimelineService.sync(this);
        if (code == REQ_FG && !TimelineService.allowed(this))
            Toast.makeText(this, "Without location access Timeline can't record", Toast.LENGTH_LONG).show();
        if (code == REQ_BG || code == 4720) TimelineService.sync(this);
        draw();
    }

    // ---------- Shizuku ----------

    private void shizukuTap() { askShizuku(SHIZUKU_REQ); }

    /** Shizuku for map apps alone: unlike the above, it changes none of this app's own permissions. */
    private void askShizukuOnly() { if (!ClipWatch.shizukuAllowed()) askShizuku(VELA_REQ); }

    private void askShizuku(int why) {
        if (!ClipWatch.shizukuRunning()) {
            Toast.makeText(this, "Start Shizuku first, then tap this again", Toast.LENGTH_LONG).show();
            Intent i = getPackageManager().getLaunchIntentForPackage("moe.shizuku.privileged.api");
            if (i != null) startActivity(i);
            return;
        }
        if (!ClipWatch.shizukuAllowed()) {
            Shizuku.requestPermission(why); // the answer comes to shizukuResult
            return;
        }
        Ui.IO.execute(this::grantWithShizuku);
    }

    /** Grants location (all the time) and turns off battery limits for Shelf, as the shell. */
    private void grantWithShizuku() {
        String pkg = getPackageName();
        String[][] cmds = {
                {"pm", "grant", pkg, Manifest.permission.ACCESS_FINE_LOCATION},
                {"pm", "grant", pkg, Manifest.permission.ACCESS_COARSE_LOCATION},
                Build.VERSION.SDK_INT >= 29 ? new String[]{"pm", "grant", pkg, Manifest.permission.ACCESS_BACKGROUND_LOCATION} : null,
                {"dumpsys", "deviceidle", "whitelist", "+" + pkg},
                {"cmd", "appops", "set", pkg, "RUN_ANY_IN_BACKGROUND", "allow"},
        };
        for (String[] c : cmds) {
            if (c == null) continue;
            try { ClipWatch.shell(c); } catch (Exception e) { Log.w(TimelineService.TAG, "shizuku " + c[0] + ": " + e); }
        }
        runOnUiThread(() -> {
            boolean ok = TimelineService.allowed(this) && TimelineService.background(this) && batteryFree();
            Toast.makeText(this, ok ? "Done: location all the time, no battery limits" : "Shizuku couldn't set everything; use the buttons below", Toast.LENGTH_LONG).show();
            TimelineService.sync(this);
            draw();
        });
    }

    private boolean batteryFree() { return getSystemService(PowerManager.class).isIgnoringBatteryOptimizations(getPackageName()); }

    // ---------- the screen ----------

    private String statusText() {
        int waiting = TimelineStore.size(this);
        long sent = TimelineService.sp(this).getLong("lastUpload", 0), point = TimelineService.sp(this).getLong("lastPoint", 0);
        String err = TimelineService.sp(this).getString("lastError", "");
        StringBuilder s = new StringBuilder(TimelineService.on(this) ? TimelineService.state : "Off");
        s.append("\n").append(waiting == 0 ? "Nothing waiting to be sent" : waiting + " point" + (waiting == 1 ? "" : "s") + " waiting to be sent");
        if (point > 0) s.append("\nLast point ").append(Ui.ago(point));
        if (sent > 0) s.append(" · last sent ").append(Ui.ago(sent));
        if (!err.isEmpty() && waiting > 0) s.append("\nNot sent yet: ").append(err).append(". It tries again by itself.");
        return s.toString();
    }

    private boolean wasOn,wasPaused;

    private void draw() {
        wasOn=TimelineService.on(this);
        wasPaused=TimelineService.sp(this).getBoolean("paused",false);
        status=null;
        page = Ui.page(this);
        Ui.add(page, Ui.text(this, "Your own location history, instead of Google Timeline. This app records where the phone goes and sends it to your hub, where each day shows on a map with your stays and trips. Nothing goes anywhere else.", 15, R.color.dim, false), 8);

        if (!ClipClient.allows(this, "timeline")) {
            Ui.add(page, Ui.text(this, "First sign this phone in to the hub, under Clipboard sync.", 15, R.color.text, false), 16);
            Button sign = Ui.button(this, "Sign in to the hub", true);
            sign.setOnClickListener(v -> startActivity(new Intent(this, ClipActivity.class)));
            Ui.add(page, sign, 10);
            return;
        }

        LinearLayout top = Ui.card(this);
        status = Ui.text(this, statusText(), 15, R.color.text, false);
        top.addView(status);
        Ui.add(page, top, 12);

        recordingOptions();
        if (TimelineService.on(this) && !TimelineBoundary.visible(this)) {
            step("Allow Timeline notifications", "Recording waits until Android can show the recording notification.", v -> {
                if (Build.VERSION.SDK_INT>=33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED
                        && !TimelineService.sp(this).getBoolean("askedNotices",false)) {
                    TimelineService.sp(this).edit().putBoolean("askedNotices",true).apply();
                    requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},4720);
                    return;
                }
                TimelineService.channel(this);
                boolean app=getSystemService(android.app.NotificationManager.class).areNotificationsEnabled();
                startActivity(new Intent(app ? Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS : Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                        .putExtra(Settings.EXTRA_APP_PACKAGE,getPackageName()).putExtra(Settings.EXTRA_CHANNEL_ID,TimelineService.CH));
            });
        }

        closely();

        boolean on = TimelineService.on(this);
        boolean fg = TimelineService.allowed(this), bg = TimelineService.background(this), bat = batteryFree();
        if (on && (!fg || !bg || !bat)) {
            if (ClipWatch.shizukuRunning() || getPackageManager().getLaunchIntentForPackage("moe.shizuku.privileged.api") != null) {
                LinearLayout sh = Ui.card(this);
                sh.addView(Ui.text(this, "With Shizuku, one tap allows location all the time and lets this app run in the background, with no trip through Settings.", 14, R.color.text, false));
                Button b = Ui.button(this, "Allow everything with Shizuku", true);
                b.setOnClickListener(v -> shizukuTap());
                Ui.add(sh, b, 10);
                Ui.add(page, sh, 12);
            }
            if (!fg) step("Allow location", "Android asks first for location while you use the app.", v -> requestPermissions(new String[]{Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION}, REQ_FG));
            else if (!TimelineService.fine(this)) step("Allow precise location", "Only approximate location is allowed, so stays are rough. In the next screen pick Precise.", v -> requestPermissions(new String[]{Manifest.permission.ACCESS_FINE_LOCATION}, REQ_FG));
            if (fg && !bg) step("Allow all the time", "So recording starts again by itself after the phone restarts. In Android's screen, pick \"Allow all the time\".", v -> askBackground());
            if (!bat) step("Let it run in the background", "So Android doesn't pause it to save battery, and points reach the hub on time.", v -> {
                try {
                    startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:" + getPackageName())));
                } catch (Exception e) {
                    startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));
                }
            });
        }

        LinearLayout acts = Ui.row(this);
        Button send = Ui.button(this, "Send now", false);
        send.setOnClickListener(v -> { TimelineService.uploadNow(this); Toast.makeText(this, "Sending…", Toast.LENGTH_SHORT).show(); });
        acts.addView(send, Ui.weight(this, 0));
        Button open = Ui.button(this, "Open on the hub", false);
        open.setOnClickListener(v -> {
            TimelineService.uploadNow(this); // so the page has them all
            try { startActivity(BrowseActivity.at(this, "#/timeline")); } catch (Exception ignored) { }
        });
        acts.addView(open, Ui.weight(this, 8));
        Ui.add(page, acts, 16);

        Ui.add(page, Ui.text(this, "Points wait on this phone while it's offline and go to the hub when it's back. On the hub's Timeline page you can name places, open them in your map app, and delete a day or everything.", 13, R.color.dim, false), 12);

        vacation();
        places();
        maps();

        if (TimelineStore.size(this) > 0) {
            Button del = Ui.button(this, "Delete points not sent yet", false);
            del.setOnClickListener(v -> Ui.closable(new android.app.AlertDialog.Builder(this)
                    .setMessage("Delete the " + TimelineStore.size(this) + " points on this phone that haven't reached the hub?")
                    .setPositiveButton("Delete", (d, w) -> { TimelineStore.clear(this); draw(); })
                    .setNegativeButton("Cancel", null).show()));
            Ui.add(page, del, 16);
        }
    }

    // ---------- recording hours ----------

    private static final String[] DAYS={"Mon","Tue","Wed","Thu","Fri","Sat","Sun"};

    private void recordingOptions() {
        SharedPreferences p=TimelineService.sp(this);
        boolean enabled=TimelineService.on(this), scheduled=p.getBoolean("scheduled",false), paused=p.getBoolean("paused",false);
        LinearLayout card=Ui.card(this);
        card.addView(Ui.text(this,"Recording on this phone",17,R.color.text,true));
        Ui.add(card,Ui.text(this,"Uses Android location even with the screen locked and no map open. Sampling slows when still or saving power. Previously recorded points may still sync after stopping. Vela history imports are separate.",14,R.color.dim,false),6);
        Button always=Ui.button(this,"Always on",enabled && !scheduled);
        always.setOnClickListener(v->{p.edit().putBoolean("scheduled",false).apply(); turnOn();});
        Ui.add(card,always,10);
        Button schedule=Ui.button(this,"Schedule",enabled && scheduled);
        schedule.setOnClickListener(v->scheduleDialog());
        Ui.add(card,schedule,6);
        if (scheduled) {
            StringBuilder days=new StringBuilder();
            for (int i=0;i<7;i++) if ((p.getInt("days",127)&(1<<i))!=0) days.append(DAYS[i]).append(" ");
            Ui.add(card,Ui.text(this,days.toString()+" · "+p.getString("zone","")+"\n"+p.getString("ranges",""),14,R.color.dim,false),6);
        }
        Button off=Ui.button(this,"Off",!enabled);
        off.setOnClickListener(v->{p.edit().putBoolean("on",false).putBoolean("paused",false).apply(); TimelineService.sync(this); draw();});
        Ui.add(card,off,6);
        if (enabled) {
            Button pause=Ui.button(this,paused?"Resume":"Pause",false);
            pause.setOnClickListener(v->{
                if (paused) {turnOn();return;}
                p.edit().putBoolean("paused",true).apply();
                TimelineService.sync(this);
                draw();
            });
            Ui.add(card,pause,6);
            Ui.add(card,Ui.text(this,"Pause lasts until you resume. Android may delay scheduled starts or require you to open Timeline.",13,R.color.dim,false),8);
        }
        Ui.add(page,card,12);
    }

    private void scheduleDialog() {
        SharedPreferences p=TimelineService.sp(this);
        ScrollView scroll=new ScrollView(this);
        LinearLayout form=Ui.card(this);
        scroll.addView(form);
        form.addView(Ui.text(this,"Start days · a range can continue past midnight",15,R.color.text,false));
        CheckBox[] boxes=new CheckBox[7];
        for (int i=0;i<7;i++) {
            CheckBox box=boxes[i]=new CheckBox(this);
            box.setText(DAYS[i]);
            box.setTextColor(getColor(R.color.text));
            box.setChecked((p.getInt("days",127)&(1<<i))!=0);
            form.addView(box);
        }
        Ui.add(form,Ui.text(this,"24-hour ranges, e.g. 08:00-12:00, 22:00-06:00",14,R.color.dim,false),8);
        EditText ranges=new EditText(this);
        ranges.setContentDescription("Recording hours");
        ranges.setText(p.getString("ranges","08:00-18:00"));
        ranges.setTextColor(getColor(R.color.text));
        form.addView(ranges);
        Ui.add(form,Ui.text(this,"Time zone · stays fixed when you travel",14,R.color.dim,false),8);
        AutoCompleteTextView zone=new AutoCompleteTextView(this);
        zone.setContentDescription("Time zone");
        zone.setAdapter(new ArrayAdapter<>(this,android.R.layout.simple_dropdown_item_1line,
                new TreeSet<>(ZoneId.getAvailableZoneIds()).toArray(new String[0])));
        zone.setText(p.getString("zone",ZoneId.systemDefault().getId()),false);
        zone.setTextColor(getColor(R.color.text));
        form.addView(zone);
        AlertDialog d=new AlertDialog.Builder(this).setTitle("Recording schedule").setView(scroll)
                .setPositiveButton("Use schedule",null).setNegativeButton("Cancel",null).show();
        d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{
            int mask=0;
            for (int i=0;i<7;i++) if (boxes[i].isChecked()) mask|=1<<i;
            String id=zone.getText().toString().trim(), hours=ranges.getText().toString().trim();
            try { new TimelineHours(id,mask,hours); }
            catch (RuntimeException invalid) {
                Toast.makeText(this,"Select a day, valid time zone and distinct start and end times (HH:mm-HH:mm)",Toast.LENGTH_LONG).show();
                return;
            }
            p.edit().putInt("days",mask).putString("zone",id).putString("ranges",hours).putBoolean("scheduled",true).apply();
            d.dismiss();
            turnOn();
        });
    }

    // ---------- how closely ----------

    private void closely() {
        int now = Detail.level(this);
        Ui.add(page, Ui.text(this, "How closely", 16, R.color.text, false), 6);
        LinearLayout row = Ui.row(this);
        for (int i = Detail.LOW; i <= Detail.HIGH; i++) {
            int level = i;
            Button b = Ui.button(this, Detail.NAMES[i], i == now);
            b.setContentDescription(Detail.NAMES[i] + (i == now ? ", chosen" : ""));
            b.setOnClickListener(v -> { Detail.set(this, level); draw(); });
            row.addView(b, Ui.weight(this, i == Detail.LOW ? 0 : 8));
        }
        Ui.add(page, row, 6);
        Ui.add(page, Ui.text(this, Detail.says(now), 13, R.color.dim, false), 6);
    }

    // ---------- vacation mode ----------

    private void vacation() {
        boolean on = Away.on(this);
        Ui.add(page, Ui.text(this, "Vacation mode", 18, R.color.text, true), 26);
        LinearLayout row = Ui.row(this), txt = Ui.column(this);
        txt.addView(Ui.text(this, "I'm on vacation", 16, R.color.text, false));
        txt.addView(Ui.text(this, "One question, \"Where are you?\", and then none: no \"Are you at...?\", and your hub names places by itself. Back in your own country it goes off by itself.", 13, R.color.dim, false));
        row.addView(txt, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(on);
        sw.setContentDescription("I'm on vacation");
        sw.setOnCheckedChangeListener((v, is) -> {
            if (is) { startActivity(new Intent(this, AwayActivity.class)); return; } // on once that's answered
            Away.set(this, false, "", "", System.currentTimeMillis());
            Away.send(this);
            draw();
        });
        row.addView(sw);
        txt.setOnClickListener(v -> sw.toggle());
        row.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        Ui.add(page, row, 4);
        if (TimelineService.sp(this).getBoolean("awayOldHub", false))
            Ui.add(page, Ui.text(this, "RaidPilot on the server needs an update for the names. This phone doesn't ask, either way.", 14, R.color.danger, false), 4);
        if (!on) return;
        LinearLayout card = Ui.card(this);
        String where = Away.where(this);
        card.addView(Ui.text(this, where.isEmpty() ? "Switched on from your hub's page" : where, 16, R.color.text, true));
        Ui.add(card, Ui.text(this, "In another country this changes by itself.", 13, R.color.dim, false), 4);
        Button change = Ui.button(this, "I'm somewhere else", false);
        change.setOnClickListener(v -> startActivity(new Intent(this, AwayActivity.class)));
        Ui.add(card, change, 10);
        Ui.add(page, card, 6);
    }

    // ---------- which place is this? ----------

    private void places() {
        Ui.add(page, Ui.text(this, "Which place I'm at", 18, R.color.text, true), 26);
        toggle("Ask me", "After ten minutes somewhere, a notification asks about the likeliest place: \"Are you at The Bean?\" Without an answer, your hub picks a name by itself. Recording has to be on, and vacation mode off.", "askPlace", PlaceAsk.on(this), on -> {
            if (!on) PlaceAsk.clear(this);
            draw();
        });
        if (!PlaceAsk.on(this)) return;
        if (!PlaceAsk.allowed(this)) step("Allow notifications", "The question comes as a notification, and they're off for it.", v ->
                startActivity(new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, getPackageName())));
        if (TimelineService.sp(this).getBoolean("askOldHub", false))
            Ui.add(page, Ui.text(this, "RaidPilot on the server needs an update for this.", 14, R.color.danger, false), 4);
        Ui.add(page, Ui.text(this, "Pick the countries you go to on the hub's Timeline page, under Settings: the names come from there. It doesn't ask between midnight and 7, or again where you have answered.", 13, R.color.dim, false), 4);
        if (PlaceAsk.spots(this) == 0) return;
        Button again = Ui.button(this, "Ask everywhere again", false);
        again.setOnClickListener(v -> { PlaceAsk.forget(this); draw(); });
        Ui.add(page, again, 10);
    }

    // ---------- map apps ----------

    private void maps() {
        Ui.add(page, Ui.text(this, "Drives with a map app", 18, R.color.text, true), 26);
        Ui.add(page, Ui.text(this, "While Waze, Ungoogled Maps, Vela Maps or another map app leads the way, this app records the drive closely: a point every 10 seconds and at each turn. It uses the positions the map app asks for anyway, so it costs no extra battery. Recording has to be on."
                + (ClipWatch.shizukuAllowed() ? " Shizuku tells it which app it was, and your hub shows that next to the trip." : ""), 14, R.color.dim, false), 4);
        if (!ClipWatch.shizukuAllowed() && (ClipWatch.shizukuRunning() || getPackageManager().getLaunchIntentForPackage("moe.shizuku.privileged.api") != null))
            step("Say which map app it was", "Map apps don't tell others when they lead the way. With Shizuku, this app can see which one uses GPS during a drive.", v -> askShizukuOnly());

        Ui.add(page, Ui.text(this, "Names from your map app", 18, R.color.text, true), 26);
        Ui.add(page, Ui.text(this, "Share a place from Vela Maps, Waze, Google Maps, Organic Maps or another map app to RaidPilot and choose Timeline: the hub then offers its name for your stays there. A file of saved places works too: export it in the map app and share it the same way.", 14, R.color.dim, false), 4);
        if (!VelaTrips.installed(this)) return;
        toggle("Vela Maps: where my drives went", "When a drive ends in Vela, the name of where it went goes to your hub. Needs Shizuku, and \"Save my trips\" turned on in Vela's settings.", "velaTrips", VelaTrips.on(this), on -> {
            if (on) askShizukuOnly();
            draw();
        });
        if (!VelaTrips.on(this)) return;
        toggle("Also the way there", "Adds each drive's points to your timeline, for when this app wasn't recording.", "velaRoute", VelaTrips.route(this), on -> { });
        if (!ClipWatch.shizukuAllowed()) step("Allow Shizuku", "Vela keeps its drives to itself. Shizuku lets this app ask for them.", v -> askShizukuOnly());
        else if (!ClipActivity.listenerAllowed(this)) step("Notice when a drive ends", "Vela's notification goes away then, so this needs notification access. The same access sends one-time codes to your PC, if that's on under Clipboard sync.", v -> Ui.IO.execute(() -> {
            try { ClipWatch.shell("cmd", "notification", "allow_listener", getPackageName() + "/" + CodeListener.class.getName()); } catch (Exception e) { Log.w(TimelineService.TAG, "listener: " + e); }
            runOnUiThread(() -> {
                if (!ClipActivity.listenerAllowed(this)) startActivity(new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS));
                draw();
            });
        }));
        Button now = Ui.button(this, "Look for drives now", false);
        now.setOnClickListener(v -> { now.setEnabled(false); velaNow(); });
        Ui.add(page, now, 10);
    }

    private void velaNow() {
        if (!ClipWatch.shizukuAllowed()) { askShizukuOnly(); draw(); return; }
        android.content.Context c = getApplicationContext();
        Ui.IO.execute(() -> {
            String said;
            try {
                try {
                    said = VelaTrips.sync(c);
                } catch (VelaTrips.NotOpen e) { // it answers only with its map open
                    runOnUiThread(() -> startActivity(getPackageManager().getLaunchIntentForPackage(VelaTrips.VELA)));
                    Thread.sleep(5000);
                    said = VelaTrips.sync(c);
                }
            } catch (Exception e) {
                said = e.getMessage() == null ? "That didn't work" : e.getMessage();
            }
            String s = said;
            runOnUiThread(() -> { Toast.makeText(c, s, Toast.LENGTH_LONG).show(); if (!isDestroyed()) draw(); });
        });
    }

    private void toggle(String title, String desc, String key, boolean is, java.util.function.Consumer<Boolean> then) {
        LinearLayout row = Ui.row(this), txt = Ui.column(this);
        txt.addView(Ui.text(this, title, 16, R.color.text, false));
        txt.addView(Ui.text(this, desc, 13, R.color.dim, false));
        row.addView(txt, Ui.weight(this, 0));
        Switch sw = new Switch(this);
        sw.setChecked(is);
        sw.setContentDescription(title);
        sw.setOnCheckedChangeListener((v, on) -> {
            TimelineService.sp(this).edit().putBoolean(key, on).apply();
            then.accept(on);
        });
        row.addView(sw);
        txt.setOnClickListener(v -> sw.toggle()); // a tap on its words turns it too
        row.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        Ui.add(page, row, 8);
    }

    private void step(String title, String desc, android.view.View.OnClickListener go) {
        LinearLayout c = Ui.card(this);
        c.addView(Ui.text(this, title, 16, R.color.text, true));
        Ui.add(c, Ui.text(this, desc, 13, R.color.dim, false), 4);
        Button b = Ui.button(this, title, false);
        b.setOnClickListener(go);
        Ui.add(c, b, 10);
        Ui.add(page, c, 10);
    }
}
