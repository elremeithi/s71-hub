package app.shelf.sync;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.text.Normalizer;
import java.util.HashSet;
import java.util.Locale;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Local OTP policy only. Source identities never come from the body of a message. */
final class CodeSources {
    private CodeSources() {}
    static final int MAX_RULES = 500, MAX_BYTES = 128 * 1024;
    private static final Pattern PKG = Pattern.compile("sms|[A-Za-z][A-Za-z0-9_]*(?:\\.[A-Za-z][A-Za-z0-9_]*)+");
    private static final Pattern DOMAIN = Pattern.compile("(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z]{2,63}");
    private static final Pattern MAIL = Pattern.compile("[a-z0-9.!#$%&'*+/=?^_`{|}~-]+@([a-z0-9.-]+)");
    private static final Pattern ANGLE = Pattern.compile("^[^<>]{0,100}<([^<>]+)>$");
    private static final Pattern OTP_LIKE = Pattern.compile("(?i)(?:\\d{4,}|\\b(?:otp|passcode|verification code|security code|one-time code|your code)\\b)");

    static String normalized(String s) {
        if (s == null || s.length() > 160 || s.matches("(?s).*[\\p{Cc}\\p{Cf}].*")) return "";
        return Normalizer.normalize(s.trim(), Normalizer.Form.NFKC).replaceAll("\\s+", " ").toLowerCase(Locale.ROOT);
    }

    static String domain(String sender) {
        String s = normalized(sender);
        Matcher a = ANGLE.matcher(s);
        if (a.matches()) s = a.group(1).trim();
        Matcher m = MAIL.matcher(s);
        if (m.matches()) s = m.group(1);
        return s.length() <= 120 && DOMAIN.matcher(s).matches() && !OTP_LIKE.matcher(s).find() ? s : "";
    }

    /** A conservative exact sender, not arbitrary subject/text or a short numeric OTP. */
    static String sender(String raw, String app) {
        String s = normalized(raw), a = normalized(app);
        if (s.isEmpty() || s.equals(a) || OTP_LIKE.matcher(s).find() || s.length() > 100 ||
            !s.matches("[\\p{L}\\p{N} ._@&+'-]+") || !s.matches(".*\\p{L}.*")) return "";
        return s;
    }

    static String identity(String raw, String app) {
        String d = domain(raw);
        return d.isEmpty() ? sender(raw, app) : d;
    }

    static boolean matches(JSONObject r, String pkg, String raw) {
        if (!pkg.equals(r.optString("pkg"))) return false;
        String mode = r.optString("mode"), s = r.optString("sender");
        if ("domain".equals(mode)) return !s.isEmpty() && s.equals(domain(raw));
        if ("sender".equals(mode)) return !s.isEmpty() && s.equals(sender(raw, ""));
        // Preserve exact legacy sender and whole-app rules without widening them.
        return mode.isEmpty() && (s.isEmpty() || (!raw.isEmpty() && s.equalsIgnoreCase(raw)));
    }

    static JSONObject lookupRule(String pkg, String app, String raw) throws JSONException {
        String d = domain(raw), s = sender(raw, app);
        if (!PKG.matcher(pkg).matches() || (d.isEmpty() && s.isEmpty())) return null;
        return new JSONObject().put("pkg", pkg).put("sender", d.isEmpty() ? s : d)
                .put("mode", d.isEmpty() ? "sender" : "domain").put("app", app);
    }

    private static String key(JSONObject r) {
        return r.optString("pkg") + "\n" + r.optString("mode") + "\n" + r.optString("sender").toLowerCase(Locale.ROOT);
    }

    /** Serialize only rules, not history, account info, incoming notification text or codes. */
    static JSONObject backup(JSONArray list) throws JSONException {
        JSONArray safe = new JSONArray();
        Set<String> keys = new HashSet<>();
        if (list.length() > MAX_RULES) throw invalid();
        for (int i = 0; i < list.length(); i++) {
            JSONObject r = list.getJSONObject(i);
            JSONObject clean = clean(r.optString("pkg"), r.optString("mode"), r.optString("sender"));
            if (keys.add(key(clean))) safe.put(clean);
        }
        return new JSONObject().put("format", "raidpilot-otp-exclusions").put("version", 1).put("rules", safe);
    }

    /** Reject malformed/oversized/unknown fields instead of importing potentially broad rules. */
    static JSONArray parse(String text) throws JSONException {
        if (text == null || text.getBytes(java.nio.charset.StandardCharsets.UTF_8).length > MAX_BYTES) throw invalid();
        JSONObject o = new JSONObject(text);
        if (o.length() != 3 || !"raidpilot-otp-exclusions".equals(o.optString("format")) ||
                !(o.opt("version") instanceof Integer) || o.getInt("version") != 1) throw invalid();
        JSONArray rr = o.getJSONArray("rules"), out = new JSONArray();
        if (rr.length() > MAX_RULES) throw invalid();
        Set<String> keys = new HashSet<>();
        for (int i=0; i<rr.length(); i++) {
            JSONObject r=rr.getJSONObject(i);
            if (r.length()!=3 || !(r.opt("pkg") instanceof String) || !(r.opt("mode") instanceof String) ||
                    !(r.opt("sender") instanceof String)) throw invalid();
            JSONObject clean=clean(r.getString("pkg"),r.getString("mode"),r.getString("sender"));
            if (keys.add(key(clean))) out.put(clean);
        }
        return out;
    }

    private static JSONObject clean(String pkg, String mode, String s) throws JSONException {
        if (pkg.length()>180 || !PKG.matcher(pkg).matches()) throw invalid();
        boolean ok;
        switch (mode) {
            case "domain": ok = !s.isEmpty() && s.equals(domain(s)); break;
            case "sender": ok = !s.isEmpty() && s.equals(sender(s, "")); break;
            case "":
                // Existing exact rules are NOT reinterpreted into domain or normalized matches.
                ok = s.isEmpty() || (!sender(s, "").isEmpty() && s.length() <= 100);
                break;
            default: ok = false;
        }
        if (!ok) throw invalid();
        return new JSONObject().put("pkg",pkg).put("mode",mode).put("sender",s);
    }

    static JSONArray merged(JSONArray existing, JSONArray imported) throws JSONException {
        JSONArray out = new JSONArray();
        Set<String> keys = new HashSet<>();
        for (JSONArray a : new JSONArray[]{existing, imported}) for(int i=0;i<a.length();i++) {
            JSONObject r=a.getJSONObject(i);
            if(keys.add(key(r))) out.put(r);
        }
        if(out.length()>MAX_RULES) throw invalid();
        return out;
    }

    private static JSONException invalid() {
        return new JSONException("Unsupported, ambiguous or oversized exclusion rules");
    }
}
