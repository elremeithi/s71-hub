package app.shelf.sync;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.widget.Toast;

/** "That was me" and "Block" straight from the notification. */
public class PromptReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent i) {
        String id = i.getStringExtra("id"), answer = i.getStringExtra("answer");
        if (id == null || answer == null) return;
        Prompts.clear(c, id);
        PendingResult pr = goAsync();
        Context app = c.getApplicationContext();
        Ui.IO.execute(() -> {
            String msg;
            try { msg = Prompts.answer(app, id, answer, null); } catch (Exception e) { msg = "Couldn't answer: " + e.getMessage(); }
            String m = msg;
            new android.os.Handler(android.os.Looper.getMainLooper()).post(() -> Toast.makeText(app, m, Toast.LENGTH_LONG).show());
            pr.finish();
        });
    }
}
