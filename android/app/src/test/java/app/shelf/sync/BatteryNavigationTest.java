package app.shelf.sync;
import android.app.*;
import android.content.*;
import android.view.*;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class BatteryNavigationTest {
    @Test public void actualBatteryShortcutHasNonOverlappingHeaderAndBack() throws Exception {
        Application c=RuntimeEnvironment.getApplication();
        if(android.os.Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        Hub.saveMe(c,new JSONObject("{user:'fixture',session:'synthetic'}"));
        BrowseActivity host=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        BottomMenu.save(c,java.util.List.of("do:battery"));
        BottomMenu bottom=ReflectionHelpers.getField(host,"bottomMenu");bottom.refresh();
        bottom.findViewWithTag("bottom-shortcut-do:battery").performClick();
        Intent in=shadowOf(host).getNextStartedActivity();
        assertEquals(BatteryActivity.class.getName(),in.getComponent().getClassName());
        BatteryActivity b=Robolectric.buildActivity(BatteryActivity.class,in).setup().get();
        assertNull("No overlapping platform ActionBar",b.getActionBar());
        View frame=b.findViewById(android.R.id.content).findViewWithTag("battery-frame");
        View header=frame.findViewWithTag("battery-header");
        View scroll=frame.findViewWithTag("battery-scroll");
        View back=frame.findViewWithTag("battery-back");
        int width=Ui.dp(b,360),height=Ui.dp(b,640);
        if(android.os.Build.VERSION.SDK_INT>=30) {
            frame.dispatchApplyWindowInsets(new WindowInsets.Builder()
                .setInsets(WindowInsets.Type.statusBars(),android.graphics.Insets.of(0,44,0,0))
                .setInsets(WindowInsets.Type.navigationBars(),android.graphics.Insets.of(0,0,24,36))
                .setVisible(WindowInsets.Type.systemBars(),true).build());
            assertEquals(44,frame.getPaddingTop());
            assertEquals(36,frame.getPaddingBottom());
            assertEquals(24,frame.getPaddingRight());
        }
        frame.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(height,View.MeasureSpec.EXACTLY));
        frame.layout(0,0,width,height);
        assertTrue(header.getTop()>=frame.getPaddingTop());
        assertTrue(scroll.getTop()>=header.getBottom());
        assertTrue(scroll.getBottom()<=height-frame.getPaddingBottom());
        assertTrue(back.getMeasuredHeight()>=Ui.dp(b,48));
        assertNotNull(Release314Test.find(scroll,"Record locally and enable selected alerts"));
        back.performLongClick();
        Intent drawerIntent=shadowOf(b).getNextStartedActivity();
        assertEquals("app.shelf.sync.SHOW_DRAWER",drawerIntent.getAction());
        assertEquals(BrowseActivity.class.getName(),drawerIntent.getComponent().getClassName());
        host.onNewIntent(drawerIntent);
        Drawer drawer=ReflectionHelpers.getField(host,"drawer");
        assertTrue(drawer.isOpen());
        assertTrue(b.isFinishing());
        BatteryActivity ordinary=Robolectric.buildActivity(BatteryActivity.class,in).setup().get();
        ordinary.findViewById(android.R.id.content).findViewWithTag("battery-back").performClick();
        assertTrue(ordinary.isFinishing());
        assertNull(shadowOf(ordinary).getNextStartedActivity());
    }
}
