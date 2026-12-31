package app.shelf.sync;

import android.annotation.SuppressLint;
import android.graphics.Bitmap;
import android.net.Uri;
import android.net.http.SslError;
import android.os.Message;
import android.view.MotionEvent;
import android.view.View;
import android.webkit.GeolocationPermissions;
import android.webkit.JavascriptInterface;
import android.webkit.PermissionRequest;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.SslErrorHandler;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;

import org.json.JSONObject;

import java.io.ByteArrayInputStream;
import java.util.Collections;

/**
 * The web view of one section: the hub's own pages, one of its apps, a window a page opened, or
 * a Shelf server without a hub. Only pages at its own address load in it; every other link opens
 * in the browser. It holds a browser's sign-in (a cookie) and nothing of the phone's.
 */
final class HubWeb extends WebView {
    final String key;  // hub | app:<id> | win:<n> | srv:<id>
    final String base; // only addresses under this one load here
    private final BrowseActivity a;
    final String shelf; // the Shelf address whose page may cast to a TV, or null
    private volatile boolean onShelf;

    String error = "";  // why its page isn't showing
    boolean reach;      // … because nothing answered
    boolean loaded;     // a page has arrived
    boolean shown;      // a new window has been brought to the front
    long closing;       // when it was asked to close; the page may still say no (unsaved changes)
    int entry;          // where its history stood when the section was last opened; -1: at the next page
    int tries;
    String target = ""; // the address it was sent to
    private final String browser;
    private final String menuAction = "s71hub:menu-" + java.util.UUID.randomUUID() + "-";
    private final String tickerAction = "s71hub:ticker-" + java.util.UUID.randomUUID() + "-";
    private static String tickerScript;
    final String drillAction="s71hub:critical-"+java.util.UUID.randomUUID()+"-";
    private static String drillScript;
    boolean dashboard(String url) {
        if(!hub() || a.signedOut || !error.isEmpty() || !base.equals(a.base)
                || url==null || !HubUrl.inside(base,url)) return false;
        String root=base.replaceAll("/+$","")+"/";
        return url.equals(root) || url.equals(root+"#/home") || url.equals(root+"#/app/raidpilot");
    }
    void attachDrill(String feedback) {
        if(!dashboard(getUrl())) return;
        if(drillScript==null) {
            try(java.io.InputStream in=getContext().getAssets().open("critical-test.js")){
                drillScript=new String(MalStudy.bytes(in,16384),java.nio.charset.StandardCharsets.UTF_8);
            } catch(java.io.IOException e){return;}
        }
        if (feedback.isEmpty() || feedback.equals("Test acknowledged"))
            feedback = (feedback.isEmpty() ? "" : feedback + "\n") + Critical.dashboardStatus(a);
        evaluateJavascript(drillScript+"("+JSONObject.quote(drillAction)+","+JSONObject.quote(feedback)+","+(feedback.startsWith("Notification submitted") || Critical.testActive(a))+");",null);
    }

    static boolean tickerPage(String key, String base, String url) {
        return "hub".equals(key) && HubUrl.isPage(base, url, "settings") && url.endsWith("#/settings");
    }

    void attachTicker() {
        if (!tickerPage(key, a.base, getUrl()) || a.signedOut || !error.isEmpty()) return;
        if (tickerScript == null) {
            try (java.io.InputStream in = getContext().getAssets().open("ticker-settings.js")) {
                tickerScript = new String(MalStudy.bytes(in, 16384), java.nio.charset.StandardCharsets.UTF_8);
            } catch (java.io.IOException e) { return; }
        }
        evaluateJavascript(tickerScript + "(" + org.json.JSONObject.quote(tickerAction) + ","
                + CryptoTicker.enabled(a) + ");", null);
    }

    final ActivityCopy activityCopy = new ActivityCopy();

