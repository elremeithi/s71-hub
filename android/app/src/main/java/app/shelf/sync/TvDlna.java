package app.shelf.sync;

import org.w3c.dom.Document;
import org.w3c.dom.Element;
import org.w3c.dom.Node;
import org.w3c.dom.NodeList;

import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

import javax.xml.parsers.DocumentBuilderFactory;

/**
 * DLNA / UPnP AV media renderer (most Samsung, LG, Sony, Panasonic, Philips
 * and Hisense TVs, many receivers and speakers): reads the device
 * description, then drives its AVTransport service with SOAP calls.
 */
public class TvDlna implements TvRenderer {
    static final String AVT = "urn:schemas-upnp-org:service:AVTransport:1";
    static final String RC = "urn:schemas-upnp-org:service:RenderingControl:1";

    private final String location;
    private String name = "TV", udn = "", avControl, avType = AVT, rcControl, rcType = RC;

    public TvDlna(String location) { this.location = location; }

    @Override public String name() { return name; }
    @Override public String kind() { return "DLNA TV"; }
    @Override public String id() { return "dlna:" + (udn.isEmpty() ? location : udn); }
    @Override public boolean canSeek() { return true; }

    /** Reads the device description. */
    @Override
    public void connect() throws IOException {
        if (avControl != null) return;
        Document d = xml(http("GET", location, null, null, null));
        name = text(d.getDocumentElement(), "friendlyName", "TV");
        udn = text(d.getDocumentElement(), "UDN", "");
        String base = text(d.getDocumentElement(), "URLBase", location);
        NodeList services = d.getElementsByTagName("service");
        for (int i = 0; i < services.getLength(); i++) {
            Element s = (Element) services.item(i);
            String type = text(s, "serviceType", "");
            String ctl = text(s, "controlURL", "");
            if (ctl.isEmpty()) continue;
            String abs = new URL(new URL(base), ctl).toString();
            if (type.startsWith("urn:schemas-upnp-org:service:AVTransport:") && avControl == null) { avControl = abs; avType = type; }
            if (type.startsWith("urn:schemas-upnp-org:service:RenderingControl:") && rcControl == null) { rcControl = abs; rcType = type; }
        }
        if (avControl == null) throw new IOException(name + " is not a media player (no AVTransport service)");
    }

    // ---- SOAP --------------------------------------------------------------------

    static String esc(String s) {
        return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace("\"", "&quot;").replace("'", "&apos;");
    }

    private Document soap(String control, String type, String action, String args) throws IOException {
        String body = "<?xml version=\"1.0\" encoding=\"utf-8\"?>"
                + "<s:Envelope xmlns:s=\"http://schemas.xmlsoap.org/soap/envelope/\" s:encodingStyle=\"http://schemas.xmlsoap.org/soap/encoding/\">"
                + "<s:Body><u:" + action + " xmlns:u=\"" + type + "\">" + args + "</u:" + action + "></s:Body></s:Envelope>";
        return xml(http("POST", control, body, "text/xml; charset=\"utf-8\"", "\"" + type + "#" + action + "\""));
    }

    private Document av(String action, String args) throws IOException {
        connect();
        return soap(avControl, avType, action, "<InstanceID>0</InstanceID>" + args);
    }

    static String http(String method, String url, String body, String type, String soapAction) throws IOException {
        HttpURLConnection c = (HttpURLConnection) new URL(url).openConnection();
        c.setRequestMethod(method);
        c.setConnectTimeout(5000);
        c.setReadTimeout(10000);
        if (soapAction != null) c.setRequestProperty("SOAPAction", soapAction);
        if (body != null) {
            byte[] b = body.getBytes(StandardCharsets.UTF_8);
            c.setDoOutput(true);
            c.setRequestProperty("Content-Type", type);
            c.setFixedLengthStreamingMode(b.length);
            try (OutputStream o = c.getOutputStream()) { o.write(b); }
        }
        int code = c.getResponseCode();
        InputStream in = code >= 400 ? c.getErrorStream() : c.getInputStream();
        String text = ShelfClient.readAll(in);
        if (code >= 400) {
            String why = "HTTP " + code;
            try {
                Document d = xml(text);
                String desc = text(d.getDocumentElement(), "errorDescription", "");
                String num = text(d.getDocumentElement(), "errorCode", "");
                if (!desc.isEmpty() || !num.isEmpty()) why = (desc.isEmpty() ? "error" : desc) + (num.isEmpty() ? "" : " (" + num + ")");
            } catch (Exception ignored) {}
            throw new ShelfClient.ApiException(code, why);
        }
        return text;
    }

