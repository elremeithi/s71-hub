package app.shelf.sync;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.graphics.Insets;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Message;
import android.view.WindowInsets;
import android.webkit.CookieManager;
import android.webkit.PermissionRequest;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.Toast;

import java.io.ByteArrayInputStream;
import java.util.Collections;
import java.util.Locale;

/**
 * Fastmail itself on a tablet, in the layout computers get, kept open beside the hub. The sign-in
 * is Fastmail's own and stays in this app's web storage: nothing goes through the hub, and none
 * of the hub's pages can see it. Only Fastmail's pages load here; every link in a message opens in
 * the browser. A phone doesn't get this screen: Fastmail's own app is better there.
 */
public class FastmailActivity extends Activity {
    static final String HOME = "https://app.fastmail.com/?ui=desktop";
    private static final int PICK = 41;

    private FrameLayout root;
    private WebView web;
    private ValueCallback<Uri[]> files;

    /** Whether a link opens on this screen. */
    static boolean takes(Context c, Uri u) {
        return "https".equals(u.getScheme()) && "app.fastmail.com".equalsIgnoreCase(u.getHost()) && c.getResources().getConfiguration().smallestScreenWidthDp >= 600;
    }

    /** Fastmail's own pages: its app, its sign-in and the settings that open from it. */
    static boolean own(Uri u) {
        String h = u.getHost();
        if (h == null || !"https".equals(u.getScheme()) || u.getPort() != -1 && u.getPort() != 443 || u.getUserInfo() != null) return false;
        h = h.toLowerCase(Locale.ROOT);
        return h.equals("fastmail.com") || h.endsWith(".fastmail.com");
    }

    /**
     * The browser's name as a computer's, like "Desktop site" in Chrome. Fastmail looks at it to pick
     * a layout, and gives Android the phone's; the address below says it only for the page it opens.
     */
    static String computer(String ua) {
        return ua.replaceFirst("\\([^)]*Android[^)]*\\)", "(X11; Linux x86_64)").replace(" Version/4.0", "").replace(" Mobile", "");
    }

    /** Folders, list and message fit side by side from 992 points; on a narrower screen all of it is somewhat smaller. */
    static final int ROOM = 1000;

    private void fit() {
        int dp = Math.round(web.getWidth() / getResources().getDisplayMetrics().density);
        if (dp <= 0) return;
        web.evaluateJavascript("(function(w){var d=document,m=d.querySelector('meta[name=viewport]');"
                + "if(!d.head||!/(^|\\.)fastmail\\.com$/.test(location.hostname))return;"
                + "if(!m){m=d.createElement('meta');m.name='viewport';d.head.appendChild(m)}"
                + "if(m.content!==w)m.content=w})('" + (dp < ROOM ? "width=" + ROOM : "width=device-width, initial-scale=1") + "')", null);
    }

