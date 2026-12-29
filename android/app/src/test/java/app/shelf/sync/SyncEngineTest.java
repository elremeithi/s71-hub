package app.shelf.sync;

import org.junit.Test;
import java.io.*;
import java.util.*;
import static org.junit.Assert.*;

public class SyncEngineTest implements LocalStore, StateStore, SyncEngine.Listener {
    private Map<String, Rec> state = new HashMap<>();
    private final Map<String, Item> files = new HashMap<>();
    private final ShelfClient.Tree tree = new ShelfClient.Tree();
    private final byte[] phone = {1, 2}, server = {3, 4};
    private final ByteArrayOutputStream bytes = new ByteArrayOutputStream();
    private boolean saved, committed, edited;

    public SyncEngineTest() {
        tree.whole = tree.trash = tree.exists = tree.writable = true;
        files.put("a", new Item("a", 2, 10000, phone));
    }

    private final ShelfClient client = new ShelfClient("https://example.test", "", "", "") {
        @Override public Tree tree(String path) { return tree; }
        @Override public String hash(String path) { return sha256Hex(server); }
        @Override public UploadResult upload(String dir, String name, long size, long time, String sha, String mode,
                                              Source source, Progress progress, Cancel cancel) throws IOException {
            assertEquals("keep", mode);
            assertEquals(sha256Hex(phone), sha);
            assertEquals(sha, sha256(source.open(), cancel));
            saved = true;
            UploadResult out = new UploadResult();
            out.duplicate = true; // retry after the server kept a conflict copy
            out.sha256 = sha;
            out.path = "a (1)";
            return out;
        }
        @Override public void download(String path, long offset, long size, OutputStream out, Progress p, Cancel c) throws IOException {
            assertTrue("save the other version first", saved);
            out.write(server);
        }
    };

    private SyncEngine.Result sync() {
        return new SyncEngine(client, this, this, this, () -> false).deletions(SyncEngine.Deletions.PASS)
                .run(1, "", SyncEngine.Mode.TWO_WAY);
    }
    @Test public void equalSizeAndTimeStillComparesContent() {
        tree.files.put("a", new long[]{2, 10000});
        SyncEngine.Result result = sync();
        assertNull(result.fatal);
        assertEquals(1, result.conflicts);
        assertTrue(saved && committed);
        assertArrayEquals(server, bytes.toByteArray());
        assertEquals(0, sync().conflicts);
    }
    @Test public void editDuringDownloadRetainsLocalCopy() {
        tree.files.put("a", new long[]{2, 10000});
        edited = true;
        assertTrue(sync().failed > 0);
        assertFalse(committed);
        assertSame(phone, files.get("a").handle);
    }
    @Test public void permanentPhoneDeletionNeedsReview() {
        for (int i = 0; i < 20; i++) {
            String name = "b" + i;
            files.put(name, new Item(name, 2, 10000, phone));
            tree.files.put(name, new long[]{2, 10000});
            state.put(name, new Rec(2, 10000, 2, 10000));
        }
        state.put("a", new Rec(2, 10000, 2, 10000));
        SyncEngine.Result result = sync();
        assertEquals(1, result.heldServer);
        assertEquals(0, result.deletedLocal);
        assertTrue(files.containsKey("a"));
    }

    public Map<String, Item> list(boolean pictures) { return new HashMap<>(files); }
    public boolean whole() { return true; }
    public boolean hasFolder(String path) { return true; }
    public InputStream open(Item f) { return new ByteArrayInputStream((byte[])f.handle); }
    public long partialSize(String path) { return 0; }
    public OutputStream openPartial(String path, boolean append) { bytes.reset(); return bytes; }
    public Item commitPartial(String path) {
        committed = true;
        Item item = new Item(path, bytes.size(), 10000, bytes.toByteArray());
        files.put(path, item);
        return item;
    }
    public boolean unchanged(Item f) { return !edited; }
    public void delete(Item f) { fail("unexpected deletion"); }
    public void removeEmptyFolders() { }
    public void removeFolderIfEmpty(String path) { }
    public Map<String, Rec> load(long id) { return state; }
    public void save(long id, Map<String, Rec> records) { state = new HashMap<>(records); }
    public void onStatus(String text) { }
    public void onFile(String path, long done, long total) { }
}
