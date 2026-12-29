package app.shelf.sync;

import java.io.IOException;
import java.io.OutputStream;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;

/**
 * Syncs one phone folder with one server folder.
 *
 * MOVE: every phone file is uploaded, the server confirms it stored exactly
 * those bytes (SHA-256), and only then is the phone copy deleted. Files that
 * are already on the server with identical content are just deleted locally.
 *
 * TWO_WAY: new and changed files go both ways. A file deleted on one side is
 * left alone on the other, unless the folder passes on deletions (below).
 * The server never loses a version either: when a phone edit replaces a server
 * file, the old one is moved to the folder's hidden .shelf-versions, and when
 * both sides changed the same file, both versions are kept.
 *
 * Passing on deletions: only a file that both sides had after an earlier sync
 * and that hasn't changed since on the side that still has it. A change wins
 * over a deletion. On the server it goes to the trash, and without a trash there
 * nothing is deleted at all. Nothing is deleted either when a list of files
 * wasn't whole, and when many are gone at once, it asks first.
 */
public class SyncEngine {
    public enum Mode { MOVE, TWO_WAY }

    /** What a two-way sync does with a file that was deleted on one side. */
    public enum Deletions {
        LEAVE,      // nothing
        SETTLE,     // just switched on: what is gone already stays as it is, from the next sync on they count
        PASS,       // delete it on the other side, and ask when there are many
        PASS_ALL,   // the answer was yes
        BRING_BACK  // the answer was no: copy them back
    }

    /** Files changed this recently may still be being written (a video recording, a download). */
    public static final long SETTLE_MS = 60_000;
    static final long MTIME_SLACK = 2_000;

    public interface Listener {
        void onStatus(String text);
        void onFile(String path, long done, long total);
    }

    public static class Result {
        public int uploaded, downloaded, deletedLocal, deletedServer, conflicts, failed, skippedRecent;
        /** Deletions that wait for a yes: files gone from the phone, and from the server. */
        public int heldPhone, heldServer;
        /** Deletions.SETTLE went through every file. */
        public boolean settled;
        public String note;
        public long bytes;
        public final List<String> errors = new ArrayList<>();
        public String fatal;

        public String summary() {
            if (fatal != null) return fatal;
            List<String> p = new ArrayList<>();
            if (uploaded > 0) p.add(uploaded + " uploaded");
            if (downloaded > 0) p.add(downloaded + " downloaded");
            if (deletedLocal > 0) p.add(deletedLocal + " removed from phone");
            if (deletedServer > 0) p.add(deletedServer + " moved to the server's trash");
            if (conflicts > 0) p.add(conflicts + " conflicts kept as copies");
            if (failed > 0) p.add(failed + " failed");
            if (skippedRecent > 0) p.add(skippedRecent + " still being written, next time");
            if (heldPhone + heldServer > 0) p.add(heldPhone + heldServer + (heldPhone + heldServer == 1 ? " deletion waits" : " deletions wait") + " for your answer");
            return (p.isEmpty() ? "Up to date" : String.join(", ", p)) + (note == null ? "" : ". " + note);
        }
    }

    private final ShelfClient client;
    private final LocalStore local;
    private final StateStore state;
    private final Listener listener;
    private final ShelfClient.Cancel cancel;
    private final long now;
    private Deletions deletions = Deletions.LEAVE;
    private Result res;

    public SyncEngine(ShelfClient client, LocalStore local, StateStore state, Listener listener, ShelfClient.Cancel cancel) {
        this(client, local, state, listener, cancel, System.currentTimeMillis());
    }

    SyncEngine(ShelfClient client, LocalStore local, StateStore state, Listener listener, ShelfClient.Cancel cancel, long now) {
        this.client = client;
        this.local = local;
        this.state = state;
        this.listener = listener;
        this.cancel = cancel;
        this.now = now;
    }

    public SyncEngine deletions(Deletions d) { deletions = d; return this; }