    static Document xml(String s) throws IOException {
        try {
            DocumentBuilderFactory f = DocumentBuilderFactory.newInstance();
            f.setNamespaceAware(true);
            f.setExpandEntityReferences(false);
            try { f.setFeature("http://apache.org/xml/features/disallow-doctype-decl", true); } catch (Exception ignored) {}
            return f.newDocumentBuilder().parse(new ByteArrayInputStream(s.getBytes(StandardCharsets.UTF_8)));
        } catch (Exception e) {
            throw new IOException("Unreadable answer from the TV", e);
        }
    }

    /** Text of the first descendant with this local name. */
    static String text(Element root, String local, String def) {
        NodeList all = root.getElementsByTagNameNS("*", local);
        if (all.getLength() == 0) all = root.getElementsByTagName(local);
        for (int i = 0; i < all.getLength(); i++) {
            Node n = all.item(i);
            String t = n.getTextContent();
            if (t != null && !t.trim().isEmpty()) return t.trim();
        }
        return def;
    }

    // ---- playback ----------------------------------------------------------------

    static String didl(Media m) {
        String cls = m.kind == 'i' ? "object.item.imageItem.photo" : m.kind == 'a' ? "object.item.audioItem.musicTrack" : "object.item.videoItem";
        boolean live = m.url.contains("/api/stream.");
        String flags = live ? "DLNA.ORG_OP=00;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=01700000000000000000000000000000"
                : "DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000";
        return "<DIDL-Lite xmlns=\"urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/\" xmlns:dc=\"http://purl.org/dc/elements/1.1/\""
                + " xmlns:upnp=\"urn:schemas-upnp-org:metadata-1-0/upnp/\" xmlns:dlna=\"urn:schemas-dlna-org:metadata-1-0/\">"
                + "<item id=\"shelf\" parentID=\"0\" restricted=\"1\">"
                + "<dc:title>" + esc(m.title) + "</dc:title>"
                + "<upnp:class>" + cls + "</upnp:class>"
                + (m.thumb.isEmpty() ? "" : "<upnp:albumArtURI>" + esc(m.thumb) + "</upnp:albumArtURI>")
                + "<res protocolInfo=\"http-get:*:" + esc(m.mime) + ":" + flags + "\">" + esc(m.url) + "</res>"
                + "</item></DIDL-Lite>";
    }

    @Override
    public void load(Media m) throws IOException {
        connect();
        // Some TVs refuse a new URL while something plays; others refuse Stop when idle.
        try { av("Stop", ""); } catch (IOException ignored) {}
        av("SetAVTransportURI", "<CurrentURI>" + esc(m.url) + "</CurrentURI><CurrentURIMetaData>" + esc(didl(m)) + "</CurrentURIMetaData>");
        play();
    }

    @Override public void play() throws IOException { av("Play", "<Speed>1</Speed>"); }
    @Override public void pause() throws IOException { av("Pause", ""); }
    @Override public void stop() throws IOException { av("Stop", ""); }

    static String hms(long ms) {
        long s = ms / 1000;
        return String.format(java.util.Locale.ROOT, "%d:%02d:%02d", s / 3600, s / 60 % 60, s % 60);
    }

    static long parseHms(String t) {
        if (t == null || !t.matches("\\d+:\\d{1,2}:\\d{1,2}(\\.\\d+)?")) return 0;
        String[] p = t.split(":");
        return (long) ((Long.parseLong(p[0]) * 3600 + Long.parseLong(p[1]) * 60 + Double.parseDouble(p[2])) * 1000);
    }

    @Override public void seek(long ms) throws IOException { av("Seek", "<Unit>REL_TIME</Unit><Target>" + hms(ms) + "</Target>"); }

    @Override
    public void volume(int step) throws IOException {
        connect();
        if (rcControl == null) throw new IOException(name + " does not allow volume control");
        Document d = soap(rcControl, rcType, "GetVolume", "<InstanceID>0</InstanceID><Channel>Master</Channel>");
        int v = Integer.parseInt(text(d.getDocumentElement(), "CurrentVolume", "10"));
        int nv = Math.max(0, Math.min(100, v + step * 2));
        soap(rcControl, rcType, "SetVolume", "<InstanceID>0</InstanceID><Channel>Master</Channel><DesiredVolume>" + nv + "</DesiredVolume>");
    }

    @Override
    public Status status() throws IOException {
        Status s = new Status();
        String st = text(av("GetTransportInfo", "").getDocumentElement(), "CurrentTransportState", "STOPPED");
        switch (st) {
            case "PLAYING": s.state = "PLAYING"; break;
            case "PAUSED_PLAYBACK": case "PAUSED_RECORDING": s.state = "PAUSED"; break;
            case "TRANSITIONING": s.state = "BUFFERING"; break;
            default: s.state = "IDLE";
        }
        Element pos = av("GetPositionInfo", "").getDocumentElement();
        s.positionMs = parseHms(text(pos, "RelTime", ""));
        s.durationMs = parseHms(text(pos, "TrackDuration", ""));
        return s;
    }

    @Override public void close() {}
}
