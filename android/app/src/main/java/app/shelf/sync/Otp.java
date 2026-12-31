package app.shelf.sync;

import java.io.BufferedReader;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.regex.Pattern;

/**
 * Finds the one-time code in a message: a text message, a notification, an email's subject and first
 * lines. RaidPilot has the same thing in Go (hub/otp.go in elremeithi/s71-hub), with the same words
 * (otp_words.txt) and tested with the same messages (otp_cases.json), so change them together.
 *
 * <p>Every number and letter-and-digit word that could be a code gets points for how it looks, for how
 * close it stands to a word that means "code", and for what surrounds it; and loses points for being a
 * price, a card, an order, a phone number, a year. The best one counts, if it has enough.
 */
final class Otp {
    // ---------- the words ----------

    private static final class Phrase {
        int[] p;
        boolean start, end; // a word has to start, or end, there
    }

    /** One of the lists, by the first letter of the phrases. */
    private static final class Words {
        final Map<Integer, List<Phrase>> by = new HashMap<>();

        Words(String list) {
            for (String w : list.split("\\|")) {
                w = w.trim();
                int from = 0, to = w.length();
                while (from < to && w.charAt(from) == '*') from++;
                while (to > from && w.charAt(to - 1) == '*') to--;
                int[] r = fold(w.substring(from, to));
                if (r.length == 0) continue;
                boolean free = noSpaces(r[0]) || r[0] >= 0x590 && r[0] < 0x700 && r.length > 3; // the Arabic and Hebrew "the", "and", "for" are part of the word
                Phrase p = new Phrase();
                p.p = r;
                p.start = !free && !w.startsWith("*") && letter(r[0]);
                p.end = !noSpaces(r[r.length - 1]) && !w.endsWith("*") && letter(r[r.length - 1]);
                by.computeIfAbsent(r[0], k -> new ArrayList<>()).add(p);
            }
        }

        /** How long the longest phrase of the list is that stands at i, 0 for none. */
        int at(int[] t, int i) {
            List<Phrase> l = by.get(t[i]);
            if (l == null) return 0;
            int best = 0;
            for (Phrase p : l) {
                int n = p.p.length;
                if (n <= best || i + n > t.length || p.start && i > 0 && wordy(t[i - 1]) || p.end && i + n < t.length && wordy(t[i + n])) continue;
                boolean same = true;
                for (int k = 1; k < n && same; k++) same = t[i + k] == p.p[k];
                if (same) best = n;
            }
            return best;
        }
    }

    private static final class Lists {
        final Words strong, weak, other, around, use, to, not, fill, unit, promo, prize, caps;

        Lists() {
            Map<String, StringBuilder> all = new HashMap<>();
            try (InputStream in = Otp.class.getResourceAsStream("/app/shelf/sync/otp_words.txt");
                 BufferedReader r = new BufferedReader(new InputStreamReader(in, StandardCharsets.UTF_8))) {
                StringBuilder b = null;
                for (String line; (line = r.readLine()) != null; ) {
                    line = line.trim();
                    if (line.isEmpty() || line.charAt(0) == '#') continue;
                    if (line.charAt(0) == '[') all.put(line.substring(1, line.length() - 1), b = new StringBuilder());
                    else if (b != null) b.append(line).append('|');
                }
            } catch (Exception e) {
                throw new IllegalStateException("otp_words.txt", e);
            }
            strong = of(all, "strong"); weak = of(all, "weak"); other = of(all, "other"); around = of(all, "around");
            use = of(all, "use"); to = of(all, "to"); not = of(all, "not"); fill = of(all, "fill");
            unit = of(all, "unit"); promo = of(all, "promo"); prize = of(all, "prize"); caps = of(all, "caps");
        }

        private static Words of(Map<String, StringBuilder> all, String name) { return new Words(all.get(name).toString()); }
    }

    private static Lists lists;

    private static synchronized Lists lists() { return lists == null ? lists = new Lists() : lists; }

    // ---------- the text, made even ----------

    private static final Map<Integer, Integer> FOLD = new HashMap<>();
    static {
        for (String p : new String[]{
                "aàáâãäåāăąạảấầẩẫậắằẳẵặ", "cçćčĉċ", "dďđ", "eèéêëēĕėęěẹẻẽếềểễệəɛ", "gĝğġģ", "hĥħ", "iìíîïĩīĭįıịỉ", "jĵ", "kķ", "lĺļľł",
                "nñńņň", "oòóôõöøōŏőọỏốồổỗộớờởỡợơ", "rŕŗř", "sśŝşšș", "tţťț", "uùúûüũūŭůűųụủứừửữựư", "wŵ", "yýÿŷỳỵỷỹ", "zźżž",
                "αά", "εέ", "ηή", "ιίϊΐ", "οό", "υύϋΰ", "ωώ", "σς", "её", "иїі", "гґ", "уў",
                "اآأإٱ", "يىیئ", "هةہۃ", "كک", "وؤ"}) {
            for (int i = 1; i < p.length(); i++) FOLD.put((int) p.charAt(i), (int) p.charAt(0));
        }
    }

