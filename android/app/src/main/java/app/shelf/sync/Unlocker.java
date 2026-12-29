package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;
import android.os.Build;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.KeyPairGenerator;
import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.Signature;
import java.security.spec.ECGenParameterSpec;
import java.util.ArrayList;
import java.util.List;

/**
 * Unlocking the server from this phone after the hub's panic button.
 *
 * The key is made in Android's key store and never leaves it. It signs only after a fingerprint,
 * face or the phone's PIN, so a stolen hub password isn't enough, and neither is the phone
 * alone: the hub also asks for its code.
 */
final class Unlocker {
    private Unlocker() {}

    static final String ALIAS = "s71-hub-unlock";

    static SharedPreferences sp(Context c) { return ClipClient.sp(c); }

    static String keyId(Context c) { return sp(c).getString("unlockKey", ""); }

    static boolean setUp(Context c) { return !keyId(c).isEmpty() && hasKey(); }

    /** This phone can approve a sign-in: its key is made, and it can see what's waiting. */
    static boolean canApprove(Context c) { return setUp(c) && ClipClient.allows(c, "clipboard"); }

    /** Set up before the relay came in: no shared key, so it can't use the relay. */
    static boolean needsRedo(Context c) { return setUp(c) && sp(c).getString("seal", "").isEmpty(); }

    /** The address to try when the usual one is cut off: the hub at home or over a VPN. */
    static String alt(Context c) { return sp(c).getString("unlockAlt", ""); }

    static boolean hasKey() {
        try {
            KeyStore ks = KeyStore.getInstance("AndroidKeyStore");
            ks.load(null);
            return ks.containsAlias(ALIAS);
        } catch (Exception e) {
            return false;
        }
    }

