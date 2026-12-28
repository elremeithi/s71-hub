package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.os.Bundle;
import android.text.InputFilter;
import android.view.Gravity;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.Toast;

import java.text.Collator;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Locale;

/** Vacation mode's one question: a country, and a town if you like (Away). */
public class AwayActivity extends Activity {
    private String country = "";
    private Button pick;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Where are you?");
        if (getActionBar() != null) getActionBar().setDisplayHomeAsUpEnabled(true);
        boolean on = Away.on(this);
        String here = Away.network(this), said = on ? TimelineService.sp(this).getString("awayCountry", "") : "";
        country = b != null ? b.getString("country", "") : said.isEmpty() ? here : said;

        LinearLayout page = Ui.page(this);
        Ui.add(page, Ui.text(this, on ? "If you've moved on, the days from now on show the new place."
                : "Or where you're going. This is the only thing you're asked: after it, places get their names by themselves.", 15, R.color.dim, false), 8);
        Ui.add(page, Ui.text(this, "Country", 13, R.color.dim, true), 18);
        pick = Ui.button(this, "", false);
        pick.setGravity(Gravity.CENTER_VERTICAL | Gravity.START);
        pick.setOnClickListener(v -> choose());
        show();
        Ui.add(page, pick, 6);
        Ui.add(page, Ui.text(this, "Town or place, if you like", 13, R.color.dim, true), 18);
        EditText place = Ui.input(this, "Kyoto");
        place.setId(R.id.away_place); // keeps what's typed when the phone is turned
        place.setFilters(new InputFilter[]{new InputFilter.LengthFilter(60)});
        place.setImeOptions(EditorInfo.IME_ACTION_DONE);
        if (b == null && on) place.setText(TimelineService.sp(this).getString("awayPlace", ""));
        Ui.add(page, place, 6);

        Button ok = Ui.button(this, on ? "Save" : "Switch on", true);
        Runnable save = () -> {
            Away.set(this, true, country, place.getText().toString().trim(), System.currentTimeMillis());
            Away.send(this);
            Toast.makeText(this, on ? "Saved" : "Vacation mode is on", Toast.LENGTH_SHORT).show();
            finish();
        };
        ok.setOnClickListener(v -> save.run());
        place.setOnEditorActionListener((v, id, e) -> { save.run(); return true; });
        Ui.add(page, ok, 18);
        Ui.add(page, Ui.text(this, "Your hub fetches the names of places in that country, if it doesn't have them yet, and looks your stays up there. Nobody else is asked.", 13, R.color.dim, false), 12);
    }

    @Override
    protected void onSaveInstanceState(Bundle b) {
        super.onSaveInstanceState(b);
        b.putString("country", country);
    }

    @Override public boolean onNavigateUp() { finish(); return true; }

    private void show() { pick.setText(country.isEmpty() ? "Choose…" : Away.name(country)); }

    private void choose() {
        List<String> ids = new ArrayList<>(Arrays.asList(Locale.getISOCountries()));
        Collator by = Collator.getInstance();
        ids.sort((x, y) -> by.compare(Away.name(x), Away.name(y)));
        String[] names = new String[ids.size()];
        for (int i = 0; i < names.length; i++) names[i] = Away.name(ids.get(i));
        Ui.closable(new AlertDialog.Builder(this).setTitle("Country")
                .setSingleChoiceItems(names, ids.indexOf(country), (d, i) -> { country = ids.get(i); show(); d.dismiss(); })
                .setNegativeButton("Cancel", null).show());
    }
}
