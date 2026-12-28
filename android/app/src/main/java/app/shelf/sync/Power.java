package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.SharedPreferences;
import android.location.LocationManager;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Toast;

/**
 * Power saving, for this phone's app only: Off, Saving and Super saving put off background work that
 * can wait. The panic button, unlocking the server, sign-in prompts and one-time codes aren't part
 * of it: they use the same connection and the same code at every level.
 */
final class Power {
    private Power() { }

    static final int OFF = 0, SAVING = 1, SUPER = 2;
    static final String[] NAMES = {"Off", "Saving", "Super saving"};

    // How often, by level. Timeline: on the way, while still, and sending.
    static final long[] MOVING_MS = {60_000, 2 * 60_000, 3 * 60_000}, STILL_MS = {5 * 60_000, 10 * 60_000, 10 * 60_000}, STILL_AFTER = {5 * 60_000, 6 * 60_000, 9 * 60_000};
    static final float[] MOVING_M = {20, 40, 100}, STILL_M = {50, 50, 100};
    static final long[] UPLOAD_EVERY = {15 * 60_000, 60 * 60_000, 3 * 60 * 60_000};
    /** Minutes between new figures on the widgets, and how old they must be when you unlock the phone. 0: not by itself. */
    static final int[] FIGURES = {30, 120, 0}, FIGURES_OLD = {5, 60, 0};
    private static final int[] SYNC = {15, 60, 360};

    private static SharedPreferences sp(Context c) { return c.getSharedPreferences("power", Context.MODE_PRIVATE); }

    static int level(Context c) { return Math.max(OFF, Math.min(SUPER, sp(c).getInt("level", OFF))); }

    /** Minutes between two runs of a sync folder that is set to `wanted`. */
    static int syncMinutes(int level, int wanted) { return wanted <= 0 ? wanted : Math.max(SYNC[level], wanted); }

    /** Changes the level, and what's running with it. */
    static void set(Context ctx, int level) {
        Context c = ctx.getApplicationContext();
        if (level == level(c)) return;
        sp(c).edit().putInt("level", level).commit();
        if (TimelineService.on(c)) TimelineService.sync(c);
        if (ClipClient.signedIn(c) && ClipClient.on(c)) ClipService.sync(c);
        Ui.IO.execute(() -> {
            Scheduler.scheduleAll(c);
            GlanceWorker.plan(c);
        });
    }

    /** What a level changes, in a few lines. */
    static String says(Context c, int level) {
        if (level == OFF) return "Everything runs as usual.";
        if (level == SAVING) return "• Timeline: a position every " + new Detail.Plan(Detail.level(c), level).movingMs / 60_000 + " minutes on the way, sent once an hour\n"
                + "• Folder sync: at most once an hour\n"
                + "• Widgets: new figures every 2 hours\n"
                + "• Half as many signals to keep the connection to RaidPilot open";
        return "• Timeline: " + (towers(c) ? "no GPS, only rough positions from Wi-Fi and cell towers" : "one GPS position every 10 minutes")
                + ", sent every 3 hours. It doesn't ask which place you're at\n"
                + "• Folder sync: at most every 6 hours\n"
                + "• Widgets: new figures only when you open the app or tap them\n"
                + "• What you copy on this phone goes to other devices only with the tile or Share. Pictures from them come when you tap them\n"
                + "• Half as many signals to keep the connection to RaidPilot open";
    }

    /** Whether the phone can tell roughly where it is without GPS. Some phones without Google can't. */
    private static boolean towers(Context c) {
        try { return c.getSystemService(LocationManager.class).getAllProviders().contains(LocationManager.NETWORK_PROVIDER); } catch (RuntimeException e) { return true; }
    }

    static int icon(int level) { return level == OFF ? R.drawable.ic_battery : level == SAVING ? R.drawable.ic_battery_save : R.drawable.ic_battery_super; }

    /** The three levels to choose from. One tap chooses. */
    static void choose(Activity a, Runnable changed) {
        LinearLayout l = Ui.column(a);
        int p = Ui.dp(a, 16);
        l.setPadding(p, Ui.dp(a, 4), p, p);
        ScrollView sv = new ScrollView(a);
        sv.addView(l);
        AlertDialog d = new AlertDialog.Builder(a).setTitle("Power saving").setView(sv).setNegativeButton("Close", null).create();
        int now = level(a);
        for (int i = OFF; i <= SUPER; i++) {
            int level = i;
            LinearLayout card = Ui.card(a);
            card.setBackground(Ui.rounded(a, level == now ? R.color.picked : R.color.panel, level == now ? R.color.accent : R.color.line, 14));
            card.addView(Ui.text(a, NAMES[i], 16, level == now ? R.color.accent : R.color.text, true));
            Ui.add(card, Ui.text(a, says(a, i), 13, R.color.dim, false), 4);
            card.setContentDescription(NAMES[i] + (level == now ? ", chosen" : "") + ". " + says(a, i));
            card.setClickable(true);
            card.setFocusable(true);
            for (int k = 0; k < card.getChildCount(); k++) card.getChildAt(k).setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            card.setOnClickListener(v -> {
                d.dismiss();
                if (level == level(a)) return;
                set(a, level);
                Toast.makeText(a, level == OFF ? "Power saving is off" : NAMES[level] + " is on", Toast.LENGTH_SHORT).show();
                changed.run();
            });
            Ui.add(l, card, i == OFF ? 4 : 10);
        }
        Ui.add(l, Ui.text(a, "Never slowed: the panic button, unlocking the server, sign-in prompts, one-time codes, everything under Keep apps awake (your apps, the hotspot and WireGuard), and what you start yourself, like Sync now.", 13, R.color.dim, false), 14);
        Ui.closable(d);
    }
}
