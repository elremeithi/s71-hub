package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.view.View;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.ProgressBar;
import android.widget.SeekBar;
import android.widget.TextView;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.List;

/** Playing on a TV: the remote under the page while casting, and the list of TVs on the Wi-Fi. */
final class TvPanel {
    private final Activity a;
    private final Runnable onSwitch; // a TV connected or went
    final TvManager tvs;
    final LinearLayout view;
    private LinearLayout tvBar;
    private TextView tvTitle, tvNote;
    private SeekBar tvSeek;
    private Button tvPlay;
    private boolean seeking, lastActive;
    private ShelfClient pendingFrom;
    private String pendingPath, pendingName;
    private boolean pendingConvert;

    TvPanel(Activity a, Runnable onSwitch) {
        this.a = a;
        this.onSwitch = onSwitch;
        tvs = TvManager.get();
        view = build();
    }

    String stateJson() { return tvs.stateJson(); }

    /** Plays a file from this Shelf on the TV, asking for a TV first when none is connected. */
    void cast(ShelfClient from, String path, String name, boolean convert) {
        if (tvs.active()) { tvs.cast(from, path, name, convert); return; }
        pendingFrom = from;
        pendingPath = path;
        pendingName = name;
        pendingConvert = convert;
        show();
    }

    private LinearLayout build() {
        tvBar = Ui.column(a);
        tvBar.setBackgroundColor(Ui.color(a, R.color.panel));
        int p = Ui.dp(a, 12);
        tvBar.setPadding(p, p / 2, p, p / 2);
        tvTitle = Ui.text(a, "", 14, R.color.text, true);
        tvTitle.setSingleLine(true);
        tvTitle.setEllipsize(android.text.TextUtils.TruncateAt.END);
        tvBar.addView(tvTitle);
        tvNote = Ui.text(a, "", 12, R.color.dim, false);
        tvBar.addView(tvNote);
        tvSeek = new SeekBar(a);
        tvSeek.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            @Override public void onProgressChanged(SeekBar s, int v, boolean user) {}
            @Override public void onStartTrackingTouch(SeekBar s) { seeking = true; }
            @Override public void onStopTrackingTouch(SeekBar s) { seeking = false; tvs.seek(s.getProgress() * 1000L); }
        });
        tvBar.addView(tvSeek, new LinearLayout.LayoutParams(-1, Ui.dp(a, 36)));
        LinearLayout row = Ui.row(a);
        tvPlay = small("Pause", true);
        tvPlay.setOnClickListener(v -> tvs.playPause());
        Button stop = small("Stop", false);
        stop.setOnClickListener(v -> tvs.stop());
        Button down = small("Vol −", false);
        down.setOnClickListener(v -> tvs.volume(-1));
        Button up = small("Vol +", false);
        up.setOnClickListener(v -> tvs.volume(+1));
        Button change = small("TV", false);
        change.setOnClickListener(v -> pick());
        for (Button b : new Button[]{tvPlay, stop, down, up, change}) row.addView(b, Ui.weight(a, b == tvPlay ? 0 : 6));
        tvBar.addView(row);
        tvBar.setVisibility(View.GONE);
        return tvBar;
    }

    private Button small(String label, boolean primary) {
        Button b = Ui.button(a, label, primary);
        b.setMinHeight(Ui.dp(a, 40));
        b.setMinimumHeight(Ui.dp(a, 40));
        b.setPadding(Ui.dp(a, 4), 0, Ui.dp(a, 4), 0);
        b.setTextSize(13);
        return b;
    }

    private static String clock(long ms) {
        long s = ms / 1000;
        return s >= 3600 ? String.format(java.util.Locale.ROOT, "%d:%02d:%02d", s / 3600, s / 60 % 60, s % 60)
                : String.format(java.util.Locale.ROOT, "%d:%02d", s / 60, s % 60);
    }

    void changed() {
        boolean active = tvs.active() || !tvs.busy.isEmpty();
        tvBar.setVisibility(active || !tvs.note.isEmpty() ? View.VISIBLE : View.GONE);
        TvRenderer t = tvs.tv;
        TvRenderer.Status s = tvs.status;
        String head = !tvs.busy.isEmpty() ? tvs.busy
                : t == null ? "Not casting"
                : (tvs.title.isEmpty() ? "Connected to " + t.name() + ": open a photo, video or song" : tvs.title + "  ·  " + t.name());
        tvTitle.setText(head);
        String line = tvs.note;
        if (line.isEmpty() && t != null && !tvs.title.isEmpty()) {
            line = (s.state.equals("PLAYING") ? "Playing" : s.state.equals("PAUSED") ? "Paused" : s.state.equals("BUFFERING") ? "Loading" : "Stopped")
                    + (s.durationMs > 0 ? "  " + clock(s.positionMs) + " / " + clock(s.durationMs) : "")
                    + (tvs.converted ? "  ·  converted for the TV" : "");
        }
        tvNote.setText(line);
        tvNote.setTextColor(Ui.color(a, tvs.note.isEmpty() ? R.color.dim : R.color.danger));
        boolean canSeek = t != null && t.canSeek() && s.durationMs > 0;
        tvSeek.setVisibility(canSeek ? View.VISIBLE : View.GONE);
        if (canSeek && !seeking) {
            tvSeek.setMax((int) (s.durationMs / 1000));
            tvSeek.setProgress((int) (s.positionMs / 1000));
        }
        tvPlay.setText("PLAYING".equals(s.state) ? "Pause" : "Play");
        boolean nowActive = tvs.active();
        if (nowActive != lastActive) {
            lastActive = nowActive;
            onSwitch.run();
        }
    }

    /** The list of TVs, with nothing to play yet. */
    void pick() {
        pendingPath = null;
        show();
    }

    /** Lists TVs as they are found on the Wi-Fi. */
    private void show() {
        List<TvRenderer> found = new ArrayList<>();
        List<String> rows = new ArrayList<>();
        ArrayAdapter<String> adapter = new ArrayAdapter<>(a, android.R.layout.simple_list_item_1, rows);
        Runnable refresh = () -> {
            rows.clear();
            for (TvRenderer t : found) rows.add(t.name() + "   ·   " + t.kind());
            rows.add("Mirror the whole screen (Android's own casting)");
            if (tvs.active()) rows.add("Stop casting to " + tvs.tv.name());
            adapter.notifyDataSetChanged();
        };
        refresh.run();
        LinearLayout box = Ui.column(a);
        int p = Ui.dp(a, 20);
        box.setPadding(p, p / 2, p, 0);
        TextView hint = Ui.text(a, "Searching this Wi-Fi for Chromecasts, Google and Android TVs, DLNA TVs (Samsung, LG, Sony, Panasonic, Philips…) and Rokus.", 13, R.color.dim, false);
        box.addView(hint);
        ProgressBar spin = new ProgressBar(a, null, android.R.attr.progressBarStyleHorizontal);
        spin.setIndeterminate(true);
        box.addView(spin);
        ListView list = new ListView(a);
        list.setAdapter(adapter);
        box.addView(list, new LinearLayout.LayoutParams(-1, Ui.dp(a, 320)));
        AlertDialog dlg = new AlertDialog.Builder(a).setTitle("Play on a TV").setView(box)
                .setNegativeButton("Close", null).create();
        TvDiscovery disc = new TvDiscovery(a, tv -> a.runOnUiThread(() -> {
            for (TvRenderer t : found) if (t.id().equals(tv.id())) return;
            found.add(tv);
            refresh.run();
        }));
        list.setOnItemClickListener((l, v, i, id) -> {
            dlg.dismiss();
            if (i < found.size()) {
                tvs.connect(found.get(i), pendingFrom, pendingPath, pendingName, pendingConvert);
                pendingPath = null;
            } else if (i == found.size()) {
                mirrorScreen();
            } else {
                tvs.stop();
            }
        });
        dlg.setOnDismissListener(d -> disc.stop());
        Ui.closable(dlg);
        disc.start();
        // Say so if nothing turns up.
        new android.os.Handler(android.os.Looper.getMainLooper()).postDelayed(() -> {
            if (!dlg.isShowing()) return;
            spin.setVisibility(View.GONE);
            if (found.isEmpty()) hint.setText("No TVs found yet. The TV must be on and on the same Wi-Fi as this phone. AirPlay-only TVs and Fire TV cannot be reached from Android; use screen mirroring or Shelf's web page in Safari instead.");
        }, 9000);
    }

    /** Opens Android's own screen casting (Miracast, Smart View, Google Cast screen). */
    void mirrorScreen() {
        String[] actions = {android.provider.Settings.ACTION_CAST_SETTINGS, "android.settings.WIFI_DISPLAY_SETTINGS"};
        for (String act : actions) {
            try { a.startActivity(new Intent(act)); return; } catch (Exception ignored) {}
        }
        Intent smartView = a.getPackageManager().getLaunchIntentForPackage("com.samsung.android.smartmirroring");
        if (smartView != null) { a.startActivity(smartView); return; }
        Toast.makeText(a, "Open Quick Settings and tap Screen cast, Smart View or Screen mirroring", Toast.LENGTH_LONG).show();
    }
}
