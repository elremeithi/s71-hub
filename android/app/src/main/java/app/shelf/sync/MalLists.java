package app.shelf.sync;

import java.io.BufferedInputStream;
import java.io.BufferedOutputStream;
import java.io.BufferedReader;
import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.zip.GZIPInputStream;

/**
 * The public lists for the malware check: files, apps and servers that were caught. They're fetched from
 * where they're made when they're used, and aren't part of this app: Zimperium's reports, Echap's list of
 * apps for spying on somebody, and HaGeZi's dangerous servers. Of every entry only a number of eight bytes
 * is kept, so the phone finds one among hundreds of thousands at once, with little memory.
 */
final class MalLists {
    static final class Table {
        final long[] keys;
        final short[] of;
        final String[] names;

        Table(Map<String, String> m) {
            List<String> l = new ArrayList<>(new java.util.TreeSet<>(m.values()));
            if (l.size() > Short.MAX_VALUE) throw new IllegalArgumentException("too many names");
            names = l.toArray(new String[0]);
            long[][] all = new long[m.size()][];
            int i = 0;
            for (Map.Entry<String, String> e : m.entrySet()) all[i++] = new long[]{key(e.getKey()), Collections.binarySearch(l, e.getValue())};
            Arrays.sort(all, (a, b) -> Long.compare(a[0], b[0]));
            keys = new long[i];
            of = new short[i];
            for (i = 0; i < all.length; i++) { keys[i] = all[i][0]; of[i] = (short) all[i][1]; }
        }

        private Table(long[] keys, short[] of, String[] names) { this.keys = keys; this.of = of; this.names = names; }

        static final Table NONE = new Table(new long[0], new short[0], new String[0]);

        /** Its name, or null when it isn't on the list. */
        String name(String what) {
            if (keys.length == 0) return null;
            int i = Arrays.binarySearch(keys, key(what));
            return i < 0 ? null : names[of[i]];
        }

        static long key(String s) {
            long h = 0xcbf29ce484222325L;
            for (int i = 0; i < s.length(); i++) h = (h ^ s.charAt(i)) * 0x100000001b3L;
            h ^= h >>> 32;
            h *= 0xd6e8feb86659fd93L;
            return h ^ h >>> 32;
        }

        void write(File f) throws IOException {
            File t = new File(f.getPath() + ".new");
            try (DataOutputStream o = new DataOutputStream(new BufferedOutputStream(new FileOutputStream(t), 1 << 16))) {
                o.writeInt(1);
                o.writeInt(names.length);
                for (String n : names) o.writeUTF(n);
                o.writeInt(keys.length);
                for (long k : keys) o.writeLong(k);
                for (short k : of) o.writeShort(k);
            }
            if (!t.renameTo(f)) throw new IOException("couldn't keep " + f.getName());
        }

        static Table read(File f) {
            try (DataInputStream i = new DataInputStream(new BufferedInputStream(new FileInputStream(f), 1 << 16))) {
                if (i.readInt() != 1) return NONE;
                String[] names = new String[i.readInt()];
                for (int n = 0; n < names.length; n++) names[n] = i.readUTF();
                long[] keys = new long[i.readInt()];
                for (int n = 0; n < keys.length; n++) keys[n] = i.readLong();
                short[] of = new short[keys.length];
                for (int n = 0; n < of.length; n++) of[n] = i.readShort();
                return new Table(keys, of, names);
            } catch (IOException | RuntimeException e) { return NONE; }
        }
    }

    Table reports = Table.NONE, servers = Table.NONE, spies = Table.NONE, spyFiles = Table.NONE, danger = Table.NONE;

    static MalLists load(File dir) {
        MalLists l = new MalLists();
        l.reports = Table.read(new File(dir, "reports"));
        l.servers = Table.read(new File(dir, "servers"));
        l.spies = Table.read(new File(dir, "spies"));
        l.spyFiles = Table.read(new File(dir, "spyfiles"));
        l.danger = Table.read(new File(dir, "danger"));
        return l;
    }

    // ---------- reading them. One that isn't what it should be is refused, and the last good one stays ----------

    private static final Pattern PACKAGE = Pattern.compile("[A-Za-z]\\w*(\\.[A-Za-z]\\w*)+"), SHA1 = Pattern.compile("[0-9a-f]{40}"), HOST = Pattern.compile("([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]");
    private static final Pattern WHERE = Pattern.compile("(?i)\\b((?:[a-z0-9_-]+\\.)+[a-z][a-z0-9-]*[a-z0-9]|(?:[0-9]{1,3}\\.){3}[0-9]{1,3})\\b");
    private static final Pattern NOT_BAD = Pattern.compile("(?i)(package-?names|mimicked|native|pdf|target|legit|inventory)"), SERVER = Pattern.compile("(?i)^c2|_c2|c2s?\\.csv$|c&c");

