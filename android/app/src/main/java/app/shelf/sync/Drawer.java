package app.shelf.sync;

import android.annotation.SuppressLint;
import android.content.Intent;
import android.content.res.ColorStateList;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewConfiguration;
import android.view.inputmethod.InputMethodManager;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.PopupMenu;
import android.widget.ScrollView;
import android.widget.TextView;

import java.util.Collections;
import java.util.List;

/** The menu at the left: the hub's own menu, in its order, and what this phone does for the hub. */
@SuppressLint("ViewConstructor")
final class Drawer extends FrameLayout {
    private final BrowseActivity a;
    private final View shade;
    private final ScrollView pane;
    private final LinearLayout list;
    private boolean open, editing, touched, stale;
    private String drawn = "";
    private float downX, downY;
    private boolean sliding;

    Drawer(BrowseActivity a) {
        super(a);
        this.a = a;
        shade = new View(a);
        shade.setBackgroundColor(0x99000000);
        shade.setContentDescription("Close the menu");
        shade.setOnClickListener(v -> close());
        addView(shade, new LayoutParams(-1, -1));
        pane = new ScrollView(a);
        pane.setBackgroundColor(a.getColor(R.color.pane));
        pane.setClickable(true);
        pane.setElevation(Ui.dp(a, 8));
        list = Ui.column(a);
        list.setPadding(Ui.dp(a, 6), Ui.dp(a, 4), Ui.dp(a, 6), Ui.dp(a, 12));
        pane.addView(list);
        addView(pane, new LayoutParams(1, -1));
        setVisibility(GONE);
    }

    /** Keeps the menu clear of the status bar, the camera cutout and the navigation bar. */
    void insets(int l, int t, int b) { pane.setPadding(l, t, 0, b); }

    boolean isOpen() { return open; }

    void open() {
        if (open) return;
        open = true;
        editing = false;
        // A page's keyboard would cover the last entries.
        a.getSystemService(InputMethodManager.class).hideSoftInputFromWindow(getWindowToken(), 0);
        fill();
        int w = Math.min(Ui.dp(a, 320), getRootView().getWidth() * 86 / 100);
        pane.setLayoutParams(new LayoutParams(w, -1));
        setVisibility(VISIBLE);
        pane.setTranslationX(-w);
        shade.setAlpha(0);
        pane.animate().translationX(0).setDuration(180).withEndAction(null);
        shade.animate().alpha(1).setDuration(180);
        pane.scrollTo(0, 0);
        pane.requestFocus();
        a.menuShown(true);
    }

    void close() {
        if (!open) return;
        open = false;
        a.menuShown(false);
        pane.animate().translationX(-pane.getWidth()).setDuration(150).withEndAction(() -> { if (!open) setVisibility(GONE); });
        shade.animate().alpha(0).setDuration(150);
    }

    /** Redrawing takes the line away from under a finger, and its tap is lost: that waits until the finger is gone. */
    @Override
    public boolean dispatchTouchEvent(MotionEvent e) {
        int act = e.getActionMasked();
        if (act == MotionEvent.ACTION_DOWN) touched = true;
        boolean out = super.dispatchTouchEvent(e);
        if (act == MotionEvent.ACTION_UP || act == MotionEvent.ACTION_CANCEL) postDelayed(() -> { // after the tap itself
            touched = false;
            if (stale) refresh();
        }, 100);
        return out;
    }

    /** Sliding the menu to the left closes it. */
    @Override
    public boolean onInterceptTouchEvent(MotionEvent e) {
        if (e.getActionMasked() == MotionEvent.ACTION_DOWN) { downX = e.getX(); downY = e.getY(); sliding = false; }
        else if (e.getActionMasked() == MotionEvent.ACTION_MOVE) {
            float dx = e.getX() - downX;
            if (dx < -ViewConfiguration.get(a).getScaledTouchSlop() && -dx > 2 * Math.abs(e.getY() - downY)) sliding = true;
        }
        return sliding;
    }

    @SuppressLint("ClickableViewAccessibility")
    @Override
    public boolean onTouchEvent(MotionEvent e) {
        if (!sliding) return super.onTouchEvent(e);
        float dx = Math.min(0, e.getX() - downX);
        int act = e.getActionMasked();
        if (act == MotionEvent.ACTION_MOVE) pane.setTranslationX(dx);
        else if (act == MotionEvent.ACTION_UP || act == MotionEvent.ACTION_CANCEL) {
            sliding = false;
            if (act == MotionEvent.ACTION_UP && -dx > pane.getWidth() / 4f) close(); else pane.animate().translationX(0).setDuration(120);
        }
        return true;
    }