    /** The same address, asking for the layout of a computer. */
    static String wide(Uri u) {
        return u == null || !own(u) ? HOME : u.getQueryParameter("ui") != null ? u.toString() : u.buildUpon().appendQueryParameter("ui", "desktop").build().toString();
    }

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        root = new FrameLayout(this);
        root.setBackgroundColor(getColor(R.color.pane));
        setContentView(root);
        if (Build.VERSION.SDK_INT >= 30) {
            getWindow().setDecorFitsSystemWindows(false);
            root.setOnApplyWindowInsetsListener((v, w) -> {
                Insets i = w.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                root.setPadding(i.left, i.top, i.right, Math.max(i.bottom, w.getInsets(WindowInsets.Type.ime()).bottom));
                return WindowInsets.CONSUMED;
            });
        }
        open(b == null ? null : b.getBundle("web"));
    }

    @SuppressLint("SetJavaScriptEnabled")
    private void open(Bundle was) {
        web = new WebView(this);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        s.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        s.setSupportMultipleWindows(true);
        s.setUserAgentString(computer(s.getUserAgentString()));
        s.setUseWideViewPort(true);
        s.setLoadWithOverviewMode(true);
        web.addOnLayoutChangeListener((v, l, t, r, b, ol, ot, or, ob) -> { if (r - l != or - ol) fit(); });
        web.setBackgroundColor(getColor(R.color.bg));
        web.setWebViewClient(new Client());
        web.setWebChromeClient(new Chrome());
        web.setDownloadListener((url, ua, disposition, mime, length) -> WebSave.start(this, web, url, disposition, mime));
        root.addView(web, new FrameLayout.LayoutParams(-1, -1));
        if (was == null || web.restoreState(was) == null) web.loadUrl(wide(getIntent().getData()));
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        setIntent(i);
        // Opened from the hub again: it stays as it was, unless the link is to a page of its own.
        Uri u = i.getData();
        if (u != null && own(u) && u.getPath() != null && u.getPath().length() > 1) web.loadUrl(wide(u));
    }

    @Override
    protected void onSaveInstanceState(Bundle b) {
        super.onSaveInstanceState(b);
        Bundle w = new Bundle();
        web.saveState(w);
        b.putBundle("web", w);
    }

    @Override protected void onPause() { super.onPause(); CookieManager.getInstance().flush(); } // the sign-in outlives the app

    @Override
    protected void onDestroy() {
        root.removeAllViews();
        web.destroy();
        super.onDestroy();
    }

    @SuppressWarnings("deprecation")
    @Override
    public void onBackPressed() {
        if (web.canGoBack()) web.goBack(); else moveTaskToBack(true); // it stays open
    }

    private void outside(Uri u) {
        if (!HubUrl.leaves(u.toString(), true)) return;
        try { startActivity(new Intent(Intent.ACTION_VIEW, u).addCategory(Intent.CATEGORY_BROWSABLE)); }
        catch (Exception e) { Toast.makeText(this, "No app here opens that link", Toast.LENGTH_SHORT).show(); }
    }

    private final class Client extends WebViewClient {
        @Override
        public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r) {
            if (!r.isForMainFrame()) return !r.getUrl().toString().matches("(?i)(https|about|blob|data):.*");
            if (own(r.getUrl())) return false;
            if (r.hasGesture()) outside(r.getUrl());
            return true;
        }

        /** The last word, also for forms and redirects, which the method above isn't asked about. */
        @Override
        public WebResourceResponse shouldInterceptRequest(WebView v, WebResourceRequest r) {
            // An attachment comes from another of Fastmail's names and is a download, not a page.
            if (!r.isForMainFrame() || own(r.getUrl()) || attachment(r.getUrl())) return null;
            return new WebResourceResponse("text/plain", "utf-8", 403, "Not opened here", Collections.emptyMap(), new ByteArrayInputStream(new byte[0]));
        }

        @Override public void onPageCommitVisible(WebView v, String url) { fit(); }
        @Override public void onPageFinished(WebView v, String url) { fit(); }

        @Override
        public boolean onRenderProcessGone(WebView v, RenderProcessGoneDetail d) {
            root.removeAllViews();
            v.destroy();
            open(null);
            return true;
        }
    }

    static boolean attachment(Uri u) {
        String h = u.getHost();
        return h != null && "https".equals(u.getScheme()) && h.toLowerCase(Locale.ROOT).endsWith(".fastmailusercontent.com");
    }

    private final WebPick pick = new WebPick(this);

    @Override public void onRequestPermissionsResult(int req, String[] p, int[] r) { super.onRequestPermissionsResult(req, p, r); if (req == WebPick.REQ) pick.allowed(); }

    private final class Chrome extends WebChromeClient {
        @Override
        public boolean onShowFileChooser(WebView v, ValueCallback<Uri[]> cb, FileChooserParams p) {
            if (files != null) files.onReceiveValue(null);
            files = cb;
            if (pick.open(p, "Attach", PICK)) return true;
            files = null;
            return false;
        }

        /** A link that wants a window: Fastmail's own page opens here, a download is one, the rest go to the browser. */
        @Override
        public boolean onCreateWindow(WebView v, boolean dialog, boolean tapped, Message result) {
            if (!tapped) return false;
            WebView w = new WebView(FastmailActivity.this);
            w.setWebViewClient(new WebViewClient() {
                private boolean done;

                private boolean go(Uri u) {
                    if (u.toString().equals("about:blank")) return false;
                    if (done) return true;
                    done = true;
                    if (own(u)) web.loadUrl(wide(u));
                    else if (attachment(u)) WebSave.start(FastmailActivity.this, web, u.toString(), null, null);
                    else outside(u);
                    w.post(w::destroy);
                    return true;
                }

                @Override public boolean shouldOverrideUrlLoading(WebView x, WebResourceRequest r) { return go(r.getUrl()); }

                @Override
                public WebResourceResponse shouldInterceptRequest(WebView x, WebResourceRequest r) { // the window opened with the address in it
                    Uri u = r.getUrl();
                    x.post(() -> go(u));
                    return new WebResourceResponse("text/plain", "utf-8", 204, "Opened elsewhere", Collections.emptyMap(), new ByteArrayInputStream(new byte[0]));
                }
            });
            ((WebView.WebViewTransport) result.obj).setWebView(w);
            result.sendToTarget();
            return true;
        }

        @Override public void onPermissionRequest(PermissionRequest r) { r.deny(); }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req != PICK || files == null) return;
        files.onReceiveValue(pick.picked(res, data));
        files = null;
    }
}
