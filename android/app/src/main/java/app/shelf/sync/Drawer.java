package app.shelf.sync;

import android.annotation.SuppressLint;
import android.content.Intent;
import android.content.res.ColorStateList;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.text.TextUtils;
import android.text.Editable;
import android.text.TextWatcher;
import android.text.InputType;
import android.widget.EditText;
import android.widget.Toast;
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
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.Map;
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
    // A drawer has local presentation states, never a web route or a recording state.
    private DrawerGroups.Group group;
    private boolean catalog, collecting;
    private String query = "";
    private EditText filter;
    private int leftInset,topInset,rightInset,bottomInset;
    private final List<Leaf> leaves = new ArrayList<>();
    private static final class Leaf {
        final String name,key;
        final LinearLayout row;
        Leaf(String name,String key,LinearLayout row){this.name=name;this.key=key;this.row=row;}
        DrawerGroups.Group group(){return DrawerGroups.group(key);}
    }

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
    void insets(int l, int t, int r, int b) {
        leftInset=l;topInset=t;rightInset=r;bottomInset=b;
        applyInsets();
    }
    private int footer;
    private void applyInsets(){pane.setPadding(leftInset,topInset,catalog||group!=null?rightInset:0,footer>0?0:bottomInset);}

    // Content is measured first. Leave the existing bottom bar reachable for a second Back tap.
    @Override protected void onMeasure(int widthSpec, int heightSpec) {
        footer = a.drawerFooter();
        applyInsets();
        if (footer > 0) heightSpec = MeasureSpec.makeMeasureSpec(
                Math.max(0, MeasureSpec.getSize(heightSpec) - footer), MeasureSpec.EXACTLY);
        super.onMeasure(widthSpec, heightSpec);
    }

    boolean isOpen() { return open; }

    void open() {
        if (open) return;
        open = true;
        editing = false; group = null; catalog = false; query = ""; filter = null;
        // A page's keyboard would cover the last entries.
        a.getSystemService(InputMethodManager.class).hideSoftInputFromWindow(getWindowToken(), 0);
        fill();
        int w = width(false);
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

    boolean backToRoot() {
        if (group == null && !catalog && !editing) return false;
        root();
        return true;
    }

    private int width(boolean full){
        int w=getRootView().getWidth();
        if(w<=0)w=a.getResources().getDisplayMetrics().widthPixels;
        return full?w:Math.min(Ui.dp(a,320),w*86/100);
    }

    private void root() {
        group=null; catalog=false; editing=false;query="";
        a.getSystemService(InputMethodManager.class).hideSoftInputFromWindow(getWindowToken(), 0);
        fill(); pane.scrollTo(0,0);
    }

    void close() {
        if (!open) return;
        open = false;
        if(filter!=null && filter.hasFocus())a.getSystemService(InputMethodManager.class).hideSoftInputFromWindow(getWindowToken(),0);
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
        boolean focused=filter!=null && filter.hasFocus();
        int selection=focused?filter.getSelectionStart():0;
        int at = pane.getScrollY();
        fill();
        if(focused && filter!=null){filter.requestFocus();filter.setSelection(Math.max(0,Math.min(selection,filter.length())));}
        pane.post(() -> pane.scrollTo(0, at)); // where the finger is about to be
    }

    /** Everything the menu shows that can change. */
    private String state() {
        StringBuilder s = new StringBuilder(a.base).append(a.signedOut).append(editing).append(a.where()).append(Hub.me(a).optString("user")).append(Hub.me(a).optBoolean("assistant"));
        s.append(Hub.me(a).optBoolean("person")).append(Hub.me(a).optBoolean("clipAllowed"));
        s.append(ClipClient.signedIn(a));
        s.append(DrawerGroups.favorites(a));
        s.append(QrScanner.enabled(a));
        s.append(CryptoTicker.enabled(a));
        s.append(Hub.me(a).optJSONObject("menuMode"));
        for (Hub.Item it : Hub.menu(a)) s.append('\n').append(it.id).append(' ').append(it.name).append(' ').append(it.path).append(' ').append(it.state);
        for (String k : a.windows()) s.append('\n').append(k).append(' ').append(a.name(k));
        for (Prefs.Server v : Prefs.servers(a)) s.append('\n').append(v.id).append(' ').append(v.label());
        return s.toString();
    }

    private void fill() {
        if (group != null || catalog || editing) a.resetExit();
        drawn = state();
        list.removeAllViews();
        leaves.clear();
        filter=null;
        pane.setLayoutParams(new LayoutParams(width(catalog || group!=null),-1));
        applyInsets();
        collecting=true;
        flat();
        collecting=false;
        // The legacy complete list remains reachable via All tools, with its original ordering
        // editor and exact leaf actions. The primary view uses the same generated rows.
        if (catalog && editing) {
            LinearLayout r = row(R.drawable.hub_back,"Back to hubs",null,null);
            list.removeView(r); list.addView(r,1);
            r.setOnClickListener(v->root());
            return;
        }
        list.removeAllViews();
        head();
        if (catalog) showCatalog();
        else if (group != null) showGroup(group);
        else showRoot();
    }

    private void flat() {
        head();
        List<Hub.Item> menu = Hub.menu(a);
        java.util.Set<String> hidden = new java.util.HashSet<>();
        org.json.JSONObject mode = Hub.me(a).optJSONObject("menuMode");
        org.json.JSONArray ids = mode == null ? null : mode.optJSONArray("hidden");
        if (ids != null) for (int i=0; i<ids.length(); i++) hidden.add(ids.optString(i));
        // Reordering must always work on the whole list or it would lose hidden entries.
        if (!editing) menu.removeIf(item -> hidden.contains(item.id));
        boolean hub = !a.base.isEmpty(), in = hub && !a.signedOut;
        boolean owner = !Hub.me(a).optBoolean("person");
        if (!hub) row(R.drawable.hub_link, "Connect to RaidPilot", "do:connect", () -> a.startActivity(new Intent(a, HubActivity.class)));
        if (hub && !in) row(R.drawable.hub_key, "Sign in", "#/home", () -> a.open("#/home", true));
        if (in) {
            row(Go.SEARCH.icon, Go.SEARCH.name, Go.SEARCH.key, a::onSearchRequested);
            page(R.drawable.hub_home, "Dashboard", "#/home");
            if (!hidden.contains("clipboard") && (owner || Hub.me(a).optBoolean("clipAllowed"))) page(R.drawable.hub_clip, "Clipboard", "#/clipboard");
            if (owner && !hidden.contains("assistant") && Hub.me(a).optBoolean("assistant")) page(R.drawable.hub_ai, "Assistant", "#/assistant");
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
        if (!hidden.contains("phone-brightness")) row(R.drawable.ic_brightness, "Smart brightness", "do:brightness", () -> Go.run(a, "do:brightness"));
        if (!hidden.contains("phone-calculator")) row(R.drawable.ic_calculator, "Calculator", "do:calculator", () -> Go.run(a, "do:calculator"));
        if (!hidden.contains("phone-routines")) row(R.drawable.ic_routines, "Phone automations", "do:routines", () -> Go.run(a, "do:routines"));
        if (!hidden.contains("phone-alarms")) row(R.drawable.ic_alarm, "Alarms", "do:alarms", () -> Go.run(a, "do:alarms"));
        if (!hidden.contains("phone-prayer")) row(R.drawable.ic_prayer, "Prayer times & Athan", "do:prayer", () -> Go.run(a, "do:prayer"));
        if (!hidden.contains("phone-qibla")) row(R.drawable.ic_qibla, "Qibla finder", "do:qibla", () -> Go.run(a, "do:qibla"));
        row(R.drawable.ic_bell, "Alerts", "do:alerts", () -> a.startActivity(new Intent(a, AlertsActivity.class)));
        for (Hub.Item it : menu) if (in && it.id.equals("homenet") && owner) row(R.drawable.ic_wake, "Wake a PC", "do:wake", () -> a.startActivity(new Intent(a, WakeActivity.class)));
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
        if(owner) row(R.drawable.ic_key, "Unlock the server", "do:unlock", () -> a.startActivity(new Intent(a, UnlockActivity.class)));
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

        if (in && owner) {
            title("Server");
            page(R.drawable.hub_backup, "Backup & restore", "#/backup");
            page(R.drawable.hub_globe, "Public page", "#/public");
            page(R.drawable.hub_power, "Server", "#/server");
            page(R.drawable.hub_shield, "Firewall", "#/firewall");
            page(R.drawable.hub_logs, "Logs", "#/logs");
            page(R.drawable.hub_guides, "Setup guides", "#/guides");
        }
        if (in) {
            page(R.drawable.hub_settings, "Settings", "#/settings");
            row(R.drawable.hub_out, "Sign out", null, a::confirmSignOut);
        }
        row(R.drawable.ic_sync, "Check for updates", null, a.appUpdate::check);
        row(R.drawable.hub_home, "Default page", null, () -> DrawerGroups.chooseDefault(a));
        row(R.drawable.hub_settings, "Customize bottom menu", null, a::customizeBottomMenu);
        version();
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

    // ---------- presentation ----------

    private boolean current(String key,String name) {
        if(FavoritesPage.KEY.equals(key))return true;
        if(key.equals("#/home") && name.equals("Sign in")) return a.signedOut && !a.base.isEmpty();
        if(key.equals("do:connect"))return a.base.isEmpty();
        // Preserve the old drawer's semantics for stopped apps (their status/page may still open).
        if (key.startsWith("#/") || key.startsWith("app:")) {
            if(a.signedOut || a.base.isEmpty())return false;
            String id=key.substring(key.startsWith("#/")?2:4);
            if(!Hub.capability(a,id))return false;
            if(List.of("server","logs","backup","public","firewall","guides").contains(id))return !Hub.me(a).optBoolean("person");
            if(id.equals("assistant"))return !Hub.me(a).optBoolean("person") && Hub.me(a).optBoolean("assistant");
            if(id.equals("clipboard"))return !Hub.me(a).optBoolean("person") || Hub.me(a).optBoolean("clipAllowed");
            if(List.of("home","search","settings").contains(id))return true;
            return Hub.menu(a).stream().anyMatch(it->it.key().equals(key));
        }
        if(key.equals("do:unlock") && Hub.me(a).optBoolean("person"))return false;
        if(key.equals("do:wake"))return !a.signedOut && !Hub.me(a).optBoolean("person") && Hub.capability(a,"homenet")
                && Hub.menu(a).stream().anyMatch(it->it.id.equals("homenet"));
        if(key.startsWith("do:")||key.startsWith("srv:"))return MenuPins.local(a,key);
        return a.windows().contains(key); // temporary windows are never favorites
    }

    private void attach(LinearLayout parent,Leaf leaf,boolean star) {
        if(leaf.row.getParent()!=null)((android.view.ViewGroup)leaf.row.getParent()).removeView(leaf.row);
        if(star && DrawerGroups.stable(leaf.key) && MenuPins.ready(a,leaf.key) && leaf.row.findViewWithTag("favorite-"+leaf.key)==null) {
            boolean fav=DrawerGroups.favorite(a,leaf.key);
            TextView icon=Ui.text(a,fav?"★":"☆",24,fav?R.color.accent:R.color.dim,true);
            icon.setGravity(Gravity.CENTER);
            icon.setTag("favorite-"+leaf.key);
            icon.setContentDescription((fav?"Remove from favorites: ":"Add to favorites: ")+leaf.name);
            icon.setOnClickListener(v->{
                if(!DrawerGroups.toggle(a,leaf.key)){
                    Toast.makeText(a,"Choose up to "+DrawerGroups.MAX_FAVORITES+" available favorites.",Toast.LENGTH_SHORT).show();return;
                }
                // Stay on the same category and keep its scroll offset.
                int at=pane.getScrollY();
                fill();pane.post(()->pane.scrollTo(0,at));
            });
            leaf.row.addView(icon,new LinearLayout.LayoutParams(Ui.dp(a,48),Ui.dp(a,48)));
        }
        parent.addView(leaf.row,new LinearLayout.LayoutParams(-1,-2));
    }

    private void showRoot() {
        for(Leaf leaf:leaves)if(DrawerGroups.direct(leaf.key,leaf.name))attach(list,leaf,false);
        LinearLayout favPage=row(R.drawable.ic_apps, "Favorites", FavoritesPage.KEY, () -> a.open(FavoritesPage.KEY,true));
        favPage.setTag("drawer-favorites-page");
        favPage.setMinimumHeight(Ui.dp(a,48));
        title("RaidPilot favorites");
        boolean any=false;
        int preview=0;
        for(String k:DrawerGroups.favorites(a)){
            for(Leaf leaf:leaves){
                if(LauncherShortcuts.same(k,leaf.key) && MenuPins.ready(a,leaf.key)){
                    distinguish(leaf);
                    attach(list,leaf,true);any=true;preview++;break;
                }
            }
            if(preview>=DrawerGroups.DRAWER_PREVIEW)break;
        }
        if(DrawerGroups.favorites(a).size()>preview && preview==DrawerGroups.DRAWER_PREVIEW)
            note("Open Favorites to see the full grid.");
        if(!any)note("Tap a star inside a hub to add a favorite.");
        title("Hubs");
        for(DrawerGroups.Group g:DrawerGroups.Group.values()) {
            int n=0;
            for(Leaf leaf:leaves)if(leaf.group()==g && !DrawerGroups.direct(leaf.key,leaf.name))n++;
            if(n==0)continue;
            // Settings is deliberately last; All tools is a searchable compatibility view.
            if(g==DrawerGroups.Group.SETTINGS)catalogRow();
            final int count=n;
            LinearLayout r=row(g.icon,g.label,null,null);
            r.setTag("drawer-group-"+g.name());
            r.setMinimumHeight(Ui.dp(a,52));
            r.setOnClickListener(v->{group=g;catalog=false;query="";fill();pane.scrollTo(0,0);});
            r.setContentDescription(g.label+", "+count+" tools");
            TextView chevron=Ui.text(a,"›",22,R.color.dim,true);
            r.addView(chevron,new LinearLayout.LayoutParams(Ui.dp(a,18),-2));
        }
        if(leaves.stream().noneMatch(l->l.group()==DrawerGroups.Group.SETTINGS && !DrawerGroups.direct(l.key,l.name)))catalogRow();
        version();
    }

    private void catalogRow() {
        LinearLayout r=row(R.drawable.hub_search,"All tools",null,null);
        r.setTag("drawer-all-tools");
        r.setOnClickListener(v->{catalog=true;group=null;query="";fill();pane.scrollTo(0,0);});
    }

    private void categoryHeader(String name,String help) {
        LinearLayout back=row(R.drawable.hub_back,"Back to hubs",null,null);
        back.setOnClickListener(v->root());
        TextView h=Ui.text(a,name,26,R.color.text,true);
        h.setPadding(Ui.dp(a,12),Ui.dp(a,18),Ui.dp(a,12),Ui.dp(a,5));
        h.setTag("drawer-hub-title");
        if(android.os.Build.VERSION.SDK_INT>=28)h.setAccessibilityHeading(true);
        list.addView(h);
        note(help);
    }

    private void showGroup(DrawerGroups.Group g) {
        categoryHeader(g.label,g.detail);
        Map<String,List<Leaf>> sections=new LinkedHashMap<>();
        for(Leaf leaf:leaves){
            if(leaf.group()!=g || DrawerGroups.direct(leaf.key,leaf.name))continue;
            String section=DrawerGroups.section(g,leaf.key);
            sections.computeIfAbsent(section,k->new ArrayList<>()).add(leaf);
        }
        for(Map.Entry<String,List<Leaf>> section:sections.entrySet()){
            title(section.getKey());
            for(Leaf leaf:section.getValue())attachCard(leaf,g);
        }
        if(g==DrawerGroups.Group.SETTINGS && !a.signedOut && !a.base.isEmpty() && !Hub.menu(a).isEmpty()) {
            LinearLayout edit=row(R.drawable.hub_settings,"Edit app order",null,null);
            edit.setOnClickListener(v->{catalog=true;group=null;editing=true;fill();pane.scrollTo(0,0);});
        }
        version();
    }

    // A favorite and its parent category must never share the same visible label.
    private void distinguish(Leaf leaf){
        if(leaf.row.getChildCount()<2 || !(leaf.row.getChildAt(1) instanceof TextView name))return;
        if("#/server".equals(leaf.key))name.setText(R.string.drawer_server_dashboard);
        if("#/settings".equals(leaf.key))name.setText(R.string.drawer_hub_settings);
    }

    /** Full-width in-app hub landing page. A card launches the original native screen or
     * checked WebView leaf; selecting the hub itself never starts a service. */
    private void attachCard(Leaf leaf, DrawerGroups.Group g){
        LinearLayout row=leaf.row;
        if(row.getChildCount()>=2 && row.getChildAt(1) instanceof TextView labelText){
            labelText.setSingleLine(false);
            labelText.setEllipsize(null);
        }
        distinguish(leaf);
        if(g==DrawerGroups.Group.MAPS && row.getChildCount()>=2 && row.getChildAt(1) instanceof TextView name){
            row.removeView(name);
            name.setSingleLine(false);
            LinearLayout label=Ui.column(a);
            label.setPadding(Ui.dp(a,14),Ui.dp(a,12),Ui.dp(a,8),Ui.dp(a,12));
            name.setPadding(0,0,0,0);
            // The title originally occupies a weighted (zero-width) slot in a horizontal row.
            // In the vertical column that same weight applies to height instead, leaving
            // the title invisible and expanding the card. Give both labels their own
            // non-weighted, wrapping parameters with the full available text width.
            label.addView(name,new LinearLayout.LayoutParams(
                    android.view.ViewGroup.LayoutParams.MATCH_PARENT,
                    android.view.ViewGroup.LayoutParams.WRAP_CONTENT));
            String help="do:record".equals(leaf.key) ? "Change recording mode, schedule and frequency on this phone" :
                    "#/timeline".equals(leaf.key) ? "Review location history and earlier trips" :
                    "Browse and navigate to saved places";
            TextView description=Ui.text(a,help,13,R.color.dim,false);
            description.setPadding(0,Ui.dp(a,4),0,0);
            label.addView(description,new LinearLayout.LayoutParams(
                    android.view.ViewGroup.LayoutParams.MATCH_PARENT,
                    android.view.ViewGroup.LayoutParams.WRAP_CONTENT));
            row.addView(label,1,new LinearLayout.LayoutParams(0,-2,1));
        }
        row.setMinimumHeight(Ui.dp(a,64));
        row.setBackground(new RippleDrawable(ColorStateList.valueOf(0x22FFFFFF),
                Ui.rounded(a,row.isSelected()?R.color.picked:R.color.panel,R.color.line,10),null));
        attach(list,leaf,true);
        LinearLayout.LayoutParams lp=(LinearLayout.LayoutParams)row.getLayoutParams();
        lp.setMargins(Ui.dp(a,8),Ui.dp(a,3),Ui.dp(a,8),Ui.dp(a,3));
        row.setLayoutParams(lp);
    }

    private void showCatalog() {
        categoryHeader("All tools","Find a tool by name or hub. The existing Search everything still searches your hub.");
        filter=Ui.input(a,"Find a tool…",InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        filter.setTag("drawer-find-tool");
        filter.setText(query);
        list.addView(filter);
        LinearLayout results=Ui.column(a);
        list.addView(results,new LinearLayout.LayoutParams(-1,-2));
        renderResults(results);
        filter.addTextChangedListener(new TextWatcher(){
            public void beforeTextChanged(CharSequence s,int start,int count,int after){}
            public void onTextChanged(CharSequence s,int start,int before,int count){query=s.toString();renderResults(results);}
            public void afterTextChanged(Editable e){}
        });
        if(!a.signedOut && !a.base.isEmpty() && !Hub.menu(a).isEmpty()) {
            LinearLayout edit=row(R.drawable.hub_settings,"Edit app order",null,null);
            edit.setOnClickListener(v->{editing=true;fill();});
        }
        version();
    }

    private void renderResults(LinearLayout results){
        results.removeAllViews();
        int n=0;
        for(Leaf leaf:leaves){
            if(!DrawerGroups.matches(leaf.name,leaf.key,leaf.group(),query))continue;
            // Catalog rerenders while typing: use the old row/listener, never duplicate stars.
            attach(results,leaf,true);
            n++;
        }
        if(n==0){
            TextView empty=Ui.text(a,"No matching tools",14,R.color.dim,false);
            empty.setPadding(Ui.dp(a,12),Ui.dp(a,16),0,0);results.addView(empty);
        }
    }

    private void version(){
        TextView v=Ui.text(a,"RaidPilot app "+a.version(),12,R.color.dim,false);
        v.setPadding(Ui.dp(a,12),Ui.dp(a,14),0,0);
        list.addView(v);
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
        if (tap != null) r.setOnClickListener(v -> {
            // Guard stale menu entries after capability changes; actions still use their existing dispatcher.
            if (key != null && !current(key,name)) { refresh(); MenuPins.unavailable(a); return; }
            close(); tap.run();
        });
        if (tap != null && key != null && !(key.equals("#/home") && a.signedOut))
            r.setOnLongClickListener(v -> MenuPins.ask(a,key,name,icon));
        list.addView(r, new LinearLayout.LayoutParams(-1, -2));
        if(collecting && tap != null){
            if(key!=null)r.setTag("drawer-leaf-"+key);
            leaves.add(new Leaf(name,key,r));
        }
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
