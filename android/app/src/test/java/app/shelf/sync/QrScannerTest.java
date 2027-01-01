package app.shelf.sync;

import android.Manifest;
import android.app.Application;
import android.app.AlertDialog;
import android.widget.BaseAdapter;
import org.robolectric.shadows.ShadowAlertDialog;
import android.content.*;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.view.*;
import android.widget.TextView;

import com.google.zxing.*;
import com.google.zxing.common.BitMatrix;
import com.google.zxing.qrcode.QRCodeWriter;
import com.journeyapps.barcodescanner.*;

import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;
import org.robolectric.annotation.Implementation;
import org.robolectric.annotation.Implements;
import org.robolectric.util.ReflectionHelpers;

import java.util.Collections;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = 34, application = Application.class, instrumentedPackages = "com.journeyapps.barcodescanner",
        shadows = QrScannerTest.Camera.class)
public class QrScannerTest {
    // Only the camera hardware is substituted. Use the activity's real QR decoder and callback.
    @Implements(value = CameraPreview.class, isInAndroidSdk = false)
    public static class Camera extends org.robolectric.shadows.ShadowViewGroup {
        @Implementation protected void resume() {}
        @Implementation protected void pause() {}
    }

    private final Application app = RuntimeEnvironment.getApplication();

    private static View find(View v, String label) {
        if (label.equals(v.getContentDescription()) || v instanceof TextView && label.contentEquals(((TextView)v).getText())) return v;
        if (v instanceof ViewGroup) {
            ViewGroup group = (ViewGroup)v;
            for (int i = 0; i < group.getChildCount(); i++) {
                View hit = find(group.getChildAt(i), label);
                if (hit != null) return hit;
            }
        }
        return null;
    }

    @Test public void actualLauncherMenuStartsScannerAndHonorsToggle() {
        Hub.saveAddresses(app, "https://hub.example.invalid", "");
        shadowOf(app).grantPermissions(Manifest.permission.POST_NOTIFICATIONS);
        BrowseActivity home = Robolectric.buildActivity(BrowseActivity.class).create().get();
        home.signedOut = true;
        View root = home.getWindow().getDecorView();
        find(root, "Menu").performClick();
        Release314Test.tap(home,"Utilities");
        ((View)find(root, "QR Scanner").getParent()).performClick();
        Intent launch = shadowOf(home).getNextStartedActivity();
        assertEquals(new ComponentName(home, QrScanner.class), launch.getComponent());
        shadowOf(app).denyPermissions(Manifest.permission.CAMERA);
        QrScanner scanner = Robolectric.buildActivity(QrScanner.class, launch).create().start().resume().get();
        scanner.onWindowFocusChanged(true);
        assertFalse(ReflectionHelpers.<Boolean>getField(scanner, "scanning"));
        QrScanner.setEnabled(app, false);
        find(root, "Menu").performClick();
        Release314Test.tap(home,"Utilities");
        assertNull(find(root, "QR Scanner"));
        assertNotNull(find(root, "QR Scanner settings"));
    }

