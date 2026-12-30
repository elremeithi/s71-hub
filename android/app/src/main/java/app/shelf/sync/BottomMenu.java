package app.shelf.sync;

import android.app.AlertDialog;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.res.ColorStateList;
import android.graphics.drawable.Drawable;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import org.json.JSONArray;
import java.util.ArrayList;
import java.util.List;

/** Device-local navigation preferences. All launches use the existing checked shortcut dispatcher. */
final class BottomMenu extends LinearLayout {
    static final int MAX_SHORTCUTS = 4;
    private static final String PREF = "bottom-menu-v1", KEY = "destinations";
    private static final List<String> DEFAULTS = List.of("#/home", "#/search", "do:alerts", "do:qr", "do:folders", "do:battery", "do:connect");
    private final BrowseActivity a;
    private final LinearLayout destinations;
    private String rendered;

    BottomMenu(BrowseActivity a, Runnable openDrawer) {
        super(a);
        this.a = a;
        setOrientation(VERTICAL);
        setLayoutDirection(LAYOUT_DIRECTION_LTR);
        setBackgroundColor(a.getColor(R.color.pane));
        View border = new View(a);
        border.setBackgroundColor(a.getColor(R.color.line));
        addView(border, new LayoutParams(-1, Ui.dp(a, 1)));
        LinearLayout row = Ui.row(a);
        row.setLayoutDirection(LAYOUT_DIRECTION_LTR);
        addView(row, new LayoutParams(-1, -2));
        Button menu = button("Menu", "Open side menu (bottom)", R.drawable.hub_menu, false);
        menu.setTag("bottom-menu-button");
        menu.setOnClickListener(v -> openDrawer.run());
        menu.setOnLongClickListener(v -> { customize(); return true; });
        row.addView(menu, new LayoutParams(Ui.dp(a, 64), -1));
        HorizontalScrollView scroll = new HorizontalScrollView(a);
        scroll.setFillViewport(true);
        scroll.setHorizontalScrollBarEnabled(false);
        destinations = Ui.row(a);
        destinations.setLayoutDirection(LAYOUT_DIRECTION_LTR);
        scroll.addView(destinations, new HorizontalScrollView.LayoutParams(-2, -1));
        row.addView(scroll, new LayoutParams(0, -2, 1));
    }

