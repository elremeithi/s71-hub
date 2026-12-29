package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Canvas;
import android.graphics.LinearGradient;
import android.graphics.Paint;
import android.graphics.Shader;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.Icon;
import android.location.Location;
import android.net.Uri;
import android.os.Bundle;
import android.text.Editable;
import android.text.TextWatcher;
import android.text.util.Linkify;
import android.view.Gravity;
import android.view.Menu;
import android.view.MenuItem;
import android.view.View;
import android.webkit.MimeTypeMap;
import android.widget.Button;
import android.widget.EditText;
import android.widget.HorizontalScrollView;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;

import androidx.core.content.FileProvider;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.TreeSet;

/**
 * Places: the hub's list of locations, with the map apps of this phone next to each. One tap on an
 * app starts the way there. With EXTRA_GO it's the question "with which app?" alone, for a link on
 * the hub's page or a shortcut on the home screen; it closes when the map app has started.
 */
public class PlacesActivity extends Activity {
    static final String EXTRA_GO = "go", EXTRA_PICK = "pick", EXTRA_PLACE = "place";
    private static final int ON_ROW = 4;

    private List<Navigate.App> apps = new ArrayList<>();
    private JSONArray places = new JSONArray();
    private String sel = "", find = "", group = "", wrong = "";
    private JSONObject go; // started from elsewhere, for this place
    private boolean asking, pick;
    private Location here;
    private LinearLayout list;

