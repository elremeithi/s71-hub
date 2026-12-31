package app.shelf.sync;

import android.content.Context;
import android.util.Log;

import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/**
 * A one-time code found on the phone (a text message or a notification) is put on the phone's own
 * clipboard, and sent to the hub at once, so it pops up on the PC with no tap on the phone. The
 * same code from both places counts once. If the hub can't be reached it tries again for about a
 * minute: a code is only useful for a few minutes.
 */
final class CodeSender {
    private CodeSender() {}

    private static String lastCode = "";
    private static long lastAt;
    private static final long[] RETRY_MS = {0, 2_000, 5_000, 10_000, 20_000, 30_000};

    /** The code in a message, or "". hints are the notification's buttons, one of which can say "Copy 482913". */
    static String find(Context c, String text, List<String> hints) {
        if (text == null || !Codes.wanted(c)) return "";
        text = Codes.prepared(text, Codes.words(c, "skip"), Codes.words(c, "cut"));
        if (text.isEmpty() || Otp.blocked(text, ClipClient.block(c))) return "";
        List<String> more = new ArrayList<>(ClipClient.keywords(c));
        more.addAll(Codes.words(c, "words"));
        // Smart actions can guess incorrectly (for example, by copying a numeric username).
        // A confident message-body detection must win even if a copy button suggests another value.
        String detected = Otp.detect(text, more);
        return detected.isEmpty() ? hinted(text, hints) : detected;
    }

    /** "Copy", as apps and Android write it on a button. */
    private static final String[] COPY = {"copy", "copi", "kopi", "نسخ", "انسخ", "копир", "复制", "複製", "コピー", "복사", "salin", "sao chép", "คัดลอก", "αντιγρ", "העתק", "کپی"};

    /** A copy action is only a fallback; its entire token must also be a plausible body candidate. */
    static String hinted(String text, List<String> hints) {
        if (text == null || hints == null) return "";
        String best = "";
        for (String h : hints) {
            if (h == null) continue;
            String low = h.toLowerCase(Locale.ROOT);
            boolean copy = false;
            for (String w : COPY) copy = copy || low.contains(w);
            for (String w : h.split("[^\\p{L}\\p{N}-]+")) {
                String code = w.replace("-", "");
                if (code.length() < 4 || code.length() > 10 || !code.matches("[A-Za-z0-9]*[0-9][A-Za-z0-9]*") || !copy && !h.trim().equals(w)) continue;
                if (code.matches("[0-9]+") && code.length() > 8 || !copy && !code.matches("[0-9]{4,8}")) continue;
                if (!Otp.hintCandidate(text, code)) continue;
                if (!best.isEmpty() && !best.equals(code)) return ""; // conflicting hints are not evidence
                best = code;
            }
        }
        return best;
    }

    /** A text message came. */
    static void sms(Context c, String text, String sender) {
        Context app = c.getApplicationContext();
        String code = find(app, text, List.of());
        if (!code.isEmpty()) arrived(app, code, text, "sms", "Text message", sender);
    }

    /** Copies the code and sends it on; false when its sender is one to leave alone. */
    static boolean arrived(Context c, String code, String text, String pkg, String name, String sender) {
        return arrived(c,code,text,pkg,name,sender,"");
    }

    static boolean arrived(Context c, String code, String text, String pkg, String name, String sender, String legacySender) {
        Context app = c.getApplicationContext();
        if (Codes.isIgnored(Codes.ignored(app), pkg, sender, legacySender)) return false;
        synchronized (CodeSender.class) {
            // The same code again: the SMS and its notification, or an updated notification.
            if (code.equals(lastCode) && System.currentTimeMillis() - lastAt < 120_000) return true;
            lastCode = code;
            lastAt = System.currentTimeMillis();
        }
        if (ClipClient.copyCodesHere(app)) Codes.here(app, code, pkg, name, sender); // first, and also when the hub can't be reached
        if (!ClipClient.signedIn(app) || !ClipClient.on(app) || !ClipClient.sendCodes(app)) return true;
        Ui.URGENT.execute(() -> {
            for (long wait : RETRY_MS) {
                try {
                    if (wait > 0) Thread.sleep(wait);
                    // An exclusion added after an interrupted send must stop retries too.
                    if (Codes.isIgnored(Codes.ignored(app), pkg, sender, legacySender)) return;
                    ClipClient.of(app).sendCode(text, code);
                    return;
                } catch (ClipClient.SignedOut e) {
                    return;
                } catch (InterruptedException e) {
                    return;
                } catch (Exception e) {
                    Log.w(ClipService.TAG, "sending a code: " + e);
                }
            }
        });
        return true;
    }
}
