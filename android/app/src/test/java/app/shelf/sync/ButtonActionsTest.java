package app.shelf.sync;
import android.app.Application;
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
        assertEquals("default",ButtonActions.action(c,"back"));
        assertEquals("default",ButtonActions.action(c,"home"));
        assertEquals("default",ButtonActions.action(c,"recents"));
        ButtonActions.set(c,"home","calculator");
        assertEquals("calculator",ButtonActions.action(c,"home"));
        ButtonActions.set(c,"home","arbitrary shell");
        assertEquals("calculator",ButtonActions.action(c,"home"));
    }
    @Test public void legacyShortcutAndGlobalPreferencesAreIgnored(){
        Application c=RuntimeEnvironment.getApplication();
        ButtonActions.prefs(c).edit().putBoolean("global",true).putString("shortcut","qr").putString("back","menu").putString("recents","device_settings").putString("home","notifications").apply();
        assertEquals("default",ButtonActions.action(c,"shortcut"));
        ButtonActions.set(c,"shortcut","menu");
        assertEquals("qr",ButtonActions.prefs(c).getString("shortcut",""));
        assertEquals("default",ButtonActions.action(c,"back"));
        assertEquals("default",ButtonActions.action(c,"recents"));
        ButtonActions.set(c,"back","qr");
        ButtonActions.set(c,"recents","calculator");
        assertEquals("menu",ButtonActions.prefs(c).getString("back",""));
        assertEquals("device_settings",ButtonActions.prefs(c).getString("recents",""));
        assertEquals("notifications",ButtonActions.action(c,"home"));
    }
    @Test public void realToolsScreenOpensAndHasManualFallback(){
        Application c=RuntimeEnvironment.getApplication();
        Go.run(c,"do:buttons");
        assertEquals(ButtonActionsActivity.class.getName(),org.robolectric.Shadows.shadowOf(c).getNextStartedActivity().getComponent().getClassName());
        ButtonActionsActivity a=Robolectric.buildActivity(ButtonActionsActivity.class).setup().get();
        android.view.View root=a.findViewById(android.R.id.content);
        assertNotNull(Release314Test.find(root,"Open side menu now"));
        assertNotNull(Release314Test.find(root,"Choose RaidPilot as digital assistant"));
        assertNull(Release314Test.find(root,"Accessibility shortcut"));
    }
    @Test public void newActionsPersistAndUseFixedSystemCommandArguments(){
        Application c=RuntimeEnvironment.getApplication();
        assertArrayEquals(new String[]{"cmd","statusbar","expand-notifications"},ButtonActions.shellArgs("notifications"));
        assertArrayEquals(new String[]{"cmd","statusbar","expand-settings"},ButtonActions.shellArgs("quick_settings"));
        assertArrayEquals(new String[]{"input","keyevent","187"},ButtonActions.shellArgs("phone_recents"));
        assertNull(ButtonActions.shellArgs("cmd statusbar disable"));
        assertNull(ButtonActions.shellArgs("unknown"));
        assertNull(ButtonActions.shellArgs("device_settings"));
        assertEquals("default",ButtonActions.action(c,"home"));
        for(String action:List.of("notifications","quick_settings","device_settings","apps","battery","phone_recents","phone_home")){
            assertTrue(ButtonActions.known(action));
            ButtonActions.set(c,"home",action);
            assertEquals(action,ButtonActions.action(c,"home"));
        }
        assertFalse(ButtonActions.available(c,"notifications")); // no optional access
        assertFalse(ButtonActions.available(c,"quick_settings"));
        assertFalse(ButtonActions.run(c,"notifications")); // safe before permission
        assertFalse(ButtonActions.run(c,"quick_settings"));
        assertTrue(ButtonActions.available(c,"device_settings"));
        ButtonActions.set(c,"home","cmd statusbar disable");
        assertEquals("phone_home",ButtonActions.action(c,"home"));
    }

    @Test public void newActionsAreVisibleInLiveToolsScreenAndChooser(){
        ButtonActionsActivity a=Robolectric.buildActivity(ButtonActionsActivity.class).setup().get();
        android.view.View root=a.findViewById(android.R.id.content);
        assertNotNull(Release314Test.find(root,"Open notifications now"));
        assertNotNull(Release314Test.find(root,"Expand Quick Settings (tiles) now"));
        assertNotNull(Release314Test.find(root,"Device Settings now"));
        assertNull(Release314Test.find(root,"Hold Back · Open RaidPilot side menu"));
        assertNull(Release314Test.find(root,"Hold Recents · System default / no change"));
        assertNull(Release314Test.find(root,"Back · tap normal / hold custom"));
        assertNull(Release314Test.find(root,"Recents · tap normal / hold custom"));
        android.view.View hold=Release314Test.find(root,"Hold Home (assistant & in-app) · System default / no change");
        assertNotNull(hold);
        hold.performClick();
        android.app.AlertDialog dialog=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
        android.widget.ListView list=dialog.getListView();
        int where=-1;
        for(int i=0;i<list.getCount();i++)if("Expand Quick Settings (tiles)".equals(list.getItemAtPosition(i)))where=i;
        assertTrue(where>=0);
        list.performItemClick(null,where,list.getItemIdAtPosition(where));
        assertEquals("quick_settings",ButtonActions.action(a,"home"));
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
    }

    @Test public void assistantEntryIsSystemProtectedAndOldServiceIsRemoved() throws Exception{
        Application c=RuntimeEnvironment.getApplication();
        android.content.pm.ActivityInfo info=c.getPackageManager().getActivityInfo(
            new android.content.ComponentName(c,HomeActionActivity.class),0);
        assertTrue(info.exported);
        assertEquals("android.permission.BIND_VOICE_INTERACTION",info.permission);
        assertFalse(HomeActionActivity.allowed(c,new android.content.Intent(android.content.Intent.ACTION_VIEW)));
        assertFalse(HomeActionActivity.allowed(c,new android.content.Intent(android.content.Intent.ACTION_ASSIST)));
        try {
            c.getPackageManager().getServiceInfo(new android.content.ComponentName(c,"app.shelf.sync.ButtonActionService"),0);
            fail("Retired Button Actions service still registered");
        } catch(android.content.pm.PackageManager.NameNotFoundException expected){}
        assertNotNull(c.getPackageManager().getServiceInfo(new android.content.ComponentName(c,ToastHistory.class),0));
    }
    @Test @Config(sdk=35) public void selectedAssistantDispatchesOnlySavedActionWhileUnlocked(){
        Application c=RuntimeEnvironment.getApplication();
        android.app.role.RoleManager role=c.getSystemService(android.app.role.RoleManager.class);
        org.robolectric.shadows.ShadowRoleManager shadow=org.robolectric.Shadows.shadowOf(role);
        shadow.addAvailableRole(android.app.role.RoleManager.ROLE_ASSISTANT);
        shadow.addHeldRole(android.app.role.RoleManager.ROLE_ASSISTANT);
        android.app.KeyguardManager k=c.getSystemService(android.app.KeyguardManager.class);
        android.os.PowerManager p=c.getSystemService(android.os.PowerManager.class);
        org.robolectric.Shadows.shadowOf(k).setKeyguardLocked(false);
        org.robolectric.Shadows.shadowOf(p).setIsInteractive(true);
        ButtonActions.set(c,"home","device_settings");
        android.content.Intent i=new android.content.Intent(android.content.Intent.ACTION_ASSIST)
            .putExtra("action","qr");
        assertTrue(HomeActionActivity.allowed(c,i));
        HomeActionActivity a=Robolectric.buildActivity(HomeActionActivity.class,i).create().get();
        assertEquals(android.provider.Settings.ACTION_SETTINGS,org.robolectric.Shadows.shadowOf(a).getNextStartedActivity().getAction());
        assertTrue(a.isFinishing());
        org.robolectric.Shadows.shadowOf(k).setKeyguardLocked(true);
        assertFalse(HomeActionActivity.allowed(c,i));
        org.robolectric.Shadows.shadowOf(k).setKeyguardLocked(false);
        org.robolectric.Shadows.shadowOf(p).setIsInteractive(false);
        assertFalse(HomeActionActivity.allowed(c,i));
        org.robolectric.Shadows.shadowOf(p).setIsInteractive(true);
        shadow.removeHeldRole(android.app.role.RoleManager.ROLE_ASSISTANT);
        assertFalse(HomeActionActivity.allowed(c,i));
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