    /** Big firms' names, and services where everybody can have a corner, good or bad: they say nothing about an app. */
    private static final Set<String> WIDE = new HashSet<>(Arrays.asList(("google.com googleapis.com gstatic.com googleusercontent.com youtube.com facebook.com facebook.net fbcdn.net instagram.com whatsapp.com whatsapp.net amazonaws.com amazon.com akamai.net akamaihd.net akamaized.net fastly.net "
            + "azure.com windows.net microsoft.com live.com office.com apple.com icloud.com github.com githubusercontent.com gitlab.com cloudflare.com twitter.com x.com yahoo.com yandex.ru yandex.net yandex.com baidu.com qq.com huawei.com hicloud.com xiaomi.com samsung.com mozilla.org mozilla.com "
            + "linkedin.com adobe.com oracle.com salesforce.com snapchat.com tiktok.com tiktokcdn.com mapbox.com openstreetmap.org wikipedia.org reddit.com spotify.com soundcloud.com paypal.com stripe.com taobao.com alibaba.com aliyuncs.com myqcloud.com vk.com mail.ru t.me telegram.org discord.com "
            + "discordapp.com ipify.org ip-api.com ipinfo.io firebaseio.com firebaseapp.com firebasedatabase.app web.app appspot.com pastebin.com github.io gitlab.io herokuapp.com blogspot.com bit.ly tinyurl.com dropbox.com steamcommunity.com medium.com w3.org android.com apache.org supabase.co "
            + "vercel.app netlify.app onrender.com workers.dev pages.dev ngrok.io ngrok.app ngrok-free.app sentry.io cloudfront.net azurewebsites.net trafficmanager.net duckdns.org ddns.net no-ip.org hopto.org zapto.org sytes.net wixsite.com weebly.com wordpress.com").split(" ")));
    private static final String[] SHARED = {".t.me", ".telegram.org", ".discord.com", ".discordapp.com", ".ipify.org", ".ip-api.com", ".ipinfo.io", ".github.com", ".githubusercontent.com"};

    static boolean wide(String h) {
        if (WIDE.contains(h)) return true;
        for (String s : SHARED) if (h.endsWith(s)) return true;
        return false;
    }

    private static Table table(Map<String, String> m, int least) throws IOException {
        if (m.size() < least) throw new IOException("only " + m.size() + " could be read");
        return new Table(m);
    }

    /** Echap's ioc.yaml, which has one plain form. The names of the apps begin with "p:", those of their makers' keys with "c:". */
    static Table spies(InputStream in) throws IOException {
        Map<String, String> m = new HashMap<>();
        Set<String> apps = new HashSet<>();
        String name = "", key = "";
        BufferedReader r = new BufferedReader(new InputStreamReader(in, StandardCharsets.UTF_8));
        for (String s; (s = r.readLine()) != null; ) {
            String t = s.trim();
            if (s.startsWith("- name:")) { name = plain(s.substring(7)); key = ""; continue; }
            if (name.isEmpty() || t.isEmpty() || t.startsWith("#")) continue;
            if (t.startsWith("- ")) {
                String v = plain(t.substring(2));
                if (key.equals("packages") && PACKAGE.matcher(v).matches()) { m.putIfAbsent("p:" + v, name); apps.add(name); }
                if (key.equals("certificates") && SHA1.matcher(v.toLowerCase(Locale.ROOT)).matches() && !MalRules.SHARED.contains(v.toLowerCase(Locale.ROOT))) { m.putIfAbsent("c:" + v.toLowerCase(Locale.ROOT), name); apps.add(name); }
                continue;
            }
            key = t.indexOf(':') < 0 ? t : t.substring(0, t.indexOf(':'));
        }
        if (apps.size() < 20) throw new IOException("only " + apps.size() + " apps could be read");
        return new Table(m);
    }

    private static String plain(String s) {
        s = s.trim().replaceAll("^['\"]|['\"]$", "").replaceAll("\\p{Cntrl}", " ").trim();
        return s.length() > 60 ? s.substring(0, 60) : s;
    }

    /** The files of those apps: SHA256,Package Name,Certificate,Version,App */
    static Table spyFiles(InputStream in) throws IOException {
        Map<String, String> m = new HashMap<>();
        BufferedReader r = new BufferedReader(new InputStreamReader(in, StandardCharsets.UTF_8));
        String head = r.readLine();
        boolean named = head != null && head.trim().endsWith(",App");
        for (String s; (s = r.readLine()) != null; ) {
            int c = s.indexOf(',');
            String h = (c < 0 ? s : s.substring(0, c)).trim().toLowerCase(Locale.ROOT);
            if (hex(h, 0) == h.length() && (h.length() == 64 || h.length() == 32)) m.put(h, named ? plain(s.substring(s.lastIndexOf(',') + 1)) : "");
        }
        return table(m, 500);
    }