    // ---------- what's in it ----------

    /** Draws the menu again, when it's showing and something in it has changed. */
    void refresh() {
        stale = open && touched;
        if (!open || touched || drawn.equals(state())) return;
        int at = pane.getScrollY();
        fill();
        pane.post(() -> pane.scrollTo(0, at)); // where the finger is about to be
    }

    /** Everything the menu shows that can change. */
    private String state() {
        StringBuilder s = new StringBuilder(a.base).append(a.signedOut).append(editing).append(a.where()).append(Hub.me(a).optString("user")).append(Hub.me(a).optBoolean("assistant"));
        s.append(QrScanner.enabled(a));
        s.append(CryptoTicker.enabled(a));
        s.append(Hub.me(a).optJSONObject("menuMode"));
        for (Hub.Item it : Hub.menu(a)) s.append('\n').append(it.id).append(' ').append(it.name).append(' ').append(it.path).append(' ').append(it.state);
        for (String k : a.windows()) s.append('\n').append(k).append(' ').append(a.name(k));
        for (Prefs.Server v : Prefs.servers(a)) s.append('\n').append(v.id).append(' ').append(v.label());
        return s.toString();
    }

    private void fill() {
        drawn = state();
        list.removeAllViews();
        head();
        List<Hub.Item> menu = Hub.menu(a);
        java.util.Set<String> hidden = new java.util.HashSet<>();
        org.json.JSONObject mode = Hub.me(a).optJSONObject("menuMode");
        org.json.JSONArray ids = mode == null ? null : mode.optJSONArray("hidden");
        if (ids != null) for (int i=0; i<ids.length(); i++) hidden.add(ids.optString(i));
        // Reordering must always work on the whole list or it would lose hidden entries.
        if (!editing) menu.removeIf(item -> hidden.contains(item.id));
        boolean hub = !a.base.isEmpty(), in = hub && !a.signedOut;
        if (!hub) row(R.drawable.hub_link, "Connect to RaidPilot", "do:connect", () -> a.startActivity(new Intent(a, HubActivity.class)));
        if (hub && !in) row(R.drawable.hub_key, "Sign in", "#/home", () -> a.open("#/home", true));
        if (in) {
            row(Go.SEARCH.icon, Go.SEARCH.name, Go.SEARCH.key, a::onSearchRequested);
            page(R.drawable.hub_home, "Dashboard", "#/home");
            if (!hidden.contains("clipboard")) page(R.drawable.hub_clip, "Clipboard", "#/clipboard");
            if (!hidden.contains("assistant") && Hub.me(a).optBoolean("assistant")) page(R.drawable.hub_ai, "Assistant", "#/assistant");
            if (!menu.isEmpty()) {
                LinearLayout h = title("Apps");
                TextView edit = Ui.text(a, editing ? "Done" : "Edit order", 13, R.color.accent, false);
                edit.setPadding(Ui.dp(a, 12), Ui.dp(a, 10), Ui.dp(a, 12), Ui.dp(a, 6));
                edit.setOnClickListener(v -> { editing = !editing; fill(); });
                h.addView(edit);
            }
            for (int i = 0; i < menu.size(); i++) app(menu, i);
            if (editing) note("The order is saved on the hub, for every device.");
        }

        title("This phone");
        if (!hidden.contains("phone-ticker")) {
            if (CryptoTicker.enabled(a)) row(R.drawable.ic_market, "Crypto ticker", "do:ticker", () -> a.startActivity(new Intent(a, TickerActivity.class)));
            else row(R.drawable.hub_settings, "Crypto ticker settings", "do:ticker-settings", () -> a.startActivity(new Intent(a, TickerActivity.class)));
        }
        if (!hidden.contains("phone-qr") && QrScanner.enabled(a)) row(Go.QR.icon, Go.QR.name, "do:qr", () -> a.startActivity(new Intent(a, QrScanner.class)));
        if (!hidden.contains("phone-qr")) row(R.drawable.hub_settings, "QR Scanner settings", "do:qr-settings", () -> QrScanner.settings(a));
        title("Tools");
        row(R.drawable.hub_settings, "Button Actions", "do:buttons", () -> Go.run(a, "do:buttons"));
        if (!hidden.contains("phone-calculator")) row(R.drawable.ic_calculator, "Calculator", "do:calculator", () -> Go.run(a, "do:calculator"));
        if (!hidden.contains("phone-routines")) row(R.drawable.ic_routines, "Phone automations", "do:routines", () -> Go.run(a, "do:routines"));
        if (!hidden.contains("phone-alarms")) row(R.drawable.ic_alarm, "Alarms", "do:alarms", () -> Go.run(a, "do:alarms"));
        if (!hidden.contains("phone-prayer")) row(R.drawable.ic_prayer, "Prayer times & Athan", "do:prayer", () -> Go.run(a, "do:prayer"));
        if (!hidden.contains("phone-qibla")) row(R.drawable.ic_qibla, "Qibla finder", "do:qibla", () -> Go.run(a, "do:qibla"));
        row(R.drawable.ic_bell, "Alerts", "do:alerts", () -> a.startActivity(new Intent(a, AlertsActivity.class)));
        for (Hub.Item it : menu) if (in && it.id.equals("homenet")) row(R.drawable.ic_wake, "Wake a PC", "do:wake", () -> a.startActivity(new Intent(a, WakeActivity.class)));
        if (!hidden.contains("phone-sync")) row(R.drawable.ic_sync, "Sync folders", "do:folders", () -> a.startActivity(new Intent(a, Prefs.configured(a) ? MainActivity.class : LoginActivity.class)));
        if (!hidden.contains("phone-clip")) row(R.drawable.ic_clip, "Clipboard sync", "do:clip", () -> a.startActivity(new Intent(a, ClipActivity.class)));
        row(R.drawable.hub_key, "Pair phone", "do:pair", () -> a.startActivity(new Intent(a, PhonePairActivity.class)));
        if (!hidden.contains("phone-settings")) row(R.drawable.ic_sync, "Sync phone settings", "do:settings", () -> PhoneSync.show(a));
        if (!hidden.contains("phone-sms")) row(R.drawable.ic_code, "SMS Sync settings", "do:sms", () -> a.startActivity(new Intent(a, SmsSettings.class)));
        if (!hidden.contains("phone-notices")) row(R.drawable.ic_bell, "Notifications & toasts", "do:notices", () -> a.startActivity(new Intent(a, NoticeActivity.class)));
        if (!hidden.contains("phone-codes")) row(R.drawable.ic_code, "One-time codes", "do:codes", () -> a.startActivity(new Intent(a, CodesActivity.class)));
        if (!hidden.contains("phone-battery")) row(R.drawable.ic_battery, "Battery monitor", "do:battery", () -> a.startActivity(new Intent(a, BatteryActivity.class)));
        if (!hidden.contains("phone-awake")) row(R.drawable.ic_awake, "Keep apps awake", "do:awake", () -> a.startActivity(new Intent(a, AwakeActivity.class)));
        if (!hidden.contains("phone-apps")) row(R.drawable.ic_apps, "Phone apps", "do:apps", () -> a.startActivity(new Intent(a, AppsActivity.class)));
        if (!hidden.contains("phone-timeline")) row(R.drawable.hub_timeline, "Timeline recording", "do:record", () -> a.startActivity(new Intent(a, TimelineActivity.class)));
        if (!hidden.contains("phone-cast")) row(R.drawable.ic_cast, "Play on a TV", "do:tv", () -> a.tv.pick());
        row(R.drawable.ic_key, "Unlock the server", "do:unlock", () -> a.startActivity(new Intent(a, UnlockActivity.class)));
        if (!hidden.contains("phone-privacy")) row(R.drawable.ic_eye, "Privacy check", "do:privacy", () -> a.startActivity(new Intent(a, PrivacyActivity.class)));
        if (!hidden.contains("phone-malware")) row(R.drawable.ic_shield, "Malware check", "do:malware", () -> a.startActivity(new Intent(a, MalwareActivity.class)));
        row(R.drawable.ic_trouble, "Troubleshooter", "do:trouble", () -> a.startActivity(new Intent(a, TroubleActivity.class)));
        if (!hidden.contains("phone-widgets")) row(R.drawable.ic_widgets, "Widgets and shortcuts", "do:widgets", () -> a.startActivity(new Intent(a, AddActivity.class)));

        boolean first = true;
        for (String k : a.windows()) {
            if (first) title("Open windows");
            first = false;
            row(R.drawable.hub_link, a.name(k), k, () -> a.open(k, true));
        }

        // The visible top-level Shelf app is the single Shelf entrance. A separately configured
        // server can use another hostname, so URL comparison alone cannot deduplicate this drawer.
        // Preserve the standalone fallback if no top-level Shelf entry is available, and never
        // remove saved connections, sync folders, or existing launcher shortcuts.
        boolean shelfAtTop = in && !hidden.contains("shelf") &&
                menu.stream().anyMatch(item -> "shelf".equals(item.id));
        if (!shelfAtTop) {
            first = true;
            for (Prefs.Server s : Prefs.servers(a)) {
                if (Hub.isHubShelf(a, s)) continue;
                if (first) title("Shelf servers");
                first = false;
                row(R.drawable.hub_shelf, s.label(), "srv:" + s.id, () -> a.open("srv:" + s.id, true));
            }
        }

        if (in) {
            title("Server");
            page(R.drawable.hub_backup, "Backup & restore", "#/backup");
            page(R.drawable.hub_globe, "Public page", "#/public");
            page(R.drawable.hub_power, "Server", "#/server");
            page(R.drawable.hub_shield, "Firewall", "#/firewall");
            page(R.drawable.hub_logs, "Logs", "#/logs");
            page(R.drawable.hub_guides, "Setup guides", "#/guides");
            page(R.drawable.hub_settings, "Settings", "#/settings");
            row(R.drawable.hub_out, "Sign out", null, a::confirmSignOut);
        }
        row(R.drawable.ic_sync, "Check for updates", null, a.appUpdate::check);
        row(R.drawable.hub_settings, "Customize bottom menu", null, a::customizeBottomMenu);
        TextView v = Ui.text(a, "RaidPilot app " + a.version(), 12, R.color.dim, false);
        v.setPadding(Ui.dp(a, 12), Ui.dp(a, 14), 0, 0);
        list.addView(v);
    }

