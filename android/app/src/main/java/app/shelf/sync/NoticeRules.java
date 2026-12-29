package app.shelf.sync;

import java.util.Locale;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Per-package rules. A blank channel or text means any channel or text. */
final class NoticeRules {
    static boolean matches(String target, String channel, String phrase,
                           String source, String actualChannel, String text) {
        return !target.isEmpty() && target.equals(source)
                && (channel.isEmpty() || channel.equals(actualChannel))
                && (phrase.isEmpty() || text.toLowerCase(Locale.ROOT).contains(phrase.toLowerCase(Locale.ROOT)));
    }

    // Only parse the requested package op. Never overwrite a UID-wide policy.
    private static final Pattern MODE = Pattern.compile("(?m)^\\s*TOAST_WINDOW: (allow|ignore|deny|default|foreground)\\b");
    static String mode(String output) {
        if (output.contains("Uid mode:")) return null;
        Matcher m = MODE.matcher(output);
        if (m.find()) return m.group(1);
        if (!output.trim().startsWith("No operations.")) return null;
        if (!output.contains("Default mode:")) return "default";
        return modeForDefault(output);
    }

    private static String modeForDefault(String output) {
        for (String value : new String[]{"allow", "default", "ignore", "deny", "foreground"}) {
            if (output.trim().endsWith("Default mode: " + value)) return value;
        }
        return null;
    }
}
