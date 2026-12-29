package app.shelf.sync;

import android.os.Bundle;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

import org.json.JSONObject;

/** One prompt from the hub, with That was me (fingerprint for a held sign-in), Block and Panic. */
public class PromptActivity extends SignActivity {
    private LinearLayout page;
    private TextView err;
    private JSONObject p;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Hub prompt");
        try { p = new JSONObject(getIntent().getStringExtra("prompt")); } catch (Exception e) { p = new JSONObject(); }
        draw(getIntent().getStringExtra("answer"));
    }

    private void draw(String pre) {
        page = Ui.page(this);
        Ui.add(page, Ui.text(this, p.optString("title", "Hub prompt"), 20, R.color.text, true), 8);
        Ui.add(page, Ui.text(this, p.optString("text"), 15, R.color.dim, false), 8);
        if (here()) Ui.add(page, Ui.text(this, "You started this sign-in in this app. Your fingerprint, face or PIN lets it in.", 15, R.color.text, false), 8);
        err = Ui.text(this, "", 14, R.color.danger, false);
        Ui.add(page, err, 10);
        String id = p.optString("id");
        boolean held = p.optBoolean("held");
        Button me = Ui.button(this, held ? "Let it in" : "That was me", true);
        me.setOnClickListener(v -> {
            if (!held) { send(id, "me", null); return; }
            signWithKey("Let this sign-in in", Prompts.approveMessage(id, "me"), new Signed() {
                @Override public void ok(byte[] sig) { send(id, "me", sig); }
                @Override public void fail(String why) { err.setText(why); }
            });
        });
        Ui.add(page, me, 16);
        if (p.optJSONArray("answers") == null || p.optJSONArray("answers").toString().contains("block")) {
            Button block = Ui.button(this, held ? "Keep it out" : "Block: sign it out", false);
            block.setOnClickListener(v -> send(id, "block", null));
            Ui.add(page, block, 10);
        }
        Button panic = Ui.button(this, "Panic: lock the server down", false);
        panic.setTextColor(getColor(R.color.danger));
        panic.setOnClickListener(v -> confirmPanic(id));
        Ui.add(page, panic, 10);
        Ui.add(page, Ui.text(this, "Panic cuts the internet off from the hub, turns file sharing off and stops the containers, until you unlock it from this phone or at home.", 13, R.color.dim, false), 6);
        if ("panic".equals(pre)) confirmPanic(id);
        else if ("me".equals(pre) && held) me.performClick();
    }

    /** Opened by this app's own sign-in page (BrowseActivity.approveHere), not from a notification. */
    private boolean here() { return getIntent().getBooleanExtra("here", false); }

    private void confirmPanic(String id) {
        Ui.closable(new android.app.AlertDialog.Builder(this).setTitle("Lock the server down?")
                .setMessage("Internet, file sharing and containers stop until you unlock it.")
                .setPositiveButton("Panic", (d, w) -> send(id, "panic", null))
                .setNegativeButton("Cancel", null).show());
    }

    private void send(String id, String answer, byte[] sig) {
        err.setText("");
        Ui.URGENT.execute(() -> {
            String res = null, fail = null;
            try {
                if (id.isEmpty() && answer.equals("panic")) { Prompts.panic(this); res = "Panic button pressed"; }
                else res = Prompts.answer(this, id, answer, sig);
            } catch (Exception e) { fail = e.getMessage(); }
            String r = res, f = fail;
            runOnUiThread(() -> {
                if (f != null) { err.setText(f); return; }
                Prompts.clear(this, id);
                if (here()) { finish(); return; } // back to the sign-in page, which goes on by itself
                page = Ui.page(this);
                Ui.add(page, Ui.text(this, r, 22, R.color.text, true), 8);
                Button close = Ui.button(this, "Close", false);
                close.setOnClickListener(v -> finish());
                Ui.add(page, close, 16);
            });
        });
    }
}
