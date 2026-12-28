package app.shelf.sync;

import android.content.Context;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import android.net.wifi.WifiManager;

import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * Looks for TVs on the Wi-Fi: Google Cast devices through mDNS (Android's
 * network service discovery), DLNA renderers and Roku players through SSDP.
 */
public final class TvDiscovery {
    public interface Listener { void found(TvRenderer tv); }

    private final Context ctx;
    private final Listener listener;
    private final AtomicBoolean running = new AtomicBoolean();
    private WifiManager.MulticastLock lock;
    private NsdManager nsd;
    private NsdManager.DiscoveryListener nsdListener;
    private final ArrayDeque<NsdServiceInfo> toResolve = new ArrayDeque<>();
    private boolean resolving;

    public TvDiscovery(Context ctx, Listener listener) {
        this.ctx = ctx.getApplicationContext();
        this.listener = listener;
    }

    public void start() {
        if (!running.compareAndSet(false, true)) return;
        WifiManager wifi = ctx.getSystemService(WifiManager.class);
        if (wifi != null) {
            lock = wifi.createMulticastLock("shelf-tv-search");
            lock.setReferenceCounted(false);
            lock.acquire();
        }
        // DLNA and Roku: ask again every few seconds while the picker is open.
        Thread ssdp = new Thread(() -> {
            while (running.get()) {
                try {
                    TvSsdp.search(4000, (st, loc) -> Ui.IO.execute(() -> {
                        TvRenderer tv = TvSsdp.ROKU.equals(st) ? new TvRoku(loc) : new TvDlna(loc);
                        try { tv.connect(); if (running.get()) listener.found(tv); } catch (Exception ignored) {}
                    }));
                } catch (Exception e) {
                    try { Thread.sleep(2000); } catch (InterruptedException ie) { return; }
                }
            }
        }, "ssdp");
        ssdp.setDaemon(true);
        ssdp.start();
        // Google Cast.
        nsd = ctx.getSystemService(NsdManager.class);
        if (nsd == null) return;
        nsdListener = new NsdManager.DiscoveryListener() {
            @Override public void onStartDiscoveryFailed(String t, int e) {}
            @Override public void onStopDiscoveryFailed(String t, int e) {}
            @Override public void onDiscoveryStarted(String t) {}
            @Override public void onDiscoveryStopped(String t) {}
            @Override public void onServiceLost(NsdServiceInfo s) {}
            @Override public void onServiceFound(NsdServiceInfo s) {
                synchronized (toResolve) { toResolve.add(s); }
                resolveNext();
            }
        };
        try { nsd.discoverServices("_googlecast._tcp", NsdManager.PROTOCOL_DNS_SD, nsdListener); }
        catch (Exception e) { nsdListener = null; }
    }

    /** Android resolves one service at a time. */
    @SuppressWarnings("deprecation")
    private void resolveNext() {
        NsdServiceInfo next;
        synchronized (toResolve) {
            if (resolving || toResolve.isEmpty() || !running.get()) return;
            resolving = true;
            next = toResolve.poll();
        }
        nsd.resolveService(next, new NsdManager.ResolveListener() {
            @Override public void onResolveFailed(NsdServiceInfo s, int e) { done(); }
            @Override public void onServiceResolved(NsdServiceInfo s) {
                if (s.getHost() != null && running.get()) {
                    Map<String, byte[]> txt = s.getAttributes();
                    String name = attr(txt, "fn", s.getServiceName());
                    String id = attr(txt, "id", s.getServiceName());
                    listener.found(new TvCast(s.getHost().getHostAddress(), s.getPort(), name, id));
                }
                done();
            }
            private void done() {
                synchronized (toResolve) { resolving = false; }
                resolveNext();
            }
        });
    }

    private static String attr(Map<String, byte[]> txt, String key, String def) {
        byte[] v = txt == null ? null : txt.get(key);
        return v == null || v.length == 0 ? def : new String(v, StandardCharsets.UTF_8);
    }

    public void stop() {
        if (!running.compareAndSet(true, false)) return;
        if (nsd != null && nsdListener != null) {
            try { nsd.stopServiceDiscovery(nsdListener); } catch (Exception ignored) {}
        }
        nsdListener = null;
        synchronized (toResolve) { toResolve.clear(); resolving = false; }
        if (lock != null && lock.isHeld()) lock.release();
    }
}