    public Result run(long pairId, String remoteRoot, Mode mode) {
        res = new Result();
        String root = normalize(remoteRoot);
        try {
            status("Checking the server folder");
            ShelfClient.Tree tree = client.tree(root);
            boolean made = !tree.exists;
            if (made) {
                status("Creating " + root + " on the server");
                client.mkdirs(root);
                tree = client.tree(root);
            }
            if (mode == Mode.MOVE) move(root, tree);
            else {
                int conflicts = twoWay(pairId, root, tree, made);
                // Conflict copies were created on the server; one more pass brings them to the phone.
                if (conflicts > 0 && !cancelled()) twoWay(pairId, root, client.tree(root), made);
            }
        } catch (IOException e) {
            res.fatal = cancelled() ? "Stopped" : message(e);
        }
        return res;
    }

    // ---- move to server ------------------------------------------------------

    private void move(String root, ShelfClient.Tree tree) throws IOException {
        if (!tree.writable) throw new IOException("Shelf cannot write to " + root + " on the server");
        status("Reading the phone folder");
        Map<String, LocalStore.Item> files = local.list(false);
        int i = 0, streak = 0;
        for (String p : new TreeSet<>(files.keySet())) {
            if (cancelled()) throw new IOException("Cancelled");
            LocalStore.Item f = files.get(p);
            i++;
            if (now - f.mtime < SETTLE_MS) { res.skippedRecent++; continue; }
            status("Moving " + i + " of " + files.size() + ": " + p);
            try {
                String sha = ShelfClient.sha256(local.open(f), cancel);
                long[] r = tree.files.get(p);
                boolean onServer = r != null && r[0] == f.size && sha.equals(client.hash(join(root, p)));
                if (!onServer) {
                    ShelfClient.UploadResult u = upload(root, p, f, sha, "keep");
                    if (!sha.equalsIgnoreCase(u.sha256)) throw new IOException("checksum mismatch");
                    res.uploaded++;
                    res.bytes += f.size;
                }
                // Only now, with the server's copy confirmed, does the phone copy go.
                if (!local.unchanged(f)) { res.skippedRecent++; continue; }
                local.delete(f);
                res.deletedLocal++;
                streak = 0;
            } catch (IOException e) {
                if (failed(p, e, ++streak)) throw e;
            }
        }
        local.removeEmptyFolders();
    }

    // ---- two-way -------------------------------------------------------------

