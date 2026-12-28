package app.shelf.sync;

import android.content.Context;

/**
 * How closely the Timeline is recorded: Low, Medium or High. A closer line means more GPS, and so
 * more battery. Power saving (Power) comes on top of it: whichever of the two is slower counts.
 */
final class Detail {
    private Detail() { }

    static final int LOW = 0, MEDIUM = 1, HIGH = 2;
    static final String[] NAMES = {"Low", "Medium", "High"};

    private static final int MIN = 60_000;
    // On the way, while still, and how long without a move counts as still.
    private static final long[] MOVING_MS = {3 * MIN, MIN, 5_000}, STILL_MS = {10 * MIN, 5 * MIN, 2 * MIN}, STILL_AFTER = {9 * MIN, 5 * MIN, 5 * MIN};
    private static final float[] MOVING_M = {50, 20, 0}, STILL_M = {100, 50, 30};

    static int level(Context c) { return Math.max(LOW, Math.min(HIGH, TimelineService.sp(c).getInt("detail", MEDIUM))); }

    static void set(Context c, int level) {
        TimelineService.sp(c).edit().putInt("detail", level).commit();
        if (TimelineService.on(c)) TimelineService.sync(c);
    }

    /** What to ask Android for. */
    static final class Plan {
        final long movingMs, stillMs, stillAfter;
        final float movingM, stillM;
        /** Every few seconds, and kept as `takes` says. */
        final boolean close;

        Plan(int level, int saves) {
            boolean usual = saves == Power.OFF;
            close = usual && level == HIGH;
            movingMs = usual ? MOVING_MS[level] : Math.max(MOVING_MS[level], Power.MOVING_MS[saves]);
            movingM = usual ? MOVING_M[level] : Math.max(MOVING_M[level], Power.MOVING_M[saves]);
            stillMs = usual ? STILL_MS[level] : Math.max(STILL_MS[level], Power.STILL_MS[saves]);
            stillM = usual ? STILL_M[level] : Math.max(STILL_M[level], Power.STILL_M[saves]);
            stillAfter = usual ? STILL_AFTER[level] : Math.max(STILL_AFTER[level], Power.STILL_AFTER[saves]);
        }

        /**
         * Whether a position is worth a point: `gap` ms and `metres` after the last one, `acc` metres exact
         * where that one was `was`. Closely: one in 10 seconds on the way and one at each turn, one a minute
         * while standing, and none from a cell tower in between good ones.
         */
        boolean takes(long gap, float metres, float acc, float was, boolean turned) {
            if (gap <= 0) return false;
            if (!close) return gap >= 15_000 || acc < was; // not a worse one right after a good one
            if (acc * 2 < was) return true;
            if (gap < 45_000 && acc > Math.max(30, 2 * was)) return false;
            return gap >= MIN || gap >= TimelineService.CLOSE_MS && metres >= 10 || turned && gap >= TimelineService.TURN_MS;
        }
    }

    static String says(int level) {
        if (level == LOW) return "A point every 3 minutes on the way. It uses the least battery, but short stops can be missed and the line on the map cuts corners.";
        if (level == MEDIUM) return "A point about every minute on the way. Good for where you were and how you got there, with little battery.";
        return "A point every 10 seconds on the way and one at each turn, so the line follows the streets. It also notices sooner when you set off. GPS stays on the whole way, so this uses clearly more battery.";
    }
}