    private static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences(PREF, Context.MODE_PRIVATE);
    }
    static boolean contains(List<String> keys, String key) {
        for (String k : keys) if (LauncherShortcuts.same(k, key)) return true;
        return false;
    }
    static List<String> clean(List<String> keys) {
        List<String> out = new ArrayList<>();
        for (String key : keys) {
            if (key == null || !key.matches("(?:#/|app:|do:)[a-z0-9_-]{1,40}|srv:[1-9][0-9]{0,18}") || contains(out, key)) continue;
            out.add(key);
            if (out.size() == MAX_SHORTCUTS) break;
        }
        return out;
    }
    static List<Go.Target> available(BrowseActivity a) {
        List<Go.Target> out = new ArrayList<>();
        List<String> keys = new ArrayList<>();
        for (Go.Target t : LauncherShortcuts.all(a)) {
            if ((a.signedOut || a.base.isEmpty()) && MenuPins.remote(t.key)) continue;
            // Do not expose command-like entry points in this navigation bar.
            if (List.of("do:send", "do:sync", "do:unlock", "do:wake").contains(t.key)) continue;
            if (contains(keys, t.key)) continue;
            out.add(t);
            keys.add(t.key);
        }
        return out;
    }
    private static Go.Target find(List<Go.Target> choices, String key) {
        for (Go.Target t : choices) if (LauncherShortcuts.same(t.key, key)) return t;
        return null;
    }
    static List<String> defaults(BrowseActivity a) {
        List<String> out = new ArrayList<>();
        List<Go.Target> choices = available(a);
        for (String key : DEFAULTS) {
            Go.Target t = find(choices, key);
            if (t != null) out.add(t.key);
            if (out.size() == MAX_SHORTCUTS) break;
        }
        return out;
    }
    static List<String> load(BrowseActivity a) {
        try {
            String stored = prefs(a).getString(KEY, null);
            if (stored == null) return defaults(a);
            JSONArray json = new JSONArray(stored);
            List<String> list = new ArrayList<>();
            for (int i = 0; i < Math.min(json.length(), 128); i++) list.add(json.optString(i, ""));
            return clean(list);
        } catch (Exception bad) { return defaults(a); }
    }
    static void save(Context c, List<String> keys) {
        prefs(c).edit().putString(KEY, new JSONArray(clean(keys)).toString()).apply();
    }
    private static String label(Go.Target t) {
        switch (t.key) {
            case "#/search": return "Search";
            case "do:qr": return "QR";
            case "do:battery": return "Battery";
            case "do:folders": return "Folders";
            default: return t.name;
        }
    }
    private Button button(String name, String description, int icon, boolean selected) {
        Button b = new Button(a, null, android.R.attr.borderlessButtonStyle);
        b.setAllCaps(false);
        b.setText(name);
        b.setTextSize(12);
        b.setSingleLine(true);
        b.setEllipsize(TextUtils.TruncateAt.END);
        b.setGravity(Gravity.CENTER);
        b.setMinimumWidth(Ui.dp(a, 56));
        b.setMinWidth(Ui.dp(a, 56));
        b.setMinimumHeight(Ui.dp(a, 56));
        b.setPadding(Ui.dp(a, 2), Ui.dp(a, 4), Ui.dp(a, 2), Ui.dp(a, 4));
        b.setContentDescription(description);
        b.setTooltipText(description);
        b.setSelected(selected);
        int color = a.getColor(selected ? R.color.accent : R.color.text);
        b.setTextColor(color);
        Drawable d = a.getDrawable(icon);
        if (d != null) {
            d = d.mutate();
            d.setTint(color);
            d.setBounds(0, 0, Ui.dp(a, 22), Ui.dp(a, 22));
            b.setCompoundDrawables(null, d, null, null);
            b.setCompoundDrawablePadding(Ui.dp(a, 2));
        }
        return b;
    }
    void refresh() {
        List<Go.Target> visible = new ArrayList<>(), choices = available(a);
        String here = a.where();
        StringBuilder signature = new StringBuilder(here == null ? "" : here);
        for (String key : load(a)) {
            Go.Target t = find(choices, key);
            if (t != null) { visible.add(t); signature.append('|').append(t.key).append('|').append(t.name).append('|').append(t.icon); }
        }
        if (signature.toString().equals(rendered)) return;
        rendered = signature.toString();
        destinations.removeAllViews();
        for (Go.Target t : visible) {
            Button b = button(label(t), "Bottom shortcut: " + t.name, t.icon, LauncherShortcuts.same(here, t.key));
            b.setTag("bottom-shortcut-" + t.key);
            b.setOnClickListener(v -> {
                Go.Target latest = find(available(a), t.key);
                if (latest != null) LauncherShortcuts.open(a, latest.key, () -> {});
                else refresh();
            });
            b.setOnLongClickListener(v -> { customize(); return true; });
            destinations.addView(b, new LayoutParams(Ui.dp(a, 56), -1, 1));
        }
        if (visible.size() < MAX_SHORTCUTS) {
            View spacer = new View(a);
            destinations.addView(spacer, new LayoutParams(0, Ui.dp(a, 56), MAX_SHORTCUTS - visible.size()));
        }
    }

    void customize() { new Editor().show(); }

    private final class Editor {
        private final List<String> draft = new ArrayList<>(load(a));
        private final LinearLayout body = Ui.column(a);
        private void show() {
            ScrollView scroll = new ScrollView(a);
            scroll.setFillViewport(true);
            body.setPadding(Ui.dp(a, 16), Ui.dp(a, 8), Ui.dp(a, 16), Ui.dp(a, 8));
            scroll.addView(body);
            render();
            new AlertDialog.Builder(a).setTitle("Customize bottom menu").setView(scroll)
                    .setNegativeButton("Cancel", null)
                    .setPositiveButton("Save", (d, w) -> { save(a, draft); refresh(); })
                    .show();
        }
        private void render() {
            body.removeAllViews();
            TextView summary = Ui.text(a, "Menu is always first. Choose up to four shortcuts saved on this device.", 14, R.color.text, false);
            body.addView(summary);
            TextView fixed = Ui.text(a, "1. Menu (fixed)", 16, R.color.text, true);
            fixed.setPadding(0, Ui.dp(a, 12), 0, Ui.dp(a, 8));
            body.addView(fixed);
            List<Go.Target> choices = available(a);
            for (int i = 0; i < draft.size(); i++) {
                final int at = i;
                String key = draft.get(i);
                Go.Target t = find(choices, key);
                String name = t == null ? "Unavailable: " + key : t.name;
                LinearLayout row = Ui.row(a);
                TextView title = Ui.text(a, (i + 2) + ". " + name, 14, R.color.text, false);
                row.addView(title, new LayoutParams(0, -2, 1));
                editButton(row, "Up", "Move " + name + " up", i > 0, () -> { java.util.Collections.swap(draft, at, at - 1); render(); }, "bottom-up-" + key);
                editButton(row, "Down", "Move " + name + " down", i + 1 < draft.size(), () -> { java.util.Collections.swap(draft, at, at + 1); render(); }, "bottom-down-" + key);
                editButton(row, "Remove", "Remove " + name, true, () -> { draft.remove(at); render(); }, "bottom-remove-" + key);
                body.addView(row, new LayoutParams(-1, -2));
            }
            Button add = Ui.button(a, "Add shortcut", false);
            add.setTag("bottom-edit-add");
            add.setEnabled(draft.size() < MAX_SHORTCUTS && choices.stream().anyMatch(t -> !contains(draft, t.key)));
            add.setOnClickListener(v -> pick());
            body.addView(add);
            Button reset = Ui.button(a, "Reset to defaults", false);
            reset.setTag("bottom-edit-reset");
            reset.setOnClickListener(v -> { draft.clear(); draft.addAll(defaults(a)); render(); });
            body.addView(reset);
        }
        private void editButton(LinearLayout row, String label, String desc, boolean enabled, Runnable act, String tag) {
            Button b = Ui.button(a, label, false);
            b.setTextSize(12);
            b.setPadding(Ui.dp(a, 4), 0, Ui.dp(a, 4), 0);
            b.setMinWidth(Ui.dp(a, 48));
            b.setMinHeight(Ui.dp(a, 48));
            b.setContentDescription(desc);
            b.setTag(tag);
            b.setEnabled(enabled);
            b.setOnClickListener(v -> act.run());
            row.addView(b, new LayoutParams(-2, -2));
        }
        private void pick() {
            List<Go.Target> choices = new ArrayList<>();
            for (Go.Target t : available(a)) if (!contains(draft, t.key)) choices.add(t);
            if (draft.size() >= MAX_SHORTCUTS || choices.isEmpty()) return;
            CharSequence[] labels = choices.stream().map(t -> t.name).toArray(CharSequence[]::new);
            new AlertDialog.Builder(a).setTitle("Add a bottom shortcut").setItems(labels, (d, i) -> {
                Go.Target t = find(available(a), choices.get(i).key);
                if (t != null && draft.size() < MAX_SHORTCUTS && !contains(draft, t.key)) draft.add(t.key);
                render();
            }).setNegativeButton("Cancel", null).show();
        }
    }
}
