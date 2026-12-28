package app.shelf.sync;

import android.content.Context;
import android.content.pm.PackageInfo;
import android.content.pm.Signature;
import androidx.core.content.FileProvider;
import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;
import java.io.File;
import java.io.IOException;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk=26)
public class RaidPilotUpdateTest {
    private static JSONObject channel(String... names) throws Exception {
        JSONArray assets = new JSONArray();
        for (String name : names) assets.put(new JSONObject().put("name", name).put("size", 1024).put("state", "uploaded"));
        return new JSONObject().put("tag_name", "android-latest").put("assets", assets);
    }

    @Test public void picksNewestAndroidBuildOnly() throws Exception {
        JSONObject data = channel("raidpilot-android-27-3.3.apk", "raidpilot-android-29-3.10.apk",
                "raidpilot-android-28-3.9.apk", "shelf-android-9.9.apk", "../raidpilot-android-80-9.9.apk");
        RaidPilotUpdate.Release r = RaidPilotUpdate.latest(data);
        assertEquals(29L, r.code);
        assertEquals("3.10", r.version);
        data.put("draft", true);
        assertThrows(IOException.class, () -> RaidPilotUpdate.latest(data));
        data.put("draft", false).put("prerelease", true);
        assertThrows(IOException.class, () -> RaidPilotUpdate.latest(data));
        assertThrows(IOException.class, () -> RaidPilotUpdate.latest(channel("raidpilot-android-26-3.2.apk")));
    }

    private static PackageInfo info(int code, String key) {
        PackageInfo p = new PackageInfo();
        p.packageName = "app.shelf.sync";
        p.versionName = "3.3";
        p.versionCode = code;
        p.signatures = new Signature[]{new Signature(key)};
        return p;
    }

    @Test public void acceptsOnlyMatchingNewerSignedPackage() throws Exception {
        RaidPilotUpdate.Release r = RaidPilotUpdate.latest(channel("raidpilot-android-27-3.3.apk"));
        PackageInfo old = info(26, "1234"), apk = info(27, "1234");
        assertTrue(RaidPilotUpdate.matches(old, apk, r));
        assertFalse(RaidPilotUpdate.matches(apk, apk, r));
        assertFalse(RaidPilotUpdate.matches(info(28, "1234"), apk, r));
        assertFalse(RaidPilotUpdate.matches(old, info(27, "2345"), r));
        assertFalse(RaidPilotUpdate.matches(old, null, r));
        assertFalse(RaidPilotUpdate.matches(old, info(28, "1234"), r));
        apk.packageName += ".preview";
        assertFalse(RaidPilotUpdate.matches(old, apk, r));
        apk = info(27, "1234");
        apk.versionName = "3.4";
        assertFalse(RaidPilotUpdate.matches(old, apk, r));
        apk = info(27, "1234");
        apk.signatures = null;
        assertFalse(RaidPilotUpdate.matches(old, apk, r));
    }

    @Test @Config(sdk=34) public void installerCanReadOnlySharedPaths() throws Exception {
        Context c = RuntimeEnvironment.getApplication();
        String authority = c.getPackageName() + ".files";
        File apk = new File(c.getCacheDir(), "updates/raidpilot-27.apk");
        assertEquals("content", FileProvider.getUriForFile(c, authority, apk).getScheme());
        assertThrows(IllegalArgumentException.class, () ->
                FileProvider.getUriForFile(c, authority, new File(c.getCacheDir(), "unrelated.apk")));
    }
}
