package app.shelf.sync;
import android.app.Application;
import android.view.KeyEvent;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import java.util.List;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class ButtonActionsTest {
    @Test public void defaultsAndAllowlist(){
        Application c=RuntimeEnvironment.getApplication();
        assertFalse(ButtonActions.global(c));
        assertEquals("menu",ButtonActions.action(c,"back"));
        assertEquals("default",ButtonActions.action(c,"home"));
        assertEquals("default",ButtonActions.action(c,"recents"));
        ButtonActions.set(c,"back","calculator");
        assertEquals("calculator",ButtonActions.action(c,"back"));
        ButtonActions.set(c,"back","arbitrary shell");
        assertEquals("calculator",ButtonActions.action(c,"back"));
        ButtonActions.global(c,true);assertTrue(ButtonActions.global(c));
        ButtonActions.global(c,false);assertFalse(ButtonActions.global(c));
    }
    @Test public void onlyBackRecentsAreEligible() {
        assertNull(ButtonActions.rawButton(KeyEvent.KEYCODE_HOME));
        assertNull(ButtonActions.rawButton(KeyEvent.KEYCODE_A));
        assertNull(ButtonActions.rawButton(KeyEvent.KEYCODE_VOLUME_UP));
        assertEquals("back",ButtonActions.rawButton(KeyEvent.KEYCODE_BACK));
        assertEquals("recents",ButtonActions.rawButton(KeyEvent.KEYCODE_APP_SWITCH));
    }
    @Test public void holdPairsByDeviceAndTime() {
        ButtonActions.Hold h=new ButtonActions.Hold();
        assertFalse(h.start(KeyEvent.KEYCODE_HOME,1,100,"menu"));
        assertFalse(h.start(KeyEvent.KEYCODE_BACK,1,100,"default"));
        assertTrue(h.start(KeyEvent.KEYCODE_BACK,1,100,"menu"));
        assertFalse(h.matches(KeyEvent.KEYCODE_BACK,2,100));
        assertFalse(h.matches(KeyEvent.KEYCODE_BACK,1,101));
        assertTrue(h.matches(KeyEvent.KEYCODE_BACK,1,100));
        assertFalse(h.longEnough(599,500));
        assertTrue(h.longEnough(600,500));
        assertFalse(h.start(KeyEvent.KEYCODE_APP_SWITCH,1,120,"qr"));
        h.clear();assertFalse(h.matches(KeyEvent.KEYCODE_BACK,1,100));
        assertTrue(h.start(KeyEvent.KEYCODE_APP_SWITCH,1,120,"qr"));
    }
    @Test public void realToolsScreenOpensAndHasManualFallback(){
        Application c=RuntimeEnvironment.getApplication();
        Go.run(c,"do:buttons");
        assertEquals(ButtonActionsActivity.class.getName(),org.robolectric.Shadows.shadowOf(c).getNextStartedActivity().getComponent().getClassName());
        ButtonActionsActivity a=Robolectric.buildActivity(ButtonActionsActivity.class).setup().get();
        android.view.View root=a.findViewById(android.R.id.content);
        assertNotNull(Release314Test.find(root,"Open side menu now"));
        assertNotNull(Release314Test.find(root,"Disable global remapping"));
        assertFalse(ButtonActions.global(a));
    }
    @Test public void newActionsPersistAndUseFixedSystemCommandArguments(){
        Application c=RuntimeEnvironment.getApplication();
        assertEquals(android.accessibilityservice.AccessibilityService.GLOBAL_ACTION_NOTIFICATIONS,ButtonActions.systemAction("notifications"));
        assertEquals(android.accessibilityservice.AccessibilityService.GLOBAL_ACTION_QUICK_SETTINGS,ButtonActions.systemAction("quick_settings"));
        assertArrayEquals(new String[]{"cmd","statusbar","expand-notifications"},ButtonActions.shellArgs("notifications"));
        assertArrayEquals(new String[]{"cmd","statusbar","expand-settings"},ButtonActions.shellArgs("quick_settings"));
        assertArrayEquals(new String[]{"input","keyevent","187"},ButtonActions.shellArgs("phone_recents"));
        assertNull(ButtonActions.shellArgs("cmd statusbar disable"));
        assertEquals(0,ButtonActions.systemAction("unknown"));
        assertNull(ButtonActions.shellArgs("device_settings"));
        assertEquals("menu",ButtonActions.action(c,"back"));
        for(String action:List.of("notifications","quick_settings","device_settings","apps","battery","phone_recents","phone_home")){
            assertTrue(ButtonActions.known(action));
            ButtonActions.set(c,"back",action);
            assertEquals(action,ButtonActions.action(c,"back"));
        }
        assertFalse(ButtonActions.available(c,"notifications")); // no optional access
        assertFalse(ButtonActions.available(c,"quick_settings"));
        assertFalse(ButtonActions.run(c,"notifications")); // safe before permission
        assertFalse(ButtonActions.run(c,"quick_settings"));
        assertTrue(ButtonActions.available(c,"device_settings"));
        ButtonActions.set(c,"back","cmd statusbar disable");
        assertEquals("phone_home",ButtonActions.action(c,"back"));
    }

    @Test public void newActionsAreVisibleInLiveToolsScreenAndChooser(){
        ButtonActionsActivity a=Robolectric.buildActivity(ButtonActionsActivity.class).setup().get();
        android.view.View root=a.findViewById(android.R.id.content);
        assertNotNull(Release314Test.find(root,"Open notifications now"));
        assertNotNull(Release314Test.find(root,"Expand Quick Settings (tiles) now"));
        assertNotNull(Release314Test.find(root,"Device Settings now"));
        android.view.View hold=Release314Test.find(root,"Hold Back · Open RaidPilot side menu");
        assertNotNull(hold);
        hold.performClick();
        android.app.AlertDialog dialog=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
        android.widget.ListView list=dialog.getListView();
        int where=-1;
        for(int i=0;i<list.getCount();i++)if("Expand Quick Settings (tiles)".equals(list.getItemAtPosition(i)))where=i;
        assertTrue(where>=0);
        list.performItemClick(null,where,list.getItemIdAtPosition(where));
        assertEquals("quick_settings",ButtonActions.action(a,"back"));
    }

    @Test public void restrictedSettingsHelperOnlyLaunchesNativeOwnerControlledPages(){
        ButtonActionsActivity a=Robolectric.buildActivity(ButtonActionsActivity.class).setup().get();
        android.view.View root=a.findViewById(android.R.id.content);
        android.view.View self=Release314Test.find(root,"Open RaidPilot app info");
        android.view.View all=Release314Test.find(root,"Open all apps in Android Settings");
        android.view.View notices=Release314Test.find(root,"Open notification access settings");
        assertNotNull(self);assertNotNull(all);assertNotNull(notices);
        assertTrue(self.performClick());
        android.content.Intent i=org.robolectric.Shadows.shadowOf(a).getNextStartedActivity();
        assertEquals(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,i.getAction());
        assertEquals("package:"+a.getPackageName(),i.getDataString());
        assertTrue(all.performClick());
        assertEquals(android.provider.Settings.ACTION_APPLICATION_SETTINGS,org.robolectric.Shadows.shadowOf(a).getNextStartedActivity().getAction());
        assertTrue(notices.performClick());
        assertEquals(android.provider.Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS,org.robolectric.Shadows.shadowOf(a).getNextStartedActivity().getAction());
        assertFalse(ButtonActions.global(a)); // viewing settings never enables a service
    }

    @Test public void toolsReachableAndNativeShortcutsValid(){
        Application c=RuntimeEnvironment.getApplication();
        assertTrue(MenuPins.local(c,"do:buttons"));
        assertNotNull(Go.find(c,"do:buttons"));
        assertNotNull(LauncherShortcuts.find(c,"do:buttons"));
        assertEquals(List.of("nav:back","nav:home","nav:recents","do:buttons"),
                BottomMenu.clean(List.of("nav:back","nav:home","nav:recents","do:buttons","nav:invalid")));
    }
}