    /** One form of a letter: digits of other scripts become 0-9, wide forms the usual ones; -1 for what can't be seen. */
    private static int even(int c) {
        if (c < 0x80) return c == '\t' ? ' ' : c == '\r' ? -1 : c;
        if (c == 0xa0 || c >= 0x2000 && c <= 0x200a || c == 0x202f || c == 0x205f || c == 0x3000) return ' ';
        if (c == 0x2028 || c == 0x2029 || c == 0x85) return '\n';
        if (c == 0xad || c >= 0x200b && c <= 0x200f || c >= 0x202a && c <= 0x202e || c >= 0x2060 && c <= 0x206f || c == 0xfeff || c == 0x34f || c == 0x61c || c == 0x180e
                || c >= 0xfe00 && c <= 0xfe0f || c >= 0x300 && c <= 0x36f || c >= 0x64b && c <= 0x65f || c == 0x670 || c == 0x640 || c == 0x20e3) return -1;
        if (c == 0xff0c) return 0x3001; // a wide comma isn't part of a number
        if (c >= 0xff01 && c <= 0xff5e) return c - 0xfee0;
        if (c >= 0x660 && c <= 0x669) return c - 0x660 + '0';
        if (c >= 0x6f0 && c <= 0x6f9) return c - 0x6f0 + '0';
        if (c >= 0x966 && c <= 0xd6f && (c - 0x966) % 0x80 < 10) return (c - 0x966) % 0x80 + '0'; // Devanagari to Malayalam
        if (c >= 0xe50 && c <= 0xe59) return c - 0xe50 + '0';
        if (c >= 0x1d7ce && c <= 0x1d7ff) return (c - 0x1d7ce) % 10 + '0';
        if (c >= 0x2010 && c <= 0x2015 || c == 0x2212) return '-';
        if (c == 0x2018 || c == 0x2019 || c == 0x2bc || c == 0xb4) return '\'';
        if (c > 0xffff || c >= 0xd800 && c < 0xe000) return 0x25a1;
        return c;
    }

    private static int lower(int c) {
        if (c >= 'A' && c <= 'Z') return c + 32;
        if (c < 0xc0) return c;
        if (c <= 0xde && c != 0xd7) c += 32;
        else if (c == 0x130) return 'i';
        else if (c == 0x178) return 'y';
        else if (c >= 0x139 && c <= 0x148 || c >= 0x179 && c <= 0x17e) { if (c % 2 == 1) c++; }
        else if (c >= 0x100 && c <= 0x177 || c >= 0x1ea0 && c <= 0x1ef9 || c >= 0x218 && c <= 0x21b) c |= 1;
        else if (c == 0x18f) return 'e';
        else if (c >= 0x391 && c <= 0x3ab) c += 32;
        else if (c == 0x386) return 0x3b1;
        else if (c >= 0x388 && c <= 0x38a) c += 37;
        else if (c == 0x38c) return 0x3bf;
        else if (c == 0x38e) return 0x3c5;
        else if (c == 0x38f) return 0x3c9;
        else if (c >= 0x410 && c <= 0x42f) c += 32;
        else if (c >= 0x400 && c <= 0x40f) c += 80;
        else if (c == 0x490) c++;
        Integer f = FOLD.get(c);
        return f == null ? c : f;
    }

    private static int[] evenAll(String s) {
        int[] out = new int[s.length()];
        int n = 0;
        for (int i = 0; i < s.length(); ) {
            int c = s.codePointAt(i);
            i += Character.charCount(c);
            c = even(c);
            if (c >= 0) out[n++] = c;
        }
        return java.util.Arrays.copyOf(out, n);
    }

    private static int[] fold(String s) {
        int[] out = evenAll(s);
        for (int i = 0; i < out.length; i++) out[i] = lower(out[i]);
        return out;
    }

    private static boolean digit(int c) { return c >= '0' && c <= '9'; }