    private int twoWay(long pairId, String root, ShelfClient.Tree tree, boolean made) throws IOException {
        status("Reading the phone folder");
        Map<String, LocalStore.Item> files = local.list(tree.pictures);
        Map<String, StateStore.Rec> prev = state.load(pairId);
        matchNames(files, tree, prev);
        Gone gone = gone(files, tree, prev, made);
        Set<String> emptied = new TreeSet<>();
        Map<String, StateStore.Rec> next = new HashMap<>(prev);
        TreeSet<String> all = new TreeSet<>(files.keySet());
        all.addAll(tree.files.keySet());
        all.addAll(prev.keySet());
        int i = 0, streak = 0, conflicts = 0, sinceSave = 0;
        for (String p : all) {
            if (cancelled()) break;
            i++;
            LocalStore.Item l = files.get(p);
            long[] r = tree.files.get(p);
            StateStore.Rec was = prev.get(p);
            try {
                // A file changed in the last minute may still be being written. Files this
                // app wrote itself (matching the last sync) are not waited for.
                boolean known = was != null && l != null && same(l.size, l.mtime, was.localSize, was.localMtime);
                if (l != null && !known && now - l.mtime < SETTLE_MS) { res.skippedRecent++; continue; }
                if (l != null && r != null) {
                    boolean lc = was == null || !same(l.size, l.mtime, was.localSize, was.localMtime);
                    boolean rc = was == null || !same(r[0], r[1], was.remoteSize, was.remoteMtime);
                    if (!lc && !rc) continue;
                    if (was == null || (lc && rc)) {
                        // New on both sides, or changed on both: equal content is fine.
                        if (l.size == r[0] && sameContent(root, p, l)) {
                            next.put(p, rec(l, r[0], r[1]));
                        } else {
                            conflict(root, p, l, r, next);
                            conflicts++;
                        }
                    } else if (lc) {
                        status(i + " of " + all.size() + ": uploading " + p);
                        if (!tree.writable) continue;
                        upload(root, p, l, null, "backup");
                        res.uploaded++;
                        res.bytes += l.size;
                        next.put(p, rec(l, l.size, l.mtime));
                    } else {
                        status(i + " of " + all.size() + ": downloading " + p);
                        next.put(p, rec(download(root, p, r, next, l), r[0], r[1]));
                    }
                } else if (l != null) {
                    // On the phone only. If it was synced before, the server copy was deleted there.
                    if (was != null && same(l.size, l.mtime, was.localSize, was.localMtime)) {
                        if (was.remoteSize == StateStore.Rec.LEFT) continue;
                        if (gone.settle) next.put(p, new StateStore.Rec(was.localSize, was.localMtime, StateStore.Rec.LEFT, 0));
                        if (gone.passServer && local.unchanged(l) && goneOnServer(join(root, p))) {
                            status("Deleted on the server, so on the phone too: " + p);
                            local.delete(l);
                            res.deletedLocal++;
                            next.remove(p);
                            for (String d = parent(p); !d.isEmpty(); d = parent(d)) if (!tree.dirs.contains(d)) emptied.add(phoneNames.containsKey(p) ? LocalStore.phoneName(d) : d);
                        }
                        if (deletions != Deletions.BRING_BACK) continue;
                    }
                    if (!tree.writable) continue;
                    status(i + " of " + all.size() + ": uploading " + p);
                    ShelfClient.UploadResult u = upload(root, p, l, null, "keep");
                    res.uploaded++;
                    res.bytes += l.size;
                    if (u.path.equals(join(root, p))) next.put(p, rec(l, l.size, l.mtime));
                } else if (r != null) {
                    // On the server only. If it was synced before, it was deleted on the phone.
                    if (was != null && same(r[0], r[1], was.remoteSize, was.remoteMtime)) {
                        if (was.localSize == StateStore.Rec.LEFT) continue;
                        if (gone.settle) next.put(p, new StateStore.Rec(StateStore.Rec.LEFT, 0, was.remoteSize, was.remoteMtime));
                        if (gone.passPhone) {
                            status("Deleted on the phone, so on the server too: " + p);
                            int folders = 0;
                            for (String d = parent(p); !d.isEmpty() && !local.hasFolder(d) && !local.hasFolder(LocalStore.phoneName(d)); d = parent(d)) folders++;
                            if (client.trash(join(root, p), r[0], r[1], folders)) {
                                res.deletedServer++;
                                next.remove(p);
                            }
                        }
                        if (deletions != Deletions.BRING_BACK) continue;
                    }
                    status(i + " of " + all.size() + ": downloading " + p);
                    next.put(p, rec(download(root, p, r, next, l), r[0], r[1]));
                } else {
                    next.remove(p); // gone on both sides
                }
                streak = 0;
                if (++sinceSave >= 25) { state.save(pairId, next); sinceSave = 0; }
            } catch (IOException e) {
                if (failed(p, e, ++streak)) { state.save(pairId, next); throw e; }
            }
        }
        state.save(pairId, next);
        res.settled = gone.settle && !cancelled();
        List<String> deepest = new ArrayList<>(emptied);
        deepest.sort((a, b) -> b.length() - a.length());
        for (String d : deepest) local.removeFolderIfEmpty(d);
        return conflicts;
    }

    /** Server files the phone keeps under another name: server path -> phone path. */
    private final Map<String, String> phoneNames = new HashMap<>();
    private final Set<String> onPhone = new HashSet<>(); // the phone's own names, as listed

    /**
     * Lists the phone's "10_30 call.md" as the server's "10:30 call.md", so that they're one file. Those
     * synced before come first: a new file on the server never takes the place of one that's there.
     */
    private void matchNames(Map<String, LocalStore.Item> files, ShelfClient.Tree tree, Map<String, StateStore.Rec> prev) {
        phoneNames.clear();
        onPhone.clear();
        onPhone.addAll(files.keySet());
        Set<String> synced = new TreeSet<>(), rest = new TreeSet<>(tree.files.keySet()), taken = new HashSet<>();
        for (Map.Entry<String, StateStore.Rec> e : prev.entrySet()) (e.getValue().localSize == StateStore.Rec.LEFT ? rest : synced).add(e.getKey());
        rest.removeAll(synced);
        for (Set<String> names : List.of(synced, rest)) {
            for (String p : names) if (LocalStore.phoneName(p).equals(p)) taken.add(p);
            for (String p : names) {
                String here = LocalStore.phoneName(p);
                if (here.equals(p) || files.containsKey(p) || !taken.add(here)) continue;
                phoneNames.put(p, here);
                LocalStore.Item f = files.remove(here);
                if (f != null) files.put(p, f);
            }
        }
    }

