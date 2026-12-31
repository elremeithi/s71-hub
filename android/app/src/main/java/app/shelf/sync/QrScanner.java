package app.shelf.sync;

import android.Manifest;
import android.annotation.SuppressLint;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.*;
import android.content.pm.PackageManager;
import android.content.pm.ShortcutManager;
import android.net.Uri;
import android.os.Bundle;
import android.provider.Settings;
import android.view.*;
import android.widget.*;

import com.google.zxing.BarcodeFormat;
import com.journeyapps.barcodescanner.*;
import java.net.URI;
import java.util.Collections;
import java.util.Locale;

/** A local, explicit scan. Never routes results to the phone pairing flow. */
public final class QrScanner extends Activity {
    private static final int CAMERA = 42;
    private static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences("qr_scanner", MODE_PRIVATE);
    }
    static boolean enabled(Context c) { return Hub.capability(c,"phone-qr") && prefs(c).getBoolean("enabled", true); }
    private static boolean auto(Context c) { return prefs(c).getBoolean("open", true); }

    static void setEnabled(Context c, boolean on) {
        prefs(c).edit().putBoolean("enabled", on).apply();
        // Removing a dynamic entry alone leaves existing home screen copies active.
        try {
            ShortcutManager shortcuts = c.getSystemService(ShortcutManager.class);
            if (on) shortcuts.enableShortcuts(Collections.singletonList(Go.QR.id()));
            else shortcuts.disableShortcuts(Collections.singletonList(Go.QR.id()),
                    "Enable QR Scanner in RaidPilot’s QR Scanner settings.");
        } catch (RuntimeException ignored) {
            // The launch guard below also covers launchers that keep stale shortcuts.
        }
        Hub.used(c, null);
        AllShortcutsWidget.refresh(c);
    }

    static void settings(Activity a) {
        AlertDialog dialog = new AlertDialog.Builder(a).setTitle("QR Scanner settings")
            .setMultiChoiceItems(new String[]{"Show and enable QR Scanner", "Open web links after copying", "Save history on this phone"},
                new boolean[]{enabled(a), auto(a), QrHistory.saving(a)}, (d, index, checked) -> {
                    if (index == 0) {
                        setEnabled(a, checked);
                        ((AlertDialog)d).getButton(AlertDialog.BUTTON_NEUTRAL).setEnabled(checked);
                    } else if (index == 1) prefs(a).edit().putBoolean("open", checked).apply();
                    else QrHistory.saving(a, checked);
                })
            .setNeutralButton("Add QR Scanner to home screen", (d, w) -> {
                if (enabled(a)) Go.pin(a, Go.QR);
            })
            .setNegativeButton("History", (d, w) -> a.startActivity(new Intent(a, QrHistory.class)))
            .setPositiveButton("Done", null).show();
        dialog.getButton(AlertDialog.BUTTON_NEUTRAL).setEnabled(enabled(a));
    }

    private BarcodeView preview;
    private TextView status, zoomLabel;
    private Button action;
    private boolean resumed, focused, scanning, finishedScan, asked;
    private int session, zoom, maximum;
    private float down;
    private int initial;

    @Override protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        if (!enabled(this)) {
            Toast.makeText(this, "QR Scanner is off. Enable it in QR Scanner settings.", Toast.LENGTH_LONG).show();
            finish();
            return;
        }
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.setBackgroundColor(getColor(R.color.bg));
        FrameLayout frame = new FrameLayout(this);
        root.addView(frame, new LinearLayout.LayoutParams(-1, 0, 1));
        preview = new BarcodeView(this);
        preview.setDecoderFactory(new DefaultDecoderFactory(Collections.singleton(BarcodeFormat.QR_CODE)));
        frame.addView(preview);
        ViewfinderView guide = new ViewfinderView(this, null);
        guide.setCameraPreview(preview);
        guide.setLaserVisibility(false);
        frame.addView(guide);
        zoomLabel = Ui.text(this, "", 14, R.color.text, true);
        zoomLabel.setBackgroundColor(0xb0000000);
        int p = Ui.dp(this, 12);
        zoomLabel.setPadding(p, p/2, p, p/2);
        zoomLabel.setVisibility(View.GONE);
        frame.addView(zoomLabel, new FrameLayout.LayoutParams(-2, -2, Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL));
        status = Ui.text(this, "", 15, R.color.text, false);
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        status.setPadding(p,p,p,p);
        status.setGravity(Gravity.CENTER);
        Ui.add(root, status, 0);
        action = Ui.button(this, "Scan again", true);
        action.setVisibility(View.GONE);
        LinearLayout controls = Ui.row(this);
        controls.setPadding(p, 0, p, p);
        Button history = Ui.button(this, "History", false);
        history.setOnClickListener(v -> {
            // A trip to history ends this scan even if the activity is later recreated.
            if (!finishedScan) done("Camera paused. Tap Scan again to resume.");
            startActivity(new Intent(this, QrHistory.class));
        });
        controls.addView(history, Ui.weight(this, 0));
        controls.addView(action, Ui.weight(this, 8));
        Ui.add(root, controls, 0);
        setContentView(root);
        configureCamera();
        if (saved != null) {
            asked = saved.getBoolean("asked");
            if (saved.getBoolean("done")) done(saved.getString("status"));
        }
        if (!finishedScan && !asked && !allowed()) ask();
    }

    @Override public boolean onNavigateUp() { finish(); return true; }
    @Override protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        out.putBoolean("asked", asked);
        out.putBoolean("done", finishedScan);
        if (finishedScan) out.putString("status", status.getText().toString());
    }
    private boolean allowed() { return checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED; }
    private void ask() {
        asked = true;
        requestPermissions(new String[]{Manifest.permission.CAMERA}, CAMERA);
    }
    @Override public void onRequestPermissionsResult(int code, String[] names, int[] results) {
        super.onRequestPermissionsResult(code, names, results);
        if (code == CAMERA) update();
    }
    @Override protected void onResume() { super.onResume(); resumed = true; update(); }
    @Override public void onWindowFocusChanged(boolean focus) {
        super.onWindowFocusChanged(focus);
        focused = focus;
        update();
    }
    @Override protected void onPause() { resumed = false; stop(); super.onPause(); }

    private void update() {
        if (preview == null || isFinishing()) return;
        if (!enabled(this)) { stop(); finish(); return; }
        if (!resumed || !focused || finishedScan) { stop(); return; }
        if (!allowed()) {
            stop();
            status.setText("Allow camera access to scan a QR code.");
            boolean retry = shouldShowRequestPermissionRationale(Manifest.permission.CAMERA);
            action.setText(retry ? "Allow camera" : "Open app settings");
            action.setVisibility(View.VISIBLE);
            action.setOnClickListener(v -> {
                if (retry) ask();
                else startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + getPackageName())));
            });
            return;
        }
        if (scanning) return;
        action.setVisibility(View.GONE);
        status.setText(auto(this) ? "Center a QR code to copy it and open web links." : "Center a QR code to copy it.");
        scanning = true;
        int current = ++session;
        preview.decodeSingle(result -> { if (current == session) accept(result.getText()); });
        preview.resume();
    }

    private void stop() {
        if (!scanning) return;
        scanning = false;
        session++;
        preview.stopDecoding();
        preview.pause();
        maximum = 0;
        zoomLabel.setVisibility(View.GONE);
    }
    private void done(String message) {
        finishedScan = true;
        stop();
        status.setText(message);
        action.setText("Scan again");
        action.setVisibility(View.VISIBLE);
        action.setOnClickListener(v -> { finishedScan = false; update(); });
    }

    static boolean web(String text) {
        try {
            URI u = new URI(text).parseServerAuthority();
            return ("https".equalsIgnoreCase(u.getScheme()) || "http".equalsIgnoreCase(u.getScheme()))
                && u.getHost() != null && u.getRawUserInfo() == null && !u.getRawAuthority().contains("@") && !u.getRawAuthority().endsWith(":")
                && u.getPort() != 0 && u.getPort() <= 65535;
        } catch (java.net.URISyntaxException invalid) { return false; }
    }

    static boolean openLink(Activity a, String text) {
        if (RetiredPartScan.payload(a,text) || !web(text)) return false;
        try {
            a.startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(text).normalizeScheme()).addCategory(Intent.CATEGORY_BROWSABLE));
            return true;
        } catch (ActivityNotFoundException | SecurityException e) {
            return false;
        }
    }

    static final String LOCAL_CLIP = "app.shelf.sync.QR_LOCAL";

    static boolean copy(Context c, String text) {
        if (RetiredPartScan.payload(c,text)) return false;
        ClipData clip = ClipData.newPlainText("QR Scanner", text);
        android.os.PersistableBundle extras = new android.os.PersistableBundle();
        extras.putBoolean("android.content.extra.IS_SENSITIVE", true);
        extras.putBoolean(LOCAL_CLIP, true);
        clip.getDescription().setExtras(extras);
        try {
            ClipWatch.appliedAt = android.os.SystemClock.elapsedRealtime();
            c.getSystemService(ClipboardManager.class).setPrimaryClip(clip);
            return true;
        } catch (RuntimeException e) { return false; }
    }

    private void accept(String text) {
        if (!scanning || !resumed || !focused || isFinishing() || !enabled(this)) return;
        if (text == null || text.isEmpty()) { done("Empty QR code."); return; }
        stop();
        if (RetiredPartScan.payload(this,text)) {
            done(RetiredPartScan.MESSAGE);
            return;
        }
        QrHistory.record(this, text);
        if (!copy(this, text)) { done("Could not copy this code. Try again."); return; }
        if (!web(text)) { done("QR text copied."); return; }
        if (!auto(this)) { done("Web link copied."); return; }
        done("Link copied and sent to your browser.");
        if (!openLink(this, text)) status.setText("Link copied. No browser could open it.");
    }

    static int zoomIndex(int start, float distance, int height, int max) {
        return Math.max(0, Math.min(max, start + Math.round(distance * max / Math.max(1, height))));
    }

    @SuppressLint("ClickableViewAccessibility")
    @SuppressWarnings("deprecation")
    private void configureCamera() {
        preview.addStateListener(new CameraPreview.StateListener() {
            public void previewSized() {}
            public void previewStopped() {}
            public void cameraClosed() {}
            public void cameraError(Exception e) { if (scanning) done("Camera unavailable. Close other camera apps and retry."); }
            public void previewStarted() {
                int current = session;
                preview.changeCameraParameters(params -> {
                    int max = params.isZoomSupported() ? params.getMaxZoom() : 0;
                    int value = max > 0 ? params.getZoom() : 0;
                    preview.post(() -> {
                        if (session != current || !scanning) return;
                        maximum = max;
                        zoom = value;
                        zoomLabel.setText(max > 0 ? "Swipe up to zoom in · Down to zoom out" : "Fixed zoom");
                        zoomLabel.setVisibility(View.VISIBLE);
                    });
                    return params;
                });
            }
        });
        preview.setOnTouchListener((v, event) -> {
            if (!scanning || maximum == 0) return false;
            if (event.getActionMasked() == MotionEvent.ACTION_DOWN) {
                down = event.getY();
                initial = zoom;
            } else if (event.getActionMasked() == MotionEvent.ACTION_MOVE) {
                int next = zoomIndex(initial, down - event.getY(), v.getHeight(), maximum);
                if (next != zoom) {
                    zoom = next;
                    int current = session;
                    preview.changeCameraParameters(params -> {
                        if (!params.isZoomSupported()) return params;
                        int index = Math.min(next, params.getMaxZoom());
                        params.setZoom(index);
                        if (params.getZoomRatios() != null) {
                            float ratio = params.getZoomRatios().get(index) / 100f;
                            preview.post(() -> {
                                if (session == current && zoom == next)
                                    zoomLabel.setText(String.format(Locale.getDefault(), "%.1f×", ratio));
                            });
                        }
                        return params;
                    });
                }
            }
            return true;
        });
    }
}
