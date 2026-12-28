package app.shelf.sync;

import java.io.IOException;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.SocketTimeoutException;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/** Finds DLNA renderers and Roku players on the local network with SSDP (UPnP discovery). */
public final class TvSsdp {
    public static final String RENDERER = "urn:schemas-upnp-org:device:MediaRenderer:1";
    public static final String ROKU = "roku:ecp";

    public interface Found {
        /** st is RENDERER or ROKU; location is the device's description URL. */
        void found(String st, String location);
    }

    private TvSsdp() {}

    public static void search(long millis, Found found) throws IOException {
        search(InetAddress.getByName("239.255.255.250"), 1900, millis, found);
    }

    static void search(InetAddress group, int port, long millis, Found found) throws IOException {
        Set<String> seen = new HashSet<>();
        try (DatagramSocket s = new DatagramSocket()) {
            s.setSoTimeout(250);
            long until = System.currentTimeMillis() + millis, nextSend = 0;
            int rounds = 0;
            byte[] buf = new byte[4096];
            while (System.currentTimeMillis() < until) {
                // UDP gets lost: ask a few times.
                if (rounds < 3 && System.currentTimeMillis() >= nextSend) {
                    for (String st : new String[]{RENDERER, ROKU}) {
                        byte[] q = ("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + st + "\r\n\r\n")
                                .getBytes(StandardCharsets.US_ASCII);
                        s.send(new DatagramPacket(q, q.length, group, port));
                    }
                    rounds++;
                    nextSend = System.currentTimeMillis() + 700;
                }
                DatagramPacket p = new DatagramPacket(buf, buf.length);
                try { s.receive(p); } catch (SocketTimeoutException e) { continue; }
                Map<String, String> h = headers(new String(p.getData(), 0, p.getLength(), StandardCharsets.UTF_8));
                String loc = h.get("location"), st = h.getOrDefault("st", "");
                if (loc == null || !seen.add(st + " " + loc)) continue;
                if (st.equalsIgnoreCase(ROKU)) found.found(ROKU, loc);
                else if (st.startsWith("urn:schemas-upnp-org:device:MediaRenderer:")) found.found(RENDERER, loc);
            }
        }
    }

    static Map<String, String> headers(String reply) {
        Map<String, String> h = new HashMap<>();
        for (String line : reply.split("\r?\n")) {
            int c = line.indexOf(':');
            if (c > 0) h.put(line.substring(0, c).trim().toLowerCase(Locale.ROOT), line.substring(c + 1).trim());
        }
        return h;
    }
}