    /** Whose hub, at which address; tapping it changes the address. */
    private void head() {
        LinearLayout h = Ui.row(a);
        h.setPadding(Ui.dp(a, 10), Ui.dp(a, 10), Ui.dp(a, 10), Ui.dp(a, 10));
        ImageView logo = new ImageView(a);
        logo.setImageResource(R.drawable.ic_launcher_fg);
        GradientDrawable g = new GradientDrawable(GradientDrawable.Orientation.TL_BR, new int[]{a.getColor(R.color.red), a.getColor(R.color.orange)});
        g.setCornerRadius(Ui.dp(a, 7));
        logo.setBackground(g);
        logo.setScaleType(ImageView.ScaleType.CENTER_CROP);
        h.addView(logo, new LinearLayout.LayoutParams(Ui.dp(a, 32), Ui.dp(a, 32)));
        LinearLayout t = Ui.column(a);
        t.setPadding(Ui.dp(a, 12), 0, 0, 0);
        String user = a.signedOut ? "" : Hub.me(a).optString("user");
        t.addView(one(Ui.text(a, "RaidPilot", 16, R.color.text, true)));
        if (!a.base.isEmpty()) t.addView(one(Ui.text(a, (user.isEmpty() ? "" : user + " at ") + a.base.replaceFirst("^https?://", "") + "  ▾", 12, R.color.dim, false)));
        h.addView(t, new LinearLayout.LayoutParams(0, -2, 1));
        if (!a.base.isEmpty()) {
            h.setBackground(new RippleDrawable(ColorStateList.valueOf(0x22FFFFFF), null, Ui.rounded(a, R.color.panel, 0, 6)));
            h.setOnClickListener(this::addresses);
        }
        list.addView(h);
    }