    @Test public void launcherAndPinRouteToScannerEvenWithoutHub() {
        ShortcutManager manager = app.getSystemService(ShortcutManager.class);
        shadowOf(manager).setMaxShortcutCountPerActivity(5);
        Hub.used(app, null);
        ShortcutInfo qr = manager.getDynamicShortcuts().stream().filter(s -> s.getId().equals(Go.QR.id())).findFirst().get();
        Intent shortcut = qr.getIntent();
        Go.pin(app, Go.QR);
        assertTrue(manager.getPinnedShortcuts().stream().anyMatch(s -> s.getId().equals(Go.QR.id())));
        assertEquals(Go.info(app, Go.QR, 0).getIntent().getStringExtra("go"), shortcut.getStringExtra("go"));
        assertEquals(new ComponentName(app, DoActivity.class), shortcut.getComponent());
        DoActivity route = Robolectric.buildActivity(DoActivity.class, shortcut).create().get();
        Intent launch = shadowOf(route).getNextStartedActivity();
        assertEquals(new ComponentName(app, QrScanner.class), launch.getComponent());
        QrScanner.setEnabled(app, false);
        assertThrows(IllegalArgumentException.class, () -> manager.createShortcutResultIntent(qr));
        assertNull(Go.find(app, "do:qr"));
        assertFalse(manager.getDynamicShortcuts().stream().anyMatch(s -> s.getId().equals(Go.QR.id())));
        // Simulate a stale icon starting a fresh task with camera access already granted.
        shadowOf(app).grantPermissions(Manifest.permission.CAMERA);
        DoActivity stale = Robolectric.buildActivity(DoActivity.class, shortcut).create().get();
        Intent cold = shadowOf(stale).getNextStartedActivity();
        QrScanner disabled = Robolectric.buildActivity(QrScanner.class, cold).create().get();
        assertTrue(disabled.isFinishing());
        assertNull(ReflectionHelpers.getField(disabled, "preview"));
        QrScanner.setEnabled(app, true);
        assertNotNull(manager.createShortcutResultIntent(qr));
        assertNotNull(Go.find(app, "do:qr"));
        QrScanner restored = Robolectric.buildActivity(QrScanner.class, launch).create().start().resume().get();
        restored.onWindowFocusChanged(true);
        assertTrue(ReflectionHelpers.<Boolean>getField(restored, "scanning"));
        restored.onWindowFocusChanged(false);
        assertFalse(ReflectionHelpers.<Boolean>getField(restored, "scanning"));
    }