    /** Opens the question for a place; the place itself comes along, so no list is needed. */
    static Intent go(Activity a, JSONObject place, boolean pick) {
        return new Intent(a, PlacesActivity.class).putExtra(EXTRA_GO, place.toString()).putExtra(EXTRA_PICK, pick);
    }

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        if (b != null) { sel = b.getString("sel", ""); group = b.getString("group", ""); find = b.getString("find", ""); }
        take(getIntent());
    }

    @Override protected void onNewIntent(Intent i) { super.onNewIntent(i); setIntent(i); sel = ""; take(i); draw(); }

    @Override
    protected void onSaveInstanceState(Bundle b) {
        super.onSaveInstanceState(b);
        b.putString("sel", sel);
        b.putString("group", group);
        b.putString("find", find);
    }

    private void take(Intent i) {
        go = null;
        pick = i.getBooleanExtra(EXTRA_PICK, false);
        String s = i.getStringExtra(EXTRA_GO), id = i.getStringExtra(EXTRA_PLACE);
        try {
            if (s != null) go = new JSONObject(s);
            else if (id != null && (go = PlaceList.find(this, id)) == null) Toast.makeText(this, "This place isn't in the list any more", Toast.LENGTH_LONG).show();
        } catch (Exception ignored) { }
        apps = Navigate.apps(this);
        if (go == null || pick) return;
        Navigate.To t = Navigate.of(go);
        Navigate.App a = null; // a shortcut can be for one app
        for (Navigate.App x : apps) if (x.pkg.equals(i.getStringExtra("with"))) a = x;
        if (a == null) a = Navigate.pick(this, t, apps);
        if (a != null && Navigate.start(this, t, a)) finish();
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (isFinishing()) return;
        apps = Navigate.apps(this);
        here = TimelineService.lastKnown(this);
        if (readGeneration == 0) {
            android.widget.ProgressBar waiting = new android.widget.ProgressBar(this);
            waiting.setContentDescription("Loading places");
            setContentView(waiting);
        }
        load();
        if (go == null && ClipClient.allows(this, "places")) refresh();
    }

    private int readGeneration;

    private void load() {
        int generation = ++readGeneration;
        Ui.FILES.execute(() -> {
            JSONArray cached = PlaceList.read(getApplicationContext()).optJSONArray("places");
            runOnUiThread(() -> {
                if (generation != readGeneration || isDestroyed() || isFinishing()) return;
                places = cached == null ? new JSONArray() : cached;
                draw();
            });
        });
    }

    private void refresh() {
        if (asking) return;
        asking = true;
        Ui.IO.execute(() -> {
            String w = "";
            boolean fresh = false;
            try { fresh = PlaceList.refresh(this); } catch (Exception e) { w = String.valueOf(e.getMessage()); }
            boolean f = fresh, changed = !w.equals(wrong);
            wrong = w;
            runOnUiThread(() -> { asking = false; if (!isDestroyed() && (f || changed || places.length() == 0)) load(); });
        });
    }

    @Override
    public boolean onCreateOptionsMenu(Menu m) {
        m.add(0, 1, 0, "Add to the home screen");
        return true;
    }

    /** A single place has a button for it on its own page. */
    @Override
    public boolean onPrepareOptionsMenu(Menu m) { m.findItem(1).setVisible(sel.isEmpty() && go == null); return true; }

    @Override
    public boolean onOptionsItemSelected(MenuItem i) {
        if (i.getItemId() != 1) return super.onOptionsItemSelected(i);
        Go.pin(this, Go.find(this, "do:places"));
        return true;
    }

    @Override public boolean onNavigateUp() { if (sel.isEmpty()) finish(); else back(); return true; }

    @Override @SuppressWarnings("deprecation")
    public void onBackPressed() { if (sel.isEmpty()) super.onBackPressed(); else back(); }

    private void back() { sel = ""; draw(); }

    // ---------- the list ----------

    private void draw() {
        if (isDestroyed() || isFinishing()) return;
        invalidateOptionsMenu();
        if (go != null) { setTitle("Start the way there"); ask(); return; }
        JSONObject p = one(sel);
        if (p != null) { setTitle("Place"); detail(p); return; }
        sel = "";
        setTitle("Places");
        LinearLayout page = Ui.page(this);
        if (!ClipClient.allows(this, "places")) {
            Ui.add(page, Ui.text(this, "Sign in once under Clipboard sync. Then the list is on this phone, also without a connection.", 15, R.color.dim, false), 8);
            Button b = Ui.button(this, "Sign in", true);
            b.setOnClickListener(v -> startActivity(new Intent(this, ClipActivity.class)));
            Ui.add(page, b, 14);
            return;
        }
        if (!wrong.isEmpty()) Ui.add(page, Ui.text(this, places.length() == 0 ? "The list can't be fetched: " + wrong : "This is the list from " + Ui.ago(PlaceList.sp(this).getLong("at", 0)) + ". The hub can't be reached now.", 13, R.color.warn, false), 8);

        LinearLayout top = Ui.row(this);
        Button add = Ui.button(this, "Add or change", places.length() == 0);
        add.setOnClickListener(v -> startActivity(BrowseActivity.at(this, "#/places")));
        top.addView(add, Ui.weight(this, 0));
        Navigate.App mine = null;
        for (Navigate.App a : apps) if (a.pkg.equals(Navigate.chosen(this))) mine = a;
        Button with = Ui.button(this, mine == null ? "Start with: ask" : "Start with: " + mine.name, false);
        with.setSingleLine();
        with.setEllipsize(android.text.TextUtils.TruncateAt.END);
        with.setOnClickListener(v -> choose());
        top.addView(with, Ui.weight(this, 8));
        Ui.add(page, top, 8);

        if (places.length() == 0) {
            Ui.add(page, Ui.text(this, asking ? "Fetching the list…" : "There are no places yet. Add home, work, the school: anything you drive to. You can also share a place from a map app to RaidPilot.", 15, R.color.dim, false), 18);
            return;
        }
        if (apps.isEmpty()) Ui.add(page, Ui.text(this, "There is no map app on this phone. Install Vela, Ungoogled Maps, Waze or another one.", 14, R.color.warn, false), 12);
        if (places.length() > 6 || !find.isEmpty()) {
            EditText q = Ui.input(this, "Find a place");
            q.setText(find);
            q.addTextChangedListener(new TextWatcher() {
                @Override public void beforeTextChanged(CharSequence s, int a, int b, int c) { }
                @Override public void onTextChanged(CharSequence s, int a, int b, int c) { }
                @Override public void afterTextChanged(Editable s) { find = s.toString(); rows(); }
            });
            Ui.add(page, q, 14);
        }
        groups(page);
        list = Ui.column(this);
        Ui.add(page, list, 4);
        rows();
    }

    private void groups(LinearLayout page) {
        Set<String> gs = new TreeSet<>(String.CASE_INSENSITIVE_ORDER);
        for (int i = 0; i < places.length(); i++) gs.add(places.optJSONObject(i).optString("group"));
        gs.remove("");
        if (!gs.contains(group)) group = "";
        if (gs.isEmpty()) return;
        LinearLayout r = Ui.row(this);
        List<String> all = new ArrayList<>(gs);
        all.add(0, "");
        for (String g : all) {
            boolean on = g.equals(group);
            TextView t = Ui.text(this, g.isEmpty() ? "All" : g, 14, on ? R.color.ink : R.color.text, on);
            t.setBackground(Ui.rounded(this, on ? R.color.accent : R.color.panel, on ? 0 : R.color.line, 18));
            t.setPadding(Ui.dp(this, 14), Ui.dp(this, 9), Ui.dp(this, 14), Ui.dp(this, 9));
            t.setOnClickListener(v -> { group = g; draw(); });
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(-2, -2);
            lp.rightMargin = Ui.dp(this, 8);
            r.addView(t, lp);
        }
        HorizontalScrollView h = new HorizontalScrollView(this);
        h.setHorizontalScrollBarEnabled(false);
        h.addView(r);
        Ui.add(page, h, 14);
    }

    private double far(JSONObject p) {
        if (here == null || !p.has("lat")) return Double.MAX_VALUE;
        float[] d = new float[1];
        Location.distanceBetween(here.getLatitude(), here.getLongitude(), p.optDouble("lat"), p.optDouble("lon"), d);
        return d[0];
    }

    static String metres(double m) { return m < 1000 ? Math.round(m) + " m" : String.format(Locale.getDefault(), m < 10000 ? "%.1f km" : "%.0f km", m / 1000); }

    private String line(JSONObject p) {
        String a = p.optString("address"), t = a.isEmpty() ? p.optString("about").split("\n", 2)[0] : a, d = far(p) == Double.MAX_VALUE ? "" : metres(far(p));
        return d.isEmpty() || t.isEmpty() ? d + t : d + " · " + t;
    }

    private void rows() {
        list.removeAllViews();
        List<JSONObject> l = new ArrayList<>();
        String[] words = find.trim().toLowerCase(Locale.ROOT).split("\\s+");
        for (int i = 0; i < places.length(); i++) {
            JSONObject p = places.optJSONObject(i);
            if (!group.isEmpty() && !p.optString("group").equals(group)) continue;
            String all = (p.optString("name") + " " + p.optString("address") + " " + p.optString("about") + " " + p.optString("group")).toLowerCase(Locale.ROOT);
            boolean ok = true;
            for (String w : words) ok &= all.contains(w);
            if (ok) l.add(p);
        }
        if (here != null) Collections.sort(l, (a, b) -> a.optBoolean("star") != b.optBoolean("star") ? (a.optBoolean("star") ? -1 : 1) : Double.compare(far(a), far(b)));
        for (JSONObject p : l) row(p);
        if (l.isEmpty()) Ui.add(list, Ui.text(this, "Nothing matches", 14, R.color.dim, false), 14);
    }

    private void row(JSONObject p) {
        LinearLayout c = Ui.card(this), r = Ui.row(this), t = Ui.column(this);
        String name = p.optString("name"), icon = p.optString("icon"), line = line(p);
        if (!icon.isEmpty()) {
            TextView e = Ui.text(this, icon, 24, R.color.text, false);
            e.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            r.addView(e, new LinearLayout.LayoutParams(Ui.dp(this, 40), -2));
        }
        TextView n = Ui.text(this, name + (p.optBoolean("star") ? "  ★" : ""), 17, R.color.text, true);
        n.setTextDirection(View.TEXT_DIRECTION_FIRST_STRONG_LTR);
        t.addView(n);
        if (!line.isEmpty()) {
            TextView s = Ui.text(this, line, 13, R.color.dim, false);
            s.setMaxLines(2);
            s.setEllipsize(android.text.TextUtils.TruncateAt.END);
            t.addView(s);
        }
        r.addView(t, Ui.weight(this, 0));
        r.setContentDescription(name + (line.isEmpty() ? "" : ", " + line));
        r.setFocusable(true);
        r.setOnClickListener(v -> { sel = p.optString("id"); draw(); });
        c.addView(r);

        LinearLayout b = Ui.row(this);
        List<Navigate.App> some = order(p);
        for (Navigate.App a : some.subList(0, Math.min(ON_ROW, some.size()))) {
            ImageView i = new ImageView(this);
            i.setImageDrawable(a.icon);
            int q = Ui.dp(this, 6);
            i.setPadding(q, q, q, q);
            i.setBackground(Ui.rounded(this, R.color.bg, R.color.line, 12));
            i.setContentDescription((a.starts ? "Navigate with " : "Show in ") + a.name + " to " + name);
            i.setOnClickListener(v -> Navigate.start(this, Navigate.of(p), a));
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(Ui.dp(this, 52), Ui.dp(this, 52));
            lp.rightMargin = Ui.dp(this, 10);
            b.addView(i, lp);
        }
        if (!some.isEmpty()) Ui.add(c, b, 10);
        Ui.add(list, c, 10);
    }

    /** This phone's map apps, the place's own first. */
    private List<Navigate.App> order(JSONObject p) {
        List<Navigate.App> l = new ArrayList<>(apps);
        Navigate.App a = Navigate.pick(this, Navigate.of(p), apps);
        if (a != null && l.remove(a)) l.add(0, a);
        return l;
    }

    private void choose() {
        String[] names = new String[apps.size() + 1];
        names[0] = "Ask each time";
        int now = 0;
        for (int i = 0; i < apps.size(); i++) {
            names[i + 1] = apps.get(i).name;
            if (apps.get(i).pkg.equals(Navigate.chosen(this))) now = i + 1;
        }
        Ui.closable(new AlertDialog.Builder(this).setTitle("Start with").setSingleChoiceItems(names, now, (d, i) -> {
            String pkg = i == 0 ? "" : apps.get(i - 1).pkg;
            Navigate.choose(this, pkg);
            d.dismiss();
            apps = Navigate.apps(this);
            draw();
            if (pkg.equals(Navigate.VELA)) vela();
        }).setNegativeButton("Cancel", null).show());
    }

    /** Vela shows the route first, unless its own setting says to start. */
    private void vela() {
        Ui.closable(new AlertDialog.Builder(this).setTitle("One setting in Vela")
                .setMessage("Vela shows the route first. To make it start at once: in Vela, open Settings → Navigation → Links from other apps, and pick Start navigation.")
                .setPositiveButton("OK", null).show());
    }

    // ---------- one place ----------

    private JSONObject one(String id) {
        for (int i = 0; !id.isEmpty() && i < places.length(); i++) if (id.equals(places.optJSONObject(i).optString("id"))) return places.optJSONObject(i);
        return null;
    }

    private void head(LinearLayout page, JSONObject p) {
        TextView n = Ui.text(this, (p.optString("icon") + " " + p.optString("name")).trim(), 22, R.color.text, true);
        n.setTextDirection(View.TEXT_DIRECTION_FIRST_STRONG_LTR);
        Ui.add(page, n, 8);
        Navigate.To t = Navigate.of(p);
        String s = p.optString("address");
        if (t.located()) s += (s.isEmpty() ? "" : "\n") + t.at() + (far(p) == Double.MAX_VALUE ? "" : ", " + metres(far(p)) + " from here");
        TextView w = Ui.text(this, s, 14, R.color.dim, false);
        w.setTextIsSelectable(true);
        Ui.add(page, w, 4);
    }

    /** The map apps on this phone, one below the other: a tap starts. */
    private void with(LinearLayout page, JSONObject p, boolean close) {
        if (apps.isEmpty()) { Ui.add(page, Ui.text(this, "There is no map app on this phone. Install Vela, Ungoogled Maps, Waze or another one.", 14, R.color.warn, false), 14); return; }
        for (Navigate.App a : order(p)) {
            LinearLayout r = Ui.row(this), t = Ui.column(this);
            r.setBackground(Ui.rounded(this, R.color.panel, R.color.line, 12));
            r.setPadding(Ui.dp(this, 12), Ui.dp(this, 10), Ui.dp(this, 12), Ui.dp(this, 10));
            ImageView i = new ImageView(this);
            i.setImageDrawable(a.icon);
            r.addView(i, new LinearLayout.LayoutParams(Ui.dp(this, 36), Ui.dp(this, 36)));
            t.addView(Ui.text(this, a.name, 16, R.color.text, true));
            t.addView(Ui.text(this, a.starts ? "Starts the way there" : "Shows the place", 13, R.color.dim, false));
            r.addView(t, Ui.weight(this, 12));
            r.setContentDescription((a.starts ? "Navigate with " : "Show in ") + a.name);
            r.setFocusable(true);
            r.setOnClickListener(v -> { if (Navigate.start(this, Navigate.of(p), a) && close) finish(); });
            Ui.add(page, r, 8);
        }
    }

    private void ask() {
        LinearLayout page = Ui.page(this);
        head(page, go);
        with(page, go, true);
        if (Navigate.chosen(this).isEmpty() && apps.size() > 1) {
            Button b = Ui.button(this, "Always start with the same app…", false);
            b.setOnClickListener(v -> choose());
            Ui.add(page, b, 16);
        }
    }

    private void detail(JSONObject p) {
        LinearLayout page = Ui.page(this);
        head(page, p);
        with(page, p, false);
        String about = p.optString("about");
        if (!about.isEmpty()) {
            TextView t = Ui.text(this, about, 15, R.color.text, false);
            t.setTextDirection(View.TEXT_DIRECTION_FIRST_STRONG_LTR);
            t.setAutoLinkMask(Linkify.WEB_URLS | Linkify.PHONE_NUMBERS);
            t.setText(about); // again, for the links
            t.setLinkTextColor(getColor(R.color.accent));
            Ui.add(page, t, 18);
        }
        JSONArray fs = p.optJSONArray("files");
        if (fs != null && fs.length() > 0) {
            Ui.add(page, Ui.text(this, "Files", 13, R.color.dim, true), 18);
            for (int i = 0; i < fs.length(); i++) attachment(page, p, fs.optJSONObject(i));
        }
        Button pin = Ui.button(this, "Put it on the home screen", false);
        pin.setOnClickListener(v -> pin(p));
        Ui.add(page, pin, 22);
        Button ch = Ui.button(this, "Change it on RaidPilot", false);
        ch.setOnClickListener(v -> startActivity(BrowseActivity.at(this, "#/places")));
        Ui.add(page, ch, 8);
    }

    private void attachment(LinearLayout page, JSONObject p, JSONObject f) {
        String name = f.optString("name"), id = f.optString("id");
        LinearLayout c = Ui.column(this);
        c.setContentDescription("Open " + name);
        c.setFocusable(true);
        c.setOnClickListener(v -> open(p, f));
        if (name.matches("(?i).*\\.(jpe?g|png|gif|webp)")) {
            ImageView i = new ImageView(this);
            i.setAdjustViewBounds(true);
            i.setMaxHeight(Ui.dp(this, 320));
            i.setScaleType(ImageView.ScaleType.FIT_START);
            c.addView(i);
            Ui.IO.execute(() -> {
                try {
                    Bitmap b = small(PlaceList.get(this, p.optString("id"), id));
                    if (b != null) runOnUiThread(() -> i.setImageBitmap(b));
                } catch (Exception ignored) { } // the name below is there without the picture
            });
        }
        TextView t = Ui.text(this, name + "  ·  " + android.text.format.Formatter.formatShortFileSize(this, f.optLong("size")), 15, R.color.accent, false);
        t.setPadding(0, Ui.dp(this, 8), 0, Ui.dp(this, 8));
        c.addView(t);
        Ui.add(page, c, 6);
    }

    private static Bitmap small(File f) {
        BitmapFactory.Options o = new BitmapFactory.Options();
        o.inJustDecodeBounds = true;
        BitmapFactory.decodeFile(f.getPath(), o);
        o.inSampleSize = 1;
        while (Math.max(o.outWidth, o.outHeight) / o.inSampleSize > 1600) o.inSampleSize *= 2;
        o.inJustDecodeBounds = false;
        return BitmapFactory.decodeFile(f.getPath(), o);
    }

    /** Opens a file in another app, which may read this one only. */
    private void open(JSONObject p, JSONObject f) {
        Ui.IO.execute(() -> {
            String why;
            try {
                String name = f.optString("name"), ext = name.contains(".") ? name.substring(name.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT) : "";
                Uri u = FileProvider.getUriForFile(this, getPackageName() + ".files", PlaceList.get(this, p.optString("id"), f.optString("id")), name);
                String type = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext);
                startActivity(new Intent(Intent.ACTION_VIEW).setDataAndType(u, type == null ? "application/octet-stream" : type).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
                return;
            } catch (android.content.ActivityNotFoundException e) { why = "No app on this phone opens this kind of file"; }
            catch (Exception e) { why = "It can't be opened: " + e.getMessage(); }
            String w = why;
            runOnUiThread(() -> Toast.makeText(this, w, Toast.LENGTH_LONG).show());
        });
    }

    // ---------- on the home screen ----------

    /** A shortcut that starts the way there: with one app, or with this phone's own choice. */
    private void pin(JSONObject p) {
        List<Navigate.App> l = order(p);
        String[] names = new String[l.size() + 1];
        names[0] = "Your choice under Start with";
        for (int i = 0; i < l.size(); i++) names[i + 1] = "Always " + l.get(i).name;
        Ui.closable(new AlertDialog.Builder(this).setTitle("A tap on it starts with").setItems(names, (d, i) -> {
            Navigate.App a = i == 0 ? null : l.get(i - 1);
            boolean ok = false;
            try {
                String id = p.optString("id");
                Intent in = new Intent(this, PlacesActivity.class).setAction(Intent.ACTION_VIEW).putExtra(EXTRA_PLACE, id).putExtra("with", a == null ? "" : a.pkg)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK);
                ShortcutInfo s = new ShortcutInfo.Builder(this, "place-" + id + (a == null ? "" : "-" + a.pkg)).setShortLabel(p.optString("name"))
                        .setIcon(Icon.createWithAdaptiveBitmap(picture(p, a))).setIntent(in).build();
                ShortcutManager sm = getSystemService(ShortcutManager.class);
                ok = sm.isRequestPinShortcutSupported() && sm.requestPinShortcut(s, null);
            } catch (Exception ignored) { }
            if (!ok) Toast.makeText(this, "Your home screen app doesn't take shortcuts from apps", Toast.LENGTH_LONG).show();
        }).setNegativeButton("Cancel", null).show());
    }

    /** The place's emoji or first letter on charcoal, with the map app's own icon in the corner. */
    private Bitmap picture(JSONObject p, Navigate.App a) {
        int s = Ui.dp(this, 108);
        Bitmap b = Bitmap.createBitmap(s, s, Bitmap.Config.ARGB_8888);
        Canvas cv = new Canvas(b);
        Paint q = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.DITHER_FLAG);
        q.setShader(new LinearGradient(0, 0, 0, s, getColor(R.color.coal_light), getColor(R.color.coal), Shader.TileMode.CLAMP));
        cv.drawRect(0, 0, s, s, q);
        q.setShader(null);
        q.setColor(getColor(R.color.gold));
        String e = p.optString("icon"), n = p.optString("name").trim();
        if (e.isEmpty()) e = n.isEmpty() ? "•" : new String(Character.toChars(Character.toUpperCase(n.codePointAt(0))));
        q.setTextAlign(Paint.Align.CENTER);
        q.setTextSize(s * .34f);
        cv.drawText(e, s / 2f, s / 2f - (q.descent() + q.ascent()) / 2, q);
        if (a != null) {
            Drawable d = a.icon.mutate();
            int k = s * 26 / 100, x = s * 54 / 100;
            android.graphics.Rect was = d.copyBounds();
            d.setBounds(x, x, x + k, x + k);
            d.draw(cv);
            d.setBounds(was);
        }
        return b;
    }
}