    private void addresses(View at) {
        PopupMenu m = new PopupMenu(a, at);
        List<String> all = Hub.addresses(a);
        for (int i = 0; i < all.size(); i++) m.getMenu().add(1, 100 + i, i, all.get(i)).setChecked(all.get(i).equals(a.base));
        m.getMenu().setGroupCheckable(1, true, true);
        m.getMenu().add(2, 1, 50, "Change the hub's addresses…");
        m.setOnMenuItemClickListener(x -> {
            if (x.getItemId() == 1) a.startActivity(new Intent(a, HubActivity.class));
            else if (!all.get(x.getItemId() - 100).equals(a.base)) { close(); a.useAddress(all.get(x.getItemId() - 100)); }
            return true;
        });
        m.show();
    }

    private void app(List<Hub.Item> menu, int i) {
        Hub.Item it = menu.get(i);
        LinearLayout r = row(Hub.icon(a, it.id), it.name, it.key(), editing ? null : () -> { if (Go.ownScreen(a, it.id)) Go.run(a, "do:places"); else a.open(it.key(), true); });
        if (!editing) {
            if (it.path.isEmpty()) return; // a page of the hub itself: always there
            View dot = new View(a);
            boolean up = it.state.equals("running");
            dot.setBackground(Ui.rounded(a, up ? R.color.ok : it.state.isEmpty() || it.state.equals("starting") ? R.color.dim : R.color.danger, 0, 4));
            dot.setContentDescription(it.state);
            r.addView(dot, new LinearLayout.LayoutParams(Ui.dp(a, 7), Ui.dp(a, 7)));
            return;
        }
        r.addView(move(menu, i, -1));
        r.addView(move(menu, i, 1));
    }