    @SuppressLint("SetJavaScriptEnabled")
    HubWeb(BrowseActivity a, String key, String base, String shelf) {
        super(a);
        this.a = a;
        this.key = key;
        this.base = base;
        this.shelf = shelf;
        WebSettings s = getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setMediaPlaybackRequiresUserGesture(false);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        s.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        s.setSupportMultipleWindows(true); // links to a new tab get a window of their own here
        browser = s.getUserAgentString();
        name();
        setBackgroundColor(a.getColor(R.color.bg));
        setWebViewClient(new Client());
        setWebChromeClient(new Chrome());
        setDownloadListener((url, ua, disposition, mime, length) -> a.download(this, url, disposition, mime));
        // The one object a page can call: Shelf's Play on a TV. It hands out no secrets and does
        // nothing but show the TV list or play a file of that same Shelf, and it answers only
        // while Shelf's own page is open (see Bridge). No other section has it.
        if (shelf != null) addJavascriptInterface(new Bridge(), "ShelfApp");
    }

    /**
     * The hub leaves out its own menu and top bar when it sees this name, and its sign-in page
     * offers "Approve on this phone" when the phone is set up for that. It's a hint about the
     * screen, nothing more: any browser could send it, and it gives no access to anything.
     */
    void name() {
        boolean ready = Unlocker.canApprove(a);
        String n = browser + " S71HubApp/" + a.version() + (ready ? " (approve)" : "");
        if (ready && hub() && HubUrl.inside(ClipClient.hub(a), base)) n += " (review)";
        if (!n.equals(getSettings().getUserAgentString())) getSettings().setUserAgentString(n);
    }

    /**
     * Hides the menu, top bar and Panic button of a hub from before it left them out by itself:
     * the app has its own. A newer hub has marked its page already, and nothing happens. A style
     * sheet made this way works under the hub's content rules, and changes nothing but the look.
     */
    private static final String ONE_MENU = "(function(d){var h=d.documentElement;"
            + "if(!h||location.pathname!=='/'||d.s71one||h.classList.contains('in-app'))return;"
            + "var s=new CSSStyleSheet();s.replaceSync('.mobile-top,nav.side,.scrim,.pn-btn{display:none!important}');"
            + "d.adoptedStyleSheets=[].concat(Array.from(d.adoptedStyleSheets||[]),s);d.s71one=true})(document)";

    private void oneMenu(String url) {
        if ((hub() || window()) && base.equals(a.base) && mine(url)) evaluateJavascript(ONE_MENU, null);
        if (hub() && base.equals(a.base) && mine(url) && HubUrl.path(url).equals("/"))
            evaluateJavascript("document.raidMenuAction="+org.json.JSONObject.quote(menuAction),null);
    }

    boolean hub() { return key.equals("hub"); }

    boolean window() { return key.startsWith("win:"); }

    int index() { return copyBackForwardList().getCurrentIndex(); }

    /** The page the section is on, when it's one that can be opened again. */
    String at() { return getUrl() == null || getUrl().startsWith("blob:") || !mine(getUrl()) || RetiredPartScan.payload(a,getUrl()) ? "" : getUrl(); }

    private boolean mine(String u) { return HubUrl.inside(base, u.startsWith("blob:") ? u.substring(5) : u); }

    void go(String url) {
        if (RetiredPartScan.payload(a,url)) { RetiredPartScan.tell(a); return; }
        error = "";
        loaded = false;
        target = url;
        loadUrl(url);
        a.watch(this);
    }

    // ---------- where links go ----------

