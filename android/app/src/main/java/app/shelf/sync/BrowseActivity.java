package app.shelf.sync;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Insets;
import android.graphics.drawable.RippleDrawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.inputmethod.InputMethodManager;
import android.webkit.CookieManager;
import android.webkit.MimeTypeMap;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebView;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.PopupMenu;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * The RaidPilot app: the hub's menu at the left, and its pages and apps as sections that stay as
 * they are while you use another. The hub's own pages share one web view; every app has its own.
 *
 * The web views sign in to the hub the way any browser does, on its sign-in page. The phone's
 * own sign-in (the token for clipboard sync) is never used for that and never given to a page.
 *
 * The class keeps the name it had in Shelf: icons already on the home screen point at it.
 */
public class BrowseActivity extends Activity implements TvManager.Listener {
    private static final int PICK_FILES = 2;
    final RaidPilotUpdate appUpdate = new RaidPilotUpdate(this);

    String base = "";    // the hub's address in use; empty: only Shelf servers are set up
    boolean signedOut;   // the hub's sign-in page is showing
    TvPanel tv;
    WebAsks asks;

    private final Map<String, HubWeb> webs = new LinkedHashMap<>();
    /** Sections to open again when they're next looked at: key -> address and title. */
    private final Map<String, String[]> kept = new HashMap<>();
    private final List<String> stack = new ArrayList<>(); // where Back goes: the sections before this one
    private final Set<String> dead = new HashSet<>();     // addresses that didn't answer since the app started
    private final Handler ui = new Handler(Looper.getMainLooper());
    private String cur = "";    // the web view that's showing
    private String wanted;      // the section to go to once signed in
    private String later;       // the app a shortcut asked for, before the hub's menu was here
    private int windows;
    private long lastGone;
    private boolean front; // the app is what's on the screen

    private FrameLayout root, pages;
    private LinearLayout content;
    private ScrollView trouble; // says why a page didn't open, and what to do
    private Drawer drawer;
    private FavoritesPage favorites;
    private boolean favoritesRoot;
    private BottomMenu bottomMenu;
    private TextView title;
    private ImageView searchBtn, castBtn, powerBtn, panicBtn, puller;
    private ProgressBar progress;
    private View fullscreen;
    private WebChromeClient.CustomViewCallback fullscreenDone;
    private ValueCallback<Uri[]> fileCallback;

    /** Opens the app at a section: a hub page (#/settings), an app (app:shelf) or a Shelf server (srv:2). */
    /** A page of the hub, perhaps one below it: #/documents/scan. */
    static final String PAGE = "#/[a-z]{1,30}(/[a-z0-9]{1,40})?";

