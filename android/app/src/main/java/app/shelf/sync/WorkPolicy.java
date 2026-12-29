package app.shelf.sync;

/** Only deferrable work uses these intervals. Interactive requests and alerts bypass them. */
final class WorkPolicy {
    private WorkPolicy() { }
    static int hours(int level) { return level == 2 ? 6 : level == 1 ? 3 : 1; }

    static long heartbeat(long stableMs, int level, long untilCheck) {
        long delay = 45_000;
        if (stableMs >= 300_000 && level > 0) delay = 120_000;
        if (stableMs >= 900_000 && level == 2) delay = 300_000;
        return Math.max(1000, Math.min(delay, untilCheck));
    }

    static long location(long preferred, boolean moving, boolean driving, int saving, boolean charging) {
        if (charging) return preferred;
        if (!moving) return Math.max(preferred, saving == 2 ? 1_800_000 : 900_000);
        if (driving && saving == 0) return Math.min(30_000, preferred);
        return preferred;
    }
}
