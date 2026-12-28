package app.shelf.sync;

import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.Map;

/** The phone side of a sync pair: a folder tree, seen through relative paths like "2026/IMG_1.jpg". */
public interface LocalStore {
    final class Item {
        public final String path;
        public final long size, mtime;
        public final Object handle;
        public Item(String path, long size, long mtime, Object handle) { this.path = path; this.size = size; this.mtime = mtime; this.handle = handle; }
    }

    /** Every file below the root, skipping hidden names, except the pictures of notes if asked for. */
    Map<String, Item> list(boolean notePictures) throws IOException;

    /** Whether the last list had everything. What is missing from one that hadn't may still be there. */
    boolean whole();

    /** Whether the last list found this folder ("2026/Trip"). */
    boolean hasFolder(String path);

    /** A hidden folder with the pictures of a note (".attachments.12"), as Nextcloud and Flowchat keep them. */
    static boolean notePictures(String folder) { return folder.startsWith(".attachments.") && folder.length() > 13 && folder.charAt(13) != '.'; }

    /** What the phone calls path. Its storage can't hold every name a server can: "10:30 call.md" becomes "10_30 call.md". */
    static String phoneName(String path) {
        StringBuilder sb = new StringBuilder(path.length());
        for (int i = 0; i < path.length(); i++) {
            char c = path.charAt(i);
            sb.append(c < 0x20 || c == 0x7f || "\"*:<>?\\|".indexOf(c) >= 0 ? '_' : c);
        }
        return sb.toString();
    }

    InputStream open(Item f) throws IOException;

    /** Size of a half-finished download of path, or 0. */
    long partialSize(String path) throws IOException;

    /** Output for the download of path, appending to an existing partial download. */
    OutputStream openPartial(String path, boolean append) throws IOException;

    /** Replaces path with the finished download and returns the new file. Its path differs if the phone had to give it another name. */
    Item commitPartial(String path) throws IOException;

    /** Whether the file is still as it was in the list, which can be an hour old. */
    boolean unchanged(Item f);

    void delete(Item f) throws IOException;

    /** Removes folders left empty below the root (not the root itself). */
    void removeEmptyFolders() throws IOException;

    /** Removes this one folder if nothing at all is in it. */
    void removeFolderIfEmpty(String path);
}