    static Intent at(Context c, String key) {
        return new Intent(c, BrowseActivity.class).setAction(Intent.ACTION_VIEW).putExtra("go", key)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP);
    }

    static void showDrawer(Context c) {
        c.startActivity(at(c, "").setAction("app.shelf.sync.SHOW_DRAWER"));
    }

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        if (RetiredPartScan.intent(this,getIntent())) { RetiredPartScan.tell(this); finish(); return; }
        Hub.used(this, null); // Publish local shortcuts even before phone pairing.
        if (ClipClient.signedIn(this) && ClipClient.on(this)) ClipService.sync(this); // clipboard sync, if set up
        List<String> all = Hub.addresses(this);
        if (all.isEmpty() && !Prefs.configured(this)) {
            startActivity(new Intent(this, HubActivity.class));
            finish();
            return;
        }
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED)
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 1);
        Scheduler.recover(getApplicationContext());
        CookieManager cookies = CookieManager.getInstance();
        cookies.setAcceptCookie(true);
        // Shelf 1.x gave its pages the phone's Shelf token as a cookie. Behind the hub the pages have
        // a sign-in of their own now, so none of the phone's stays with them.
        for (String u : all) cookies.setCookie(u, "shelf=; Max-Age=0; path=/");
        asks = new WebAsks(this);
        tv = new TvPanel(this, this::castChanged);
        build();
        if (Build.VERSION.SDK_INT >= 33) {
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                    android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT, this::onBackPressed);
        }

        base = all.isEmpty() ? "" : all.get(0);
        // Only a normal launcher start changes the root. Explicit destinations win.
        Intent start=getIntent();
        favoritesRoot=b!=null ? b.getBoolean("favoritesRoot") : ordinaryLauncher(start) && DrawerGroups.favoritesFirst(this);
        String first = home();
        if (b != null && b.containsKey("keys")) {
            String was = b.getString("base", "");
            if (was.isEmpty() ? all.isEmpty() : all.contains(was)) {
                base = was;
                first = b.getString("cur", first);
                stack.addAll(b.getStringArrayList("stack"));
                stack.removeIf(RetiredPartScan::key);
                List<String> k = b.getStringArrayList("keys"), u = b.getStringArrayList("urls"), t = b.getStringArrayList("names");
                for (int i = 0; i < k.size(); i++) if(!RetiredPartScan.key(k.get(i)) && !RetiredPartScan.payload(this,u.get(i))) kept.put(k.get(i), new String[]{u.get(i), t.get(i)});
                windows = b.getInt("windows");
            }
        }
        if (b != null || !handle(getIntent())) open(known(first) ? first : home(), false);
    }

    @Override
    protected void onSaveInstanceState(Bundle b) {
        super.onSaveInstanceState(b);
        if (root == null) return;
        ArrayList<String> k = new ArrayList<>(), u = new ArrayList<>(), t = new ArrayList<>();
        for (Map.Entry<String, String[]> e : kept.entrySet()) if (!webs.containsKey(e.getKey())) { k.add(e.getKey()); u.add(e.getValue()[0]); t.add(e.getValue()[1]); }
        for (HubWeb w : webs.values()) if (!w.at().isEmpty() && !isSignIn(w.at())) { k.add(w.key); u.add(w.at()); t.add(name(w.key)); }
        b.putStringArrayList("keys", k);
        b.putStringArrayList("urls", u);
        b.putStringArrayList("names", t);
        b.putStringArrayList("stack", new ArrayList<>(stack));
        b.putString("base", base);
        b.putString("cur", where());
        b.putInt("windows", windows);
        b.putBoolean("favoritesRoot",favoritesRoot);
    }

    // A launcher icon start is different from a deep link, a pinned tool or a resume from Recents.
    private static boolean ordinaryLauncher(Intent i) {
        return i!=null && Intent.ACTION_MAIN.equals(i.getAction()) && i.hasCategory(Intent.CATEGORY_LAUNCHER)
            && i.getData()==null && !i.hasExtra("go") && !i.hasExtra(MenuPins.EXTRA)
            && !i.hasExtra(LauncherShortcuts.EXTRA) && !i.hasExtra("isolate") && !i.hasExtra("tv");
    }

    @Override
    protected void onNewIntent(Intent i) {
        resetExit();
        super.onNewIntent(i);
        setIntent(i);
        if (root == null) return;
        if (ordinaryLauncher(i)) {
            ++menuRequest; // cancel a pending verified-menu request from a different launch
            wanted=later=null;
            favoritesRoot=DrawerGroups.favoritesFirst(this);
            stack.clear();
            drawer.close();
            open(home(),false);
        } else handle(i);
    }

    /** What the app was opened for: a shortcut's section, or a link for the isolated browser. */
    private int menuRequest;
    private boolean handle(Intent i) {
        int request=++menuRequest;
        if (RetiredPartScan.intent(this,i)) { RetiredPartScan.tell(this); return true; }
        // Data intents cannot select a shortcut, isolated URL or another extra.
        if (i.getData() != null) {
            String target = AppLinkActivity.target(i, base);
            if (target == null) {
                Toast.makeText(this, "Link unavailable for this hub", Toast.LENGTH_SHORT).show();
                return false;
            }
            wanted = later = null;
            // The hub checks its own session, then resumes this validated relative
            // destination through its normal login. Never accept an inbound next.
            hubAt(base + AppLinkActivity.signInPath(base) + "?next=" + Uri.encode(target));
            return true;
        }
        if ("app.shelf.sync.SHOW_DRAWER".equals(i.getAction())) {
            if (cur.isEmpty()) open(home(),false);
            drawer.open();
            return true;
        }
        String menu;
        try { menu=i.getStringExtra(MenuPins.EXTRA); } catch (RuntimeException bad) { return false; }
        if (menu!=null) {
            if (cur.isEmpty()) open(home(),false);
            if (menu.equals("do:qr-settings") || menu.equals("do:settings")) {
                if (!MenuPins.local(this,menu)) MenuPins.unavailable(this);
                else if (menu.equals("do:qr-settings")) QrScanner.settings(this);
                else PhoneSync.show(this);
                return true;
            }
            if (!MenuPins.remote(menu) || base.isEmpty() || signedOut) { MenuPins.unavailable(this); return true; }
            String origin=base, previous=where();
            Ui.IO.execute(()->{
                try {
                    org.json.JSONObject me=Hub.call(origin,"GET","/api/me",null);
                    runOnUiThread(()->{
                        if (request!=menuRequest || isFinishing() || isDestroyed() || signedOut || !origin.equals(base) || !previous.equals(where())) return;
                        openVerifiedMenu(menu,me);
                    });
                } catch (Exception unavailable) {
                    runOnUiThread(()->{ if(request==menuRequest && !isDestroyed()) MenuPins.unavailable(this); });
                }
            });
            return true;
        }
        String go, link;
        try { go = i.getStringExtra("go"); link = i.getStringExtra("isolate"); } catch (Exception e) { return false; } // another app's odd extras
        if (link != null && link.matches("(?i)https?://.*") && !base.isEmpty()) {
            // The hub's page shows the link and asks before anything opens.
            hubAt(base + "/open#" + Uri.encode(link));
            return true;
        }
        if (go == null) return false;
        if (i.getBooleanExtra("tv", false)) {
            if (cur.isEmpty()) open(home(), false);
            ui.post(() -> tv.pick());
            return true;
        }
        String key = go;
        for (Prefs.Server s : Prefs.servers(this)) if (go.equals("srv:" + s.id) && Hub.isHubShelf(this, s)) key = "app:shelf";
        if (!known(key)) {
            // A shortcut to an app, but signed out, so there's no menu: it opens after the sign-in.
            if (!base.isEmpty() && Hub.menu(this).isEmpty() && key.matches("app:[a-z0-9_-]{1,40}")) later = key;
            else if (key.startsWith("app:")) Toast.makeText(this, "That app isn't in the hub's menu now", Toast.LENGTH_LONG).show();
            return false;
        }
        open(key, !cur.isEmpty());
        return true;
    }

    // Resolve only with a complete authenticated menu. Device actions still need a separate tap.
    void openVerifiedMenu(String menu,org.json.JSONObject me) {
        if (RetiredPartScan.key(menu)) { RetiredPartScan.tell(this); return; }
        if (signedOut || !MenuPins.remote(menu) || me.optJSONArray("menu")==null || me.optJSONArray("apps")==null || me.optString("session").isEmpty()
                || !Hub.saveMe(this,me) || !MenuPins.allowed(this,menu)) { MenuPins.unavailable(this); return; }
        if (menu.equals("do:wake")) startActivity(new Intent(this,WakeActivity.class).putExtra("confirmWake",true));
        else if (menu.equals("do:scan")) open("#/documents/scan",true);
        else if (menu.equals("#/places") && Go.ownScreen(this,"places")) Go.run(this,"do:places");
        else if (known(menu)) open(menu,true);
        else MenuPins.unavailable(this);
    }

    @Override
    protected void onResume() {
        super.onResume();
        if(root==null) return;
        front = true;
        favorites.refresh();
        if (bottomMenu != null) bottomMenu.refresh();
        timeline.refresh();
        HubWeb settings = webs.get("hub");
        if (settings != null) { settings.attachTicker(); settings.attachDrill(""); }
        Power.sp(this).registerOnSharedPreferenceChangeListener(powerChanged);
        updatePowerIcon();
        for (HubWeb w : webs.values()) w.name(); // back from Unlock the server, perhaps set up now
        if (tv != null) { tv.tvs.addListener(this); tv.changed(); }
    }

    @Override
    protected void onPause() {
        resetExit();
        super.onPause();
        if(root==null) return;
        Power.sp(this).unregisterOnSharedPreferenceChangeListener(powerChanged);
        drawerSwipe.cancel();
        // A Back release after resuming must not complete a pre-pause key press.
        android.view.KeyEvent.DispatcherState keys = getWindow().getDecorView().getKeyDispatcherState();
        if (keys != null) keys.reset(this);
        searchFocusRequest++;
        timeline.stop();
        front = false;
        if (tv != null) tv.tvs.removeListener(this);
        Ui.FILES.execute(() -> CookieManager.getInstance().flush());
    }

    @Override
    protected void onStop() {
        menuRequest++;
        super.onStop();
        if (root!=null && !signedOut) Widgets.refreshIfOld(this, 1, true); // on the way to the home screen
    }

    @Override
    protected void onDestroy() {
        resetExit();
        appUpdate.close();
        ui.removeCallbacksAndMessages(null);
        for (HubWeb w : webs.values()) w.destroy();
        webs.clear();
        super.onDestroy();
    }

    String version() {
        try { return getPackageManager().getPackageInfo(getPackageName(), 0).versionName; } catch (Exception e) { return "?"; }
    }

    // ---------- the screen ----------

    private void build() {
        root = new FrameLayout(this);
        root.setBackgroundColor(getColor(R.color.pane));
        content = Ui.column(this);

        LinearLayout bar = Ui.row(this);
        bar.setBackgroundColor(getColor(R.color.pane));
        bar.addView(tool(R.drawable.hub_menu, "Menu", v -> drawer.open()));
        title = Ui.text(this, "RaidPilot", 17, R.color.text, true);
        title.setSingleLine(true);
        title.setEllipsize(TextUtils.TruncateAt.END);
        title.setPadding(Ui.dp(this, 4), 0, 0, 0);
        bar.addView(title, new LinearLayout.LayoutParams(0, -2, 1));
        panicBtn = tool(R.drawable.hub_shield, "Panic: lock the server down", v -> {
            HubWeb w = webs.get("hub");
            if (w != null) w.evaluateJavascript("window.openPanic && openPanic()", null); // the hub's own dialog, which asks first
        });
        panicBtn.setColorFilter(getColor(R.color.danger));
        castBtn = tool(R.drawable.ic_cast, "Play on a TV", v -> tv.pick());
        powerBtn = tool(R.drawable.ic_battery, "Power saving", v -> Power.choose(this, this::update));
        searchBtn = tool(Go.SEARCH.icon, Go.SEARCH.name, v -> onSearchRequested());
        bar.addView(searchBtn);
        bar.addView(powerBtn);
        bar.addView(panicBtn);
        bar.addView(castBtn);
        ImageView more = tool(R.drawable.ic_more, "More", this::more);
        bar.addView(more);

        content.addView(bar, new LinearLayout.LayoutParams(-1, Ui.dp(this, 48)));

        pages = new FrameLayout(this);
        pages.setBackgroundColor(getColor(R.color.bg));
        favorites=new FavoritesPage(this);
        pages.addView(favorites,new FrameLayout.LayoutParams(-1,-1));
        trouble = new ScrollView(this);
        trouble.setFillViewport(true);
        trouble.setVisibility(View.GONE);
        pages.addView(trouble, new FrameLayout.LayoutParams(-1, -1));
        progress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        progress.setVisibility(View.GONE);
        FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(-1, Ui.dp(this, 14));
        lp.topMargin = -Ui.dp(this, 6); // the line sits in the middle of a taller view
        pages.addView(progress, lp);
        puller = new ImageView(this);
        puller.setImageResource(R.drawable.ic_sync);
        puller.setColorFilter(getColor(R.color.accent));
        puller.setBackground(Ui.rounded(this, R.color.panel, R.color.line, 21));
        int q = Ui.dp(this, 9), s = Ui.dp(this, 42);
        puller.setPadding(q, q, q, q);
        puller.setVisibility(View.GONE);
        pages.addView(puller, new FrameLayout.LayoutParams(s, s, Gravity.TOP | Gravity.CENTER_HORIZONTAL));
        content.addView(pages, new LinearLayout.LayoutParams(-1, 0, 1));
        content.addView(tv.view, new LinearLayout.LayoutParams(-1, -2)); // the TV remote sits under the page while casting

        bottomMenu = new BottomMenu(this, () -> drawer.open());
        content.addView(bottomMenu, new LinearLayout.LayoutParams(-1, -2));
        root.addView(content, new FrameLayout.LayoutParams(-1, -1));
        drawer = new Drawer(this);
        root.addView(drawer, new FrameLayout.LayoutParams(-1, -1));
        setContentView(root);
        // Newer Androids draw apps under the system bars and the keyboard: keep clear of them.
        if (Build.VERSION.SDK_INT >= 30) {
            getWindow().setDecorFitsSystemWindows(false);
            root.setOnApplyWindowInsetsListener((v, w) -> {
                Insets i = w.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                int bottom = Math.max(i.bottom, w.getInsets(WindowInsets.Type.ime()).bottom);
                if (fullscreen != null) content.setPadding(0, 0, 0, 0); else content.setPadding(i.left, i.top, i.right, bottom);
                bottomMenu.imeVisible(w.isVisible(WindowInsets.Type.ime()));
                drawer.insets(i.left, i.top, i.right, bottom);
                return WindowInsets.CONSUMED;
            });
        }
    }

    private ImageView tool(int icon, String label, View.OnClickListener tap) {
        ImageView b = new ImageView(this);
        b.setImageResource(icon);
        b.setColorFilter(getColor(R.color.text));
        b.setScaleType(ImageView.ScaleType.CENTER);
        b.setContentDescription(label);
        b.setTooltipText(label);
        b.setBackground(new RippleDrawable(ColorStateList.valueOf(0x33FFFFFF), null, null));
        b.setOnClickListener(tap);
        b.setLayoutParams(new LinearLayout.LayoutParams(Ui.dp(this, 48), Ui.dp(this, 48)));
        return b;
    }

    /** Use the hub's signed-in search page, including its results, filters and deep links. */
    @Override
    public boolean onSearchRequested() {
        if (base.isEmpty() || signedOut || fullscreen != null) return false;
        drawer.close();
        HubWeb w = webs.get("hub");
        if (w == null || !w.error.isEmpty() || !where().equals(Go.SEARCH.key)) {
            open(Go.SEARCH.key, true);
            w = webs.get("hub");
        }
        if (w != null && w.error.isEmpty() && HubUrl.isPage(base, w.at(), "search")) focusSearch(w);
        return true;
    }

    private int searchFocusRequest;
    private boolean canFocusSearch(HubWeb w,int request) {
        return request==searchFocusRequest && !isFinishing() && !signedOut && fullscreen==null
                && w==webs.get(cur) && w.hub() && w.error.isEmpty() && HubUrl.isPage(base,w.at(),"search");
    }
    private void focusSearch(HubWeb w) {
        // A second bottom Search tap reselects the existing page, preserving its query.
        focusSearch(w,++searchFocusRequest,5);
    }
    private void focusSearch(HubWeb w,int request,int attempts) {
        if(!canFocusSearch(w,request))return;
        w.setFocusableInTouchMode(true);
        w.requestFocusFromTouch();
        w.evaluateJavascript("(() => { const q = document.querySelector('.sr-in'); "
                + "if (!q) return false; q.focus(); q.select(); return document.activeElement === q; })()", ok -> {
            if(!canFocusSearch(w,request)||!w.isShown()||!front)return;
            if("true".equals(ok)){
                // Give WebView a frame to establish its editable input connection.
                ui.post(()->showSearchKeyboard(w,request,3));
            }else if(attempts>1){
                ui.postDelayed(()->focusSearch(w,request,attempts-1),100);
            }
        });
    }
    private void showSearchKeyboard(HubWeb w,int request,int attempts){
        if(!canFocusSearch(w,request)||!w.isShown()||!front)return;
        if(!w.hasFocus())w.requestFocusFromTouch(); // Android validates the actual input connection
        if(!getSystemService(InputMethodManager.class).showSoftInput(w,InputMethodManager.SHOW_IMPLICIT)&&attempts>1)
            ui.postDelayed(()->showSearchKeyboard(w,request,attempts-1),100);
    }

    @Override
    public boolean dispatchKeyShortcutEvent(KeyEvent event) {
        if (event.getKeyCode() == KeyEvent.KEYCODE_K && event.getAction() == KeyEvent.ACTION_DOWN
                && (event.hasModifiers(KeyEvent.META_CTRL_ON) || event.hasModifiers(KeyEvent.META_META_ON))
                && onSearchRequested()) return true;
        return super.dispatchKeyShortcutEvent(event);
    }

    private void more(View at) {
        if(FavoritesPage.KEY.equals(cur)){
            PopupMenu m=new PopupMenu(this,at);m.getMenu().add("Grid layout");m.getMenu().add("Default page on launch");
            m.setOnMenuItemClickListener(item->{if("Grid layout".contentEquals(item.getTitle()))favorites.chooseGrid();else DrawerGroups.chooseDefault(this);return true;});m.show();return;
        }
        HubWeb w = webs.get(cur);
        if (w == null) return;
        PopupMenu m = new PopupMenu(this, at);
        m.getMenu().add(0, 1, 0, "Reload");
        if (!w.at().isEmpty() && w.error.isEmpty()) m.getMenu().add(0, 2, 1, "Open in the browser");
        if (!w.hub()) m.getMenu().add(0, 3, 2, w.window() ? "Close this window" : "Close " + name(cur));
        if (cur.startsWith("srv:")) m.getMenu().add(0, 5, 3, "Server and login");
        String here = where();
        if (!signedOut && Go.find(this, here) != null) m.getMenu().add(0, 6, 4, "Add to the home screen");
        m.getMenu().add(0, 4, 5, "Mirror the whole screen to a TV");
        m.getMenu().add(0, 7, 6, "Check for updates");
        m.getMenu().add(0, 8, 7, "Customize bottom menu");
        m.setOnMenuItemClickListener(x -> {
            if (x.getItemId() == 1) { if (w.error.isEmpty()) w.reload(); else w.go(w.target); }
            else if (x.getItemId() == 2) openOutside(Uri.parse(w.at()));
            else if (x.getItemId() == 3) close(w);
            else if (x.getItemId() == 5) Servers.edit(this);
            else if (x.getItemId() == 6) pin(here);
            else if (x.getItemId() == 7) appUpdate.check();
            else if (x.getItemId() == 8) customizeBottomMenu();
            else tv.mirrorScreen();
            return true;
        });
        m.show();
    }

    /** A shortcut to a section. The launcher asks before it adds one. */
    boolean pin(String key) {
        Go.Target t = Go.find(this, key);
        if (t != null) Go.pin(this, t);
        return t != null;
    }

    private final SharedPreferences.OnSharedPreferenceChangeListener powerChanged = Power.listener(this::updatePowerIcon);

    private void updatePowerIcon() {
        if (powerBtn == null) return;
        int saves = Power.level(this);
        powerBtn.setImageResource(Power.icon(saves));
        powerBtn.setColorFilter(getColor(saves == Power.OFF ? R.color.text : R.color.accent));
        powerBtn.setContentDescription("Power saving: " + Power.NAMES[saves]);
    }

    /** The title, the buttons and the page or the problem, for the section that's showing. */
    void customizeBottomMenu() { bottomMenu.customize(); }
    void addFavoritesBottomShortcut(){bottomMenu.addFavorites(favorites::refresh);}

    void tickerChanged() {
        favorites.refresh();
        bottomMenu.refresh();
        drawer.refresh();
    }

    boolean timelineForeground(HubWeb w) { return front && !signedOut && w!=null && w==webs.get(cur) && fullscreen==null; }
    HubWeb timelineWeb() { return webs.get(cur); }
    final TimelinePage timeline=new TimelinePage(this);

    private void update() {
        if (bottomMenu != null) bottomMenu.refresh();
        HubWeb w = webs.get(cur);
        for (HubWeb x : webs.values()) x.setVisibility(x == w && x.error.isEmpty() ? View.VISIBLE : View.GONE);
        timeline.refresh();
        favorites.setVisibility(FavoritesPage.KEY.equals(cur)?View.VISIBLE:View.GONE);
        if(FavoritesPage.KEY.equals(cur))trouble.setVisibility(View.GONE);
        favorites.refresh();
        title.setText(name(where()));
        boolean shelf = where().equals("app:shelf") || where().startsWith("srv:"), casting = tv.tvs.active();
        castBtn.setVisibility(shelf || casting ? View.VISIBLE : View.GONE);
        castBtn.setImageResource(casting ? R.drawable.ic_cast_on : R.drawable.ic_cast);
        castBtn.setContentDescription(casting ? "Casting to " + tv.tvs.tv.name() : "Play on a TV");
        searchBtn.setVisibility(!base.isEmpty() && !signedOut ? View.VISIBLE : View.GONE);
        updatePowerIcon();
        powerBtn.setVisibility(where().equals("#/home") && !signedOut ? View.VISIBLE : View.GONE); // the phone's own, so also while the hub can't be reached
        panicBtn.setVisibility(where().equals("#/home") && w != null && w.loaded && w.error.isEmpty() && !signedOut ? View.VISIBLE : View.GONE);
        if (w != null && w.error.isEmpty()) trouble.setVisibility(View.GONE);
        if (w == null || !w.error.isEmpty()) progress.setVisibility(View.GONE);
        drawer.refresh();
    }

    // ---------- sections ----------

    boolean openFavoriteDrawer(){
        if(!FavoritesPage.KEY.equals(cur)||drawer.isOpen()||!canOpenDrawerGesture())return false;
        drawer.open();
        return true;
    }
    void openFavoriteRemote(String key){
        // Reuse the shortcut's authenticated menu check only when a tile is tapped.
        handle(new Intent().putExtra(MenuPins.EXTRA,key));
    }

    private String home() {
        if(favoritesRoot)return FavoritesPage.KEY;
        if (!base.isEmpty()) return "#/home";
        Prefs.Server s = Prefs.current(this);
        return s == null ? "#/home" : "srv:" + s.id;
    }

    /** The section that's showing: the hub's web view says which of its pages. */
    String where() {
        HubWeb w = webs.get(cur);
        return w != null && w.hub() ? pageOf(w) : cur;
    }

    private String pageOf(HubWeb w) {
        String u = w.at().isEmpty() ? w.target : w.at();
        if (HubUrl.path(u).equals("/open")) return "#/browser";
        return HubUrl.path(u).equals("/") ? HubUrl.page(u) : "#/home";
    }

    private Hub.Item item(String key) {
        for (Hub.Item it : Hub.menu(this)) if (it.key().equals(key)) return it;
        return null;
    }

    private boolean known(String key) {
        if(FavoritesPage.KEY.equals(key))return true;
        if (RetiredPartScan.key(key)) return false;
        if (key.startsWith("#/")) return !base.isEmpty() && key.matches(PAGE);
        if (key.startsWith("app:")) return !base.isEmpty() && item(key) != null;
        if (key.startsWith("srv:")) { for (Prefs.Server s : Prefs.servers(this)) if (key.equals("srv:" + s.id)) return true; return false; }
        return webs.containsKey(key) || key.startsWith("win:") && kept.containsKey(key);
    }

    String name(String key) {
        if(FavoritesPage.KEY.equals(key))return "Favorites";
        if (key.isEmpty()) return "RaidPilot";
        HubWeb w = webs.get(key.startsWith("#/") ? "hub" : key);
        if (key.startsWith("srv:")) for (Prefs.Server s : Prefs.servers(this)) if (key.equals("srv:" + s.id)) return s.label();
        Hub.Item it = item(key);
        if (it != null) return it.name;
        if (w == null || w.window()) {
            String t = w != null ? w.getTitle() : kept.containsKey(key) ? kept.get(key)[1] : null;
            return t == null || t.isEmpty() ? "New window" : t;
        }
        if (signedOut) return "Sign in";
        String t = w.getTitle() == null || w.at().isEmpty() ? "" : w.getTitle(); // "Settings · RaidPilot"
        for (String hub : new String[]{" · RaidPilot", " · S71 Hub"}) if (t.endsWith(hub)) return t.substring(0, t.length() - hub.length()); // the second is a hub from before December 2026
        return "RaidPilot";
    }

    /** The windows that pages opened, for the menu. */
    List<String> windows() {
        Set<String> out = new LinkedHashSet<>();
        for (String k : kept.keySet()) if (k.startsWith("win:")) out.add(k);
        for (HubWeb w : webs.values()) if (w.window() && w.loaded) out.add(w.key);
        return new ArrayList<>(out);
    }

    /** Goes to a section. Back returns to the one before it when `remember` is set. */
    void open(String key, boolean remember) {
        resetExit();
        if (RetiredPartScan.key(key)) { RetiredPartScan.tell(this); return; }
        String was = where();
        if (remember && !was.isEmpty() && !was.equals(key)) { stack.remove(was); stack.add(was); if (stack.size() > 20) stack.remove(0); }
        stack.remove(key);
        if(FavoritesPage.KEY.equals(key)){
            if(favoritesRoot)stack.clear();
            show(key);
            return;
        }
        if (item(key) != null && !was.equals(key)) Hub.used(this, key);
        if (key.startsWith("#/")) {
            HubWeb w = webs.get("hub");
            if (w == null) {
                w = add("hub", base, null);
                String[] k = kept.remove("hub");
                w.go(k != null && HubUrl.path(k[0]).equals("/") && HubUrl.page(k[0]).equals(key) ? k[0] : base + "/" + key);
            } else if (isSignIn(w.at())) {
                if (!key.equals("#/home")) wanted = key;
            } else if (!w.error.isEmpty() || !w.loaded || !HubUrl.path(w.at()).equals("/")) {
                w.go(base + "/" + key);
            } else if (!HubUrl.page(w.at()).equals(key) || remember && was.equals(key) && cur.equals("hub") && !w.at().endsWith(key)) { // picked again on a page below it: its first page
                w.entry = -1; // set again when the page has changed
                w.evaluateJavascript("location.hash = " + JSONObject.quote(key.substring(1)), null);
            }
            show("hub");
            if (key.equals("#/timeline") || key.startsWith("#/timeline/")) timeline.navigation();
            return;
        }
        if (!webs.containsKey(key)) {
            String[] k = kept.remove(key);
            String at = k == null ? "" : k[0];
            if (key.startsWith("srv:")) openServer(Long.parseLong(key.substring(4)), at);
            else if (key.startsWith("app:")) {
                Hub.Item it = item(key);
                HubWeb w = add(key, base, it.id.equals("shelf") ? base + "/app/shelf" : null);
                w.go(at.isEmpty() ? base + it.path : at);
            } else add(key, base, null).go(at);
        }
        show(key);
    }

    /** A page of the hub outside its menu, in the hub's own web view. */
    private void hubAt(String url) {
        if (RetiredPartScan.payload(this,url)) { RetiredPartScan.tell(this); return; }
        String was = where();
        if (!was.isEmpty()) { stack.remove(was); stack.add(was); }
        HubWeb w = webs.get("hub");
        if (w == null) w = add("hub", base, null);
        w.entry = -1;
        w.go(url);
        show("hub");
    }

    private void show(String web) {
        if(!web.equals(cur))searchFocusRequest++;
        cur = web;
        HubWeb w = webs.get(web);
        update();
        if (w != null && !w.error.isEmpty()) showTrouble(w);
        if (w != null) {
            w.requestFocus();
            progress(w, w.loaded ? 100 : w.getProgress());
        }
    }

    private HubWeb add(String key, String under, String shelf) {
        HubWeb w = new HubWeb(this, key, under, shelf);
        w.setVisibility(View.GONE);
        webs.put(key, w);
        pages.addView(w, 0, new FrameLayout.LayoutParams(-1, -1));
        return w;
    }

    /** A Shelf server without a hub, signed in with the login saved for it, as before. */
    private void openServer(long id, String at) {
        ShelfClient c = Prefs.client(this, id);
        String root = c.baseUrl();
        HubWeb w = add("srv:" + id, root, root);
        Prefs.setCurrent(this, id); // the one that Sync folders shows
        Ui.IO.execute(() -> {
            try { c.connect(); } catch (Exception ignored) { } // the page shows its own login if this fails
            runOnUiThread(() -> {
                if (webs.get(w.key) != w) return;
                String t = c.token();
                CookieManager cm = CookieManager.getInstance();
                if (t != null && !t.isEmpty()) cm.setCookie(root, "shelf=" + t + "; path=/");
                w.go(at.isEmpty() ? root + "/" : at);
            });
        });
    }

    ShelfClient shelfClient(HubWeb w, String shelf) {
        if (w.key.startsWith("srv:")) return Prefs.client(this, Long.parseLong(w.key.substring(4)));
        ShelfClient c = new ShelfClient(shelf, "", "", null);
        c.cookie = CookieManager.getInstance().getCookie(shelf + "/");
        return c;
    }

    /** Closes a window or an app's section. The page is asked first, so unsaved work isn't lost. */
    private void close(HubWeb w) {
        if (w.error.isEmpty() && w.loaded && SystemClock.elapsedRealtime() - w.closing > 4_000) {
            w.closing = SystemClock.elapsedRealtime();
            w.loadUrl("about:blank"); // when that arrives, the section goes; a second try goes at once
        } else drop(w);
    }

    /** Takes a section away for good. */
    void drop(HubWeb w) {
        if (webs.get(w.key) != w) return;
        webs.remove(w.key);
        kept.remove(w.key);
        stack.remove(w.key);
        pages.removeView(w);
        ui.post(w::destroy);
        if (cur.equals(w.key)) { cur = ""; back(); } else update();
    }

    HubWeb newWindow(String under) { return add("win:" + ++windows, under, null); } // shown once its page arrives (moved)

    final DrawerSwipe drawerSwipe=new DrawerSwipe(this);

    boolean swipeAllowed(HubWeb w) {
        return canOpenDrawerGesture() && !drawer.isOpen() && !signedOut && w==webs.get(cur) && w.isShown()
                && w.hub() && w.loaded && w.error.isEmpty() && base.equals(w.base)
                && HubUrl.inside(base,w.at()) && "/".equals(HubUrl.path(w.at()));
    }

    void openFromEdge(HubWeb w) {
        if (swipeAllowed(w)) drawer.open();
    }

    private boolean canOpenDrawerGesture() {
        View focus = getWindow().getDecorView().findFocus();
        // isAcceptingText() can stay true while the WebView has an input connection but
        // the keyboard is closed. Prefer actual keyboard visibility on current Android.
        boolean keyboard;
        WindowInsets insets = root == null ? null : root.getRootWindowInsets();
        if (Build.VERSION.SDK_INT >= 30 && insets != null) keyboard = insets.isVisible(WindowInsets.Type.ime());
        else keyboard = getSystemService(InputMethodManager.class).isAcceptingText();
        return front && hasWindowFocus() && fullscreen == null && drawer != null
                && (focus == null || focus instanceof WebView || !focus.onCheckIsTextEditor())
                && !getSystemService(android.view.accessibility.AccessibilityManager.class).isTouchExplorationEnabled()
                && !keyboard;
    }

    @Override public void onWindowFocusChanged(boolean focused) {
        if (!focused) { resetExit(); drawerSwipe.cancel(); }
        super.onWindowFocusChanged(focused);
    }

    private Toast exitToast;
    private long exitUntil;

    void resetExit() {
        exitUntil = 0;
        if (exitToast != null) exitToast.cancel();
        exitToast = null;
    }

    @Override
    public void onBackPressed() {
        if (drawer == null || isFinishing() || isDestroyed()) return;
        if (fullscreen != null) endFullscreen();
        else if (!drawer.isOpen()) back();
        else if (!drawer.backToRoot()) {
            long now = android.os.SystemClock.elapsedRealtime();
            boolean confirmed = now < exitUntil;
            resetExit();
            if (confirmed) {
                finish();
                return;
            }
            int timeout = 2000;
            if (Build.VERSION.SDK_INT >= 29) {
                android.view.accessibility.AccessibilityManager manager =
                        getSystemService(android.view.accessibility.AccessibilityManager.class);
                if (manager != null) timeout = manager.getRecommendedTimeoutMillis(timeout,
                        android.view.accessibility.AccessibilityManager.FLAG_CONTENT_TEXT);
            }
            exitUntil = now + timeout;
            exitToast = Toast.makeText(this, "Press Back again to exit", Toast.LENGTH_SHORT);
            exitToast.show();
        }
    }

    /** Page history and prior sections take precedence over opening the side menu. */
    private void back() {
        if(FavoritesPage.KEY.equals(cur)&&favorites.endEdit())return;
        HubWeb w = webs.get(cur);
        if (w != null && w.error.isEmpty() && w.canGoBack() && w.index() > Math.max(0, w.entry)) { w.goBack(); return; }
        if (w != null && w.window()) { close(w); return; }
        while (!stack.isEmpty()) {
            String k = stack.remove(stack.size() - 1);
            if (known(k)) { open(k, false); return; }
        }
        if (!where().equals(home()) && known(home())) open(home(), false);
        else drawer.open();
    }

    // ---------- what the web views report ----------

    boolean isSignIn(String url) { return !base.isEmpty() && HubUrl.inside(base, url) && HubUrl.path(url).equals("/login"); }

    /** A link to another part of the hub opens that part's section. True: it's taken care of here. */
    boolean route(HubWeb w, String u) {
        resetExit();
        if (RetiredPartScan.payload(this,u)) { RetiredPartScan.tell(this); return true; }
        if (base.isEmpty() || !w.base.equals(base)) return false; // a Shelf server without a hub
        Map<String, String> apps = new LinkedHashMap<>();
        for (Hub.Item it : Hub.menu(this)) if (!it.path.isEmpty()) apps.put(it.key(), it.path);
        String to = HubUrl.section(u, w.key, apps);
        if (to == null) return false;
        if (to.equals("open")) hubAt(u);
        else if (to.equals("login")) {
            // One sign-in for every section, in the hub's own web view, then back to where this was going.
            wanted = w.window() ? null : w.key;
            HubWeb h = webs.get("hub");
            if (h == null) h = add("hub", base, null);
            if (!isSignIn(h.at())) h.go(base + "/login");
            show("hub");
            String[] later = {w.target, name(w.key)};
            ui.post(() -> { drop(w); if (!w.window()) kept.put(w.key, later); });
        } else if (to.startsWith("app:") && item(to) != null) {
            String p = HubUrl.path(u); // "/" for the hub's own address of an app, #/app/shelf: its front page
            boolean there = webs.containsKey(to), deep = p.length() > apps.get(to).replaceAll("/+$", "").length() + 1 || !p.equals("/") && u.contains("#");
            if (!there && deep) kept.put(to, new String[]{u, item(to).name});
            open(to, true);
            if (there && deep) webs.get(to).go(u);
        } else open(known(to) ? to : "#/home", true);
        return true;
    }

    /** A page arrived, or changed its address by itself. */
    void moved(HubWeb w, String url) {
        if (webs.get(cur)==w) drawerSwipe.cancel();
        if (w.hub()) {
            boolean in = isSignIn(url);
            if (in) { signedOut = true; favorites.refresh(); }
            else if (signedOut) {
                signedOut = false;
                w.entry = -1; // Back doesn't return to the sign-in page
                CookieManager.getInstance().flush();
                if (wanted != null) { String k = wanted; wanted = null; ui.post(() -> { if (known(k)) open(k, true); }); }
            }
            String page = HubUrl.page(url);
            if (!in && HubUrl.path(url).equals("/") && page.startsWith("app:") && item(page) != null) {
                // The hub's page went to an app, which has a section of its own here.
                if (w.canGoBack()) w.goBack();
                ui.post(() -> open(page, true));
                return;
            }
            // Only on entry. Typing changes the hash to #/search/<words> on every edit.
            if (w.key.equals(cur) && url.equals(base + "/" + Go.SEARCH.key)) focusSearch(w);
            if (w.entry < 0) w.entry = w.index();
        }
        if (w.window() && !cur.equals(w.key) && !w.shown) { w.shown = true; open(w.key, true); return; }
        if (w.key.equals(cur)) update();
    }

    void arrived(HubWeb w) {
        if (w.hub() && !signedOut) loadMenu(false);
        if (w.shelf != null) w.castChanged(tv.stateJson()); // a TV may have been connected before the page was
        if (w.key.equals(cur)) update();
    }

    void titled(HubWeb w) {
        if (!w.key.equals(cur)) return;
        title.setText(name(where()));
        if (w.hub()) timeline.navigation();
    }

    void progress(HubWeb w, int p) {
        if (!w.key.equals(cur) || !w.error.isEmpty()) return;
        progress.setVisibility(p < 100 ? View.VISIBLE : View.GONE);
        progress.setProgress(p);
    }

    /** Says so when nothing answers, instead of a blank page for minutes. */
    void watch(HubWeb w) {
        int n = ++w.tries;
        ui.postDelayed(() -> {
            if (webs.get(w.key) != w || w.tries != n || w.loaded || !w.error.isEmpty()) return;
            w.stopLoading();
            failed(w, "It isn't answering. The phone may be offline, or this address works only at home.", true);
        }, 15_000);
    }

    /** A page didn't load. `reach`: nothing answered, so the hub's other address may. */
    void failed(HubWeb w, String why, boolean reach) {
        if (w.window() && !w.loaded) { Toast.makeText(this, why, Toast.LENGTH_LONG).show(); ui.post(() -> drop(w)); return; }
        w.error = why;
        w.reach = reach;
        if (!w.key.startsWith("srv:") && reach) {
            dead.add(base);
            // Over to the other address by itself only when it's https, which proves it's the hub.
            // On a strange network anyone could answer at a plain http one, so that takes a tap.
            String o = other();
            if (!w.loaded && o != null && o.startsWith("https://")) {
                Toast.makeText(this, "Trying " + o, Toast.LENGTH_SHORT).show();
                ui.post(() -> useAddress(o));
                return;
            }
        }
        if (w.key.equals(cur)) { update(); showTrouble(w); }
    }

    /** The hub's other address, when it hasn't failed as well. */
    private String other() {
        for (String o : Hub.addresses(this)) if (!o.equals(base) && !dead.contains(o)) return o;
        return null;
    }

    private void showTrouble(HubWeb w) {
        trouble.removeAllViews();
        LinearLayout box = Ui.column(this);
        box.setGravity(Gravity.CENTER_VERTICAL);
        int pad = Ui.dp(this, 24);
        box.setPadding(pad, pad, pad, pad);
        trouble.addView(box);
        Ui.add(box, Ui.text(this, w.key.startsWith("srv:") || !HubUrl.inside(base, w.target) ? "This page didn't open" : "Can't open " + base.replaceFirst("^https?://", ""), 20, R.color.text, true), 0);
        Ui.add(box, Ui.text(this, w.error, 15, R.color.dim, false), 8);
        Button again = Ui.button(this, "Try again", true);
        again.setOnClickListener(v -> { dead.clear(); w.go(w.target); update(); });
        Ui.add(box, again, 20);
        if (w.key.startsWith("srv:")) {
            Button edit = Ui.button(this, "Server and login", false);
            edit.setOnClickListener(v -> Servers.edit(this));
            Ui.add(box, edit, 10);
        } else {
            for (String o : Hub.addresses(this)) {
                if (!w.reach || o.equals(base)) continue;
                Button use = Ui.button(this, "Use " + o, false);
                use.setOnClickListener(v -> useAddress(o));
                Ui.add(box, use, 10);
                if (o.startsWith("http://")) Ui.add(box, Ui.text(this, "Only on your home network or VPN: this address isn't protected by https.", 13, R.color.dim, false), 6);
            }
            if (w.reach && Unlocker.setUp(this)) {
                Button un = Ui.button(this, "Unlock the server", false);
                un.setOnClickListener(v -> startActivity(new Intent(this, UnlockActivity.class)));
                Ui.add(box, un, 10);
            }
            Button set = Ui.button(this, "Hub addresses", false);
            set.setOnClickListener(v -> startActivity(new Intent(this, HubActivity.class)));
            Ui.add(box, set, 10);
        }
        trouble.setVisibility(View.VISIBLE);
    }

    /** Uses the hub at its other address. Each address has its own sign-in, as in any browser. */
    void useAddress(String to) {
        String at = where();
        forgetHub();
        base = to;
        open(known(at) ? at : home(), false);
    }

    /** Takes every section of the hub away; Shelf servers without a hub stay. */
    private void forgetHub() {
        for (HubWeb w : new ArrayList<>(webs.values())) {
            if (w.key.startsWith("srv:")) continue;
            webs.remove(w.key);
            pages.removeView(w);
            w.destroy();
        }
        kept.keySet().removeIf(k -> !k.startsWith("srv:"));
        menuAt = 0;
        signedOut = false;
        wanted = null;
        cur = "";
        trouble.setVisibility(View.GONE);
    }

    /** Android ended the web views' process, or it crashed. Open again what was showing. */
    void gone(HubWeb w, boolean crash) {
        if (webs.get(w.key) != w) return;
        if (!w.at().isEmpty() && !isSignIn(w.at())) kept.put(w.key, new String[]{w.at(), name(w.key)});
        String at = where();
        boolean here = w.key.equals(cur), again = crash && SystemClock.elapsedRealtime() - lastGone < 20_000;
        webs.remove(w.key);
        pages.removeView(w);
        w.destroy();
        if (!here) return;
        cur = "";
        lastGone = SystemClock.elapsedRealtime();
        if (!again) { ui.post(() -> open(known(at) ? at : home(), false)); return; }
        HubWeb x = add(w.key, w.base, w.shelf);
        x.target = kept.containsKey(w.key) ? kept.remove(w.key)[0] : base + "/";
        cur = w.key;
        failed(x, "This page keeps closing. The phone may be short of memory.", false);
    }

    // ---------- the hub's menu, and signing out ----------

    int drawerFooter() {
        if (bottomMenu.getVisibility() != View.VISIBLE || !bottomMenu.hasBack()) return 0;
        return bottomMenu.getMeasuredHeight() + content.getPaddingBottom();
    }

    void closeDrawer() { drawer.close(); }

    void menuShown(boolean on) {
        resetExit();
        // Keep a configured Back shortcut accessible while shielding the page behind the drawer.
        for (int i=0; i<content.getChildCount(); i++) {
            View child = content.getChildAt(i);
            if (child != bottomMenu) child.setImportantForAccessibility(on
                    ? View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS : View.IMPORTANT_FOR_ACCESSIBILITY_AUTO);
        }
        bottomMenu.setImportantForAccessibility(on && !bottomMenu.hasBack()
                ? View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS : View.IMPORTANT_FOR_ACCESSIBILITY_AUTO);
        if(!on)favorites.refresh();
        if (on && !signedOut) loadMenu(true);
    }

    private long menuAt;

    private void loadMenu(boolean now) {
        if (base.isEmpty() || !now && SystemClock.elapsedRealtime() - menuAt < 60_000 && menuAt > 0) return;
        menuAt = SystemClock.elapsedRealtime();
        String at = base;
        Ui.IO.execute(() -> {
            try {
                JSONObject me = Hub.call(at, "GET", "/api/me", null);
                runOnUiThread(() -> {
                    if (!at.equals(base) || signedOut || isDestroyed()) return;
                    String was = Hub.me(this).toString();
                    Hub.saveMe(this, me);
                    String go = later;
                    later = null;
                    if (!was.equals(Hub.me(this).toString())) {
                        Hub.used(this, null);
                        Widgets.menu(this);
                        update();
                    }
                    if (go != null && known(go)) open(go, true);
                });
            } catch (Exception ignored) { } // the menu stays as it was; the page itself says what's wrong
        });
    }

    void saveOrder(List<Hub.Item> menu) {
        JSONArray ids = new JSONArray();
        for (Hub.Item it : menu) ids.put(it.id);
        Hub.saveOrder(this, menu);
        Widgets.menu(this);
        drawer.refresh();
        String at = base;
        Ui.IO.execute(() -> {
            String fail = null;
            try {
                JSONObject out = Hub.call(at, "PUT", "/api/menu", new JSONObject().put("order", ids));
                Hub.saveMe(this, Hub.call(at, "GET", "/api/me", null).put("menu", out.getJSONArray("menu")));
            } catch (Exception e) { fail = e.getMessage(); }
            String f = fail;
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                if (f != null) { Toast.makeText(this, f, Toast.LENGTH_LONG).show(); loadMenu(true); }
                drawer.refresh();
            });
        });
    }

    void confirmSignOut() {
        Ui.closable(new AlertDialog.Builder(this).setTitle("Sign out of the hub?")
                .setMessage("The hub's pages and apps close here. Sync folders, clipboard sync, codes and unlocking have their own sign-in and go on.")
                .setPositiveButton("Sign out", (d, w) -> {
                    String at = base;
                    forgetHub();
                    stack.clear();
                    Hub.forget(this);
                    progress.setVisibility(View.VISIBLE);
                    title.setText("Signing out…");
                    Ui.IO.execute(() -> { Hub.signOut(at); runOnUiThread(() -> { if (!isDestroyed() && cur.isEmpty()) open("#/home", false); }); });
                })
                .setNegativeButton("Cancel", null).show());
    }

    // ---------- the way to a place, from the hub's own page ----------

    boolean isPlaces(String page) { return HubUrl.isPage(base, page, "places"); }

    /** The page says which place, with all that's needed: the phone starts its map app. */
    void goTo(Uri u) {
        try {
            JSONObject p = new JSONObject();
            Uri q = Uri.parse("s71hub://go?" + u.getEncodedSchemeSpecificPart().replaceFirst("^go\\?", ""));
            for (String k : new String[]{"name", "address", "mode", "app"}) if (q.getQueryParameter(k) != null) p.put(k, q.getQueryParameter(k));
            for (String k : new String[]{"lat", "lon"}) if (q.getQueryParameter(k) != null) p.put(k, Double.parseDouble(q.getQueryParameter(k)));
            startActivity(PlacesActivity.go(this, p, "1".equals(q.getQueryParameter("pick"))));
        } catch (Exception e) {
            Toast.makeText(this, "This link can't be read", Toast.LENGTH_LONG).show();
        }
    }

    // ---------- approving this app's own sign-in ----------

    /**
     * The hub's sign-in page asked this phone to let it in. The request comes from this app, so
     * the prompt opens right here instead of as a notification. It's the same prompt: it needs
     * your fingerprint, and the phone's key signs the answer. The token only fetches the prompt.
     */
    void approveHere(Uri u, boolean own) {
        String pattern = own ? "s71hub:approve\\?(request|prompt)=" : "s71hub:review\\?(request)=";
        java.util.regex.Matcher m = java.util.regex.Pattern.compile(pattern + "([A-Za-z0-9_-]{1,80})").matcher(u.toString());
        if (!m.matches()) return;
        if (!Unlocker.canApprove(this)) {
            Toast.makeText(this, "This phone can't approve sign-ins yet. Set it up in the menu, under Unlock the server.", Toast.LENGTH_LONG).show();
            return;
        }
        String field = m.group(1).equals("request") ? "login" : "id", id = m.group(2);
        Ui.IO.execute(() -> {
            JSONObject p = null;
            for (int t = 0; t < 4 && p == null; t++) {
                try {
                    JSONArray a = Unlocker.get(ClipClient.hub(this) + "/api/approvals", ClipClient.token(this)).optJSONArray("pending");
                    for (int i = 0; a != null && i < a.length(); i++) if (id.equals(a.getJSONObject(i).optString(field))) p = a.getJSONObject(i);
                } catch (Exception ignored) { }
                if (p == null) SystemClock.sleep(700);
            }
            JSONObject f = p;
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                if (f == null) { Toast.makeText(this, "Approve it from the notification", Toast.LENGTH_LONG).show(); return; }
                if (!front) { Prompts.show(this, f); return; }
                Prompts.here = f.optString("id");
                Prompts.clear(this, Prompts.here);
                Intent prompt = new Intent(this, PromptActivity.class).putExtra("prompt", f.toString());
                // A remote browser must be reviewed before presenting the biometric challenge.
                if (own) prompt.putExtra("answer", "me").putExtra("here", true);
                startActivity(prompt);
            });
        });
    }

    // ---------- links out, files, full screen ----------

    void openOutside(Uri u) {
        if (FastmailActivity.takes(this, u)) { startActivity(new Intent(this, FastmailActivity.class).setData(u)); return; }
        try { startActivity(new Intent(Intent.ACTION_VIEW, u).addCategory(Intent.CATEGORY_BROWSABLE)); }
        catch (Exception e) { Toast.makeText(this, "No app on this phone opens that link", Toast.LENGTH_SHORT).show(); }
    }

    void download(HubWeb w, String url, String disposition, String mime) {
        WebSave.start(this, w, url, disposition, mime);
        if (w.window() && !w.loaded) ui.post(() -> drop(w)); // a new tab that was only a file
    }

    private final WebPick pick = new WebPick(this);

    /** A file that another screen of the app has ready for the next button in a page that asks for one. */
    private static Uri ready;
    private static long readyAt;
    static void ready(Uri u) { ready = u; readyAt = android.os.SystemClock.elapsedRealtime(); }

    boolean choose(ValueCallback<Uri[]> cb, WebChromeClient.FileChooserParams p) {
        Uri u = ready;
        ready = null;
        if (u != null && cur.startsWith("#/apkclean") && android.os.SystemClock.elapsedRealtime() - readyAt < 10 * 60_000) { cb.onReceiveValue(new Uri[]{u}); return true; }
        if (fileCallback != null) fileCallback.onReceiveValue(null);
        fileCallback = cb;
        if (pick.open(p, "Upload to the hub", PICK_FILES)) return true;
        fileCallback = null;
        return false;
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req == RaidPilotUpdate.INSTALL_ACCESS) { appUpdate.accessResult(); return; }
        if (req != PICK_FILES || fileCallback == null) return;
        fileCallback.onReceiveValue(pick.picked(res, data));
        fileCallback = null;
    }

    @Override
    public void onRequestPermissionsResult(int req, String[] p, int[] r) { if (req == WebAsks.REQ) asks.result(); else if (req == WebPick.REQ) pick.allowed(); }

    void fullscreen(View v, WebChromeClient.CustomViewCallback cb) {
        resetExit();
        if (fullscreen != null) { cb.onCustomViewHidden(); return; }
        fullscreen = v;
        fullscreenDone = cb;
        v.setBackgroundColor(0xFF000000);
        root.addView(v, new FrameLayout.LayoutParams(-1, -1));
        content.setVisibility(View.INVISIBLE);
        systemBars(false);
        root.requestApplyInsets();
    }

    void endFullscreen() {
        if (fullscreen == null) return;
        root.removeView(fullscreen);
        fullscreen = null;
        content.setVisibility(View.VISIBLE);
        systemBars(true);
        root.requestApplyInsets();
        if (fullscreenDone != null) fullscreenDone.onCustomViewHidden();
        fullscreenDone = null;
    }

    @SuppressWarnings("deprecation")
    private void systemBars(boolean show) {
        if (Build.VERSION.SDK_INT >= 30) {
            WindowInsetsController c = getWindow().getInsetsController();
            if (c == null) return;
            if (show) c.show(WindowInsets.Type.systemBars());
            else {
                c.hide(WindowInsets.Type.systemBars());
                c.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
            }
        } else {
            getWindow().getDecorView().setSystemUiVisibility(show ? 0 : View.SYSTEM_UI_FLAG_FULLSCREEN
                    | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION | View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY);
        }
    }

    /** Pulling a page down from its top: the arrow follows the finger, and letting go far enough down reloads. */
    void pull(HubWeb w, float down, boolean end) {
        float full = Ui.dp(this, 150);
        if (!w.key.equals(cur) || end || down <= 0) {
            puller.setVisibility(View.GONE);
            if (end && down >= full && w.key.equals(cur)) w.reload();
            return;
        }
        float f = Math.min(1, down / full);
        puller.setVisibility(View.VISIBLE);
        puller.setTranslationY(f * Ui.dp(this, 64) - Ui.dp(this, 42));
        puller.setRotation(f * 300);
        puller.setAlpha(f < 1 ? .35f + f * .4f : 1f);
    }

    // ---------- TV ----------

    @Override
    public void onTvChanged() { if (tv != null) tv.changed(); }

    private void castChanged() {
        update();
        for (HubWeb w : webs.values()) w.castChanged(tv.stateJson());
    }
}
