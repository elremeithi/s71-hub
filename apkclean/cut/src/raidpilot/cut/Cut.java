package raidpilot.cut;

import java.io.IOException;
import java.io.InputStream;
import java.net.Proxy;
import java.net.Socket;
import java.net.SocketAddress;
import java.net.URL;
import java.net.URLConnection;
import java.util.Map;
import java.util.Timer;
import java.util.TimerTask;

import android.webkit.WebView;
import okhttp3.Call;
import okhttp3.Callback;
import okhttp3.Response;

/**
 * Goes into every cleaned app. The trackers' own calls to the network lead here instead, and end the
 * way they do on a phone without a connection, which every tracker has to cope with. The rest of the
 * app keeps its network.
 */
public final class Cut {
    private Cut() {}

    private static IOException off() { return new IOException("no connection"); }

    public static URLConnection open(URL u) throws IOException { throw off(); }
    public static URLConnection open(URL u, Proxy p) throws IOException { throw off(); }
    public static InputStream stream(URL u) throws IOException { throw off(); }

    public static void connect(Socket s, SocketAddress a) throws IOException { throw off(); }
    public static void connect(Socket s, SocketAddress a, int timeout) throws IOException { throw off(); }

    public static Response execute(Call c) throws IOException { throw off(); }

    /** Says no a little later and on another thread, as OkHttp does: at once would let some trackers try again without end. */
    public static void enqueue(final Call c, final Callback back) {
        if (back == null) return;
        final Timer t = new Timer(true);
        t.schedule(new TimerTask() {
            @Override public void run() {
                t.cancel();
                try { back.onFailure(c, off()); } catch (Throwable ignored) { }
            }
        }, 2000);
    }

    public static void load(WebView w, String url) { }
    public static void load(WebView w, String url, Map<String, String> headers) { }
    public static void post(WebView w, String url, byte[] data) { }
    public static void data(WebView w, String data, String type, String encoding) { }
    public static void data(WebView w, String base, String data, String type, String encoding, String history) { }
}