    private static boolean latin(int c) { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'; }

    /** Letters of alphabets that put spaces between words. */
    private static boolean letter(int c) {
        return latin(c) || c >= 0xc0 && c <= 0x24f && c != 0xd7 && c != 0xf7 || c >= 0x250 && c <= 0x2af || c >= 0x370 && c <= 0x52f || c >= 0x5d0 && c <= 0x5ea
                || c >= 0x620 && c <= 0x6d3 || c >= 0x900 && c <= 0xdff && !(c >= 0x964 && c <= 0x965) || c >= 0x1ea0 && c <= 0x1eff;
    }

    private static boolean wordy(int c) { return letter(c) || digit(c); }

    /** Thai, Chinese, Japanese and Korean, where a word can stand against the next. */
    private static boolean noSpaces(int c) {
        return c >= 0xe00 && c <= 0xe7f || c >= 0x3040 && c <= 0x30ff || c >= 0x3400 && c <= 0x9fff || c >= 0xac00 && c <= 0xd7a3;
    }

    /** Letters that a code can't stand against ("4521st", "x1234"). */
    private static boolean tight(int c) {
        return latin(c) || c >= 0xc0 && c <= 0x24f && c != 0xd7 && c != 0xf7 || c >= 0x370 && c <= 0x52f || c >= 0x900 && c <= 0xdff && c != 0x964 && c != 0x965;
    }

    private static boolean space(int c) { return c == ' ' || c == '\n'; }

    private static boolean code(int c) { return latin(c) || digit(c); }

    // ---------- what could be a code ----------

    private static final class Candidate {
        int from, to;
        String code;
        double points;
        char kind; // 'd' digits, 'a' letters and digits, 'l' letters
        boolean hash, small; // #123456; has small letters in it

        Candidate(int from, int to, String code, double points, char kind) { this.from = from; this.to = to; this.code = code; this.points = points; this.kind = kind; }
    }

    private final int[] t, low;
    private final boolean[] skip; // links

    private Otp(int[] raw) {
        t = raw;
        low = new int[raw.length];
        skip = new boolean[raw.length];
        for (int i = 0; i < raw.length; i++) low[i] = lower(raw[i]);
    }

    private int c(int i) { return i < 0 || i >= t.length ? ' ' : t[i]; }

    private String text(int from, int to) { return new String(t, from, to - from); }

    private String lowText(int from, int to) { return new String(low, from, to - from); }

    /** Marks web and email addresses: numbers in them aren't codes. */
    private void links() {
        int n = t.length;
        for (int i = 0; i < n; ) {
            if (space(t[i])) { i++; continue; }
            int j = i;
            boolean link = false;
            for (; j < n && !space(t[j]); j++) {
                int c = t[j];
                if (c == '/' && c(j + 1) == '/' && c(j - 1) == ':' || c == '@' && j > i && wordy(c(j - 1)) && wordy(c(j + 1))) link = true;
                if (c == '.' && j > i && wordy(c(j - 1)) && j + 1 < n && low[j + 1] >= 'a' && low[j + 1] <= 'z') { // example.com/123456
                    for (int k = j; k < n && !space(t[k]); k++) if (t[k] == '/' || t[k] == '?') link = true;
                }
            }
            if (link) for (int k = i; k < j; k++) skip[k] = true;
            i = j;
        }
    }

    private void add(List<Candidate> out, int from, int to, String code, double points) {
        if (!edge(from, to)) return;
        Candidate c = new Candidate(from, to, code, points, 'd');
        c.hash = c(from - 1) == '#';
        out.add(c);
    }

    /** The numbers first, then words of letters and digits. */
    private List<Candidate> candidates() {
        List<Candidate> out = new ArrayList<>();
        int n = t.length;
        for (int i = 0; i < n; ) {
            if (!digit(t[i]) || skip[i]) { i++; continue; }
            // groups of digits with one space, line or point between them: {from, to, what's before it}
            List<int[]> gs = new ArrayList<>();
            int j = i, sep = 0;
            while (j < n && digit(t[j])) {
                int k = j;
                while (k < n && digit(t[k])) k++;
                gs.add(new int[]{j, k, sep});
                j = k;
                if (k + 1 < n && (t[k] == ' ' || t[k] == '-' || t[k] == '.' || t[k] == ',' || t[k] == ':' && !digit(c(k + 4)) || t[k] == '/') && digit(t[k + 1])) {
                    sep = t[k];
                    j = k + 1;
                    continue;
                }
                break;
            }
            int len = gs.size(), end = gs.get(len - 1)[1], total = 0;
            boolean ones = true, twos = true, spaced = true, even = true;
            for (int g = 0; g < len; g++) {
                int[] a = gs.get(g);
                total += a[1] - a[0];
                ones &= a[1] - a[0] == 1;
                twos &= a[1] - a[0] == 2;
                spaced &= g == 0 || a[2] == ' ';
                if (g > 0) even &= a[2] == gs.get(1)[2] && (a[2] == ' ' || a[2] == '-'); // the same thing between all of them
            }
            boolean plus = c(i - 1) == '+' || c(i - 1) == '(' && c(i - 2) == '+';
            int s0 = size(gs, 0), s1 = len > 1 ? size(gs, 1) : 0;
            if (plus || !even && total > 8 && !spaced) {
                // a phone number, a date, a sum
            } else if (len == 1) {
                double p = shape(s0);
                if (p > 0) add(out, i, end, text(i, end), p);
            } else if (len == 2 && even && s0 == 3 && s1 == 3) {
                add(out, i, end, join(gs), 2.5);
            } else if (len == 2 && even && s0 == 4 && s1 == 4) {
                add(out, i, end, join(gs), 1);
            } else if (len >= 4 && len <= 8 && even && ones) {
                add(out, i, end, join(gs), 2);
            } else if ((len == 3 || len == 4) && even && twos) {
                add(out, i, end, join(gs), 1);
            } else if (spaced && (total < 9 || len == 2 && t[i] != '0')) { // numbers that happen to stand beside each other
                for (int g = 0; g < len; g++) {
                    int[] a = gs.get(g);
                    double p = shape(size(gs, g));
                    if (p > 0) add(out, a[0], a[1], text(a[0], a[1]), p);
                }
            } else {
                // one by itself beside a date, a price or a time: "12/05 482913", "6182 400.00 AZN"
                for (int g = 0; g < len; g++) {
                    int[] a = gs.get(g);
                    boolean last = g == len - 1;
                    double p = shape(size(gs, g));
                    if (p > 0 && !even && !spaced && (g == 0 || a[2] == ' ') && (last || gs.get(g + 1)[2] == ' ') && (size(gs, g) == 6 || g == 0 || last)) add(out, a[0], a[1], text(a[0], a[1]), p);
                }
            }
            i = Math.max(end, i + 1);
        }
        for (int i = 0; i < n; ) { // words
            if (!code(t[i]) || skip[i]) { i++; continue; }
            int j = i;
            while (j < n && (code(t[j]) || t[j] == '-' && j + 1 < n && code(t[j + 1]) && code(t[j - 1]))) j++;
            Candidate c = word(i, j);
            if (c != null) out.add(c);
            i = j;
        }
        return out;
    }

    private static int size(List<int[]> gs, int g) { return gs.get(g)[1] - gs.get(g)[0]; }

    private String join(List<int[]> gs) {
        StringBuilder b = new StringBuilder();
        for (int[] a : gs) b.append(text(a[0], a[1]));
        return b.toString();
    }

    private static double shape(int n) { return n == 6 ? 3 : n == 5 || n == 7 || n == 8 ? 1.5 : n == 4 ? 1 : 0; }

    /** Whether a number stands by itself, and isn't part of a longer one, a price, a date or a time. */
    private boolean edge(int from, int to) {
        int b = c(from - 1), b2 = c(from - 2), a = c(to), a2 = c(to + 1);
        if (tight(b) || digit(b) || tight(a) || digit(a)) return false;
        if ((b == '.' || b == ',' || b == '/' || b == '-') && digit(b2) || b == ':' && digit(b2) && (to - from < 5 || c(from - 4) == '.' || digit(c(from - 4)))) return false;
        if (b == ' ' && b2 == '-' && c(from - 3) == ' ' && number(from - 4) || a == ' ' && a2 == '-' && c(to + 2) == ' ' && digit(c(to + 3))) return false; // 1234 - 5678 - 9012
        if (b == '/' || b == '+' || b == '=' && tight(b2) && skip[Math.max(from - 2, 0)] || b == '_' && a != '_') return false;
        if ((b == '*' || b == 0x2022 || b == 0xb7) && (a != b || b2 == b)) return false; // **1234 is the end of a card, *1234* is bold
        if (b == '-' && tight(b2)) { // A-1234, but code-1234
            int k = from - 2;
            while (k >= 0 && tight(t[k])) k--;
            return from - 2 - k > 3;
        }
        if ((a == '.' || a == ',' || a == ':' || a == '/' || a == '-') && digit(a2)) return false;
        return !(a == '%' || a == ' ' && a2 == '%' && !tight(c(to + 2)) || a == 0xb0 || a == '*' && b != '*' || a == '/' && !space(a2) || a == '+');
    }

    /** The word that ends at i is a number, not XX1234. */
    private boolean number(int i) {
        if (!digit(c(i))) return false;
        while (i >= 0 && digit(t[i])) i--;
        return !tight(c(i)) && c(i) != '*';
    }

    /** G-123456, ABC-123, 8F3K2Q, R4HKD; null when it isn't one. */
    private Candidate word(int from, int to) {
        int b = c(from - 1), a = c(to);
        if (tight(b) || tight(a) || b == '@' || b == '/' || b == '&' || b == '_' || b == '.' && wordy(c(from - 2)) || a == '@' || a == '_' || a == '/' && !space(c(to + 1)) || a == '='
                || (a == '.' || a == ':' || a == ',') && wordy(c(to + 1)) || b == '-' || a == '-' || (b == '.' || b == ',') && digit(c(from - 2))) return null;
        boolean masked = false, plain = false; // XXX-XXX, 4xx26
        for (int i = from; i < to; i++) {
            masked |= i + 1 < to && low[i] == 'x' && low[i + 1] == 'x';
            plain |= tight(t[i]) && low[i] != 'x';
        }
        if (masked && !plain) return null;
        int upper = 0, small = 0, digits = 0, dashes = 0, last = from;
        List<Integer> parts = new ArrayList<>();
        for (int i = from; i < to; i++) {
            int r = t[i];
            if (r == '-') {
                dashes++;
                parts.add(i - last);
                last = i + 1;
            } else if (digit(r)) digits++;
            else if (r >= 'a') small++;
            else upper++;
        }
        parts.add(to - last);
        int n = to - from - dashes;
        String s = text(from, to);
        if (digits == 0) {
            if (small > 0 || n < 5 || dashes == 0 && n > 8) return null;
            if (dashes > 1 || dashes == 1 && (!parts.get(0).equals(parts.get(1)) || parts.get(0) < 3)) return null;
            return new Candidate(from, to, s, 0, 'l');
        }
        if (upper + small == 0) return null; // a number: above
        if (dashes == 1 && small == 0 && digits == parts.get(1) && parts.get(0) <= 3 && digits >= 4 && digits <= 8 && upper == parts.get(0)) {
            return new Candidate(from, to, s.substring(parts.get(0) + 1), 4, 'd'); // G-123456, FB-12345: the number is what's typed
        }
        if (n < 4 || n > 10 || dashes > 2 || upper > 0 && small > 0 && dashes > 0) return null;
        if (n == digits + 1 && dashes == 0 && n < 6) return null; // 24H, 5000K
        Candidate c = new Candidate(from, to, s, small > 0 ? 0 : 1, 'a');
        c.small = small > 0;
        return c;
    }

    // ---------- how likely each is ----------

    private static final double ENOUGH = 6;

    private static final class Noun {
        final int from, to;
        final boolean strong;

        Noun(int from, int to, boolean strong) { this.from = from; this.to = to; this.strong = strong; }
    }

    /** The one-time code in text, or "" when there is none. extra are more words that mean "code". */
    static String detect(String text, List<String> extra) {
        if (text == null || text.length() > 16 << 10) return "";
        int[] raw = evenAll(text);
        if (raw.length < 4 || raw.length > 4000) return "";
        Otp x = new Otp(raw);
        for (int i = 1; i + 2 < raw.length; i++) { // 482913,5分钟: the comma isn't part of a number
            if (raw[i] == ',' && digit(raw[i - 1]) && digit(raw[i + 1])) {
                int j = i + 1;
                while (j < raw.length && digit(raw[j])) j++;
                if (j < raw.length && j - i < 4 && noSpaces(raw[j]) && raw[j] != 0x5143 && raw[j] != 0xc6d0 && raw[j] != 0x5186) raw[i] = x.low[i] = 0x3001; // but 1,234元
            }
        }
        x.links();
        List<Candidate> cs = x.candidates();
        return cs.isEmpty() ? "" : x.best(cs, extra);
    }

    /** Check copy-action hints against complete candidate tokens, not substrings of identifiers.
     * This deliberately does not require a code noun: explicit copy actions can help in short messages.
     */
    static boolean hintCandidate(String text, String hinted) {
        if (text == null || hinted == null || hinted.isEmpty() || text.length() > 16 << 10) return false;
        int[] raw = evenAll(text);
        if (raw.length < 4 || raw.length > 4000) return false;
        Otp x = new Otp(raw);
        x.links();
        for (Candidate candidate : x.candidates()) {
            if (!candidate.code.replace("-", "").equals(hinted)) continue;
            // Underscores can wrap Markdown codes, but cannot connect the code to an identifier.
            int before = x.c(candidate.from - 1), after = x.c(candidate.to);
            if (before == '_' && wordy(x.c(candidate.from - 2)) || after == '_' && wordy(x.c(candidate.to + 1))) continue;
            // A plain alphanumeric user identifier must not become an OTP because a button copied it.
            if (hinted.matches("(?i)(user(?:name|id)?|account|member|customer|client|login|uid|profile)[0-9]{1,}")) continue;
            // Numeric identifiers may also be written with a space or colon (Username: 123456).
            if (x.identityLabel(candidate.from)) continue;
            return true;
        }
        return false;
    }

    private String best(List<Candidate> cs, List<String> extra) {
        Lists l = lists();
        Words more = null;
        if (extra != null && !extra.isEmpty()) {
            StringBuilder b = new StringBuilder();
            for (String e : extra) if (e != null) b.append(e.replace("*", "")).append('|');
            more = new Words(b.toString());
        }
        // where words for "code" are, the sentences, and the words
        List<Noun> nouns = new ArrayList<>();
        int around = 0, sn = 0, wn = 0, aroundTo = 0, nounTo = 0, len = t.length;
        boolean promo = false, prize = false;
        int[] sentence = new int[len + 1], words = new int[len + 1];
        for (int i = 0; i < len; i++) {
            int c = low[i];
            sentence[i] = sn;
            if (noSpaces(c)) wn++; // about right: a sign or two is a word
            else if (wordy(c) && (i == 0 || !wordy(low[i - 1]))) wn += 2;
            words[i] = wn;
            if (c == '\n' || c == '!' || c == '?' || c == ';' || c == 0x3002 || c == 0x964 || c == 0x61f) sn++;
            else if (c == '.' && space(c(i + 1)) && !(i > 2 && (low[i - 1] == 'o' && low[i - 2] == 'n' || low[i - 1] == 's' && low[i - 2] == 'r' || low[i - 1] == 'f' && low[i - 2] == 'e' && low[i - 3] == 'r'))) sn++;
            if (skip[i]) continue;
            if (i >= nounTo) {
                int n = l.strong.at(low, i);
                boolean strong = true;
                if (more != null) n = Math.max(n, more.at(low, i));
                int o = l.other.at(low, i);
                if (o > n) {
                    nounTo = i + o;
                    n = 0;
                } else if (n == 0) {
                    n = l.weak.at(low, i);
                    strong = false;
                }
                if (n > 0) {
                    nouns.add(new Noun(i, i + n, strong));
                    nounTo = i + n;
                }
            }
            if (i >= aroundTo) {
                int n = l.around.at(low, i);
                if (n > 0) {
                    around++;
                    aroundTo = i + n;
                }
            }
            promo = promo || l.promo.at(low, i) > 0;
            prize = prize || l.prize.at(low, i) > 0;
        }
        sentence[len] = sn;
        words[len] = wn;
        double support = Math.min(around, 2);

        String best = "";
        double points = 0;
        for (Candidate c : cs) {
            if (identityLabel(c.from)) continue;
            double p = c.points + support, near = 0; // near: the nearest word for "code"
            boolean direct = false, touch = false, said = says(c.from);
            for (Noun n : nouns) {
                double v;
                if (n.to <= c.from && sentence[n.from] == sentence[c.from]) { // code … 123456
                    int gap = (words[Math.max(c.from - 1, 0)] - words[Math.max(n.to - 1, 0)]) / 2;
                    v = n.strong ? 4 : 3;
                    if (gap <= 3) v = n.strong ? 6 : gap == 0 || said ? 4.5 : 4;
                    else if (gap > 12) v--;
                    if (said) v += gap > 3 ? n.strong ? 1.5 : 2 : 1;
                    touch |= gap == 0;
                    direct |= n.strong && (gap <= 1 || said && gap <= 12) || !n.strong && gap <= 3 && said && around > 0;
                } else if (n.from >= c.to && sentence[n.from] == sentence[c.to - 1]) { // 123456 is your code
                    int gap = (words[Math.max(n.from - 1, 0)] - words[c.to - 1]) / 2;
                    boolean is = next(c.to, "is ") || next(c.to, "- ") || next(c.to, ": ") || next(c.to, "as ");
                    v = n.strong ? 4 : 2;
                    if (gap <= 6) v = (n.strong ? 5.5 : 4.5) + (is ? 1 : 0);
                    direct |= is && gap <= 6 && (n.strong || c.kind == 'a' && next(c.to, "is your "));
                } else {
                    v = n.strong ? 2.5 : 1;
                    int d = sentence[c.from] - sentence[n.from];
                    if (d >= 1 && d <= 3 && alone(c.from, c.to)) { // a line of its own under it
                        v = n.strong ? 5 : 4;
                        direct |= n.strong;
                    } else if (d >= -2 && d < 0 && alone(c.from, c.to)) v = n.strong ? 4.5 : 3.5;
                }
                near = Math.max(near, v);
            }
            if (before(l.use, c.from) && after(l.to, c.to) && around > 0) near = Math.max(near, 5); // use 123456 to verify
            if (c.hash && site(c.from - 1)) { // @example.com #123456: how texts tell a browser which site the code is for
                near = Math.max(near, 6);
                p += 3;
            }
            if (near == 0) continue;
            p += near;
            for (Candidate o : cs) { // said twice
                if (o.from != c.from && o.code.equals(c.code) && c.kind == 'd') { p++; break; }
            }
            boolean named = false, strong = false; // a word for "code" is in the same sentence
            for (Noun n : nouns) {
                if (sentence[n.from] != sentence[c.from]) continue;
                named = true;
                strong |= n.strong;
            }
            p += against(c, l, named, strong, touch);
            if (prize && near < 6) p -= 4; // "quoting claim code 1234"
            if (c.kind != 'd') {
                if (promo) p -= 4;
                boolean your = next(c.to, "is your ");
                if (!direct || c.small && !said && !your || c.kind == 'l' && (!said && !your && (!touch || around == 0) || l.caps.at(low, c.from) == c.to - c.from || loud(c))) continue;
            }
            if (p >= ENOUGH && p > points) {
                best = c.code;
                points = p;
            }
        }
        return best;
    }

    /** Steps over spaces and signs before i, and says where the word there starts and ends; null when there is none. */
    private int[] back(int i) {
        int to = i;
        while (to > 0 && !wordy(low[to - 1]) && !noSpaces(low[to - 1]) && low[to - 1] != '\n') to--;
        if (to == 0 || low[to - 1] == '\n') return null;
        if (noSpaces(low[to - 1])) return new int[]{to - 1, to};
        int from = to;
        while (from > 0 && (wordy(low[from - 1]) || (low[from - 1] == '/' || low[from - 1] == '\'' || low[from - 1] == '-') && from > 1 && wordy(low[from - 2]))) from--;
        return new int[]{from, to};
    }

    /** A number explicitly identified as a username (not a code), even in verification notices. */
    private boolean identityLabel(int from) {
        int[] label = back(from);
        if (label == null) return false;
        String word = lowText(label[0], label[1]);
        if (!Set.of("user", "username", "userid", "uid").contains(word)) return false;
        for (int i = label[1]; i < from; i++) if (low[i] != ' ' && low[i] != ':' && low[i] != '=' && low[i] != '_') return false;
        return true;
    }

    /** Right before it stands "is" or a colon. */
    private boolean says(int from) {
        for (int i = from - 1; i >= 0; i--) {
            int c = low[i];
            if (c == ':' || c == '=' || c == '-' || c == 0x3010 || c == '[') return true;
            if (wordy(c) || noSpaces(c) || c == '\n') break;
        }
        int[] w = back(from);
        return w != null && IS.contains(lowText(w[0], w[1]));
    }

    private static final Set<String> IS = Set.of("is", "are", "es", "est", "ist", "lautet", "e", "هو", "هي", "adalah", "ialah", "la", "on", "ar", "er", "je", "to", "jest", "su", "ni", "है", "হল", "হলো", "是", "为", "為", "は", "는", "은", "คือ");

    private boolean next(int to, String s) {
        int i = to;
        while (i < low.length && (low[i] == ' ' || low[i] == '*' || low[i] == ')' || low[i] == ']' || low[i] == '"')) i++;
        if (i + s.length() > low.length) return false;
        for (int k = 0; k < s.length(); k++) if (low[i + k] != s.charAt(k)) return false;
        return true;
    }

    /** Nothing else is on its line. */
    private boolean alone(int from, int to) {
        for (int i = from - 1; i >= 0 && low[i] != '\n'; i--) if (wordy(low[i]) || noSpaces(low[i])) return false;
        for (int i = to; i < low.length && low[i] != '\n'; i++) if (wordy(low[i]) || noSpaces(low[i])) return false;
        return true;
    }

    private boolean before(Words s, int from) {
        int[] w = back(from);
        for (int n = 0; w != null && n < 3; n++) {
            if (s.at(low, w[0]) > 0) return true;
            w = back(w[0]);
        }
        return false;
    }

    private boolean after(Words s, int to) {
        for (int i = to; i < low.length && i < to + 4; i++) if ((i == 0 || !wordy(low[i - 1]) || noSpaces(low[i])) && s.at(low, i) > 0) return true;
        return false;
    }

    /** "@example.com " stands before the #. */
    private boolean site(int hash) {
        int i = hash - 1;
        while (i >= 0 && t[i] == ' ') i--;
        boolean dot = false;
        for (; i >= 0 && !space(t[i]); i--) {
            dot |= t[i] == '.';
            if (t[i] == '@') return dot;
        }
        return false;
    }

    /** The message is written in capital letters, so a word in them says nothing. */
    private boolean loud(Candidate c) {
        int n = 0;
        for (int i = 0; i < t.length; i++) {
            if (!tight(t[i])) continue;
            int j = i;
            boolean up = true;
            for (; j < t.length && tight(t[j]); j++) up &= t[j] >= 'A' && t[j] <= 'Z';
            if (up && j - i > 3 && i != c.from) n++;
            i = j;
        }
        return n > 2;
    }

    private static boolean money(int r) { return r == '$' || r == 0xa3 || r == 0xa5 || r >= 0x20a0 && r <= 0x20bf || r == 0xe3f || r == 0xfdfc; }

    private static final Set<String> CURRENCY = Set.of(("aed|usd|eur|sar|gbp|inr|pkr|egp|qar|kwd|bhd|omr|jod|bdt|tk|taka|lkr|npr|tl|ksh|kes|tsh|tzs|ugx|ghs|ngn|zar|idr|rp|myr|rm|sgd|php|thb|vnd|jpy|cny|rmb|hkd|twd|ntd|nt|krw|brl|r|mxn|cop|clp|ars|pen|chf|sek|nok|dkk|pln|czk|huf|ron|rub|uah|azn|mzn|btc|eth|usdt|dhs|dh|rs|درهم|بقيمه|بمبلغ").split("\\|"));
    private static final Set<String> TO = Set.of("to", "at", "on", "a", "al", "au", "an");
    private static final Set<String> SEND = Set.of("text", "txt", "sms", "send", "reply", "msg", "message", "forward", "fwd", "report", "envia", "envie", "envoyez", "gonder", "stop", "unsubscribe", "unsub", "optout", "opt-out", "call", "dial", "contact", "helpline", "complain", "complaint", "reach", "phone", "ring");
    private static final Set<String> TIME = Set.of("at", "by", "until", "till", "before", "after");
    private static final Set<String> YEAR = Set.of("in", "since", "by", "of", "during", "until", "from", "en", "im", "seit", "c");
    private static final String MONTHS = "january february march april may june july august september october november december enero febrero marzo abril mayo junio julio agosto septiembre octubre noviembre diciembre janvier fevrier mars avril mai juin juillet aout septembre octobre decembre januar februar marz juni juli oktober dezember ocak subat nisan mayis haziran temmuz agustos eylul ekim kasim aralik";

    /** What speaks against it. */
    private double against(Candidate c, Lists l, boolean named, boolean strong, boolean touch) {
        double p = 0;
        // money right before or after it
        int i = c.from - 1;
        while (i >= 0 && (t[i] == ' ' || t[i] == '.')) i--;
        if (i >= 0 && money(t[i])) return -10;
        i = c.to;
        while (i < t.length && t[i] == ' ') i++;
        if (i < t.length && (money(t[i]) || l.unit.at(low, i) > 0)) p -= 8;
        // a word before it that says what it is; "the code for your order is 1234" is about the code
        int[] w = back(c.from);
        boolean is = false, word = false;
        for (int n = 0, after = c.from; w != null && n < 6; n++) {
            int a = w[0], b = w[1];
            boolean stop = false;
            for (int k = b; k < after; k++) {
                switch (low[k]) {
                    case ',': case ';': case ')': case '!': case '?': case ']': case '}': case 0x3001: case 0x60c: case 0x61b: stop = true; break;
                    case '.': stop = stop || b - a > 5; break;
                    case ':': case '=': is = true; break;
                    default:
                }
            }
            if (stop) break;
            if (n == 0 && c.kind == 'd' && CURRENCY.contains(lowText(a, b))) return -10;
            word = word || IS.contains(lowText(a, b));
            double cost = word && strong ? 0 : word && named ? -1 : is && named ? -2 : -8;
            int m = l.not.at(low, a);
            if (m > 0 && a + m >= b) return p + cost;
            if (noSpaces(low[a])) { // 尾号1234
                for (int s = a - 1; s >= 0 && s > a - 6 && noSpaces(low[s]); s--) {
                    m = l.not.at(low, s);
                    if (m > 0 && s + m >= b) return p + cost;
                }
            }
            m = l.fill.at(low, a);
            if (m == 0 || a + m < b) break;
            after = a;
            w = back(a);
        }
        w = back(c.from);
        String prev = w == null ? "" : lowText(w[0], w[1]);
        // "text YES to 12345", "SMS BLOCK to 56767", "report it at 14440"
        if (c.kind == 'd' && TO.contains(prev)) {
            int[] v = w;
            for (int n = 0; n < 7; n++) {
                v = back(v[0]);
                if (v == null) break;
                if (SEND.contains(lowText(v[0], v[1]))) return p - 8;
            }
        }
        if (c.to - c.from != 4 || c.kind != 'd') return p;
        if (TIME.contains(prev)) return p - 5; // a time: "expires at 1430"
        // a year
        if (t[c.from] == '1' && t[c.from + 1] == '9' || t[c.from] == '2' && t[c.from + 1] == '0') {
            if (!touch && !says(c.from)) p--;
            p--;
            if (w != null && (YEAR.contains(prev) || w[1] - w[0] >= 3 && MONTHS.contains(prev) || digit(low[w[1] - 1]) && w[1] - w[0] <= 2)) p -= 6;
        }
        return p;
    }

    // ---------- the hub's rules ----------

    /** Whether text matches one of the hub's never-sync rules: plain words, or /regex/. */
    static boolean blocked(String text, List<String> rules) {
        if (rules == null) return false;
        String low = text.toLowerCase(Locale.ROOT);
        for (String r : rules) {
            if (r == null || r.isEmpty()) continue;
            if (r.length() > 2 && r.startsWith("/") && r.endsWith("/")) {
                try {
                    if (Pattern.compile(r.substring(1, r.length() - 1)).matcher(text).find()) return true;
                } catch (Exception ignored) { /* a pattern Java can't read is skipped, as the hub skips bad ones */ }
                continue;
            }
            if (low.contains(r.toLowerCase(Locale.ROOT))) return true;
        }
        return false;
    }
}
