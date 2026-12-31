package app.shelf.sync;

import android.app.Activity;
import android.appwidget.AppWidgetManager;
import android.appwidget.AppWidgetProviderInfo;
import android.content.ComponentName;
import android.content.Intent;
import android.content.pm.ShortcutManager;
import android.os.Bundle;
import android.widget.Button;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;

/**
 * Widgets and shortcuts: puts any of them on the home screen. A launcher that has a list of
 * shortcuts of its own opens this as well (ACTION_CREATE_SHORTCUT), to pick one for it.
 */
public class AddActivity extends Activity {
    private boolean picking;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        picking = Intent.ACTION_CREATE_SHORTCUT.equals(getIntent().getAction());
        if (picking) setTitle("Choose a shortcut");
        LinearLayout page = Ui.page(this);
        if (!picking) {
            head(page, "Install shortcuts", "Choose all enabled shortcuts at once. The launcher asks for each one.");
            row(page, R.drawable.ic_widgets, Go.Kind.APP, "Add shortcuts in bulk", "Already added shortcuts are skipped; pause or resume any time.", () -> startActivity(new Intent(this,PinQueueActivity.class)));
            head(page, "Widgets", "Android asks before anything lands on the home screen. You can also hold an empty spot there and look under Widgets.");
            AppWidgetManager m = getSystemService(AppWidgetManager.class);
            for (Class<?> k : Widgets.ALL) {
                ComponentName n = new ComponentName(this, k);
                for (AppWidgetProviderInfo p : m.getInstalledProvidersForPackage(getPackageName(), null)) {
                    if (!p.provider.equals(n)) continue;
                    row(page, Widgets.icon(k), Go.Kind.APP, p.loadLabel(getPackageManager()), getString(Widgets.about(k)), () -> widget(m, n));
                }
            }
            if (!Hub.addresses(this).isEmpty() && Widgets.addresses(Hub.addresses(this), false).isEmpty()) // no https
                Ui.add(page, Ui.text(this, "Your hub's address is a plain http one, so the Server and Pi-hole widgets ask for new figures only when you tap them or use this app. On a strange network, a widget asking by itself could give your sign-in away.", 13, R.color.dim, false), 10);
        }
        if (!picking && android.os.Build.VERSION.SDK_INT >= 33) {
            head(page, "Quick Settings", "Buttons in the panel you pull down from the top.");
            row(page, R.drawable.ic_clip, Go.Kind.PHONE, "Send clipboard", null, () -> tile(ClipTile.class, "Send clipboard", R.drawable.ic_clip));
            row(page, R.drawable.ic_wake, Go.Kind.PHONE, "Wake PC", null, () -> tile(WakeTile.class, "Wake PC", R.drawable.ic_wake));
        }
        Go.Kind was = null;
        for (Go.Target t : LauncherShortcuts.all(this)) {
            if (t.kind != was) head(page, t.kind == Go.Kind.APP ? picking ? "Apps" : "Shortcuts to the hub's apps" : t.kind == Go.Kind.PAGE ? "The hub's own pages" : "This phone", null);
            was = t.kind;
            row(page, t.icon, t.kind, t.name, null, () -> shortcut(t));
        }
    }

    @android.annotation.TargetApi(33)
    private void tile(Class<?> k, String name, int icon) {
        getSystemService(android.app.StatusBarManager.class).requestAddTileService(new ComponentName(this, k), name, android.graphics.drawable.Icon.createWithResource(this, icon), getMainExecutor(),
                r -> { if (r == android.app.StatusBarManager.TILE_ADD_REQUEST_RESULT_TILE_ALREADY_ADDED) Toast.makeText(this, "It's there already", Toast.LENGTH_SHORT).show(); });
    }

    private void shortcut(Go.Target t) {
        if (!picking) { LauncherShortcuts.pin(this, t); return; }
        try {
            Intent result=getSystemService(ShortcutManager.class).createShortcutResultIntent(LauncherShortcuts.info(this, t));
            if(result!=null) { setResult(RESULT_OK,result); finish(); return; }
        } catch(RuntimeException ignored) { }
        MenuPins.unavailable(this);
    }

    private void widget(AppWidgetManager m, ComponentName n) {
        if (!m.isRequestPinAppWidgetSupported() || !m.requestPinAppWidget(n, null, null))
            Toast.makeText(this, "Hold an empty spot on the home screen, then choose Widgets", Toast.LENGTH_LONG).show();
    }

    private void head(LinearLayout page, String title, String more) {
        TextView t = Ui.text(this, title, 18, R.color.text, true);
        if (android.os.Build.VERSION.SDK_INT >= 28) t.setAccessibilityHeading(true);
        Ui.add(page, t, 22);
        if (more != null) Ui.add(page, Ui.text(this, more, 13, R.color.dim, false), 4);
    }

    private void row(LinearLayout page, int icon, Go.Kind kind, String name, String about, Runnable add) {
        LinearLayout r = Ui.row(this);
        ImageView i = new ImageView(this);
        i.setImageResource(icon);
        if (!BrandIcons.isLogo(icon)) i.setColorFilter(getColor(Go.ink(kind)));
        i.setBackgroundResource(Go.tile(kind));
        int q = Ui.dp(this, 11), s = Ui.dp(this, 44);
        i.setPadding(q, q, q, q);
        r.addView(i, new LinearLayout.LayoutParams(s, s));
        LinearLayout t = Ui.column(this);
        t.setPadding(Ui.dp(this, 14), 0, Ui.dp(this, 10), 0);
        t.addView(Ui.text(this, name, 16, R.color.text, false));
        if (about != null) t.addView(Ui.text(this, about, 13, R.color.dim, false));
        r.addView(t, new LinearLayout.LayoutParams(0, -2, 1));
        Button b = Ui.button(this, picking ? "Choose" : "Add", false);
        b.setContentDescription((picking ? "Choose " : "Add ") + name);
        b.setOnClickListener(v -> add.run());
        r.addView(b);
        Ui.add(page, r, 12);
    }
}