    /** Makes a new key and returns its public half (X.509, base64). */
    static String newKey() throws IOException {
        try {
            KeyStore ks = KeyStore.getInstance("AndroidKeyStore");
            ks.load(null);
            if (ks.containsAlias(ALIAS)) ks.deleteEntry(ALIAS);
            KeyGenParameterSpec.Builder b = new KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_SIGN)
                    .setAlgorithmParameterSpec(new ECGenParameterSpec("secp256r1"))
                    .setDigests(KeyProperties.DIGEST_SHA256)
                    .setUserAuthenticationRequired(true)
                    .setInvalidatedByBiometricEnrollment(false); // adding a fingerprint later doesn't lose it
            if (Build.VERSION.SDK_INT >= 30) {
                b.setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG | KeyProperties.AUTH_DEVICE_CREDENTIAL);
            } else {
                b.setUserAuthenticationValidityDurationSeconds(30);
            }
            KeyPairGenerator g = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore");
            g.initialize(b.build());
            return Base64.encodeToString(g.generateKeyPair().getPublic().getEncoded(), Base64.NO_WRAP);
        } catch (Exception e) {
            String m = String.valueOf(e.getMessage());
            if (m.contains("secure lock screen") || e instanceof IllegalStateException)
                throw new IOException("Set a screen lock (PIN, pattern or fingerprint) on this phone first");
            throw new IOException("This phone couldn't make a key: " + m);
        }
    }

    static void forget(Context c) {
        try {
            KeyStore ks = KeyStore.getInstance("AndroidKeyStore");
            ks.load(null);
            ks.deleteEntry(ALIAS);
        } catch (Exception ignored) { }
        sp(c).edit().remove("unlockKey").remove("seal").apply();
    }

    /** A signature ready to use once the person has confirmed it's them. */
    static Signature signer() throws Exception {
        KeyStore ks = KeyStore.getInstance("AndroidKeyStore");
        ks.load(null);
        PrivateKey k = (PrivateKey) ks.getKey(ALIAS, null);
        if (k == null) throw new IOException("This phone's unlock key is gone: set it up again");
        Signature s = Signature.getInstance("SHA256withECDSA");
        s.initSign(k);
        return s;
    }

    /** What the hub checks: the same text, byte for byte, as unlockMessage in the hub. */
    static byte[] message(String nonce, String keyId, boolean restore) {
        return ("s71-hub-unlock\n" + nonce + "\n" + keyId + "\n" + (restore ? "1" : "0")).getBytes(StandardCharsets.UTF_8);
    }

    /** Gives the hub this phone's public key. Needs the phone's hub sign-in and the hub code. */
    static String register(Context c, String pub, String code) throws IOException {
        try {
            JSONObject out = post(ClipClient.hub(c) + "/api/app/unlock-key", new JSONObject().put("pub", pub).put("code", code), ClipClient.token(c), 20_000);
            String id = out.optString("id");
            if (id.isEmpty()) throw new IOException("The hub didn't take the key");
            sp(c).edit().putString("unlockKey", id).putString("seal", out.optString("seal")).putString("relay", out.optString("relay")).apply();
            return id;
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        }
    }

    /** The hub's answer to "are you locked?", from the first address that answers. */
    static final class State {
        String base; // null: through the relay
        boolean active;
        String nonce;
        long since;
    }

    static List<String> bases(Context c) {
        List<String> out = new ArrayList<>();
        if (!ClipClient.hub(c).isEmpty()) out.add(ClipClient.hub(c));
        if (!alt(c).isEmpty() && !out.contains(alt(c))) out.add(alt(c));
        return out;
    }

    static State check(Context c) throws IOException {
        IOException last = new IOException("Set the hub's address first");
        for (String base : bases(c)) {
            try {
                HttpURLConnection con = (HttpURLConnection) new URL(base + "/api/panic/challenge").openConnection();
                con.setConnectTimeout(6_000);
                con.setReadTimeout(10_000);
                con.setRequestProperty("X-S71", "1");
                try {
                    int st = con.getResponseCode();
                    if (st != 200) { last = new IOException(base + " answered HTTP " + st); continue; }
                    JSONObject j = new JSONObject(read(con.getInputStream()));
                    State s = new State();
                    s.base = base;
                    s.active = j.optBoolean("active");
                    s.nonce = j.optString("nonce");
                    s.since = j.optLong("since");
                    return s;
                } finally {
                    con.disconnect();
                }
            } catch (Exception e) {
                last = new IOException("Can't reach the hub at " + base);
            }
        }
        if (Relay.on(c)) {
            Relay.Answer a = Relay.call(c, "challenge", null, 60_000);
            if (a.status != 200) throw new IOException(a.error());
            State s = new State();
            s.active = a.body.optBoolean("active");
            s.nonce = a.body.optString("nonce");
            s.since = a.body.optLong("since");
            return s;
        }
        throw last;
    }

    static void unlock(Context c, State s, byte[] sig, String code, boolean restore) throws IOException {
        try {
            if (s.base == null) {
                Relay.Answer a = Relay.call(c, "unlock", new JSONObject().put("nonce", s.nonce)
                        .put("sig", Base64.encodeToString(sig, Base64.NO_WRAP)).put("code", code).put("restore", restore), 60_000);
                if (a.status != 200) throw new IOException(a.error());
                return;
            }
            post(s.base + "/api/panic/remote-unlock", new JSONObject().put("key", keyId(c)).put("nonce", s.nonce)
                    .put("sig", Base64.encodeToString(sig, Base64.NO_WRAP)).put("code", code).put("restore", restore), null, 30_000);
        } catch (org.json.JSONException e) {
            throw new IOException(e);
        }
    }

    static JSONObject get(String url, String token) throws IOException {
        HttpURLConnection con = (HttpURLConnection) new URL(url).openConnection();
        try {
            con.setConnectTimeout(10_000);
            con.setReadTimeout(20_000);
            con.setRequestProperty("X-S71", "1");
            if (token != null && !token.isEmpty()) con.setRequestProperty("Authorization", "Bearer " + token);
            int st = con.getResponseCode();
            if (st != 200) throw new IOException("The hub answered HTTP " + st);
            return new JSONObject(read(con.getInputStream()));
        } catch (IOException e) {
            throw e;
        } catch (Exception e) {
            throw new IOException("Can't reach the hub");
        } finally {
            con.disconnect();
        }
    }

    static JSONObject post(String url, JSONObject body, String token, int timeout) throws IOException {
        HttpURLConnection con = (HttpURLConnection) new URL(url).openConnection();
        try {
            con.setRequestMethod("POST");
            con.setConnectTimeout(10_000);
            con.setReadTimeout(timeout);
            con.setRequestProperty("X-S71", "1");
            con.setRequestProperty("Content-Type", "application/json");
            if (token != null && !token.isEmpty()) con.setRequestProperty("Authorization", "Bearer " + token);
            byte[] b = body.toString().getBytes(StandardCharsets.UTF_8);
            con.setDoOutput(true);
            con.setFixedLengthStreamingMode(b.length);
            try (OutputStream o = con.getOutputStream()) { o.write(b); }
            int st = con.getResponseCode();
            InputStream in = st >= 400 ? con.getErrorStream() : con.getInputStream();
            JSONObject out;
            try { out = new JSONObject(in == null ? "{}" : read(in)); } catch (Exception e) { out = new JSONObject(); }
            if (st == 401) throw new IOException("This phone was signed out of the hub: sign in again first");
            if (st != 200) throw new IOException(out.optString("error", "The hub answered HTTP " + st));
            return out;
        } catch (IOException e) {
            throw e;
        } catch (Exception e) {
            throw new IOException("Can't reach the hub");
        } finally {
            con.disconnect();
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
