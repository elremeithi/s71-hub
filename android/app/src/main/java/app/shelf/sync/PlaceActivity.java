package app.shelf.sync;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.text.InputFilter;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** "Somewhere else": the other places there, a name of your own, or not a place at all (PlaceAsk). */
public class PlaceActivity extends Activity {
    private JSONObject ask;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Where are you?");
        draw();
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        setIntent(i);
        draw();
    }

    private void draw() {
        try { ask = new JSONObject(getIntent().getStringExtra("ask")); } catch (Exception e) { finish(); return; }
        LinearLayout page = Ui.page(this);
        Ui.add(page, Ui.text(this, "Tap the place you're at. It goes to the Timeline on your hub.", 15, R.color.dim, false), 8);
        JSONArray names = ask.optJSONArray("names");
        for (int i = 0; names != null && i < names.length(); i++) {
            JSONObject n = names.optJSONObject(i);
            if (n == null) continue;
            LinearLayout card = Ui.card(this);
            card.addView(Ui.text(this, n.optString("name"), 16, R.color.text, true));
            String kind = PlaceAsk.capital(n.optString("kind")), far = n.optInt("m") > 0 ? n.optInt("m") + " m away" : "";
            String line = kind.isEmpty() || far.isEmpty() ? kind + far : kind + " · " + far;
            if (!line.isEmpty()) card.addView(Ui.text(this, line, 13, R.color.dim, false));
            card.setClickable(true);
            card.setFocusable(true);
            card.setContentDescription(n.optString("name") + ", " + line);
            card.setOnClickListener(v -> say(n));
            Ui.add(page, card, 8);
        }

        Ui.add(page, Ui.text(this, "Or write it", 13, R.color.dim, true), 18);
        EditText own = Ui.input(this, "Dad's office");
        own.setFilters(new InputFilter[]{new InputFilter.LengthFilter(100)});
        own.setSingleLine(true);
        own.setImeOptions(EditorInfo.IME_ACTION_DONE);
        Ui.add(page, own, 6);
        Button save = Ui.button(this, "Save", true);
        Runnable write = () -> {
            String s = own.getText().toString().trim();
            if (s.isEmpty()) { own.requestFocus(); return; }
            try { say(new JSONObject().put("name", s)); } catch (JSONException ignored) { }
        };
        save.setOnClickListener(v -> write.run());
        own.setOnEditorActionListener((v, id, e) -> { write.run(); return true; });
        Ui.add(page, save, 10);

        Button none = Ui.button(this, "Not a place", false);
        none.setOnClickListener(v -> say(null));
        Ui.add(page, none, 22);
        Button never = Ui.button(this, "Don't ask here again", false);
        never.setOnClickListener(v -> {
            PlaceAsk.remember(this, ask.optDouble("lat"), ask.optDouble("lon"), PlaceAsk.NEVER, System.currentTimeMillis());
            PlaceAsk.clear(this);
            finish();
        });
        Ui.add(page, never, 10);
        Ui.add(page, Ui.text(this, "Your hub tells this phone only public names, not the places you saved. So it can ask once at those too.", 13, R.color.dim, false), 12);
    }

    private void say(JSONObject name) {
        PlaceAsk.say(this, ask, name);
        PlaceAsk.send(this, () -> { });
        Toast.makeText(this, "Thanks", Toast.LENGTH_SHORT).show();
        finish();
    }
}
