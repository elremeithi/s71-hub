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
    static final String DER="MIIE+DCCAuCgAwIBAgIJAM9VSTkqCp0rMA0GCSqGSIb3DQEBDAUAMCkxDDAKBgNVBAoTA1M3MTEZMBcGA1UEAxMQUGFydFNjYW4gUmVsZWFzZTAgFw0yNjEyMjkwODU2MTlaGA8yMDgxMTAwMTA4NTYxOVowKTEMMAoGA1UEChMDUzcxMRkwFwYDVQQDExBQYXJ0U2NhbiBSZWxlYXNlMIICIjANBgkqhkiG9w0BAQEFAAOCAg8AMIICCgKCAgEAvxGl8JEjNcLUlh0N/GqQAoq5B1MHC6rGfuMaU65A0Py1Eeqz0LChd1jGj5ELH+dTIUUvO1bXvweorxJ58zRy3YmiAgghpFQuTi8F55LWYj5KPPqA1+68ciA6Qv4GLfo/BoNgVNsW4AJHNKOgDjMpJKXvzcs8uMRm58vWStfjwdlfffE6dfvcX0frVsDgqVpvJNvcVG3HDGZ3N5uBn+x1MN62c/rOWIQn6Pcr2g0peoFWxqpDxoMiwOc1tqrO5obZDtaY569zn8icjCl8LYzLewuJoA8ZEbaxpt+b0vXGWc3Drcfi6/RkaK+E4WqQ/UyPqGp3RYoeLsdeLlmkxWX89n8lsMwQcEzw/GPsXxvXEaIyowmEYdOPuJXVGO0Om1IP0sqtvjXlvCc9HZ8BP4pgXyDAZ+4qSsXTNONhu5UZDzTXwOdXrVOrJN+hTA50qVe4Jo3eQe6/8NvoDlSx9liSY8e3JHSNVywGosV+WEZpfN9E3SdrmSs5d0tjx760uCmTi4AoOTZ/uxq2jscQR1phr4kFJvhnQbYqXwWDUjNIJnAuAnoqx8rHkt0L2sxBRPWgPGNwgt4McvXb3ekKI0w4FZr5tT858k5gRXcDJBLegePD/jGconnOPCElMiUb/zZxTxdZR/k9h4Cr1PF5ntE/jK2pUWZrxWS/TQv8MudVr4cCAwEAAaMhMB8wHQYDVR0OBBYEFLftvsQCsLuI+mGTe4Y++U5lVm4BMA0GCSqGSIb3DQEBDAUAA4ICAQBPfdS50KK7BebO4A4+0s10NaBbPk457tj3gCRN73cZyjfkzmH2fA+WKVIAVJubAPaN/laCSxm2xiy67qgYMWsGe9OXU6JE5xQyvmTBtL2JI4idhzMHo035Ox+HY0Lds7HbdDdWPspJQOBdiWrBseyHL/4x2kBowqKQb8C+8MGu3f02mHCGc9nrRzQico7BQqKtoPXYw5NECuyQFL5djPGOurstKvTN28WLq3R1qECPpqmkrYrpNJ3UOdaWNBbmjOSPsJDHIyi5yf9t8AgyTe0vTMRiR5evn28wkZu4KdIuUzSEWLbW7mTtwM6YLAtDIvvW5w7OKkSoWTUZUeWw3OsTxQGimp+C9O9WqMkCjhzh78DopVZxLuTGOPWIYRb4SG7bOJcbzN0VnWz7v4zB90W2eyiIsn5F12Ve4c9nnm+Go66jnsUY0XnilKvA6hQiOt3q/nzXgdByuwaKguuPJBb54O2T1lFV7F2l0gwc2sKubpWnpNvd8QTWBwLZ+vbUvqvA3ek2r15/X84qDSPPCO51H83EYlySdahakapFpWLtjSWbwOZTXr65bfd9Mr3Ke3j9ZZzd+ii6ukIueJmgYd8N05QHj1ObG0brGRj1/dG6onMREVtbgw7hBQT+88mzleQJutb33xOzEaQpfIApCa3vbgeYVGbZkGaMK9pX0JHTkQ==";

    @Test public void confirmedTransfer() {
        PackageInfo pkg=new PackageInfo();
        pkg.packageName="com.s71nas.partscan";
        pkg.versionCode=5;
        pkg.signatures=new Signature[]{new Signature(java.util.Base64.getDecoder().decode(DER))};
        shadowOf(RuntimeEnvironment.getApplication().getPackageManager()).installPackage(pkg);
        long expires=System.currentTimeMillis()+90000;
        var a=Robolectric.buildActivity(android.app.Activity.class).setup().get();
        PartScan.launch(a,"01234567",expires);
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(pkg.packageName,i.getPackage());
        assertEquals("com.s71nas.partscan.PairActivity",i.getComponent().getClassName());
        assertNull(i.getData());
        assertEquals("01234567",i.getStringExtra("pin"));
        assertEquals(expires,i.getLongExtra("until",0));
    }
}