    private View move(List<Hub.Item> menu, int i, int by) {
        ImageView b = new ImageView(a);
        b.setImageResource(by < 0 ? R.drawable.hub_up : R.drawable.hub_down);
        b.setPadding(Ui.dp(a, 12), Ui.dp(a, 12), Ui.dp(a, 12), Ui.dp(a, 12));
        b.setMinimumWidth(Ui.dp(a, 48));
        b.setContentDescription("Move " + menu.get(i).name + (by < 0 ? " up" : " down"));
        boolean can = i + by >= 0 && i + by < menu.size();
        b.setAlpha(can ? 1f : .3f);
        b.setLayoutParams(new LinearLayout.LayoutParams(Ui.dp(a, 46), Ui.dp(a, 46)));
        if (can) b.setOnClickListener(v -> { Collections.swap(menu, i, i + by); a.saveOrder(menu); });
        return b;
    }

    // ---------- lines ----------

    private void page(int icon, String name, String key) { row(icon, name, key, () -> a.open(key, true)); }

    private LinearLayout row(int icon, String name, String key, Runnable tap) {
        LinearLayout r = Ui.row(a);
        r.setMinimumHeight(Ui.dp(a, 46));
        r.setPadding(Ui.dp(a, 12), 0, Ui.dp(a, 12), 0);
        ImageView ic = new ImageView(a);
        ic.setImageResource(icon);
        boolean here = key != null && key.equals(a.where());
        if (!BrandIcons.isLogo(icon)) ic.setColorFilter(a.getColor(here ? R.color.accent : R.color.text));
        r.addView(ic, new LinearLayout.LayoutParams(Ui.dp(a, 21), Ui.dp(a, 21)));
        TextView t = one(Ui.text(a, name, 15, R.color.text, here));
        t.setPadding(Ui.dp(a, 14), 0, Ui.dp(a, 8), 0);
        r.addView(t, new LinearLayout.LayoutParams(0, -2, 1));
        r.setBackground(new RippleDrawable(ColorStateList.valueOf(0x22FFFFFF), here ? Ui.rounded(a, R.color.picked, 0, 6) : null, Ui.rounded(a, R.color.panel, 0, 6)));
        r.setSelected(here);
        if (tap != null) r.setOnClickListener(v -> { close(); tap.run(); });
        if (tap != null && key != null && !(key.equals("#/home") && a.signedOut))
            r.setOnLongClickListener(v -> MenuPins.ask(a,key,name,icon));
        list.addView(r, new LinearLayout.LayoutParams(-1, -2));
        return r;
    }

    private LinearLayout title(String s) {
        LinearLayout r = Ui.row(a);
        r.setGravity(Gravity.BOTTOM);
        TextView t = Ui.text(a, s, 13, R.color.dim, true);
        t.setPadding(Ui.dp(a, 12), Ui.dp(a, 14), 0, Ui.dp(a, 6));
        if (android.os.Build.VERSION.SDK_INT >= 28) t.setAccessibilityHeading(true);
        r.addView(t, new LinearLayout.LayoutParams(0, -2, 1));
        list.addView(r);
        return r;
    }

    private void note(String s) {
        TextView t = Ui.text(a, s, 12, R.color.dim, false);
        t.setPadding(Ui.dp(a, 12), Ui.dp(a, 6), Ui.dp(a, 12), 0);
        list.addView(t);
    }

    private static TextView one(TextView t) {
        t.setSingleLine(true);
        t.setEllipsize(TextUtils.TruncateAt.END);
        return t;
    }
}
