package app.shelf.sync;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;

/**
 * RaidPilot's own rules for how malware behaves, and what an app's signs mean by them. The rules are the
 * same file that RaidPilot's own malware check uses (hub/apk_malware.json in its repository, here
 * assets/malware/rules.json); a newer one is fetched with the lists.
 */
final class MalRules {
    static final class Sign {
        String id;
        List<String> perms, binds, actions, calls, texts, apps;
        int count;
        boolean libs;
    }

    private static final class Rule {
        String kind, level, title, why;
        List<String> all, any, not;
        int least;
    }

    /** One thing that was found. */
    static final class Alarm {
        final String kind, level, title, why, from;
        final List<String> where;
        Alarm(String kind, String level, String title, String why, List<String> where, String from) { this.kind = kind; this.level = level; this.title = title; this.why = why; this.where = where; this.from = from; }

        JSONObject json() throws JSONException { return new JSONObject().put("kind", kind).put("level", level).put("title", title).put("why", why).put("where", new JSONArray(where)).put("from", from); }
        static Alarm of(JSONObject o) { return new Alarm(o.optString("kind"), o.optString("level"), o.optString("title"), o.optString("why"), strings(o, "where"), o.optString("from")); }
    }

    static final List<String> LEVELS = Arrays.asList("note", "careful", "bad"); // the worst last

    String made = "";
    final List<Sign> signs = new ArrayList<>();
    final Map<String, List<Sign>> calls = new HashMap<>(), apps = new HashMap<>();
    final Set<String> callNames = new HashSet<>();
    MalStudy.Finder texts;
    private final List<Rule> rules = new ArrayList<>();
    private List<String> libs;
    private final Map<String, List<String>> names = new HashMap<>(), signers = new HashMap<>();

    static List<String> strings(JSONObject o, String key) {
        JSONArray a = o.optJSONArray(key);
        List<String> l = new ArrayList<>();
        for (int i = 0; a != null && i < a.length(); i++) l.add(a.optString(i));
        return l;
    }

    /** Reads them, and refuses what isn't whole. */
    static MalRules read(String json) throws JSONException {
        JSONObject o = new JSONObject(json);
        MalRules r = new MalRules();
        r.made = o.getString("made");
        if (!r.made.matches("\\d{4}-\\d{2}-\\d{2}")) throw new JSONException("made: " + r.made);
        r.libs = strings(o, "libs");
        Map<String, List<String>> texts = new LinkedHashMap<>();
        JSONArray a = o.getJSONArray("signs");
        for (int i = 0; i < a.length(); i++) {
            JSONObject x = a.getJSONObject(i);
            Sign s = new Sign();
            s.id = x.getString("id");
            s.perms = strings(x, "perms");
            s.binds = strings(x, "binds");
            s.actions = strings(x, "actions");
            s.calls = strings(x, "calls");
            s.texts = strings(x, "texts");
            s.apps = strings(x, "apps");
            s.count = Math.max(1, x.optInt("count", 1));
            s.libs = x.optBoolean("libs");
            for (String c : s.calls) { r.calls.computeIfAbsent(c, k -> new ArrayList<>()).add(s); r.callNames.add(c.substring(c.indexOf("->") + 2)); }
            for (String c : s.apps) r.apps.computeIfAbsent(c, k -> new ArrayList<>()).add(s);
            for (String t : s.texts) { if (t.length() < 5) throw new JSONException(s.id + ": " + t); texts.computeIfAbsent(t, k -> new ArrayList<>()).add(s.id); }
            r.signs.add(s);
        }
        r.texts = new MalStudy.Finder(texts);
        a = o.getJSONArray("rules");
        for (int i = 0; i < a.length(); i++) {
            JSONObject x = a.getJSONObject(i);
            Rule n = new Rule();
            n.kind = x.getString("kind");
            n.level = x.getString("level");
            n.title = x.getString("title");
            n.why = x.getString("why");
            n.all = strings(x, "all");
            n.any = strings(x, "any");
            n.not = strings(x, "not");
            n.least = x.optInt("least");
            if (!LEVELS.contains(n.level) || n.all.isEmpty() && (n.any.isEmpty() || n.least < 1)) throw new JSONException("rule " + x.optString("id"));
            r.rules.add(n);
        }
        if (r.signs.size() < 20 || r.rules.size() < 20) throw new JSONException("too few rules");
        a = o.optJSONArray("names");
        for (int i = 0; a != null && i < a.length(); i++) r.names.put(a.getJSONObject(i).getString("name").toLowerCase(java.util.Locale.ROOT), strings(a.getJSONObject(i), "packages"));
        JSONObject s = o.optJSONObject("signers");
        if (s != null) for (java.util.Iterator<String> k = s.keys(); k.hasNext(); ) { String p = k.next(); r.signers.put(p, strings(s, p)); }
        return r;
    }

    int count() { return rules.size(); }

    /** The well-known parts that many apps have. */
    boolean known(String type) {
        for (String l : libs) if (type.startsWith(l, 1)) return true;
        return false;
    }

    // ---------- what it means ----------

    /** Keys that come with Android's own tools and source: anybody can sign with them. */
    static final Set<String> SHARED = new HashSet<>(Arrays.asList("61ed377e85d386a8dfee6b864bd85b0bfaa5af81", "27196e386b875e76adf700e7ea84e4c6eee33dfa", "b79df4a82e90b57ea76525ab7037ab238a42f5d3", "5b368cff2da2686996bc95eac190eaa4f5630fe5"));