    private static int hex(String s, int i) {
        for (; i < s.length(); i++) { char c = s.charAt(i); if (!(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F')) break; }
        return i;
    }

    static Table danger(InputStream in) throws IOException {
        Map<String, String> m = new HashMap<>(1 << 19);
        BufferedReader r = new BufferedReader(new InputStreamReader(in, StandardCharsets.UTF_8), 1 << 16);
        for (String s; (s = r.readLine()) != null; ) {
            s = s.trim().toLowerCase(Locale.ROOT);
            if (s.startsWith("*.")) s = s.substring(2);
            if (s.isEmpty() || s.charAt(0) == '#' || s.charAt(0) == '!' || s.indexOf('.') < 1 || s.length() > 253 || WIDE.contains(s) || !HOST.matcher(s).matches()) continue;
            m.put(s, "");
        }
        return table(m, 10_000);
    }

    /** The archive of Zimperium's reports: one folder for each, with tables. First the files, then the servers such apps take their orders from. */
    static Table[] reports(InputStream in) throws IOException {
        Map<String, String> files = new HashMap<>(), hosts = new HashMap<>();
        InputStream t = new BufferedInputStream(new GZIPInputStream(in), 1 << 16);
        byte[] h = new byte[512];
        String longer = null;
        while (full(t, h)) {
            String name = field(h, 0, 100), more = field(h, 345, 155), size = field(h, 124, 12).trim();
            if (name.isEmpty() && size.isEmpty()) break;
            long n = size.isEmpty() ? 0 : Long.parseLong(size, 8);
            char kind = (char) h[156];
            if (kind == 'x' || kind == 'L') { // the next one has a long name
                if (n > 1 << 20) throw new IOException("not an archive");
                byte[] b = new byte[(int) (n + 511 & ~511L)];
                if (!full(t, b)) throw new IOException("the archive ends too early");
                String x = new String(b, 0, (int) n, StandardCharsets.UTF_8);
                Matcher m = Pattern.compile("(?m)^\\d+ path=(.*)$").matcher(x);
                longer = kind == 'L' ? x.replace("\0", "") : m.find() ? m.group(1) : null;
                continue;
            }
            if (longer != null) { name = longer; longer = null; } else if (!more.isEmpty()) name = more + "/" + name;
            String[] p = name.split("/");
            String base = p[p.length - 1];
            boolean use = (kind == '0' || kind == 0) && p.length > 2 && (base.endsWith(".csv") || base.endsWith(".txt")) && !NOT_BAD.matcher(base).find() && n <= 40 << 20;
            Limited body = new Limited(t, n);
            if (use) {
                String of = plain(p[1].replaceFirst("^[0-9]{4}(-[0-9]{2})?-", "").replace('-', ' '));
                boolean c2 = SERVER.matcher(base).find();
                BufferedReader r = new BufferedReader(new InputStreamReader(body, StandardCharsets.UTF_8));
                for (String s; (s = r.readLine()) != null; ) line(s, of, c2, files, hosts);
            }
            body.rest();
            for (long pad = (512 - n % 512) % 512; pad > 0; pad--) if (t.read() < 0) break;
        }
        return new Table[]{table(files, 5000), table(hosts, 50)};
    }

    private static void line(String s, String of, boolean c2, Map<String, String> files, Map<String, String> hosts) {
        for (int i = 0; i < s.length(); ) {
            int e = hex(s, i), n = e - i;
            if ((n == 64 || n == 32) && (i == 0 || !word(s.charAt(i - 1))) && (e == s.length() || !word(s.charAt(e)))) files.put(s.substring(i, e).toLowerCase(Locale.ROOT), of);
            i = Math.max(e, i + 1);
        }
        if (!c2) return;
        Matcher m = WHERE.matcher(s);
        for (int i = 0; i < 20 && m.find(); i++) {
            String x = m.group().toLowerCase(Locale.ROOT);
            if (x.matches("[0-9.]+")) { if (!MalStudy.open(x) || x.startsWith("1.") && x.length() < 9 || x.startsWith("8.8.")) continue; }
            else if (x.endsWith(".apk") || !HOST.matcher(x).matches() || wide(x)) continue;
            hosts.put(x, of);
        }
    }

    private static boolean word(char c) { return Character.isLetterOrDigit(c) || c == '_'; }

    private static String field(byte[] b, int at, int n) {
        int e = at;
        while (e < at + n && b[e] != 0) e++;
        return new String(b, at, e - at, StandardCharsets.UTF_8);
    }

    private static boolean full(InputStream s, byte[] b) throws IOException {
        int at = 0;
        for (int n; at < b.length && (n = s.read(b, at, b.length - at)) > 0; ) at += n;
        return at == b.length;
    }

    /** So many bytes of a stream, and no more. */
    private static final class Limited extends InputStream {
        private final InputStream in;
        private long left;
        Limited(InputStream in, long left) { this.in = in; this.left = left; }
        @Override public int read() throws IOException { if (left <= 0) return -1; int x = in.read(); if (x >= 0) left--; return x; }
        @Override public int read(byte[] b, int at, int n) throws IOException { if (left <= 0) return -1; int x = in.read(b, at, (int) Math.min(n, left)); if (x > 0) left -= x; return x; }
        void rest() throws IOException { byte[] b = new byte[8192]; while (read(b, 0, b.length) > 0) { /* on to the next */ } }
    }
}
