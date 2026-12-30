package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.view.*;
import android.widget.*;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.util.ReflectionHelpers;
import java.util.*;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class BottomMenuTest {
    Application c;
    JSONObject me;
    BrowseActivity a;
    BottomMenu bar;
    @Before public void setup() throws Exception {
        c=RuntimeEnvironment.getApplication();
        if(android.os.Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        me=new JSONObject("{user:'fixture',session:'synthetic',menu:[{id:'office',name:'Office'}]}");
        Hub.saveMe(c,me);
        a=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        a.base="https://fixture.invalid";
        a.signedOut=false;
        bar=ReflectionHelpers.getField(a,"bottomMenu");
        bar.refresh();
    }
    private View view(String tag) { return bar.findViewWithTag(tag); }
    @Test public void actualBrowseRootHasFixedDrawerAndFourShortcuts() {
        assertNotNull(bar.getParent());
        assertNotNull(view("bottom-menu-button"));
        assertEquals(List.of("#/home","#/search","do:alerts","do:qr"),BottomMenu.load(a));
        for(String k:BottomMenu.load(a)) assertNotNull(view("bottom-shortcut-"+k));
        view("bottom-menu-button").performClick();
        Drawer drawer=ReflectionHelpers.getField(a,"drawer");
        assertTrue(drawer.isOpen());
        a.onBackPressed();
        assertFalse(drawer.isOpen());
    }
    @Test public void persistenceOrderEmptyAndValidation() {
        assertEquals(List.of("do:places","do:qr","do:battery","#/home"),
                BottomMenu.clean(List.of("do:places","#/places","https://fixture.invalid","do:qr","do:qr","do:battery","#/home","#/search")));
        BottomMenu.save(a,List.of("do:battery","do:qr"));
        bar.refresh();
        assertNotNull(view("bottom-shortcut-do:battery"));
        assertNull(view("bottom-shortcut-#/home"));
        assertEquals(List.of("do:battery","do:qr"),BottomMenu.load(a));
        BottomMenu.save(a,List.of());
        bar.refresh();
        assertTrue(BottomMenu.load(a).isEmpty());
        assertNotNull(view("bottom-menu-button"));
        assertNull(view("bottom-shortcut-do:qr"));
    }
    @Test public void editorCancelAndSaveAndReset() {
        BottomMenu.save(a,List.of("do:battery","do:qr"));
        bar.refresh();
        view("bottom-menu-button").performLongClick();
        AlertDialog d=ShadowAlertDialog.getLatestAlertDialog();
        d.getWindow().getDecorView().findViewWithTag("bottom-up-do:qr").performClick();
        d.getButton(DialogInterface.BUTTON_NEGATIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(List.of("do:battery","do:qr"),BottomMenu.load(a));
        view("bottom-menu-button").performLongClick();
        d=ShadowAlertDialog.getLatestAlertDialog();
        d.getWindow().getDecorView().findViewWithTag("bottom-up-do:qr").performClick();
        d.getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(List.of("do:qr","do:battery"),BottomMenu.load(a));
        view("bottom-menu-button").performLongClick();
        d=ShadowAlertDialog.getLatestAlertDialog();
        d.getWindow().getDecorView().findViewWithTag("bottom-edit-reset").performClick();
        d.getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(BottomMenu.defaults(a),BottomMenu.load(a));
    }
    @Test public void disabledAndSignedOutAreNotVisibleAndStaleTapIsDenied() throws Exception {
        BottomMenu.save(a,List.of("#/office","do:battery","do:send","do:unlock"));
        bar.refresh();
        View office=view("bottom-shortcut-#/office");
        assertNotNull(office);
        assertNotNull(view("bottom-shortcut-do:battery"));
        assertNull(view("bottom-shortcut-do:send"));
        assertNull(view("bottom-shortcut-do:unlock"));
        a.signedOut=true;
        while(shadowOf(a).getNextStartedActivity()!=null) {}
        office.performClick();
        assertNull(shadowOf(a).getNextStartedActivity());
        bar.refresh();
        assertNull(view("bottom-shortcut-#/office"));
        assertEquals(4,BottomMenu.load(a).size());
        a.signedOut=false;
        Hub.saveMe(c,me.put("menuMode",new JSONObject("{hidden:['phone-battery','office']}")));
        bar.refresh();
        assertNull(view("bottom-shortcut-#/office"));
        assertNull(view("bottom-shortcut-do:battery"));
    }
    @Test public void menuLayoutAt360AndKeyboardInsets() {
        int width=Ui.dp(a,360);
        bar.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(0,View.MeasureSpec.UNSPECIFIED));
        bar.layout(0,0,width,bar.getMeasuredHeight());
        View menu=view("bottom-menu-button");
        assertTrue(menu.getMeasuredWidth()>=Ui.dp(a,48));
        assertTrue(menu.getMeasuredHeight()>=Ui.dp(a,48));
        assertEquals(0,menu.getLeft());
        for(String k:BottomMenu.load(a)) {
            View v=view("bottom-shortcut-"+k);
            assertTrue(k,v.getMeasuredWidth()>=Ui.dp(a,48));
            assertTrue(k,v.getMeasuredHeight()>=Ui.dp(a,48));
        }
        if(android.os.Build.VERSION.SDK_INT>=30) {
            View root=ReflectionHelpers.getField(a,"root");
            View content=ReflectionHelpers.getField(a,"content");
            root.dispatchApplyWindowInsets(new WindowInsets.Builder()
                .setInsets(WindowInsets.Type.navigationBars(),android.graphics.Insets.of(0,0,24,36))
                .setVisible(WindowInsets.Type.navigationBars(),true).build());
            assertEquals(36,content.getPaddingBottom());
            assertEquals(View.VISIBLE,bar.getVisibility());
            root.dispatchApplyWindowInsets(new WindowInsets.Builder()
                .setInsets(WindowInsets.Type.ime(),android.graphics.Insets.of(0,0,0,180)).setVisible(WindowInsets.Type.ime(),true).build());
            assertEquals(180,content.getPaddingBottom());
            assertEquals(View.GONE,bar.getVisibility());
        }
    }
    @Test public void launchesViaCheckedDispatcher() {
        BottomMenu.save(a,List.of("#/office","do:battery"));
        bar.refresh();
        while(shadowOf(a).getNextStartedActivity()!=null) {}
        view("bottom-shortcut-do:battery").performClick();
        assertEquals(BatteryActivity.class.getName(),shadowOf(a).getNextStartedActivity().getComponent().getClassName());
        view("bottom-shortcut-#/office").performClick();
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(BrowseActivity.class.getName(),i.getComponent().getClassName());
        assertEquals("#/office",i.getStringExtra(MenuPins.EXTRA));
    }
}
