package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.NotificationManager;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.os.Bundle;
import android.provider.Settings;
import android.service.notification.StatusBarNotification;
import android.view.WindowManager;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.SearchView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.TreeMap;

import rikka.shizuku.Shizuku;

public final class NoticeActivity extends Activity {
    private LinearLayout page;
    private boolean toasts;
    private final Shizuku.OnRequestPermissionResultListener result = (code, answer) -> {
        if (code == 7146) runOnUiThread(() -> {
            if (!isDestroyed()) draw();
        });
    };

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        toasts = b != null && b.getBoolean("toasts");
        Shizuku.addRequestPermissionResultListener(result);
    }

    @Override protected void onDestroy() {
        Shizuku.removeRequestPermissionResultListener(result);
        super.onDestroy();
    }

    @Override protected void onSaveInstanceState(Bundle b) {
        b.putBoolean("toasts", toasts);
        super.onSaveInstanceState(b);
    }

    @Override protected void onResume() { super.onResume(); draw(); }
    @Override public boolean onNavigateUp() { finish(); return true; }

    private void note(String text) { Ui.add(page, Ui.text(this, text, 14, R.color.dim, false), 10); }
    private void title(String text) { Ui.add(page, Ui.text(this, text, 18, R.color.text, true), 20); }
    private void message(String text) { Toast.makeText(this, text, Toast.LENGTH_LONG).show(); }

    private void button(String label, Runnable run) {
        Button b = Ui.button(this, label, false);
        b.setSingleLine(false);
        b.setOnClickListener(v -> run.run());
        Ui.add(page, b, 8);
    }

    private String name(String pkg) {
        PackageManager pm = getPackageManager();
        try { return pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString(); }
        catch (PackageManager.NameNotFoundException e) { return pkg; }
    }

    private void draw() {
        page = Ui.page(this);
        LinearLayout tabs = Ui.row(this);
        for (String label : new String[]{"Notifications", "Toasts"}) {
            boolean second = label.equals("Toasts");
            Button tab = Ui.button(this, label, second == toasts);
            tab.setOnClickListener(v -> { toasts = second; draw(); });
            tabs.addView(tab, Ui.weight(this, second ? 6 : 0));
        }
        Ui.add(page, tabs, 6);
        if (toasts) history(); else notifications();
    }

    private void notifications() {
        note("Matching alerts are dismissed after posting. They may still sound or flash. Ongoing alerts are snoozed for 15 minutes each time Android allows it. Protected alerts and ongoing trip tracking may stay visible.");
        if (!CodeListener.connected()) button("Open notification access", () ->
                startActivity(new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)));
        serviceNotices();
        note("RaidPilot itself can hide only ordinary local routine and vacation notices. Critical alerts, power, security, disk failures, codes, approvals, other channels and ongoing notifications remain visible.");
        button("Choose a user or system app", this::pick);
        JSONArray rules = NoticeFilter.read(this, "rules");
        title("Hide rules · " + rules.length());
        for (int i = 0; i < rules.length(); i++) {
            JSONObject rule = rules.optJSONObject(i);
            if (rule == null) continue;
            int index = i;
            String channel = rule.optString("channel"), phrase = rule.optString("phrase");
            String pkg = rule.optString("pkg");
            note(name(pkg) + " · " + pkg + "\n" + (channel.isEmpty() ? "All channels" : channel)
                    + (phrase.isEmpty() ? " · Any text" : " · Contains “" + phrase + "”"));
            button("Remove rule", () -> { rules.remove(index); save(rules); });
        }
        title("Current notifications");
        button("Refresh", this::draw);
        for (StatusBarNotification s : currentNotices()) {
            int service = ServiceNoticeSettings.serviceIndex(this, s);
            if (service >= 0) {
                addCurrentService(service);
                continue;
            }
            if (!NoticeFilter.eligible(this, s)) continue;
            String pkg = s.getPackageName();
            String text = NoticeFilter.text(s.getNotification());
            String channel = s.getNotification().getChannelId();
            button(name(pkg) + "\n" + text.substring(0, Math.min(text.length(), 120)), () -> rule(pkg, channel, text));
        }
    }

    // Own app notifications are available directly, without granting access to other apps.
    // Deduplicate the same posted status if notification access is also enabled.
    private StatusBarNotification[] currentNotices() {
        LinkedHashMap<String,StatusBarNotification> all = new LinkedHashMap<>();
        for (StatusBarNotification s : CodeListener.currentNotices()) if (s != null) all.put(s.getKey(), s);
        try {
            NotificationManager nm = getSystemService(NotificationManager.class);
            if (nm != null) for (StatusBarNotification s : nm.getActiveNotifications())
                if (s != null && getPackageName().equals(s.getPackageName())) all.put(s.getKey(), s);
        } catch (RuntimeException ignored) { /* Android may refuse access. */ }
        return all.values().toArray(new StatusBarNotification[0]);
    }

    private void addCurrentService(int index) {
        String id = ServiceNoticeSettings.CHANNELS[index];
        note(ServiceNoticeSettings.NAMES[index] + "\n" + getPackageName() + " · " + id
                + "\n" + ServiceNoticeSettings.status(this, id));
        boolean timeline = TimelineService.CH.equals(id);
        note(timeline ? "Keep visible to record. Turning this channel off pauses Timeline recording. Choose Silent or Minimize if Android offers it."
                : "Managed by Android. A normal Hide rule cannot dismiss this foreground service notification.");
        button((timeline ? "Keep visible to record · " : "Use Android category settings · ")
                + ServiceNoticeSettings.NAMES[index], () -> openServiceSettings(id));
    }

    private void openServiceSettings(String id) {
        if (ServiceNoticeSettings.channel(this, id) == null) {
            message("Start this feature once to create its notification channel.");
            return;
        }
        try { startActivity(ServiceNoticeSettings.intent(this, id)); }
        catch (RuntimeException e) { message("Android did not make this channel's settings available."); }
    }

    private void serviceNotices() {
        title("RaidPilot background service notifications");
        note("Android controls these persistent notices separately from Hide rules. Choose a service below, then make its notification quiet or turn off that specific channel if Android permits. Do not turn off all RaidPilot notifications. System privacy and VPN indicators are unaffected.");
        for (int i = 0; i < ServiceNoticeSettings.CHANNELS.length; i++) {
            String id = ServiceNoticeSettings.CHANNELS[i];
            String name = ServiceNoticeSettings.NAMES[i];
            if (TimelineService.CH.equals(id))
                note("Timeline: keep this channel enabled. Turning it off pauses Timeline recording; choose Silent or Minimize instead if available.");
            button(name + " · " + ServiceNoticeSettings.status(this, id), () -> openServiceSettings(id));
        }
        note("WireGuard and clipboard background work can continue with their status channels off if Android permits. Clipboard codes, sign-out and lock alerts use other channels and are not changed here.");
    }

    private void save(JSONArray rules) {
        NoticeFilter.prefs(this).edit().putString("rules", rules.length() == 0 ? null : rules.toString()).apply();
        draw();
    }

    private void rule(String pkg, String channel, String text) {
        LinearLayout box = Ui.card(this);
        boolean self = getPackageName().equals(pkg);
        if (self) Ui.add(box, Ui.text(this, "Only ordinary local routine and vacation notices qualify. Foreground service notices are managed by Android category settings in Current notifications; Timeline must stay visible to record. Critical alerts and all other RaidPilot notices stay protected.", 14, R.color.dim, false), 4);
        Ui.add(box, Ui.text(this, pkg + "\nLeave the phrase empty to hide every matching alert. Dismissed alerts cannot be restored.", 14, R.color.dim, false), 4);
        CheckBox only = new CheckBox(this);
        if (channel != null && !channel.isEmpty()) {
            only.setText("Only channel " + channel);
            only.setChecked(true);
            Ui.add(box, only, 8);
        }
        EditText input = Ui.input(this, "Title or message contains");
        input.setSingleLine(false);
        input.setMaxLines(4);
        input.setText(text);
        Ui.add(box, input, 8);
        AlertDialog.Builder dialog = new AlertDialog.Builder(this).setTitle("Hide alerts from " + name(pkg)).setView(box);
        if (!self || channel != null && !channel.isEmpty()) dialog.setNeutralButton("Android settings", (d, w) -> {
            boolean specific = channel != null && !channel.isEmpty();
            Intent intent = new Intent(specific ? Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS
                    : Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, pkg);
            if (specific) intent.putExtra(Settings.EXTRA_CHANNEL_ID, channel);
            try { startActivity(intent); }
            catch (RuntimeException e) { message("Android did not make these settings available"); }
        });
        dialog
                .setNegativeButton("Cancel", null).setPositiveButton(self && !CodeListener.connected() ? "Save rule" : "Hide now and later", (d, w) -> {
                    try {
                        JSONObject r = new JSONObject().put("pkg", pkg).put("channel", only.isChecked() ? channel : "")
                                .put("phrase", input.getText().toString().trim());
                        if (self) r.put("ownSafeOptIn", true);
                        JSONArray rules = NoticeFilter.read(this, "rules");
                        for (int i = 0; i < rules.length(); i++)
                            if (r.toString().equals(rules.getString(i))) { message("Rule already exists"); return; }
                        save(rules.put(r));
                        CodeListener.applyRules();
                        if (self && !CodeListener.connected()) message("Rule saved. Enable notification access to dismiss matching alerts.");
                    } catch (JSONException e) { message("Could not save rule"); }
                }).show();
    }

    private void history() {
        note("Android Accessibility can report toast messages. The last 40 distinct messages stay on this phone and may contain sensitive text. Some Android versions omit messages or report System UI as the sender.");
        button(ToastHistory.connected ? "Toast history on · Accessibility settings" : "Enable RaidPilot toast history in Accessibility",
                () -> startActivity(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS)));
        note("Shizuku can restrict an app’s toast windows. Modern Android may still display system-rendered toasts. Restore changes here before uninstalling RaidPilot.");
        if (!ClipWatch.shizukuRunning()) note("Start Shizuku to change restrictions.");
        else if (!ClipWatch.shizukuAllowed()) button("Allow Shizuku", () -> {
            try { Shizuku.requestPermission(7146); }
            catch (RuntimeException e) { message("Open Shizuku to grant access"); }
        });
        button("Choose a user or system app", this::pick);
        title("Toast restrictions");
        for (String key : NoticeFilter.prefs(this).getAll().keySet()) {
            if (!key.startsWith("toast:")) continue;
            String pkg = key.substring(6);
            button("Restore · " + name(pkg) + "\n" + pkg, () -> change(pkg, true));
        }
        title("Toast history");
        button("Refresh", this::draw);
        JSONArray items = NoticeFilter.read(this, "history");
        if (items.length() == 0) note("No messages captured yet.");
        else button("Clear history", () -> { NoticeFilter.prefs(this).edit().remove("history").apply(); draw(); });
        for (int i = 0; i < items.length(); i++) {
            JSONObject item = items.optJSONObject(i);
            if (item == null) continue;
            String pkg = item.optString("pkg");
            note(name(pkg) + " · " + Ui.ago(item.optLong("time")) + "\n" + item.optString("text"));
            button("Mute app’s toasts", () -> change(pkg, false));
        }
    }

    private void change(String pkg, boolean restore) {
        if (!ClipWatch.shizukuAllowed()) { message("Start Shizuku and grant access first"); draw(); return; }
        new AlertDialog.Builder(this).setTitle(name(pkg)).setMessage(pkg + "\n" + (restore ?
                "Restore the previous toast setting?" : "Restrict all toast windows from this app, including future messages? This setting persists after uninstall and may not affect system-rendered messages."))
                .setNegativeButton("Cancel", null).setPositiveButton(restore ? "Restore" : "Mute app", (d, w) ->
                    Ui.IO.execute(() -> {
                        String status;
                        try { status = ToastControl.change(getApplicationContext(), pkg, restore); }
                        catch (Exception e) { status = "Could not verify the setting. Check Shizuku and use Restore if listed."; }
                        String answer = status;
                        runOnUiThread(() -> { if (!isDestroyed()) { draw(); message(answer); } });
                    })).show();
    }

    private void pick() {
        boolean forToasts = toasts;
        Ui.IO.execute(() -> {
            PackageManager pm = getPackageManager();
            TreeMap<String,String> apps = new TreeMap<>(String.CASE_INSENSITIVE_ORDER);
            if (!forToasts) apps.put("RaidPilot (safe local notifications only)", getPackageName());
            for (ApplicationInfo a : pm.getInstalledApplications(0)) {
                if (a.packageName.equals(getPackageName())) continue;
                String type = (a.flags & ApplicationInfo.FLAG_SYSTEM) != 0 ? "System" : "User";
                apps.put(pm.getApplicationLabel(a) + " · " + type + " · " + a.packageName, a.packageName);
            }
            runOnUiThread(() -> {
                if (isFinishing() || isDestroyed() || toasts != forToasts) return;
                LinearLayout box = Ui.column(this);
                SearchView search = new SearchView(this);
                search.setIconifiedByDefault(false);
                box.addView(search);
                ListView list = new ListView(this);
                ArrayAdapter<String> adapter = new ArrayAdapter<>(this, android.R.layout.simple_list_item_1, new ArrayList<>(apps.keySet()));
                list.setAdapter(adapter);
                box.addView(list);
                search.setOnQueryTextListener(new SearchView.OnQueryTextListener() {
                    public boolean onQueryTextChange(String q) { adapter.getFilter().filter(q); return true; }
                    public boolean onQueryTextSubmit(String q) { return false; }
                });
                AlertDialog dialog = new AlertDialog.Builder(this).setView(box).setNegativeButton("Cancel", null).show();
                list.setOnItemClickListener((p, v, i, id) -> {
                    dialog.dismiss();
                    String pkg = apps.get(adapter.getItem(i));
                    if (forToasts) change(pkg, false); else rule(pkg, null, "");
                });
            });
        });
    }
}
