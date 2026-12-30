package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.os.Bundle;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

/** A see-through screen that wakes a computer: the only one with a Wake button under Home network, or the one you pick. */
public class WakeActivity extends Activity {
    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        if (!ClipClient.allows(this, "clipboard")) {
            Toast.makeText(this, "Sign in to RaidPilot first: menu → Clipboard sync", Toast.LENGTH_LONG).show();
            startActivity(new Intent(this, ClipActivity.class));
            finish();
            return;
        }
        Ui.IO.execute(() -> {
            try {
                JSONArray a = ClipClient.of(this).wakeable();
                runOnUiThread(() -> { if (!isDestroyed()) pick(a); });
            } catch (Exception e) { end("Not woken: " + e.getMessage()); }
        });
    }

    private void pick(JSONArray a) {
        AlertDialog.Builder d = new AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert).setTitle("Wake a PC").setOnCancelListener(x -> finish());
        if (a.length() == 0) {
            Ui.closable(d.setMessage("No computer has a Wake button yet. In RaidPilot: Home network → Devices → the computer → Show a button that wakes it.")
                    .setPositiveButton("Open Home network", (x, i) -> { startActivity(BrowseActivity.at(this, "#/homenet")); finish(); })
                    .setNegativeButton("Close", (x, i) -> finish()).show());
            return;
        }
        if (a.length() == 1 && !getIntent().getBooleanExtra("confirmWake",false)) { wake(a.optJSONObject(0)); return; }
        String[] names = new String[a.length()];
        for (int i = 0; i < names.length; i++) names[i] = label(a.optJSONObject(i));
        Ui.closable(d.setItems(names, (x, i) -> wake(a.optJSONObject(i))).setNegativeButton("Cancel", (x, i) -> finish()).show());
    }

    static String label(JSONObject c) { return c.optString("name") + (c.optBoolean("here") ? "  ·  seems to be on" : ""); }

    private void wake(JSONObject c) {
        Ui.IO.execute(() -> {
            try { end(ClipClient.of(this).wake(c.optString("id"))); }
            catch (Exception e) { end("Not woken: " + e.getMessage()); }
        });
    }

    private void end(String msg) {
        runOnUiThread(() -> { Toast.makeText(getApplicationContext(), msg, Toast.LENGTH_LONG).show(); finish(); });
    }
}
