package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.os.Bundle;
import android.text.InputType;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;

import java.io.IOException;

/** Where the hub is: its usual address, and the one that works only at home or over a VPN. */
public class HubActivity extends Activity {
    private EditText usual, home;
    private TextView error;
    private ProgressBar busy;
    private Button go;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        boolean set = !Hub.addresses(this).isEmpty();
        setTitle(set ? "Hub addresses" : "Connect to RaidPilot");
        LinearLayout page = Ui.page(this);
        if (!ClipClient.signedIn(this)) {
            Button pair = Ui.button(this, "Scan pairing QR", true);
            pair.setOnClickListener(v -> startActivity(new Intent(this, PhonePairActivity.class).putExtra("scan", true)));
            Ui.add(page, pair, 10);
        }
        Ui.add(page, Ui.text(this, "The address you open the hub with in a browser. You sign in on its own page next.", 15, R.color.dim, false), 8);
        usual = field("https://hub.example.com", Hub.usual(this));
        java.util.List<String> all = Hub.addresses(this);
        home = field("http://192.168.1.10:8280", all.size() > 1 ? all.get(1) : "");
        Ui.add(page, Ui.text(this, "Usual address", 13, R.color.dim, true), 20);
        Ui.add(page, usual, 6);
        Ui.add(page, Ui.text(this, "Address at home (optional)", 13, R.color.dim, true), 18);
        Ui.add(page, home, 6);
        Ui.add(page, Ui.text(this, "For when the usual one doesn't answer: the hub on your home network or VPN. Unlocking the server uses it too. Each address has its own sign-in.", 13, R.color.dim, false), 6);
        error = Ui.text(this, "", 14, R.color.danger, false);
        Ui.add(page, error, 12);
        busy = new ProgressBar(this);
        busy.setVisibility(View.GONE);
        Ui.add(page, busy, 8);
        go = Ui.button(this, set ? "Save" : "Connect", true);
        go.setOnClickListener(v -> save());
        Ui.add(page, go, 12);
        if (!Prefs.configured(this)) {
            Button shelf = Ui.button(this, "I only have a Shelf server", false);
            shelf.setOnClickListener(v -> startActivity(new Intent(this, LoginActivity.class)));
            Ui.add(page, shelf, 10);
        }
    }

    private EditText field(String hint, String value) {
        EditText e = Ui.input(this, hint, InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        e.setText(value);
        return e;
    }

    /** An address as typed, or pasted from the browser with its page still on it. */
    private static String clean(String typed) throws IOException {
        String u = ClipClient.normalize(typed).replaceFirst("[#?].*$", "").replaceFirst("/(login|app/.*)?$", "");
        if (HubUrl.origin(u) == null || !HubUrl.path(u).equals("/")) throw new IOException("Enter just the hub's address, like https://hub.example.com");
        return u;
    }

    private void save() {
        String u, h;
        try {
            u = clean(usual.getText().toString());
            h = home.getText().toString().trim().isEmpty() ? "" : clean(home.getText().toString());
        } catch (IOException e) { error.setText(e.getMessage()); return; }
        error.setText("");
        busy.setVisibility(View.VISIBLE);
        go.setEnabled(false);
        Ui.IO.execute(() -> {
            String fail = null;
            for (String a : h.isEmpty() ? new String[]{u} : new String[]{u, h}) {
                try { Hub.check(a); }
                catch (IOException e) { fail = a + ": " + (e.getMessage() == null ? "no answer" : e.getMessage()); break; }
            }
            String f = fail;
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                busy.setVisibility(View.GONE);
                go.setEnabled(true);
                if (f == null) { done(u, h); return; }
                Ui.closable(new AlertDialog.Builder(this).setTitle("Save it anyway?")
                        .setMessage("No hub answered there right now.\n\n" + f + "\n\nThe address at home answers only when this phone is at home.")
                        .setPositiveButton("Save", (d, w) -> done(u, h)).setNegativeButton("Change it", null).show());
            });
        });
    }

    private void done(String u, String h) {
        if (!u.equals(Hub.usual(this))) Hub.forget(this); // another hub: its menu isn't this one's
        Hub.saveAddresses(this, u, h);
        startActivity(new Intent(this, BrowseActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK));
    }
}
