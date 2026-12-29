package app.shelf.sync;

import android.content.Context;
import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;

import java.io.IOException;
import java.util.Arrays;
import java.util.Collections;

import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = 34)
public class PhonePairTest {
    private static final String ID = "1234567890abcdef1234567890abcdef";
    private static final String SECRET = ID + ID;
    private JSONObject code() throws Exception {
        return new JSONObject().put("raidpilot", 1).put("origin", "https://hub.example.com:8443")
                .put("id", ID).put("invite", SECRET).put("services", new JSONArray().put("sms").put("settings"));
    }
    @Test public void qrAndResponseMustAgree() throws Exception {
        PhonePair p = new PhonePair(code().toString());
        assertEquals(Arrays.asList("sms", "settings"), p.grants);
        JSONObject reply = new JSONObject().put("device", "Phone").put("user", "Owner")
                .put("token", SECRET).put("grants", new JSONArray(p.grants));
        PhonePair.verify(reply, p.grants);
        reply.put("folders", "rpf." + SECRET);
        try { PhonePair.verify(reply, p.grants); fail("unrequested folder credential"); }
        catch (IOException expected) { }
        reply.remove("folders");
        reply.getJSONArray("grants").put("apps");
        try { PhonePair.verify(reply, p.grants); fail("unexpected app access"); }
        catch (IOException expected) { }
    }
    @Test public void rejectUnsafeQr() throws Exception {
        for (String u : new String[]{"http://host", "https://user@host", "https://host:99999",
                "https://host?x=y", "https://host/a", "https://host#fragment", "file:///etc"}) {
            try { new PhonePair(code().put("origin", u).toString()); fail(u); }
            catch (IOException expected) { }
        }
        for (JSONObject bad : new JSONObject[]{code().put("invite", ID), code().put("raidpilot", 2),
                code().put("services", new JSONArray()), code().put("services", new JSONArray().put("admin")),
                code().put("services", new JSONArray().put("sms").put("sms"))}) {
            try { new PhonePair(bad.toString()); fail("unsafe code"); }
            catch (IOException expected) { }
        }
    }
    @Test public void onlyInstallHostBoundHubCookie() throws Exception {
        String value = PhonePair.session("s71_session=" + SECRET + "; Path=/admin; Domain=example.com");
        assertFalse(value.contains("Domain"));
        assertFalse(value.contains("/admin"));
        assertTrue(value.contains("Secure; HttpOnly"));
        for (String header : new String[]{null, "other=" + SECRET, "s71_session=wrong"}) {
            try { PhonePair.session(header); fail("unrelated cookie"); }
            catch (IOException expected) { }
        }
    }
    @Test public void retainManualLoginAndHonorSelectedGrants() {
        Context c = RuntimeEnvironment.getApplication();
        ClipClient.sp(c).edit().putString("hub", "https://hub.example.com").putString("token", SECRET).apply();
        assertTrue(ClipClient.allows(c, "clipboard"));
        ClipClient.sp(c).edit().putStringSet("grants", Collections.singleton("sms")).apply();
        assertFalse(ClipClient.on(c));
        assertTrue(ClipClient.allows(c, "sms"));
        assertFalse(ClipClient.allows(c, "timeline"));
        try (org.robolectric.android.controller.ActivityController<PhonePairActivity> a =
                     Robolectric.buildActivity(PhonePairActivity.class).setup()) {
            assertEquals("Pair phone", a.get().getTitle());
            assertEquals(SECRET, ClipClient.token(c));
        }
    }
}
