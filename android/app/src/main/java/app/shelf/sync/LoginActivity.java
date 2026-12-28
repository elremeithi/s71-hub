package app.shelf.sync;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.text.InputType;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;

/** Adds a server, or edits the open one: name, address and login. */
public class LoginActivity extends Activity {
    private EditText label, url, user, pass;
    private TextView error;
    private Button go;
    private ProgressBar busy;
    private Prefs.Server editing; // null when adding

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        boolean add = getIntent().getBooleanExtra("add", false) || !Prefs.configured(this);
        editing = add ? null : Prefs.current(this);
        setTitle(editing != null ? "Edit server" : Prefs.configured(this) ? "Add a server" : "Connect to a Shelf server");
        LinearLayout page = Ui.page(this);

        Ui.add(page, Ui.text(this, "Enter the address you open Shelf with in a browser, and the login set on the server.", 15, R.color.dim, false), 8);
        label = Ui.input(this, "Name, like Home NAS (optional)");
        url = Ui.input(this, "http://192.168.1.10:8080", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        user = Ui.input(this, "Username (leave empty if Shelf has no login)");
        pass = Ui.input(this, editing != null ? "Password (leave empty to keep it)" : "Password",
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        pass.setImeOptions(EditorInfo.IME_ACTION_GO);
        pass.setOnEditorActionListener((v, id, e) -> { connect(); return true; });
        if (editing != null) {
            label.setText(editing.name);
            url.setText(editing.url);
            user.setText(editing.user);
        } else if (!Hub.usual(this).isEmpty() && !Prefs.configured(this)) {
            url.setText(Hub.usual(this) + "/app/shelf"); // sync folders with the hub's own Shelf
        }
        Ui.add(page, Ui.text(this, "Name", 13, R.color.dim, true), 20);
        Ui.add(page, label, 6);
        Ui.add(page, Ui.text(this, "Server address", 13, R.color.dim, true), 18);
        Ui.add(page, url, 6);
        Ui.add(page, Ui.text(this, "Login", 13, R.color.dim, true), 18);
        Ui.add(page, user, 6);
        Ui.add(page, pass, 8);
        error = Ui.text(this, "", 14, R.color.danger, false);
        Ui.add(page, error, 12);
        busy = new ProgressBar(this);
        busy.setVisibility(View.GONE);
        Ui.add(page, busy, 8);
        go = Ui.button(this, editing != null ? "Save" : "Connect", true);
        go.setOnClickListener(v -> connect());
        Ui.add(page, go, 12);
        Ui.add(page, Ui.text(this, "Tip: over the internet, use an https:// address behind a reverse proxy.", 13, R.color.dim, false), 18);
    }

    private void connect() {
        String u = url.getText().toString().trim();
        if (u.isEmpty()) { error.setText("Enter the server address."); return; }
        String name = user.getText().toString().trim();
        String typed = pass.getText().toString();
        // Editing without retyping the password keeps the saved one.
        String pw = typed.isEmpty() && editing != null && name.equals(editing.user) ? editing.pass : typed;
        error.setText("");
        busy.setVisibility(View.VISIBLE);
        go.setEnabled(false);
        Ui.IO.execute(() -> {
            String msg = null;
            ShelfClient c = new ShelfClient(u, name, pw, null);
            try { c.connect(); }
            catch (Exception e) { msg = e.getMessage() == null ? e.toString() : e.getMessage(); }
            final String fail = msg;
            runOnUiThread(() -> {
                busy.setVisibility(View.GONE);
                go.setEnabled(true);
                if (fail != null) { error.setText("Could not connect: " + fail); return; }
                Prefs.Server s = editing != null ? editing : new Prefs.Server();
                s.name = label.getText().toString().trim();
                s.url = c.baseUrl();
                s.user = name;
                s.pass = pw;
                s.token = c.token() == null ? "" : c.token();
                long id = Prefs.save(this, s);
                // Open the server's root folder, starting the app over.
                Servers.open(this, id);
            });
        });
    }
}
