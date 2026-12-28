package app.shelf.sync;

import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Finds one notification's text in what "dumpsys notification --noredact" says, for the codes that
 * Android hides from apps. Only Shizuku can ask for it.
 */
final class NotificationDump {
    private NotificationDump() {}

    private static final Pattern EXTRA = Pattern.compile("^\\s+(android\\.[A-Za-z.]+|[A-Za-z][\\w.]*)=");

    /** The notification with this key, or null when it isn't there. */
    static CodeListener.Message find(String dump, String key) {
        String[] lines = dump.split("\n");
        for (int i = 0; i < lines.length; i++) {
            if (!lines[i].contains("NotificationRecord(") || !lines[i].contains(key) && !(i + 6 < lines.length && has(lines, i + 1, i + 7, "key=" + key))) continue;
            int end = i + 1;
            while (end < lines.length && !lines[end].contains("NotificationRecord(")) end++;
            String title = extra(lines, i, end, "android.title"), text = extra(lines, i, end, "android.text"), big = extra(lines, i, end, "android.bigText");
            StringBuilder b = new StringBuilder();
            for (String s : new String[]{CodeListener.words(title) ? title : "", big, text}) {
                if (s.isEmpty() || b.indexOf(s) >= 0) continue;
                if (b.length() > 0) b.append('\n');
                b.append(s);
            }
            if (b.length() == 0) continue;
            CodeListener.Message m = new CodeListener.Message();
            m.sender = title;
            m.text = b.length() > 4000 ? b.substring(0, 4000) : b.toString();
            return m;
        }
        return null;
    }

    private static boolean has(String[] lines, int from, int to, String s) {
        for (int i = from; i < to; i++) {
            if (lines[i].contains("NotificationRecord(")) return false;
            if (lines[i].contains(s)) return true;
        }
        return false;
    }

    /** android.text=String (Your code is 482913): what's in the brackets, which can go over several lines. */
    private static String extra(String[] lines, int from, int to, String name) {
        for (int i = from; i < to; i++) {
            String l = lines[i].trim();
            if (!l.startsWith(name + "=")) continue;
            int open = l.indexOf('(');
            if (open < 0) return "";
            StringBuilder b = new StringBuilder(l.substring(open + 1));
            for (int k = i + 1; k < to && !EXTRA.matcher(lines[k]).find() && !lines[k].trim().equals("}"); k++) b.append('\n').append(lines[k]);
            String s = b.toString().trim();
            Matcher end = Pattern.compile("\\)\\s*$").matcher(s);
            return end.find() ? s.substring(0, end.start()) : s;
        }
        return "";
    }
}
