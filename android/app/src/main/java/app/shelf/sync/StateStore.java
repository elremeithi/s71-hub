package app.shelf.sync;

import java.util.Map;

/** What both sides looked like after the last sync, per file. */
public interface StateStore {
    final class Rec {
        /** In place of a size: the file isn't on that side, and that's how it stays. */
        public static final long LEFT = -1;
        public final long localSize, localMtime, remoteSize, remoteMtime;
        public Rec(long ls, long lm, long rs, long rm) { localSize = ls; localMtime = lm; remoteSize = rs; remoteMtime = rm; }
    }

    Map<String, Rec> load(long pairId);

    /** Replaces the stored state of the pair with these records. */
    void save(long pairId, Map<String, Rec> recs);
}