    private final class Client extends WebViewClient {
        @Override
        public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r) {
            String u = r.getUrl().toString();
            if (RetiredPartScan.payload(a,u)) {
                if (r.isForMainFrame() && r.hasGesture()) RetiredPartScan.tell(a);
                return true;
            }
            // A frame inside a page may show another site (the isolated browser, a mail app). It
            // stays in its frame, and can't call on the phone's apps.
            if (!r.isForMainFrame()) return !u.matches("(?i)(https?|about|blob|data):.*");
            if (u.startsWith("s71hub:timeline-")) {
                if (r.hasGesture() && v.isShown() && v.hasWindowFocus()) a.timeline.request(HubWeb.this,u);
                return true;
            }
            if (u.startsWith("s71hub:menu-")) {
                if (u.startsWith(menuAction) && hub() && base.equals(a.base) && r.hasGesture()
                        && v.isShown() && v.hasWindowFocus() && !a.signedOut && error.isEmpty()
                        && v.getUrl()!=null && mine(v.getUrl()) && HubUrl.path(v.getUrl()).equals("/")) {
                    String route=u.substring(menuAction.length());
                    String dest=route.startsWith("app/") ? "app:"+route.substring(4) : "#/"+route;
                    Go.Target t=Go.find(a,dest);
                    if (dest.equals("#/marketnews")) t=new Go.Target(dest,"Crypto market news",R.drawable.ic_market,Go.Kind.PAGE);
                    if (t!=null) MenuPins.ask(a,dest,t.name,t.icon);
                    else MenuPins.unavailable(a);
                }
                return true;
            }
            if(u.startsWith("s71hub:critical-")){
                if(!r.hasGesture() || !v.isShown() || !v.hasWindowFocus() || !dashboard(v.getUrl())) return true;
                if(u.equals(drillAction+"test")) attachDrill(Critical.test(a));
                else if(u.equals(drillAction+"ack")) {Critical.endTest(a);attachDrill("Test acknowledged");}
                else if(u.equals(drillAction+"settings")) a.startActivity(new android.content.Intent(a,AlertsActivity.class));
                return true;
            }
            if (u.startsWith("s71hub:ticker-")) {
                if (r.hasGesture() && v.isShown() && v.hasWindowFocus() && !a.signedOut
                        && tickerPage(key, a.base, v.getUrl()) && error.isEmpty()
                        && (u.equals(tickerAction + "on") || u.equals(tickerAction + "off"))) {
                    TickerActivity.setEnabled(a, u.equals(tickerAction + "on"));
                    a.tickerChanged();
                }
                attachTicker();
                return true;
            }
            if (u.equals("about:blank")) return false;
            if (mine(u)) return !u.startsWith("blob:") && sent(u);
            if (u.startsWith("s71hub:review?")) {
                if (hub() && r.hasGesture() && HubUrl.reviewPage(ClipClient.hub(a), v.getUrl()))
                    a.approveHere(r.getUrl(), false);
            } else if (u.startsWith("s71hub:approve?") && v.getUrl() != null && a.isSignIn(v.getUrl())) a.approveHere(r.getUrl(), true);
            else if (u.startsWith("s71hub:go?")) { if (v.getUrl() != null && a.isPlaces(v.getUrl())) a.goTo(r.getUrl()); }
            else outside(r.getUrl(), r.hasGesture());
            if (window() && !loaded) a.drop(HubWeb.this); // a new tab for another site: it's in the browser now
            return true;
        }

        /** A link inside the hub: to another section, or to a page of this one. */
        private boolean sent(String u) {
            boolean fresh = window() && !loaded;
            if (!a.route(HubWeb.this, u)) { target = u; return false; }
            if (fresh) a.drop(HubWeb.this);
            return true;
        }

        /** The last word, also for forms and redirects, which the method above isn't asked about. */
        @Override
        public WebResourceResponse shouldInterceptRequest(WebView v, WebResourceRequest r) {
            if (RetiredPartScan.payload(a,r.getUrl().toString()))
                return new WebResourceResponse("text/plain", "utf-8", 410, "Retired integration", Collections.emptyMap(), new ByteArrayInputStream(new byte[0]));
            if (!r.isForMainFrame() || HubUrl.origin(r.getUrl().toString()) == null || mine(r.getUrl().toString())) return null;
            return new WebResourceResponse("text/plain", "utf-8", 403, "Not opened here", Collections.emptyMap(), new ByteArrayInputStream(new byte[0]));
        }

        @Override
        public void onPageStarted(WebView v, String url, Bitmap icon) {
            if (RetiredPartScan.payload(a,url)) { stopLoading(); RetiredPartScan.tell(a); return; }
            error = "";
            onShelf = shelf != null && HubUrl.inside(shelf, url);
            if (url.equals("about:blank")) return;
            if (mine(url)) target = url;
            else {
                stopLoading();
                a.failed(HubWeb.this, "That page isn't on your hub, so it isn't opened here.", false);
            }
        }

