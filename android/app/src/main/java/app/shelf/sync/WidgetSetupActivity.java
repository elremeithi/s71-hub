package app.shelf.sync;

import android.app.Activity;
import android.appwidget.AppWidgetManager;
import android.appwidget.AppWidgetProviderInfo;
import android.content.Intent;
import android.content.res.ColorStateList;
import android.os.Bundle;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;

import java.util.ArrayList;
import java.util.List;

/** Which apps a "Hub apps" widget shows. Without a choice it shows the hub's whole menu. */
public class WidgetSetupActivity extends Activity {
    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        int id = getIntent().getIntExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, 0);
        AppWidgetProviderInfo p = getSystemService(AppWidgetManager.class).getAppWidgetInfo(id);
        if (p == null || !p.provider.getClassName().equals(Widgets.Apps.class.getName())) { finish(); return; }
        setResult(RESULT_OK, new Intent().putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, id)); // leaving without a choice keeps the widget
        setTitle("Apps in this widget");
        LinearLayout page = Ui.page(this);
        List<String> on = Widgets.picks(this, id);
        List<CheckBox> boxes = new ArrayList<>();
        Ui.add(page, Ui.text(this, "With none ticked, the widget shows the hub's whole menu, and new apps as they come.", 14, R.color.dim, false), 8);
        for (Go.Target t : Go.all(this)) {
            CheckBox x = new CheckBox(this);
            x.setText(t.name);
            x.setTextSize(16);
            x.setTextColor(getColor(R.color.text));
            x.setTag(t.key);
            x.setChecked(Go.among(on, t));
            x.setMinHeight(Ui.dp(this, 48));
            x.setPadding(Ui.dp(this, 10), 0, 0, 0);
            x.setButtonTintList(new ColorStateList(new int[][]{{android.R.attr.state_checked}, {}}, new int[]{getColor(R.color.gold), getColor(R.color.dim)}));
            boxes.add(x);
            Ui.add(page, x, 0);
        }
        Button save = Ui.button(this, "Save", true);
        save.setOnClickListener(v -> {
            List<String> keys = new ArrayList<>();
            for (CheckBox x : boxes) if (x.isChecked()) keys.add((String) x.getTag());
            Widgets.pick(this, id, keys);
            finish();
        });
        Ui.add(page, save, 16);
    }
}
