package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;

import java.util.List;

/** Shared actions on saved servers. */
final class Servers {
    private Servers() {}

    /** Opens the app at a saved server (the hub's own Shelf: at its section in the menu). */
    static void open(Activity a, long id) {
        Prefs.setCurrent(a, id);
        a.startActivity(BrowseActivity.at(a, "srv:" + id).setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK));
    }

    static void add(Activity a) { a.startActivity(new Intent(a, LoginActivity.class).putExtra("add", true)); }

    static void edit(Activity a) { a.startActivity(new Intent(a, LoginActivity.class)); }

    /** Asks, then forgets a server and its sync folders. Files are not touched. */
    static void confirmRemove(Activity a, Prefs.Server s) {
        if (s == null) return;
        int n = 0;
        for (Db.Pair p : Db.get(a).pairs()) if (p.serverId == s.id) n++;
        String syncs = n == 0 ? "" : n == 1 ? " Its sync folder is removed too." : " Its " + n + " sync folders are removed too.";
        Ui.closable(new AlertDialog.Builder(a)
                .setTitle("Remove " + s.label() + "?")
                .setMessage("The app forgets this server and its login." + syncs + " No files are deleted, on the phone or the server.")
                .setPositiveButton("Remove", (d, w) -> {
                    for (Db.Pair p : Db.get(a).pairs()) {
                        if (p.serverId != s.id) continue;
                        Scheduler.remove(a, p.id);
                        Db.get(a).delete(p.id);
                    }
                    Prefs.remove(a, s.id);
                    Intent next = new Intent(a, BrowseActivity.class)
                            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK);
                    a.startActivity(next);
                })
                .setNegativeButton("Cancel", null)
                .show());
    }
}