    static final class App {
        String pkg = "", label = "", cert1 = "";
        boolean signed = true, debugKey;
        /** One that's on the phone: what Android really lets it do now, in words. Empty for a file. */
        List<String> powers = Collections.emptyList();
        /** On the phone, and not from a shop for apps. */
        boolean byHand;
    }

    /** Turns what was found into what it means, the worst first. */
    List<Alarm> weigh(App a, MalStudy.Found f, MalLists lists) {
        List<Alarm> out = new ArrayList<>();
        // files that were reported
        Map<String, String> what = new LinkedHashMap<>();
        if (!f.sha256.isEmpty()) { what.put(f.sha256, ""); what.put(f.md5, ""); }
        for (String[] x : f.inner) { what.put(x[1], x[0]); what.put(x[2], x[0]); }
        Set<String> said = new HashSet<>();
        for (Map.Entry<String, String> x : what.entrySet()) {
            String n = lists.reports.name(x.getKey());
            if (n != null && said.add("r" + n)) out.add(new Alarm("trojan", "bad", "It's known malware", "Researchers found exactly this file in the campaign they call “" + n + "”.", some(x.getValue()), "Zimperium"));
            n = lists.spyFiles.name(x.getKey());
            if (n != null && said.add("s" + n)) out.add(spy(n, x.getValue()));
        }
        String s = lists.spies.name("p:" + a.pkg);
        if (s == null && !a.cert1.isEmpty()) s = lists.spies.name("c:" + a.cert1);
        if (s != null && said.add("s" + s)) out.add(spy(s, a.pkg));

        // servers. An app that blocks others' has such a list in it, and isn't one of them.
        Map<String, String> known = new TreeMap<>();
        List<String> danger = new ArrayList<>();
        for (String h : f.hosts) {
            String n = lists.servers.name(h);
            if (n != null) known.put(h, n);
            for (String p = h; p.indexOf('.') > 0; p = p.substring(p.indexOf('.') + 1)) if (lists.danger.name(p) != null) { danger.add(h); break; }
        }
        if (!known.isEmpty() && known.size() < 8) out.add(new Alarm("trojan", "bad", "It takes orders from a server of malware", "Researchers saw this server in the campaign they call “" + known.values().iterator().next() + "”.", first(new ArrayList<>(known.keySet()), 3), "Zimperium"));
        if (!danger.isEmpty()) out.add(new Alarm("malware", danger.size() > 12 ? "note" : "careful", "It knows a server that's on a list of dangerous ones", danger.size() > 12 ? "Many of them, as in apps that protect against such servers." : "A public list of dangerous servers has it. Now and then such a list is wrong.", first(danger, 3), "HaGeZi"));

        // what it could do
        Map<String, Set<String>> signs = new HashMap<>(f.signs);
        List<String> own = names.get(a.label.trim().replaceAll("\\s+", " ").toLowerCase(java.util.Locale.ROOT)), makers = signers.get(a.pkg);
        if (!a.pkg.isEmpty() && own != null && !own.contains(a.pkg)) signs.put("fakename", Collections.singleton(a.pkg));
        if (makers != null && !makers.isEmpty() && !a.cert1.isEmpty() && !makers.contains(a.cert1)) signs.put("othersigner", Collections.singleton(a.pkg));
        if (!a.signed) signs.put("notsigned", Collections.emptySet());
        if (a.debugKey || SHARED.contains(a.cert1)) signs.put("sharedkey", Collections.emptySet());
        Set<String> done = new HashSet<>();
        for (int l = LEVELS.size() - 1; l >= 0; l--) for (Rule r : rules) {
            if (!r.level.equals(LEVELS.get(l)) || !signs.keySet().containsAll(r.all) || !Collections.disjoint(signs.keySet(), r.not)) continue;
            int n = 0;
            List<String> where = new ArrayList<>();
            for (List<String> of : Arrays.asList(r.all, r.any)) for (String x : of) {
                if (!signs.containsKey(x)) continue;
                if (!signs.get(x).isEmpty() && !where.contains(signs.get(x).iterator().next())) where.add(signs.get(x).iterator().next());
                if (of == r.any) n++;
            }
            if (n < r.least || !done.add(r.title)) continue;
            out.add(new Alarm(r.kind, r.level, r.title, r.why, first(where, 4), ""));
        }
        if (!f.error.isEmpty()) out.add(new Alarm("malware", "careful", "Not all of it could be studied", f.error + ". Only the lists looked at the rest.", Collections.emptyList(), ""));

        // what this phone lets it do
        if (a.byHand && signs.containsKey("noicon") && !a.powers.isEmpty()) out.add(new Alarm("trojan", "careful", "It hides, and has strong rights on this phone", "It has no icon, didn't come from a shop for apps, and may: " + String.join(", ", a.powers) + ". If you didn't put it there yourself, somebody else did.", Collections.emptyList(), ""));
        out.sort((x, y) -> LEVELS.indexOf(y.level) - LEVELS.indexOf(x.level));
        return out;
    }

    static String verdict(List<Alarm> l) { return l.isEmpty() || l.get(0).level.equals("note") ? "ok" : l.get(0).level; }

    private static Alarm spy(String name, String where) {
        return new Alarm("trojan", "bad", "It's a known app for spying on somebody", "It's sold or made for following a person in secret" + (name.isEmpty() ? "" : ", under the name “" + name + "”") + ". If you didn't put it there yourself, somebody else had this phone in their hands.", some(where), "Echap");
    }

    private static List<String> some(String s) { return s.isEmpty() ? Collections.emptyList() : Collections.singletonList(s); }
    private static List<String> first(List<String> l, int n) { return l.size() > n ? new ArrayList<>(l.subList(0, n)) : l; }
}
