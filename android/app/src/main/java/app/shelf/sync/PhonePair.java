package app.shelf.sync;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.IOException;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/** A scanner can request web access only from its own HTTPS origin, without any existing credentials. */
final class PhonePair {
    static final List<String> OPTIONS = Arrays.asList("clipboard", "settings", "sms", "timeline",
            "places", "apps", "privacy", "share", "folders");
    static final List<String> LABELS = Arrays.asList("Clipboard, codes, alerts, Wake and prompts",
            "Sync settings and keep backups", "SMS Sync", "Timeline", "Places", "App backups",
            "Phone privacy reports", "Share files and notes", "Folder sync (read and write)");
    final String origin, id, invite;
    final List<String> grants;

    static String origin(String base) throws IOException {
        try {
            URI u = URI.create(base);
            if (base.startsWith("https://") && u.getHost() != null && u.getRawUserInfo() == null
                    && base.equals("https://" + u.getRawAuthority()) && !base.endsWith(":")
                    && HubUrl.origin(base) != null) return base;
        } catch (IllegalArgumentException ignored) { }
        throw new IOException("Pair using the hub’s main HTTPS address.");
    }

    static List<String> grants(JSONArray items) throws Exception {
        List<String> g = new ArrayList<>();
        for (int i = 0; i < items.length(); i++) {
            String key = items.getString(i);
            if (!OPTIONS.contains(key) || g.contains(key)) throw new IOException("Unexpected phone services.");
            g.add(key);
        }
        if (g.isEmpty()) throw new IOException("Select at least one phone service.");
        return g;
    }

    PhonePair(String qr) throws Exception {
        if (qr == null || qr.length() > 2048) throw new IOException();
        JSONObject obj = new JSONObject(qr);
        origin = origin(obj.getString("origin"));
        id = obj.getString("id");
        invite = obj.getString("invite");
        if (obj.getInt("raidpilot") != 1 || !id.matches("[0-9a-f]{32}") || !invite.matches("[0-9a-f]{64}"))
            throw new IOException();
        grants = grants(obj.getJSONArray("services"));
    }

    static void verify(JSONObject out, List<String> requested) throws Exception {
        if (!requested.equals(grants(out.getJSONArray("grants")))) throw new IOException("Service selection changed.");
        if (!out.getString("token").matches("[0-9a-f]{64}") || out.getString("device").isEmpty()
                || out.getString("user").isEmpty()) throw new IOException("Incomplete pairing.");
        if (out.has("folders") && (!requested.contains("folders")
                || !out.getString("folders").matches("rpf\\.[0-9a-f]{64}"))) throw new IOException("Invalid folder access.");
    }

    static String session(String header) throws IOException {
        // Accept only a host-only hub cookie. Never import a Domain or Path from a scanned server.
        if (header != null) {
            String value = header.split(";", 2)[0];
            if (value.matches("s71_session=[0-9a-f]{64}"))
                return value + "; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=2592000";
        }
        throw new IOException("Missing hub session.");
    }

    JSONObject claim(String ticket, String model) throws Exception {
        JSONObject in = new JSONObject().put("id", id);
        if (ticket == null) in.put("invite", invite).put("device", model);
        else in.put("ticket", ticket);
        byte[] bytes = in.toString().getBytes(StandardCharsets.UTF_8);
        HttpURLConnection c = (HttpURLConnection) new URL(origin + "/api/phone-claim").openConnection();
        try {
            c.setInstanceFollowRedirects(false);
            c.setUseCaches(false);
            c.setConnectTimeout(6000);
            c.setReadTimeout(12000);
            c.setRequestMethod("POST");
            c.setRequestProperty("Content-Type", "application/json");
            c.setRequestProperty("X-S71", "1");
            c.setDoOutput(true);
            c.setFixedLengthStreamingMode(bytes.length);
            try (OutputStream stream = c.getOutputStream()) { stream.write(bytes); }
            if (c.getResponseCode() != 200) throw new IOException("Pairing ended. Create a fresh code on your hub.");
            JSONObject out = new JSONObject(new String(ClipClient.readAll(c.getInputStream(), 65536), StandardCharsets.UTF_8));
            if (ticket == null) {
                if (!out.getString("ticket").matches("[0-9a-f]{64}") || !out.getString("match").matches("[0-9a-f]{6}")
                        || !grants.equals(grants(out.getJSONArray("grants")))) throw new IOException("Pairing changed.");
            } else if (!out.optBoolean("waiting")) {
                verify(out, grants);
                out.put("cookie", session(c.getHeaderField("Set-Cookie")));
            }
            return out;
        } finally { c.disconnect(); }
    }
}