    private static BarcodeResult code(BarcodeView view, String text) throws Exception {
        BitMatrix image = new QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, 256, 256);
        int[] pixels = new int[256 * 256];
        for (int i = 0; i < pixels.length; i++) pixels[i] = image.get(i % 256, i / 256) ? 0xff000000 : 0xffffffff;
        Result r = view.getDecoderFactory().createDecoder(Collections.emptyMap()).decode(new RGBLuminanceSource(256, 256, pixels));
        assertNotNull(r);
        return new BarcodeResult(r, null);
    }

    @Implements(ClipboardManager.class)
    public static class Denied extends org.robolectric.shadows.ShadowClipboardManager {
        @Implementation public void setPrimaryClip(ClipData data) { throw new SecurityException(); }
    }

    @Test @Config(shadows={Camera.class,Denied.class})
    public void dashboardQrStillOpensWhenCopyDenied() throws Exception {
        browser("http");
        Hub.saveAddresses(app, "https://hub.example.invalid", "");
        shadowOf(app).grantPermissions(Manifest.permission.CAMERA, Manifest.permission.POST_NOTIFICATIONS);
        BrowseActivity home = Robolectric.buildActivity(BrowseActivity.class).create().get();
        home.signedOut = true;
        home.getWindow().getDecorView().findViewWithTag("bottom-shortcut-do:qr").performClick();
        Intent launch = shadowOf(home).getNextStartedActivity();
        assertEquals(new ComponentName(home, QrScanner.class),launch.getComponent());
        QrScanner scanner = Robolectric.buildActivity(QrScanner.class,launch).create().start().resume().get();
        scanner.onWindowFocusChanged(true);
        BarcodeView view = ReflectionHelpers.getField(scanner, "preview");
        String link = "http://example.invalid:8080/test";
        ReflectionHelpers.<BarcodeCallback>getField(view, "callback").barcodeResult(code(view,link));
        assertEquals(link,shadowOf(scanner).getNextStartedActivity().getDataString());
        assertTrue(ReflectionHelpers.<TextView>getField(scanner, "status").getText().toString().contains("Could not copy"));
    }

    @Test public void rotationKeepsButtonsWithoutRepeatingScan() throws Exception {
        browser("https");
        shadowOf(app).grantPermissions(Manifest.permission.CAMERA);
        org.robolectric.android.controller.ActivityController<QrScanner> c = Robolectric.buildActivity(QrScanner.class).setup().windowFocusChanged(true);
        BarcodeView view = ReflectionHelpers.getField(c.get(),"preview");
        String link = "https://example.invalid/rotate";
        ReflectionHelpers.<BarcodeCallback>getField(view,"callback").barcodeResult(code(view,link));
        assertNotNull(shadowOf(c.get()).getNextStartedActivity());
        c.recreate().windowFocusChanged(true);
        assertNull(shadowOf(c.get()).getNextStartedActivity());
        View button=find(c.get().getWindow().getDecorView(),"Open link");
        assertTrue(button.isShown());
        button.performClick();
        assertEquals(link,shadowOf(c.get()).getNextStartedActivity().getDataString());
        assertEquals(1,QrHistory.entries(app).size());
    }

    private void browser(String scheme) {
        android.content.pm.ResolveInfo match = new android.content.pm.ResolveInfo();
        match.activityInfo = new android.content.pm.ActivityInfo();
        match.activityInfo.packageName = "fixture.browser";
        match.activityInfo.name = "fixture.browser.Main";
        match.activityInfo.exported = true;
        match.isDefault = true;
        shadowOf(app.getPackageManager()).addResolveInfoForIntent(
            new Intent(Intent.ACTION_VIEW, android.net.Uri.parse(scheme + "://")).addCategory(Intent.CATEGORY_BROWSABLE), match);
    }

    @Test public void missingBrowserThenRetry() throws Exception {
        shadowOf(app).grantPermissions(Manifest.permission.CAMERA);
        QrScanner scanner = Robolectric.buildActivity(QrScanner.class).create().start().resume().get();
        scanner.onWindowFocusChanged(true);
        BarcodeView view = ReflectionHelpers.getField(scanner, "preview");
        String raw = " HTTPS://hub.s71nas.com/test?q=1#fragment ";
        ReflectionHelpers.<BarcodeCallback>getField(view, "callback").barcodeResult(code(view, raw));
        assertNull(shadowOf(scanner).getNextStartedActivity());
        View root = scanner.getWindow().getDecorView();
        assertTrue(ReflectionHelpers.<TextView>getField(scanner, "status").getText().toString().contains("No browser"));
        browser("https");
        find(root,"Open link").performClick();
        Intent i = shadowOf(scanner).getNextStartedActivity();
        assertEquals("fixture.browser", i.getComponent().getPackageName());
        assertEquals("https://hub.s71nas.com/test?q=1#fragment", i.getDataString());
        find(root,"Copy").performClick();
        assertEquals(raw,scanner.getSystemService(ClipboardManager.class).getPrimaryClip().getItemAt(0).getText().toString());
        assertEquals(1,QrHistory.entries(app).size());
    }

    @Test public void oneScanCopiesAndOpensOnceThenExplicitRescanAndCopyOnly() throws Exception {
        browser("https");
        shadowOf(app).grantPermissions(Manifest.permission.CAMERA);
        QrScanner scanner = Robolectric.buildActivity(QrScanner.class).create().start().resume().get();
        scanner.onWindowFocusChanged(true);
        BarcodeView view = ReflectionHelpers.getField(scanner, "preview");
        BarcodeCallback callback = ReflectionHelpers.getField(view, "callback");
        String link = "https://example.org/a?q=1&b=2#anchor";
        BarcodeResult result = code(view, link);
        callback.barcodeResult(result);
        ClipboardManager clips = scanner.getSystemService(ClipboardManager.class);
        assertEquals(link, clips.getPrimaryClip().getItemAt(0).getText().toString());
        Intent browser = shadowOf(scanner).getNextStartedActivity();
        assertEquals(Intent.ACTION_VIEW, browser.getAction());
        assertEquals(link, browser.getDataString());
        assertTrue(browser.hasCategory(Intent.CATEGORY_BROWSABLE));
        clips.setPrimaryClip(ClipData.newPlainText("test", "unchanged"));
        callback.barcodeResult(result);
        assertEquals(1, QrHistory.entries(app).size());
        assertEquals("unchanged", clips.getPrimaryClip().getItemAt(0).getText().toString());
        assertNull(shadowOf(scanner).getNextStartedActivity());
        View again = find(scanner.getWindow().getDecorView(), "Scan again");
        again.performClick();
        BarcodeCallback second = ReflectionHelpers.getField(view, "callback");
        String unsafe = "intent://anything#Intent;scheme=file;end";
        second.barcodeResult(code(view, unsafe));
        assertEquals(unsafe, clips.getPrimaryClip().getItemAt(0).getText().toString());
        assertNull(shadowOf(scanner).getNextStartedActivity());
        app.getSharedPreferences("qr_scanner", 0).edit().putBoolean("open", false).apply();
        again.performClick();
        BarcodeCallback stale = ReflectionHelpers.getField(view, "callback");
        scanner.onWindowFocusChanged(false);
        stale.barcodeResult(result);
        assertEquals(unsafe, clips.getPrimaryClip().getItemAt(0).getText().toString());
        assertEquals(2, QrHistory.entries(app).size());
        scanner.onWindowFocusChanged(true);
        ReflectionHelpers.<BarcodeCallback>getField(view, "callback").barcodeResult(result);
        assertEquals(link, clips.getPrimaryClip().getItemAt(0).getText().toString());
        assertNull(shadowOf(scanner).getNextStartedActivity());
        find(scanner.getWindow().getDecorView(), "Open link").performClick();
        assertEquals(link,shadowOf(scanner).getNextStartedActivity().getDataString());
    }

    @Test public void historyStopsCaptureUntilExplicitRescan() throws Exception {
        shadowOf(app).grantPermissions(Manifest.permission.CAMERA);
        QrScanner scanner = Robolectric.buildActivity(QrScanner.class).create().start().resume().get();
        scanner.onWindowFocusChanged(true);
        BarcodeView view = ReflectionHelpers.getField(scanner, "preview");
        BarcodeCallback stale = ReflectionHelpers.getField(view, "callback");
        View root = scanner.getWindow().getDecorView();
        find(root, "History").performClick();
        Intent launch = shadowOf(scanner).getNextStartedActivity();
        assertEquals(new ComponentName(app, QrHistory.class), launch.getComponent());
        assertFalse(ReflectionHelpers.<Boolean>getField(scanner, "scanning"));
        scanner.onWindowFocusChanged(false);
        stale.barcodeResult(code(view, "stale"));
        assertTrue(QrHistory.entries(app).isEmpty());
        scanner.onWindowFocusChanged(true);
        assertFalse(ReflectionHelpers.<Boolean>getField(scanner, "scanning"));
        find(root, "Scan again").performClick();
        BarcodeResult result = code(view, "repeat");
        ReflectionHelpers.<BarcodeCallback>getField(view, "callback").barcodeResult(result);
        find(root, "Scan again").performClick();
        ReflectionHelpers.<BarcodeCallback>getField(view, "callback").barcodeResult(result);
        assertEquals(2, QrHistory.entries(app).size());
        assertNotEquals(QrHistory.entries(app).get(0).id, QrHistory.entries(app).get(1).id);
    }

    @Test public void privateHistoryNavigationWithoutCameraAndSafeActions() {
        browser("https");
        shadowOf(app).denyPermissions(Manifest.permission.CAMERA);
        String link = "https://example.org/a?x=1&y=2#anchor";
        String unsafe = "javascript:alert(1)\n  " + new String(new char[140]).replace((char)0, 'x') + "  ";
        QrHistory.record(app, link);
        QrHistory.record(app, unsafe);
        QrHistory page = Robolectric.buildActivity(QrHistory.class).create().start().resume().get();
        assertNull(shadowOf(page).getNextStartedActivity());
        BaseAdapter rows = ReflectionHelpers.getField(page, "rows");
        assertEquals(2, rows.getCount());
        assertTrue(((QrHistory.Entry)rows.getItem(0)).time > 0);
        assertEquals(unsafe, ((QrHistory.Entry)rows.getItem(0)).text);
        View text = rows.getView(0, null, null);
        assertNull(find(text, "Open"));
        assertFalse(QrScanner.openLink(page, unsafe));
        assertTrue(QrHistory.preview(unsafe).endsWith("…"));
        assertFalse(QrHistory.preview(unsafe).contains("\n"));
        find(text, "Copy").performClick();
        ClipData clip = page.getSystemService(ClipboardManager.class).getPrimaryClip();
        assertEquals(unsafe, clip.getItemAt(0).getText().toString());
        assertTrue(clip.getDescription().getExtras().getBoolean(QrScanner.LOCAL_CLIP));
        assertNull(shadowOf(page).getNextStartedActivity());
        find(text, "Delete").performClick();
        assertEquals(1, rows.getCount());
        find(rows.getView(0, null, null), "Open").performClick();
        Intent browser = shadowOf(page).getNextStartedActivity();
        assertEquals(Intent.ACTION_VIEW, browser.getAction());
        assertEquals(link, browser.getDataString());
        assertTrue(browser.hasCategory(Intent.CATEGORY_BROWSABLE));
        assertEquals(1, QrHistory.entries(app).size());
        View root = page.getWindow().getDecorView();
        find(root, "Save history on this phone").performClick();
        QrHistory.record(app, "do not save");
        assertEquals(1, QrHistory.entries(app).size());
        find(root, "Clear all").performClick();
        AlertDialog confirm = ShadowAlertDialog.getLatestAlertDialog();
        assertEquals(1, rows.getCount());
        confirm.getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
        assertTrue(QrHistory.entries(app).isEmpty());
        assertFalse(QrHistory.saving(app));
    }

    @Test public void historyPersistsAcrossScreensAndIsBounded() {
        for (int i = 0; i <= QrHistory.LIMIT; i++) QrHistory.record(app, "scan " + i);
        QrHistory first = Robolectric.buildActivity(QrHistory.class).create().start().resume().get();
        assertEquals(QrHistory.LIMIT, QrHistory.entries(first).size());
        assertEquals("scan 1", QrHistory.entries(first).get(QrHistory.LIMIT - 1).text);
        first.finish();
        QrHistory second = Robolectric.buildActivity(QrHistory.class).create().start().resume().get();
        assertEquals("scan " + QrHistory.LIMIT, QrHistory.entries(second).get(0).text);
        QrScanner.settings(second);
        ShadowAlertDialog.getLatestAlertDialog().getButton(DialogInterface.BUTTON_NEGATIVE).performClick();
        org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(new ComponentName(app, QrHistory.class), shadowOf(second).getNextStartedActivity().getComponent());
    }

    @Test public void strictLinksAndBoundedZoom() {
        for (String s : new String[]{"https://example.org", "HTTP://host:8080/x", "https://[::1]/"}) assertTrue(s, QrScanner.web(s));
        for (String s : new String[]{"https://user:pw@example.org", "https://@example.org", "file:///foo", "javascript:alert(1)",
                "intent://example.org", "https:foo", "https:///foo", "http://x:65536", "http://x:", "https://a b", "not a URL"})
            assertFalse(s, QrScanner.web(s));
        assertEquals(0, QrScanner.zoomIndex(0, 100, 100, 0));
        assertEquals(10, QrScanner.zoomIndex(5, 200, 100, 10));
        assertEquals(0, QrScanner.zoomIndex(5, -200, 100, 10));
        assertEquals(6, QrScanner.zoomIndex(5, 10, 100, 10));
    }

    @Test public void partScanCodeIsNeverCopiedOrStored() throws Exception {
        shadowOf(app).grantPermissions(Manifest.permission.CAMERA);
        QrScanner scanner=Robolectric.buildActivity(QrScanner.class).create().start().resume().get();
        scanner.onWindowFocusChanged(true);
        BarcodeView view=ReflectionHelpers.getField(scanner,"preview");
        BarcodeCallback callback=ReflectionHelpers.getField(view,"callback");
        ClipboardManager clips=scanner.getSystemService(ClipboardManager.class);
        clips.setPrimaryClip(ClipData.newPlainText("test","unchanged"));
        callback.barcodeResult(code(view,"partscan-pair:v1:00000000:expired"));
        assertEquals("unchanged",clips.getPrimaryClip().getItemAt(0).getText().toString());
        assertTrue(QrHistory.entries(app).isEmpty());
        assertNull(shadowOf(scanner).getNextStartedActivity());
        assertNotNull(find(scanner.getWindow().getDecorView(),RetiredPartScan.MESSAGE));
        assertNull(ShadowAlertDialog.getLatestAlertDialog());
    }
}
