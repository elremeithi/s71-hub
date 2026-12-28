package app.shelf.sync;

import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.Base64;

import javax.crypto.Cipher;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.SecretKeySpec;

/**
 * Sealing for messages through the S71 Relay: AES-256-GCM with the key this phone shares with
 * the hub. The relay carries them but can't read or change them. The extra text bound into each
 * message (its "AAD") matches the hub's sealAAD byte for byte.
 */
final class Seal {
    private Seal() {}

    private static final SecureRandom RNG = new SecureRandom();

    static byte[] reqAAD(String keyId) { return ("s71r1 req " + keyId).getBytes(StandardCharsets.UTF_8); }

    static byte[] resAAD(String keyId, String nonce) { return ("s71r1 res " + keyId + " " + nonce).getBytes(StandardCharsets.UTF_8); }

    /** Returns {iv, ciphertext}, both base64. */
    static String[] seal(byte[] key, byte[] aad, byte[] plain) throws Exception {
        byte[] iv = new byte[12];
        RNG.nextBytes(iv);
        Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
        c.init(Cipher.ENCRYPT_MODE, new SecretKeySpec(key, "AES"), new GCMParameterSpec(128, iv));
        c.updateAAD(aad);
        byte[] out = c.doFinal(plain);
        return new String[]{Base64.getEncoder().encodeToString(iv), Base64.getEncoder().encodeToString(out)};
    }

    static byte[] open(byte[] key, byte[] aad, String iv, String sealed) throws Exception {
        Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
        c.init(Cipher.DECRYPT_MODE, new SecretKeySpec(key, "AES"), new GCMParameterSpec(128, Base64.getDecoder().decode(iv)));
        c.updateAAD(aad);
        return c.doFinal(Base64.getDecoder().decode(sealed));
    }

    static String nonce() {
        byte[] b = new byte[16];
        RNG.nextBytes(b);
        StringBuilder s = new StringBuilder();
        for (byte x : b) s.append(String.format("%02x", x));
        return s.toString();
    }
}
