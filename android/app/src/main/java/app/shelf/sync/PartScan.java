package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.widget.Toast;
import java.security.MessageDigest;
import java.time.Instant;
import org.json.JSONObject;

/** No PIN in a URI, broadcast, saved state, browser history or clipboard. */
final class PartScan {
    static final String PACKAGE = "com.s71nas.partscan";
    static final String SERVER = "https://partscan.s71nas.com";
    static final String QR = "partscan-pair:";
    static final String CERT = "afd9094d3de9a66e7ae3c85e1dbe9d583e77ce7922cfe72886570e6fbf4b4a08";

    @SuppressWarnings("deprecation")
    private static boolean verified(Activity a, boolean pair) {
        try {
            var pkg = a.getPackageManager().getPackageInfo(PACKAGE, PackageManager.GET_SIGNATURES);
            return (!pair || pkg.versionCode >= 5) && pkg.signatures.length == 1 &&
                CERT.equals(ShelfClient.hex(MessageDigest.getInstance("SHA-256").digest(pkg.signatures[0].toByteArray())));
        } catch (Exception e) { return false; }
    }

    static boolean valid(String pin, long expiry, long now) {
        return pin != null && pin.matches("[0-9]{8}") && expiry > now && expiry <= now + 120000;
    }

    static void tell(Activity a, String msg) { Toast.makeText(a, msg, Toast.LENGTH_LONG).show(); }

    static void launch(Activity a, String pin, long expiry) {
        if (a.isFinishing() || a.isDestroyed()) return;
        if (!verified(a, pin != null)) { tell(a,"Install the signed PartScan update or use a manual PIN."); return; }
        Intent i = new Intent().setPackage(PACKAGE);
        if (pin != null) {
            if (!valid(pin, expiry, System.currentTimeMillis())) { tell(a,"Invalid or expired pairing code."); return; }
            i.setClassName(PACKAGE, PACKAGE+".PairActivity").putExtra("server", SERVER)
                    .putExtra("pin", pin).putExtra("until", expiry);
        } else i.setClassName(PACKAGE, PACKAGE+".MainActivity");
        try { a.startActivityForResult(i, 7190); }
        catch (RuntimeException e) { tell(a,"PartScan could not open. Use manual pairing."); }
    }

    static void request(BrowseActivity a, String base) {
        if (!verified(a,true)) { tell(a,"Update PartScan first, or use the manual code."); return; }
        new AlertDialog.Builder(a).setTitle("Pair PartScan on this phone?")
            .setMessage("Generate a one-use code for "+SERVER+" and send it to PartScan’s server settings?")
            .setNegativeButton("Cancel",null).setPositiveButton("Continue",(d,w)->Ui.FILES.execute(()->{
                try {
                    JSONObject j=Hub.call(base,"POST","/api/partscan/pair",new JSONObject());
                    if (!SERVER.equals(j.optString("url"))) throw new IllegalArgumentException();
                    a.runOnUiThread(()->{ if(a.hasWindowFocus() && base.equals(a.base)) launch(a,j.optString("pin"),j.optLong("until")); });
                } catch (Exception e) { a.runOnUiThread(()->tell(a,"Could not issue a code. Check the relay and any active PIN.")); }
            })).show();
    }

    static void scan(Activity a, String data) {
        try {
            String[] fields=data.split(":",4);
            if (!fields[1].equals("v1")) throw new IllegalArgumentException();
            long expiry=Instant.parse(fields[3]).toEpochMilli();
            if (!valid(fields[2],expiry,System.currentTimeMillis())) throw new IllegalArgumentException();
            new AlertDialog.Builder(a).setTitle("Send code to PartScan?")
                    .setMessage("Open server settings for "+SERVER+" on this phone.")
                    .setNegativeButton("Cancel",null)
                    .setPositiveButton("Continue",(d,w)->launch(a,fields[2],expiry)).show();
        } catch (RuntimeException e) { tell(a,"Invalid or expired PartScan code."); }
    }
}
