package app.shelf.sync;

import android.content.Context;

/**
 * How closely the Timeline is recorded: Low, Medium, High or Off. A closer line means more GPS, and so
 * more battery. Power saving (Power) comes on top of it: whichever of the two is slower counts.
 */
final class Detail {
    private Detail() { }

    static final int LOW = 0, MEDIUM = 1, HIGH = 2, OFF = 3;
    static final String[] NAMES = {"Low", "Medium", "High", "Off"};

    private static final int MIN = 60_000;
    // On the way, while still, and how long without a move counts as still.
    private static final long[] MOVING_MS = {3 * MIN, MIN, 5_000}, STILL_MS = {10 * MIN, 5 * MIN, 2 * MIN}, STILL_AFTER = {9 * MIN, 5 * MIN, 5 * MIN};
    private static final float[] MOVING_M = {50, 20, 0}, STILL_M = {100, 50, 30};

    // OFF is a command. Keep the last chosen speed and the single existing recording switch.
    static int level(Context c) {
        return Math.max(LOW,Math.min(HIGH,TimelineService.sp(c).getInt("detail",MEDIUM)));
    }

    static void set(Context c, int level) {
        if (level < LOW || level > OFF) return;
        android.content.SharedPreferences.Editor edit = TimelineService.sp(c).edit();
        if (level == OFF) edit.putBoolean("on",false).putBoolean("paused",false);
        else edit.putInt("detail",level);
        edit.apply();
        if (level == OFF || TimelineService.on(c)) TimelineService.sync(c);
    }

    // Preserve navigation behaviour for already active installations. No opt-in on a fresh install.
    static boolean navigation(Context c) {
        return TimelineService.sp(c).getBoolean("denseNavigation",TimelineService.on(c));
    }

    static boolean interval(Context c, long fix) {
        int level=level(c);
        long previous=TimelineService.sp(c).getLong("lastPoint",0);
        if (previous==0) return true;
        if (level==LOW) return fix-previous>=MOVING_MS[LOW];
        return level!=MEDIUM || navigation(c) || fix-previous>=30_000;
    }

    /** What to ask Android for. */
    static final class Plan {
        final long movingMs, stillMs, stillAfter;
        final float movingM, stillM;
        /** Every few seconds, and kept as `takes` says. */
        final boolean close, low, disabled;

        Plan(int level, int saves) {
            low = level == LOW;
            disabled = level < LOW || level > HIGH;
            if (disabled) {
                close = false;
                movingMs = stillMs = stillAfter = Long.MAX_VALUE;
                movingM = stillM = Float.MAX_VALUE;
                return;
            }
            boolean usual = saves == Power.OFF;
            close = usual && level == HIGH;
            movingMs = usual ? MOVING_MS[level] : Math.max(MOVING_MS[level], Power.MOVING_MS[saves]);
            movingM = usual ? MOVING_M[level] : Math.max(MOVING_M[level], Power.MOVING_M[saves]);
            stillMs = usual ? STILL_MS[level] : Math.max(STILL_MS[level], Power.STILL_MS[saves]);
            stillM = usual ? STILL_M[level] : Math.max(STILL_M[level], Power.STILL_M[saves]);
            stillAfter = usual ? STILL_AFTER[level] : Math.max(STILL_AFTER[level], Power.STILL_AFTER[saves]);
        }

        boolean requestGps(boolean network, boolean moving, int saves) {
            return !disabled && (!network || !low && moving && saves != Power.SUPER);
        }

        boolean lowSample(long gap, float metres, boolean moving) {
            return !disabled && (!low || gap >= (moving ? movingMs : stillMs) && metres >= (moving ? movingM : stillM));
        }

        /**
         * Whether a position is worth a point: `gap` ms and `metres` after the last one, `acc` metres exact
         * where that one was `was`. Closely: one in 10 seconds on the way and one at each turn, one a minute
         * while standing, and none from a cell tower in between good ones.
         */
        boolean takes(long gap, float metres, float acc, float was, boolean turned) {
            if (gap <= 0 || !lowSample(gap, metres, true)) return false;
            if (!close) return gap >= 15_000 || acc < was; // not a worse one right after a good one
            if (acc * 2 < was) return true;
            if (gap < 45_000 && acc > Math.max(30, 2 * was)) return false;
            return gap >= MIN || gap >= TimelineService.CLOSE_MS && metres >= 10 || turned && gap >= TimelineService.TURN_MS;
        }
    }

    static String says(int level) {
        if (level == LOW) return "Moving 3 min / 50 m · Still 10 min / 100 m. Prefers network location and passive fixes. GPS fallback without a network provider. May miss short stops or turns. No rapid map or place checks.";
        if (level == MEDIUM) return "Moving 1 min / 20 m · Driving as often as 30 s. Still 15 min / 50 m on battery or 5 min while charging. Balanced GPS and network. Active navigation may add detail.";
        if (level == HIGH) return "Moving GPS requests every 5 s / 0 m. Usually saves a point every 10 s / 10 m or at turns. Still 2 min / 30 m. Highest battery use. Precise permission improves detail.";
        return "Stops live Timeline recording. Your schedule, last frequency and history are retained.";
    }
}