    /** A name for a copy of p on the phone, where p itself is the name of another file. */
    private String free(String p, Map<String, StateStore.Rec> next) {
        int dot = p.lastIndexOf('.'), cut = dot > p.lastIndexOf('/') + 1 ? dot : p.length();
        for (int i = 1; ; i++) {
            String q = p.substring(0, cut) + " (" + i + ")" + p.substring(cut);
            if (!onPhone.contains(q) && !next.containsKey(q)) return q;
        }
    }

    // ---- deletions -----------------------------------------------------------

    /** What this sync does with files that are gone on one side. */
    private static final class Gone {
        boolean settle, passPhone, passServer; // passPhone: those deleted on the phone go on the server too
    }

    private Gone gone(Map<String, LocalStore.Item> files, ShelfClient.Tree tree, Map<String, StateStore.Rec> prev, boolean made) {
        Gone g = new Gone();
        res.heldPhone = res.heldServer = 0;
        res.note = null;
        if (deletions == Deletions.LEAVE || deletions == Deletions.BRING_BACK) return g;
        boolean whole = tree.whole && local.whole();
        if (deletions == Deletions.SETTLE) {
            g.settle = whole && !made;
            return g;
        }
        int known = 0, phone = 0, server = 0;
        for (Map.Entry<String, StateStore.Rec> e : prev.entrySet()) {
            StateStore.Rec was = e.getValue();
            if (was.localSize == StateStore.Rec.LEFT || was.remoteSize == StateStore.Rec.LEFT) continue;
            known++;
            LocalStore.Item l = files.get(e.getKey());
            long[] r = tree.files.get(e.getKey());
            if (l == null && r != null && same(r[0], r[1], was.remoteSize, was.remoteMtime)) phone++;
            if (r == null && l != null && same(l.size, l.mtime, was.localSize, was.localMtime)) server++;
        }
        if (phone + server == 0) return g;
        if (!tree.trash || !tree.writable) {
            res.note = "Deletions weren't passed on: " + (tree.writable ? "the server has no trash, or it needs its update" : "this folder is read-only on the server");
            return g;
        }
        if (!whole) {
            res.note = "Deletions weren't passed on, because a part of the folder couldn't be read";
            return g;
        }
        boolean all = deletions == Deletions.PASS_ALL;
        g.passPhone = all || !many(phone, known, files.isEmpty());
        // Unlike server trash, removing the last phone copy cannot be undone.
        g.passServer = all || server == 0;
        if (!g.passPhone) res.heldPhone = phone;
        if (!g.passServer) res.heldServer = server;
        return g;
    }

    /** More than a person deletes by the way: a card that was taken out or a share that isn't there looks like this too. */
    static boolean many(int gone, int known, boolean allGone) {
        return gone > 0 && (allGone && known > 1 || gone > 4 && gone * 4 > known);
    }

    /** The list can be some minutes old, and on the phone a deletion is final: ask once more. */
    private boolean goneOnServer(String path) throws IOException {
        try {
            client.hash(path);
            return false;
        } catch (ShelfClient.ApiException e) {
            if (e.status == 404) return true;
            throw e;
        }
    }

    private static String parent(String p) { int i = p.lastIndexOf('/'); return i < 0 ? "" : p.substring(0, i); }

    /** Both sides changed: keep the phone version on the server under a new name, then take the server's. */
    private void conflict(String root, String p, LocalStore.Item l, long[] r, Map<String, StateStore.Rec> next) throws IOException {
        status("Both sides changed " + p + ", keeping both");
        ShelfClient.UploadResult u = upload(root, p, l, null, "keep");
        res.uploaded++;
        res.bytes += l.size;
        res.conflicts++;
        // A previous pass may have saved the other copy before a download was interrupted.
        // The server verified the upload hash even if it already had the bytes.
        if (u.duplicate && l.size == r[0] && sameContent(root, p, l)) next.put(p, rec(l, r[0], r[1]));
        else next.put(p, rec(download(root, p, r, next, l), r[0], r[1]));
    }

