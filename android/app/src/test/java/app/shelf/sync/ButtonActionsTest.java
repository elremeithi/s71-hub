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
    @Test public void toolsReachableAndNativeShortcutsValid(){
        Application c=RuntimeEnvironment.getApplication();
        assertTrue(MenuPins.local(c,"do:buttons"));
        assertNotNull(Go.find(c,"do:buttons"));
        assertNotNull(LauncherShortcuts.find(c,"do:buttons"));
        assertEquals(List.of("nav:back","nav:home","nav:recents","do:buttons"),
                BottomMenu.clean(List.of("nav:back","nav:home","nav:recents","do:buttons","nav:invalid")));
    }
}
