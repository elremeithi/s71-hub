package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.SharedPreferences;
import android.os.Bundle;
import android.text.TextUtils;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.widget.*;

import java.text.DateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.List;

/** Private device preferences, outside the phone settings sync allowlist. Android backup is disabled. */
public final class QrHistory extends Activity {
    static final int LIMIT = 100;

    static final class Entry {
        final long id, time;
        final String text;
        Entry(long id, long time, String text) {
            this.id = id;
            this.time = time;
            this.text = text;
        }
    }

    private static SharedPreferences store(Context c) {
        return c.getSharedPreferences("qr_local_history", MODE_PRIVATE);
    }

    static boolean saving(Context c) { return store(c).getBoolean("save", true); }
    static void saving(Context c, boolean on) { store(c).edit().putBoolean("save", on).apply(); }

    // All edits run on the UI thread. Sequence numbers distinguish intentional repeat scans,
    // even in the same millisecond. Base64 preserves XML-incompatible control characters.
    static void record(Context c, String text) {
        if (!saving(c) || text.isEmpty() || RetiredPartScan.payload(c,text)) return;
        SharedPreferences s = store(c);
        long id = s.getLong("last", 0) + 1;
        String data = android.util.Base64.encodeToString(text.getBytes(java.nio.charset.StandardCharsets.UTF_8), android.util.Base64.NO_WRAP);
        s.edit().putLong("last", id).putLong("time" + id, System.currentTimeMillis())
                .putString("text" + id, data).remove("time" + (id - LIMIT)).remove("text" + (id - LIMIT)).apply();
    }

    static List<Entry> entries(Context c) {
        SharedPreferences s = store(c);
        List<Entry> out = new ArrayList<>();
        long last = s.getLong("last", 0);
        for (long id = last; id > Math.max(0, last - LIMIT); id--) {
            String data = s.getString("text" + id, null);
            if (data == null) continue;
            try {
                String text = new String(android.util.Base64.decode(data, android.util.Base64.NO_WRAP), java.nio.charset.StandardCharsets.UTF_8);
                if (RetiredPartScan.payload(c,text)) { remove(c,id); continue; } // old private codes never redisplay or recopy
                out.add(new Entry(id, s.getLong("time" + id, 0), text));
            } catch (IllegalArgumentException ignored) { /* Skip invalid local data without logging it. */ }
        }
        return out;
    }

    static void remove(Context c, long id) {
        store(c).edit().remove("text" + id).remove("time" + id).apply();
    }

    static void clear(Context c) {
        SharedPreferences s = store(c);
        s.edit().clear().putBoolean("save", saving(c)).putLong("last", s.getLong("last", 0)).apply();
    }

    static String preview(String text) {
        int length = text.codePointCount(0, text.length());
        String shortText = length > 120 ? text.substring(0, text.offsetByCodePoints(0, 120)) + "…" : text;
        return shortText.replaceAll("[\\p{Cc}\\p{Cf}\\p{Zl}\\p{Zp}]", " ");
    }

    private final List<Entry> scans = new ArrayList<>();
    private final DateFormat date = DateFormat.getDateTimeInstance(DateFormat.MEDIUM, DateFormat.SHORT);
    private Button clear;
    private Switch save;
    private TextView empty;
    private final BaseAdapter rows = new BaseAdapter() {
        public int getCount() { return scans.size(); }
        public Entry getItem(int position) { return scans.get(position); }
        public long getItemId(int position) { return getItem(position).id; }
        public boolean hasStableIds() { return true; }
        public View getView(int position, View recycled, ViewGroup parent) {
            Entry e = getItem(position);
            boolean link = QrScanner.web(e.text);
            LinearLayout card = Ui.card(QrHistory.this);
            Ui.add(card, Ui.text(QrHistory.this, (link ? "Web link" : "Text") + "  ·  " + date.format(new Date(e.time)),
                    13, R.color.dim, false), 0);
            TextView label = Ui.text(QrHistory.this, preview(e.text), 16, link ? R.color.accent : R.color.text, true);
            label.setMaxLines(2);
            label.setEllipsize(TextUtils.TruncateAt.END);
            if (link) label.setTextDirection(View.TEXT_DIRECTION_LTR);
            label.setOnClickListener(v -> { if (link) open(e); else copy(e); });
            Ui.add(card, label, 8);
            LinearLayout actions = Ui.row(QrHistory.this);
            if (link) button(actions, "Open", () -> open(e));
            button(actions, "Copy", () -> copy(e));
            button(actions, "Delete", () -> { remove(QrHistory.this, e.id); refresh(); });
            Ui.add(card, actions, 8);
            return card;
        }
    };

    private void button(LinearLayout row, String name, Runnable action) {
        Button b = Ui.button(this, name, false);
        b.setPadding(0, 0, 0, 0);
        b.setTextColor(getColor(name.equals("Delete") ? R.color.danger : R.color.accent));
        b.setOnClickListener(v -> action.run());
        row.addView(b, Ui.weight(this, 0));
    }

    private void open(Entry entry) {
        if (!QrScanner.openLink(this, entry.text)) Toast.makeText(this, "Could not open this link", Toast.LENGTH_SHORT).show();
    }

    private void copy(Entry entry) {
        boolean ok = QrScanner.copy(this, entry.text);
        Toast.makeText(this, ok ? "Copied" : "Could not copy", Toast.LENGTH_SHORT).show();
    }

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        int p = Ui.dp(this, 12);
        LinearLayout body = Ui.column(this);
        body.setPadding(p, p, p, p);
        root.addView(body, new LinearLayout.LayoutParams(-1, -1));
        save = new Switch(this);
        save.setText("Save history on this phone");
        save.setMinHeight(Ui.dp(this, 48));
        save.setChecked(saving(this));
        save.setOnCheckedChangeListener((button, checked) -> { saving(this, checked); refresh(); });
        Ui.add(body, save, 0);
        Ui.add(body, Ui.text(this, "Up to 100 scans, newest first. Turning this off keeps existing scans.", 14, R.color.dim, false), 4);
        clear = Ui.button(this, "Clear all", false);
        clear.setOnClickListener(v -> new AlertDialog.Builder(this).setTitle("Clear QR history?")
                .setMessage("Delete all saved scans on this phone? This cannot be undone.")
                .setNegativeButton("Cancel", null)
                .setPositiveButton("Clear all", (d, w) -> { clear(this); refresh(); }).show());
        Ui.add(body, clear, 8);
        empty = Ui.text(this, "", 16, R.color.dim, false);
        Ui.add(body, empty, 16);
        ListView list = new ListView(this);
        list.setDividerHeight(p);
        list.setAdapter(rows);
        body.addView(list, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
    }

    @Override protected void onResume() { super.onResume(); refresh(); }
    @Override public boolean onNavigateUp() { finish(); return true; }

    private void refresh() {
        scans.clear();
        scans.addAll(entries(this));
        save.setChecked(saving(this));
        clear.setVisibility(scans.isEmpty() ? View.GONE : View.VISIBLE);
        empty.setVisibility(scans.isEmpty() ? View.VISIBLE : View.GONE);
        empty.setText(saving(this) ? "No saved scans yet." : "History is off.");
        rows.notifyDataSetChanged();
    }
}
