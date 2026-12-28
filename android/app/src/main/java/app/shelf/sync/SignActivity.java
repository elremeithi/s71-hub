package app.shelf.sync;

import android.app.Activity;
import android.app.KeyguardManager;
import android.content.Intent;
import android.hardware.biometrics.BiometricManager;
import android.hardware.biometrics.BiometricPrompt;
import android.os.Build;
import android.os.CancellationSignal;

import java.security.Signature;

/** A screen that signs with the phone's unlock key after a fingerprint, face or the phone's PIN. */
public abstract class SignActivity extends Activity {
    interface Signed { void ok(byte[] sig); void fail(String why); }

    private Runnable afterConfirm; // Android 8 and 9: run once the phone's PIN was confirmed
    private Signed waiting;

    protected void signWithKey(String title, byte[] msg, Signed cb) {
        Signature sig;
        try {
            sig = Unlocker.signer();
        } catch (Exception e) {
            cb.fail(e.getMessage());
            return;
        }
        if (Build.VERSION.SDK_INT >= 30) {
            BiometricPrompt p = new BiometricPrompt.Builder(this).setTitle(title).setSubtitle("Confirm it's you")
                    .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG | BiometricManager.Authenticators.DEVICE_CREDENTIAL).build();
            p.authenticate(new BiometricPrompt.CryptoObject(sig), new CancellationSignal(), getMainExecutor(), new BiometricPrompt.AuthenticationCallback() {
                @Override public void onAuthenticationSucceeded(BiometricPrompt.AuthenticationResult r) { finishSign(r.getCryptoObject().getSignature(), msg, cb); }
                @Override public void onAuthenticationError(int code, CharSequence s) { cb.fail(String.valueOf(s)); }
            });
            return;
        }
        // Android 8 and 9: the key works for 30 seconds after the phone's PIN or fingerprint
        Intent i = getSystemService(KeyguardManager.class).createConfirmDeviceCredentialIntent(title, "Confirm it's you");
        if (i == null) { cb.fail("Set a screen lock on this phone first"); return; }
        waiting = cb;
        afterConfirm = () -> {
            try { finishSign(Unlocker.signer(), msg, cb); } catch (Exception e) { cb.fail(e.getMessage()); }
        };
        startActivityForResult(i, 7);
    }

    private void finishSign(Signature s, byte[] msg, Signed cb) {
        try {
            s.update(msg);
            cb.ok(s.sign());
        } catch (Exception e) {
            cb.fail("This phone couldn't sign: " + e.getMessage());
        }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req != 7) return;
        Runnable r = afterConfirm;
        Signed cb = waiting;
        afterConfirm = null;
        waiting = null;
        if (res == RESULT_OK && r != null) r.run();
        else if (cb != null) cb.fail("Not confirmed");
    }
}
