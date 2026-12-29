package app.shelf.sync;

import android.content.Intent;
import android.content.pm.*;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.robolectric.Shadows.shadowOf;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk=34)
public class HandoffTest {
    // Public X.509 from the other app's existing APK.
    static final String DER="MIIDADCCAeigAwIBAgIJAN5tQF3s4YvbMA0GCSqGSIb3DQEBDAUAMC4xFDASBgNVBAoTC0RldmVsb3BtZW50MRYwFAYDVQQDEw1QYXJ0U2NhbiB0ZXN0MB4XDTI2MTIyOTA1MTYzMloXDTM2MTIyNjA1MTYzMlowLjEUMBIGA1UEChMLRGV2ZWxvcG1lbnQxFjAUBgNVBAMTDVBhcnRTY2FuIHRlc3QwggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQDyDBuGrEl/ykouo3Ae7085OWbdEy2LIozMiLpTeD3B1iKbzrMhDvNfZShuQ/zMMFZN7vcy79a7HZDqfhDkP2WTyq6i0jHlhKmrYUtaaZeD4+qsIGdT5wltsEDlzMBTTSlQkU1E7JL4PmtovRsdCAMnbStZ8J9nQ/M1y0bUlhvQpr2iuX2i5uN7O65G8SC8Tre6VWL5in8z1NsEXZo2Dj92FcXtGLtgek4A/zvqh0VOLwueITcHRYbK9Lf4aN9A9hcTEnj4EuWiI07s7ANsueSNryWV3sL/XfzPm/MCxruS4x40FStPmRIxZLwvCB5ay1OJR/MQrkfSzXR9OGn2HvSVAgMBAAGjITAfMB0GA1UdDgQWBBT2cNSzHMRA/Hjo3+sHnPdLDxlSAjANBgkqhkiG9w0BAQwFAAOCAQEA1Im7l0oMSxn/Y2xYgtc0NekwhKp2yWEUYT/l+rODhPWXs/RythTW2fIiL2dW1lmC6dqWkP98gTOBT2Am8i571AiewGp/Itf4SSbRVVAlNXGKP62mcAE5aV7GeGoleI4GNzXN3J/SdC4lpxREBUNC+naq6OABTpPKYD70v5sn0xNervNzjSN+PHRwE334DdqLHlVytAI80/9QsMJzuDYhvorzJqErid5nKOu5XEPmzNXPpPfPXYE7Kj5sSrPcX1y7lE8C1pygRRV1C6VuIgj5hdC1JBBNosW10LDcO8DU6QMq9B6vc/d3QcVLRkZ1rKVC9iZv9UUHzqrHRNyqNG5/sw==";

    @Test public void confirmedTransfer() {
        PackageInfo pkg=new PackageInfo();
        pkg.packageName="com.partscan.mobile";
        pkg.versionCode=4;
        pkg.signatures=new Signature[]{new Signature(java.util.Base64.getDecoder().decode(DER))};
        shadowOf(RuntimeEnvironment.getApplication().getPackageManager()).installPackage(pkg);
        long expires=System.currentTimeMillis()+90000;
        var a=Robolectric.buildActivity(android.app.Activity.class).setup().get();
        PartScan.launch(a,"01234567",expires);
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(pkg.packageName,i.getPackage());
        assertEquals("com.partscan.mobile.PairActivity",i.getComponent().getClassName());
        assertNull(i.getData());
        assertEquals("01234567",i.getStringExtra("pin"));
        assertEquals(expires,i.getLongExtra("until",0));
    }
}