    private boolean sameContent(String root, String p, LocalStore.Item l) throws IOException {
        status("Comparing " + p);
        return ShelfClient.sha256(local.open(l), cancel).equals(client.hash(join(root, p)));
    }

    // ---- transfers -----------------------------------------------------------

    private ShelfClient.UploadResult upload(String root, String p, LocalStore.Item f, String sha, String mode) throws IOException {
        if (sha == null) sha = ShelfClient.sha256(local.open(f), cancel);
        int slash = p.lastIndexOf('/');
        String dir = slash < 0 ? root : join(root, p.substring(0, slash));
        String name = slash < 0 ? p : p.substring(slash + 1);
        final String path = p;
        return client.upload(dir, name, f.size, f.mtime, sha, mode, () -> local.open(f),
                (done, total) -> listener.onFile(path, done, total), cancel);
    }

    private LocalStore.Item download(String root, String p, long[] r, Map<String, StateStore.Rec> next, LocalStore.Item previous) throws IOException {
        boolean copy = phoneNames.containsValue(p); // another file has this name on the phone
        String here = copy ? free(p, next) : phoneNames.containsKey(p) ? phoneNames.get(p) : p;
        long have = local.partialSize(here);
        if (have > r[0]) have = 0;
        try (OutputStream out = local.openPartial(here, have > 0)) {
            final String path = p;
            client.download(join(root, p), have, r[0], out, (done, total) -> listener.onFile(path, done, total), cancel);
        }
        if (previous != null && !local.unchanged(previous)) throw new IOException("File edited during sync. Keeping both until the next pass.");
        LocalStore.Item f = local.commitPartial(here);
        res.downloaded++;
        res.bytes += r[0];
        if (f.path.equals(here) && !copy) return f;
        // The name was taken ("A.md" next to "a.md"), so it's a copy: this name isn't missing on the phone
        // because someone deleted it, and the copy isn't a new file for the server.
        next.put(f.path, new StateStore.Rec(f.size, f.mtime, StateStore.Rec.LEFT, 0));
        return new LocalStore.Item(p, StateStore.Rec.LEFT, 0, null);
    }

    // ---- helpers -------------------------------------------------------------

    /** Records a failure. Returns true when the run should stop (the connection looks gone). */
    private boolean failed(String p, IOException e, int streak) {
        if (cancelled()) return true;
        res.failed++;
        if (res.errors.size() < 20) res.errors.add(p + ": " + message(e));
        boolean network = !(e instanceof ShelfClient.ApiException);
        return network && streak >= 3;
    }

    static String message(IOException e) {
        String m = e.getMessage();
        if (e instanceof java.net.ConnectException || e instanceof java.net.SocketTimeoutException || e instanceof java.net.UnknownHostException)
            return "Cannot reach the server (" + (m == null ? e.getClass().getSimpleName() : m) + ")";
        return m == null ? e.getClass().getSimpleName() : m;
    }

    private static StateStore.Rec rec(LocalStore.Item l, long rs, long rm) { return new StateStore.Rec(l.size, l.mtime, rs, rm); }

    static boolean near(long a, long b) { return Math.abs(a - b) <= MTIME_SLACK; }

    static boolean same(long size, long mtime, long size2, long mtime2) { return size == size2 && near(mtime, mtime2); }

    static String normalize(String p) {
        StringBuilder sb = new StringBuilder();
        for (String seg : p.replace('\\', '/').split("/")) {
            if (seg.isEmpty() || seg.equals(".")) continue;
            if (seg.equals("..")) throw new IllegalArgumentException("invalid server folder");
            sb.append('/').append(seg);
        }
        return sb.length() == 0 ? "/" : sb.toString();
    }

    static String join(String root, String p) { return root.equals("/") ? "/" + p : root + "/" + p; }

    private boolean cancelled() { return cancel != null && cancel.cancelled(); }

    private void status(String s) { listener.onStatus(s); }
}
