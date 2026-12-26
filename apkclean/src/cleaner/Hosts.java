package cleaner;

import java.nio.charset.StandardCharsets;
import java.util.function.Consumer;
import java.util.function.Predicate;

/** Finds and changes names of servers in texts and in files. */
final class Hosts {
    private Hosts() {}

    private static boolean part(int c) {
        return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.';
    }

    private static boolean letter(int c) { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'; }

    /** Hands on every word of the text that could be a server's name. */
    static void each(String s, Consumer<String> to) {
        int n = s.length();
        if (n < 4 || s.indexOf('.') < 0) return;
        for (int i = 0; i < n; ) {
            if (!part(s.charAt(i))) { i++; continue; }
            int j = i;
            while (j < n && part(s.charAt(j))) j++;
            int from = i, end = j;
            while (from < end && s.charAt(from) == '.') from++;
            while (end > from && s.charAt(end - 1) == '.') end--;
            int dot = s.indexOf('.', from);
            if (dot > 0 && dot < end && end - from <= 253 && !mail(s, i)) to.accept(s.substring(from, end));
            i = j;
        }
    }

    /** somebody@example.com isn't a server, but https://key@example.com is one. */
    private static boolean mail(String s, int i) {
        return i > 0 && s.charAt(i - 1) == '@' && s.lastIndexOf("://", i) < 0;
    }

    /** Puts .invalid behind each such name: by the internet's own rules (RFC 6761), no server can ever have that ending. */
    static String cut(String s, Predicate<String> which) {
        int n = s.length();
        if (n < 4 || s.indexOf('.') < 0) return s;
        StringBuilder b = null;
        int done = 0;
        for (int i = 0; i < n; ) {
            if (!part(s.charAt(i))) { i++; continue; }
            int j = i;
            while (j < n && part(s.charAt(j))) j++;
            int end = j;
            while (end > i && s.charAt(end - 1) == '.') end--; // the end of a sentence
            int from = i;
            while (from < end && s.charAt(from) == '.') from++; // ".example.com", put behind something later
            if (end - from >= 4 && !mail(s, i) && which.test(s.substring(from, end))) {
                if (b == null) b = new StringBuilder(n + 16);
                b.append(s, done, end).append(".invalid");
                done = end;
            }
            i = j;
        }
        return b == null ? s : b.append(s, done, n).toString();
    }

    /** The server of a web address, or "". */
    static String ofAddress(String s) {
        int i = s.indexOf("://");
        if (i < 2 || i > 6) return "";
        String scheme = s.substring(0, i);
        if (!(scheme.equals("https") || scheme.equals("http") || scheme.equals("wss") || scheme.equals("ws"))) return "";
        int j = i += 3;
        while (j < s.length() && part(s.charAt(j))) j++;
        if (j < s.length() && s.charAt(j) == '@') { i = ++j; while (j < s.length() && part(s.charAt(j))) j++; }
        String h = s.substring(i, j);
        int dot = h.lastIndexOf('.');
        if (dot <= 0 || dot == h.length() - 1 || h.length() > 253 || !letter(h.charAt(dot + 1))) return "";
        return h.toLowerCase();
    }

    interface Found { boolean at(String host); }

    /**
     * Looks through a file for servers' names. Where f says so, the last letter of the name becomes a 0:
     * the file keeps its length, which programs and scripts need, and no server's name can end that way.
     */
    static int inFile(byte[] b, Found f) {
        int n = b.length, count = 0;
        for (int i = 1; i < n - 2; i++) {
            if (b[i] != '.' || !letter(b[i + 1])) continue;
            int s = i, e = i;
            while (s > 0 && i - s < 200 && part(b[s - 1])) s--;
            while (e < n && e - i < 200 && part(b[e])) e++;
            int next = e;
            while (e > i && b[e - 1] == '.') e--;
            while (s < i && b[s] == '.') s++;
            if (e - s >= 6 && s < i && letter(b[e - 1])) {
                String host = new String(b, s, e - s, StandardCharsets.US_ASCII);
                if (f.at(host)) { b[e - 1] = '0'; count++; }
            }
            i = Math.max(i, next - 1);
        }
        return count;
    }
}
