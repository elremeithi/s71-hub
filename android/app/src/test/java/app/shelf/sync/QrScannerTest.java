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
        ((View)find(root, "QR Scanner").getParent()).performClick();
        Intent launch = shadowOf(home).getNextStartedActivity();
        assertEquals(new ComponentName(home, QrScanner.class), launch.getComponent());
        shadowOf(app).denyPermissions(Manifest.permission.CAMERA);
        QrScanner scanner = Robolectric.buildActivity(QrScanner.class, launch).create().start().resume().get();
        scanner.onWindowFocusChanged(true);
        assertFalse(ReflectionHelpers.<Boolean>getField(scanner, "scanning"));
        QrScanner.setEnabled(app, false);
        find(root, "Menu").performClick();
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

    @Test public void oneScanCopiesAndOpensOnceThenExplicitRescanAndCopyOnly() throws Exception {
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
        callback.barcodeResult(code(view,PartScan.QR+"v1:01234567:"+java.time.Instant.now().plusSeconds(90)));
        assertEquals("unchanged",clips.getPrimaryClip().getItemAt(0).getText().toString());
        assertTrue(QrHistory.entries(app).isEmpty());
        assertNull(shadowOf(scanner).getNextStartedActivity());
        assertTrue(ShadowAlertDialog.getLatestAlertDialog().isShowing());
        assertFalse(PartScan.valid("00000000",42,42));
        assertFalse(PartScan.valid("1234567",99,42));
        assertFalse(PartScan.valid("00000000",200000,42));
        assertTrue(PartScan.valid("01234567",99,42));
    }
}
