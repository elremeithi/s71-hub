package app.shelf.sync;
import android.app.Application;
import android.content.Intent;
import android.content.pm.PackageManager;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;
@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class SmartBrightnessRouteTest {
    @Test public void nativeRouteVisibleAndOptIn() throws Exception {
        Application c=RuntimeEnvironment.getApplication();
        assertNull(SmartBrightnessService.active);
        assertFalse(SmartBrightnessService.prefs(c).getBoolean("restore-pending",false));
        Hub.saveMe(c,new JSONObject("{user:'fixture',session:'synthetic'}"));
        assertTrue(MenuPins.local(c,"do:brightness"));
        assertNotNull(LauncherShortcuts.find(c,"do:brightness"));
        BrowseActivity host=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        Go.run(host,"do:brightness");
        Intent intent=shadowOf(host).getNextStartedActivity();
        assertNotNull(intent);assertEquals(SmartBrightnessActivity.class.getName(),intent.getComponent().getClassName());
        assertFalse(c.getPackageManager().getServiceInfo(new android.content.ComponentName(c,SmartBrightnessService.class),PackageManager.GET_META_DATA).exported);
        Hub.saveMe(c,new JSONObject("{user:'fixture',session:'synthetic',menuMode:{hidden:['phone-brightness']}}"));
        assertFalse(MenuPins.local(c,"do:brightness"));
        assertNull(LauncherShortcuts.find(c,"do:brightness"));
    }
}