        @Override
        public void doUpdateVisitedHistory(WebView v, String url, boolean reload) {
            if (RetiredPartScan.payload(a,url)) {
                stopLoading();
                // Same-document script hash changes may not reach shouldOverrideUrlLoading.
                // Replace the retired fragment without copying it or persisting it in native state.
                if (mine(url) && HubUrl.path(url).equals("/")) evaluateJavascript("history.replaceState(null,'','#/partscan-retired')",null);
                RetiredPartScan.tell(a);
                return;
            }
            if (url.equals("about:blank")) { if (closing > 0) a.drop(HubWeb.this); return; }
            if (!error.isEmpty()) return;
            loaded = true;
            oneMenu(url);
            a.moved(HubWeb.this, url);
            attachDrill("");
            attachTicker();
        }

        @Override
        public void onPageFinished(WebView v, String url) {
            if (closing > 0 && url.equals("about:blank")) { a.drop(HubWeb.this); return; }
            if (!error.isEmpty()) return;
            oneMenu(url); // once more: the first time may have been a moment too soon for the new page
            a.arrived(HubWeb.this);
            attachDrill("");
            activityCopy.attach(HubWeb.this, key, a.base, url);
            attachTicker();
        }

        @Override
        public void onReceivedError(WebView v, WebResourceRequest r, WebResourceError e) {
            if (!r.isForMainFrame()) return;
            if (!error.isEmpty()) return; // said already, and better (a certificate that isn't valid)
            boolean reach = e.getErrorCode() == ERROR_HOST_LOOKUP || e.getErrorCode() == ERROR_CONNECT || e.getErrorCode() == ERROR_TIMEOUT || e.getErrorCode() == ERROR_IO
                    || String.valueOf(e.getDescription()).matches(".*(DISCONNECTED|UNREACHABLE|TIMED_OUT|REFUSED|RESET|CLOSED|NOT_RESOLVED|NETWORK_CHANGED).*");
            if (e.getErrorCode() == ERROR_FAILED_SSL_HANDSHAKE) a.failed(HubWeb.this, "It didn't answer with a safe connection (https).", false);
            else a.failed(HubWeb.this, reach ? "It isn't answering. The phone may be offline, or this address works only at home." : "The page didn't load: " + e.getDescription() + ".", reach);
        }

        @Override
        public void onReceivedSslError(WebView v, SslErrorHandler h, SslError e) {
            h.cancel(); // never past a bad certificate
            String o = HubUrl.origin(e.getUrl());
            if (o != null && o.equals(HubUrl.origin(base)))
                a.failed(HubWeb.this, "Its certificate isn't valid " + (e.hasError(SslError.SSL_EXPIRED) ? "(it ran out)" : e.hasError(SslError.SSL_IDMISMATCH) ? "(it's for another address)" : "(this phone doesn't trust who made it)")
                        + ", so this may not be your hub. The app doesn't go on. Renew the certificate, or install your own certificate authority on this phone.", false);
        }

