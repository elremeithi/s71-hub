package app.shelf.sync;

import android.app.Application;
import android.content.Intent;
import android.view.View;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;
import java.util.List;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

/** Cross-feature navigation regression: each new tool survives the shared route merges. */
@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class CombinedToolsTest {
    @Test public void newToolsShareTheActualBottomMenuWithoutRouteCollision() throws Exception {
        Application c=RuntimeEnvironment.getApplication();
        if(android.os.Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        JSONObject me=new JSONObject("{user:'fixture',session:'synthetic'}");
        Hub.saveMe(c,me);
        BrowseActivity host=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        List<String> keys=List.of("do:calculator","do:prayer","do:qibla","do:routines","do:alarms");
        BottomMenu.save(c,keys);
        BottomMenu menu=ReflectionHelpers.getField(host,"bottomMenu");
        menu.refresh();
        assertEquals(keys,BottomMenu.load(host));
        String[] classes={CalculatorActivity.class.getName(),PrayerActivity.class.getName(),PrayerActivity.class.getName(),PhoneRoutinesActivity.class.getName(),AlarmsActivity.class.getName()};
        for(int i=0;i<keys.size();i++){
            String key=keys.get(i);
            assertNotNull(key,LauncherShortcuts.find(c,key));
            View button=menu.findViewWithTag("bottom-shortcut-"+key);
            assertNotNull(key,button);
            button.performClick();
            Intent in=shadowOf(host).getNextStartedActivity();
            assertNotNull(key,in);
            assertEquals(key,classes[i],in.getComponent().getClassName());
            if(key.equals("do:qibla")) assertTrue(in.getBooleanExtra(PrayerActivity.QIBLA,false));
            if(key.equals("do:prayer")) assertFalse(in.getBooleanExtra(PrayerActivity.QIBLA,false));
        }
        assertFalse(PhoneRoutines.enabled(c));
        assertFalse(PhoneRoutines.shizukuEnabled(c));
        Hub.saveMe(c,me.put("menuMode",new JSONObject("{hidden:['phone-calculator','phone-prayer','phone-qibla','phone-routines']}")));
        menu.refresh();
        for(int i=0;i<4;i++){
            assertNull(LauncherShortcuts.find(c,keys.get(i)));
            assertNull(menu.findViewWithTag("bottom-shortcut-"+keys.get(i)));
        }
        assertNotNull(menu.findViewWithTag("bottom-shortcut-do:alarms"));
    }
}
