package cleaner;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.security.KeyFactory;
import java.security.PrivateKey;
import java.security.cert.CertificateFactory;
import java.security.cert.X509Certificate;
import java.security.spec.PKCS8EncodedKeySpec;
import java.util.Base64;

import com.reandroid.json.JSONObject;

/**
 * RaidPilot's app cleaner. RaidPilot (hub/apkclean.go) runs it, as the user the apps run as, on one
 * file at a time, in a folder of its own:
 *
 *   scan  LIST IN DIR              what's in the app: DIR/scan.json, DIR/icon.*, and DIR/whole.apk when
 *                                  the file is a package of several parts
 *   clean LIST IN DIR PLAN OUT     cuts what PLAN names and signs the result: OUT and DIR/report.json.
 *                                  The key comes on the standard input, so that it's never in DIR.
 *   study RULES IN DIR             what it could do to you, for the malware check: DIR/study.json. It uses
 *                                  the whole.apk and base.apk that a scan left.
 *
 * It prints "P <0-100> <what it does>" on the way. A problem somebody can do something about is
 * printed as "E <text>".
 */
public final class Main {
    /** A problem to show as it is. */
    static final class Sorry extends Exception {
        Sorry(String text) { super(text); }
    }

    static void step(int percent, String what) {
        System.out.println("P " + percent + " " + what);
        System.out.flush();
    }

    public static void main(String[] a) {
        try {
            if (a.length == 4 && a[0].equals("scan")) {
                Trackers list = Trackers.load(new File(a[1]));
                JSONObject out = new Scan(list, new File(a[2]), new File(a[3])).run();
                write(new File(a[3], "scan.json"), out);
            } else if (a.length == 4 && a[0].equals("study")) {
                write(new File(a[3], "study.json"), new Study(new File(a[1]), new File(a[2]), new File(a[3])).run());
            } else if (a.length == 6 && a[0].equals("clean")) {
                Trackers list = Trackers.load(new File(a[1]));
                JSONObject plan = new JSONObject(Files.readString(new File(a[4]).toPath()));
                String pem = new String(readAll(System.in), StandardCharsets.US_ASCII);
                JSONObject out = new Clean(list, new File(a[2]), new File(a[3]), plan, new File(a[5]), key(pem), certificate(pem)).run();
                write(new File(a[3], "report.json"), out);
            } else {
                System.err.println("usage: scan LIST IN DIR | study RULES IN DIR | clean LIST IN DIR PLAN OUT < key.pem");
                System.exit(2);
            }
            step(100, "Done");
        } catch (Sorry e) {
            System.out.println("E " + e.getMessage());
            System.exit(3);
        } catch (OutOfMemoryError e) {
            System.out.println("E This app is too big for the memory the cleaner may use");
            System.exit(3);
        } catch (Throwable e) {
            e.printStackTrace();
            System.exit(1);
        }
    }

    private static void write(File f, JSONObject o) throws Exception {
        Files.writeString(f.toPath(), o.toString());
    }

    static byte[] readAll(InputStream in) throws Exception {
        try (in) { return in.readAllBytes(); }
    }

    private static byte[] block(String pem, String kind) {
        String from = "-----BEGIN " + kind + "-----", to = "-----END " + kind + "-----";
        int i = pem.indexOf(from), j = pem.indexOf(to);
        if (i < 0 || j < i) throw new IllegalArgumentException("no " + kind + " on the standard input");
        return Base64.getMimeDecoder().decode(pem.substring(i + from.length(), j));
    }

    private static PrivateKey key(String pem) throws Exception {
        return KeyFactory.getInstance("RSA").generatePrivate(new PKCS8EncodedKeySpec(block(pem, "PRIVATE KEY")));
    }

    private static X509Certificate certificate(String pem) throws Exception {
        return (X509Certificate) CertificateFactory.getInstance("X.509")
                .generateCertificate(new ByteArrayInputStream(block(pem, "CERTIFICATE")));
    }
}