        @Override
        public boolean onRenderProcessGone(WebView v, RenderProcessGoneDetail d) {
            a.gone(HubWeb.this, d.didCrash());
            return true;
        }
    }

    private void outside(Uri u, boolean tapped) {
        if (HubUrl.leaves(u.toString(), tapped)) a.openOutside(u);
    }

    // ---------- what pages may ask for ----------

    private final class Chrome extends WebChromeClient {
        @Override public boolean onJsPrompt(WebView v, String url, String message, String value, android.webkit.JsPromptResult result) {
            if (!activityCopy.channel.equals(message)) return super.onJsPrompt(v,url,message,value,result);
            if (v.isShown() && v.hasWindowFocus() && ActivityCopy.allowed(key,a.base,url)
                    && ActivityCopy.allowed(key,a.base,v.getUrl()) && ActivityCopy.copy(a,value)) {
                result.confirm("copied");
            } else result.cancel();
            return true;
        }

        @Override public void onProgressChanged(WebView v, int p) { a.progress(HubWeb.this, p); }
        @Override public void onReceivedTitle(WebView v, String t) { a.titled(HubWeb.this); }
        @Override public boolean onShowFileChooser(WebView v, ValueCallback<Uri[]> cb, FileChooserParams p) { return a.choose(cb, p); }
        @Override public void onShowCustomView(View v, CustomViewCallback cb) { a.fullscreen(v, cb); }
        @Override public void onHideCustomView() { a.endFullscreen(); }
        @Override public void onCloseWindow(WebView v) { if (window()) a.drop(HubWeb.this); }

        @Override
        public boolean onCreateWindow(WebView v, boolean dialog, boolean tapped, Message result) {
            if (!tapped) return false;
            ((WebViewTransport) result.obj).setWebView(a.newWindow(base));
            result.sendToTarget();
            return true;
        }

        // Camera and microphone: only for this section's own pages (not a site shown in a frame), and after asking.
        @Override
        public void onPermissionRequest(PermissionRequest r) {
            if (mine(r.getOrigin().toString())) a.asks.media(r, key); else r.deny();
        }
        @Override public void onPermissionRequestCanceled(PermissionRequest r) { a.asks.cancel(r); }

        @Override
        public void onGeolocationPermissionsShowPrompt(String origin, GeolocationPermissions.Callback cb) {
            if (mine(origin)) a.asks.location(origin, cb); else cb.invoke(origin, false, false);
        }
    }

    // ---------- pull down to reload ----------

    // The hub's pages scroll inside themselves, so the view's own scroll position says nothing.
    // Android reports a pull only when nothing under the finger can scroll further up, and maps
    // that use the gesture themselves don't report it at all. The report comes a moment after
    // the touch it's about, so whether a finger is down is kept here.
    private float lastX, lastY, fromX, fromY = -1;
    private boolean finger;

    @Override
    protected boolean overScrollBy(int dx, int dy, int sx, int sy, int rx, int ry, int mx, int my, boolean touch) {
        if (finger && dy < 0 && sy <= 0 && fromY < 0 && !window()) { fromX = lastX; fromY = lastY; }
        return super.overScrollBy(dx, dy, sx, sy, rx, ry, mx, my, touch);
    }

    @SuppressLint("ClickableViewAccessibility")
    @Override
    public boolean onTouchEvent(MotionEvent e) {
        if (!a.drawerSwipe.finishes(this,e)) return pageTouch(e);
        // Cancel the underlying click and any pending refresh before opening the existing drawer.
        MotionEvent cancel=MotionEvent.obtain(e);
        cancel.setAction(MotionEvent.ACTION_CANCEL);
        try { pageTouch(cancel); } finally { cancel.recycle(); }
        a.openFromEdge(this);
        return true;
    }

    @SuppressLint("ClickableViewAccessibility")
    private boolean pageTouch(MotionEvent e) {
        int act = e.getActionMasked();
        if (act == MotionEvent.ACTION_DOWN) { fromY = -1; finger = true; }
        else if (act == MotionEvent.ACTION_POINTER_DOWN) { finger = false; if (fromY >= 0) a.pull(this, 0, true); fromY = -1; }
        lastX = e.getX();
        lastY = e.getY();
        if (fromY >= 0) {
            float down = Math.abs(lastX - fromX) > Math.max(lastY - fromY, 0) ? 0 : lastY - fromY;
            boolean end = act == MotionEvent.ACTION_UP || act == MotionEvent.ACTION_CANCEL;
            a.pull(this, act == MotionEvent.ACTION_CANCEL ? 0 : down, end);
            if (end) fromY = -1;
        }
        if (act == MotionEvent.ACTION_UP || act == MotionEvent.ACTION_CANCEL) finger = false;
        return super.onTouchEvent(e);
    }

    // ---------- Shelf's Play on a TV (see castApp in Shelf's app.js) ----------

    private final class Bridge {
        @JavascriptInterface
        public String state() { return onShelf ? a.tv.stateJson() : "{\"active\":false}"; }

        @JavascriptInterface
        public void cast(String json) {
            a.runOnUiThread(() -> {
                if (!onShelf) return;
                try {
                    JSONObject j = new JSONObject(json);
                    a.tv.cast(a.shelfClient(HubWeb.this, shelf), j.getString("path"), j.optString("name", j.getString("path")), j.optBoolean("convert"));
                } catch (Exception ignored) { }
            });
        }

        @JavascriptInterface
        public void pick() { a.runOnUiThread(() -> { if (onShelf) a.tv.pick(); }); }
    }

    /** Tells Shelf's page whether a TV is connected. */
    void castChanged(String json) {
        if (onShelf) evaluateJavascript("window.shelfCastChanged && shelfCastChanged(" + json + ")", null);
    }
}
