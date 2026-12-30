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
        int id;
        AppWidgetProviderInfo p;
        try {
            if(this instanceof AllShortcutsConfigActivity && !AppWidgetManager.ACTION_APPWIDGET_CONFIGURE.equals(getIntent().getAction())) {
                setResult(RESULT_CANCELED);finish();return;
            }
            id = getIntent().getIntExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, 0);
            p = getSystemService(AppWidgetManager.class).getAppWidgetInfo(id);
        } catch(RuntimeException malformed) { setResult(RESULT_CANCELED);finish();return; }
        if (p == null || p.provider==null || !p.provider.getPackageName().equals(getPackageName())) { setResult(RESULT_CANCELED); finish(); return; }
        if (p.provider.getClassName().equals(AllShortcutsWidget.class.getName())) {
            setupShortcuts(id); return;
        }
        if (this instanceof AllShortcutsConfigActivity || !p.provider.getClassName().equals(Widgets.Apps.class.getName())) { setResult(RESULT_CANCELED); finish(); return; }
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
    /** Each installed widget has independent all-or-selected configuration. Explicitly selecting
     * zero items is different from following every enabled item. */
    private void setupShortcuts(int id) {
        setResult(RESULT_CANCELED,new Intent().putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID,id));
        setTitle("All Shortcuts widget");
        LinearLayout page=Ui.page(this);
        boolean follow=AllShortcutsWidget.showAll(this,id);
        List<String> old=AllShortcutsWidget.picks(this,id);
        List<Go.Target> targets=LauncherShortcuts.all(this);
        List<CheckBox> boxes=new ArrayList<>();
        CheckBox showAll=new CheckBox(this);
        showAll.setText("Show all enabled shortcuts (updates automatically)");
        showAll.setTextSize(16);showAll.setTextColor(getColor(R.color.text));
        showAll.setMinHeight(Ui.dp(this,48));showAll.setChecked(follow);
        Ui.add(page,showAll,8);
        Ui.add(page,Ui.text(this,"Turn this off to choose favorites for this widget. You can resize or scroll the grid on your launcher.",14,R.color.dim,false),8);
        LinearLayout options=Ui.row(this);
        Button all=Ui.button(this,"Select all",false),clear=Ui.button(this,"Clear",false);
        options.addView(all,new LinearLayout.LayoutParams(0,-2,1));options.addView(clear,new LinearLayout.LayoutParams(0,-2,1));Ui.add(page,options,12);
        for(Go.Target t:targets) {
            CheckBox box=new CheckBox(this);box.setText(t.name);box.setTextSize(16);
            box.setTextColor(getColor(R.color.text));box.setMinHeight(Ui.dp(this,48));box.setTag(t.key);
            box.setButtonTintList(new ColorStateList(new int[][]{{android.R.attr.state_checked},{}},new int[]{getColor(R.color.gold),getColor(R.color.dim)}));
            box.setChecked(follow||Go.among(old,t));boxes.add(box);Ui.add(page,box,0);
        }
        Runnable enabled=()-> {
            for(CheckBox box:boxes) box.setEnabled(!showAll.isChecked());
            all.setEnabled(!showAll.isChecked());clear.setEnabled(!showAll.isChecked());
        };
        showAll.setOnCheckedChangeListener((b,on)->enabled.run());enabled.run();
        all.setOnClickListener(v->{for(CheckBox box:boxes) box.setChecked(true);});
        clear.setOnClickListener(v->{for(CheckBox box:boxes) box.setChecked(false);});
        Button save=Ui.button(this,"Save",true);
        save.setOnClickListener(v->{
            List<String> keys=new ArrayList<>();
            for(CheckBox box:boxes) if(box.isChecked()) keys.add((String)box.getTag());
            // A hidden shortcut which was already selected may return to the grid when re-enabled.
            for(String k:old) {
                boolean visible=false;
                for(Go.Target t:targets) if(Go.among(java.util.Collections.singletonList(k),t)) { visible=true;break; }
                if(!visible&&!keys.contains(k)) keys.add(k);
            }
            if(AllShortcutsWidget.owns(this,id)) {
                AllShortcutsWidget.save(this,id,showAll.isChecked(),keys);
                setResult(RESULT_OK,new Intent().putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID,id));
            }
            finish();
        });
        Ui.add(page,save,16);
    }

}
