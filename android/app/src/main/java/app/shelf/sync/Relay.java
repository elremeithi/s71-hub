package app.shelf.sync;

import android.content.Context;
import android.util.Base64;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

/** Talks to the hub through the S71 Relay, sealed, when the phone can't reach the hub itself. */
final class Relay {
    private Relay() {}

    static String url(Context c) { return Unlocker.sp(c).getString("relay", ""); }

    static boolean on(Context c) {
        return !url(c).isEmpty() && !Unlocker.sp(c).getString("seal", "").isEmpty() && !Unlocker.keyId(c).isEmpty();
    }

    static void setUrl(Context c, String u) {
        if (u == null) return;
        String now = url(c);
        if (!u.equals(now)) Unlocker.sp(c).edit().putString("relay", u).apply();
    }

    /** The hub's answer: status and body. Throws when the relay or the hub can't be reached. */
    static final class Answer {
        int status;
        JSONObject body;
        String error() { return body.optString("error", "The hub answered " + status); }
    }

    static Answer call(Context c, String what, JSONObject body, int timeoutMs) throws IOException {
        if (!on(c)) throw new IOException("No relay set up");
        String keyId = Unlocker.keyId(c);
        byte[] key = Base64.decode(Unlocker.sp(c).getString("seal", ""), Base64.NO_WRAP);
        String nonce = Seal.nonce();
        HttpURLConnection con = null;
        try {
            JSONObject req = new JSONObject().put("p", what).put("t", System.currentTimeMillis()).put("n", nonce);
            if (body != null) req.put("b", body);
            String[] s = Seal.seal(key, Seal.reqAAD(keyId), req.toString().getBytes(StandardCharsets.UTF_8));
            byte[] env = new JSONObject().put("k", keyId).put("iv", s[0]).put("c", s[1]).toString().getBytes(StandardCharsets.UTF_8);
            con = (HttpURLConnection) new URL(url(c) + "/v1/send").openConnection();
            con.setRequestMethod("POST");
            con.setConnectTimeout(10_000);
            con.setReadTimeout(timeoutMs);
            con.setRequestProperty("Content-Type", "application/json");
            con.setDoOutput(true);
            con.setFixedLengthStreamingMode(env.length);
            try (OutputStream o = con.getOutputStream()) { o.write(env); }
            int st = con.getResponseCode();
            InputStream in = st >= 400 ? con.getErrorStream() : con.getInputStream();
            JSONObject out = new JSONObject(in == null ? "{}" : read(in));
            if (st != 200) throw new IOException(out.optString("error", "The relay answered HTTP " + st));
            if (!out.has("c")) throw new IOException(out.optString("error", "The relay's answer wasn't from the hub"));
            byte[] plain = Seal.open(key, Seal.resAAD(keyId, nonce), out.getString("iv"), out.getString("c"));
            JSONObject res = new JSONObject(new String(plain, StandardCharsets.UTF_8));
            Answer a = new Answer();
            a.status = res.optInt("s");
            Object b = res.opt("b");
            a.body = b instanceof JSONObject ? (JSONObject) b : new JSONObject().put("list", b);
            return a;
        } catch (IOException e) {
            throw e;
        } catch (javax.crypto.AEADBadTagException e) {
            throw new IOException("The answer through the relay didn't open: someone tampered with it");
        } catch (Exception e) {
            throw new IOException("Can't reach the hub through the relay");
        } finally {
            if (con != null) con.disconnect();
        }
    }

    private static String read(InputStream in) throws IOException {
        try (InputStream i = in) {
            ByteArrayOutputStream b = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            int n;
            while ((n = i.read(buf)) > 0 && b.size() < (1 << 20)) b.write(buf, 0, n);
            return b.toString("UTF-8");
        }
    }
}
