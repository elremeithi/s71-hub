package app.shelf.sync;

import java.io.IOException;

/** A TV or streaming box that plays a URL: Google Cast, DLNA or Roku. */
public interface TvRenderer {
    /** What to play: a URL the TV fetches itself. */
    final class Media {
        public String url, mime, title, thumb = "";
        public char kind = 'v'; // v video, a audio, i image
    }

    final class Status {
        /** PLAYING, PAUSED, BUFFERING, IDLE (nothing loaded or finished), or ERROR. */
        public String state = "IDLE";
        public long positionMs, durationMs;
        public String error = "";
    }

    String name();

    /** "Chromecast", "DLNA TV" or "Roku", for the device list. */
    String kind();

    /** A stable id, to recognise the same device across scans. */
    String id();

    void connect() throws IOException;

    void load(Media m) throws IOException;

    void play() throws IOException;

    void pause() throws IOException;

    /** Stops playback and leaves the TV's player. */
    void stop() throws IOException;

    boolean canSeek();

    void seek(long ms) throws IOException;

    /** One step louder (+1) or quieter (-1). */
    void volume(int step) throws IOException;

    Status status() throws IOException;

    void close();
}
