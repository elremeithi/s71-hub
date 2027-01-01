package app.shelf.sync;
import android.view.*;
import android.app.AlertDialog;
import android.content.DialogInterface;
import org.robolectric.shadows.ShadowAlertDialog;
import static org.robolectric.Shadows.shadowOf;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.util.ReflectionHelpers;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34,35})
public class BackDrawerTest {
    BrowseActivity a;
    Drawer drawer;
    ActivityController<BrowseActivity> c;
    long start=100;
    @Before public void launch(){
        if(android.os.Build.VERSION.SDK_INT>=34) ReflectionHelpers.callStaticMethod(org.robolectric.shadows.ShadowWindowOnBackInvokedDispatcher.class, "setEnablePredictiveBack", ReflectionHelpers.ClassParameter.from(boolean.class,true));
        Hub.saveAddresses(RuntimeEnvironment.getApplication(),"https://fixture.invalid","");
        c=Robolectric.buildActivity(BrowseActivity.class).setup().windowFocusChanged(true);
        a=c.get();
        drawer=ReflectionHelpers.getField(a,"drawer");
    }
    boolean send(int action,int repeat,int flags){
        return a.dispatchKeyEvent(new KeyEvent(start,start+repeat*600+action,action,KeyEvent.KEYCODE_BACK,repeat,0,1,0,flags));
    }
    void down(){start+=2000; send(0,0,0);}
    void hold(){down();send(0,1,KeyEvent.FLAG_LONG_PRESS);send(0,2,0);send(1,0,0);}
    @Test public void heldBackOnlyActsOnceOnRelease(){
        ButtonActions.prefs(a).edit().putString("back","menu").apply();
        hold();assertTrue(drawer.isOpen());
        assertNull(ReflectionHelpers.getField(a,"exitDialog"));
        down();send(1,0,0);assertFalse(drawer.isOpen());
        cancelExit(a);
    }
    @Test public void cancelAndBlur(){
        down(); send(1,0,KeyEvent.FLAG_CANCELED); send(0,1,KeyEvent.FLAG_LONG_PRESS);
        assertFalse(drawer.isOpen());
        down(); c.windowFocusChanged(false).windowFocusChanged(true);
        send(0,1,KeyEvent.FLAG_LONG_PRESS); send(1,0,0); assertFalse(drawer.isOpen());
        down(); c.pause().resume(); send(0,1,KeyEvent.FLAG_LONG_PRESS); send(1,0,0); assertFalse(drawer.isOpen());
    }
    @Test public void holdWithoutRepeatedKeysWaitsForRelease(){
        down();
        org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(ViewConfiguration.getLongPressTimeout()+20));
        assertFalse(drawer.isOpen());
        send(1,0,0);assertTrue(drawer.isOpen());
    }
    static AlertDialog prompt(BrowseActivity a){
        AlertDialog d=ReflectionHelpers.getField(a,"exitDialog");
        assertNotNull(d);assertTrue(d.isShowing());
        assertSame(d,ShadowAlertDialog.getLatestAlertDialog());
        assertEquals("Exit",d.getButton(DialogInterface.BUTTON_POSITIVE).getText().toString());
        assertEquals("Cancel",d.getButton(DialogInterface.BUTTON_NEGATIVE).getText().toString());
        return d;
    }
    static void cancelExit(BrowseActivity a){
        AlertDialog d=prompt(a);
        d.getButton(DialogInterface.BUTTON_NEGATIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertFalse(a.isFinishing());assertFalse(d.isShowing());
    }
    @Test public void rootBackCancelAndExit(){
        String page=a.where();
        down();send(1,0,0);assertTrue(drawer.isOpen());
        down();send(1,0,0);
        AlertDialog d=prompt(a);
        a.onBackPressed();a.onBackPressed();
        assertSame(d,prompt(a));assertFalse(drawer.isOpen());
        cancelExit(a);assertEquals(page,a.where());
        a.onBackPressed();assertTrue(drawer.isOpen());a.onBackPressed();
        prompt(a).getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertTrue(a.isFinishing());
    }
    @Test public void fullscreenAndDialogConsumeBack(){
        boolean[] hidden={false};
        a.fullscreen(new View(a),()->hidden[0]=true);
        a.onBackPressed();assertTrue(hidden[0]);assertFalse(drawer.isOpen());
        a.onBackPressed();a.onBackPressed();
        prompt(a).onBackPressed();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertFalse(a.isFinishing());assertFalse(drawer.isOpen());
        a.onBackPressed();assertTrue(drawer.isOpen());
    }
    @Test @Config(sdk={34,35}) public void systemCallback(){
        android.window.OnBackInvokedCallback back=ReflectionHelpers.callInstanceMethod(
                ReflectionHelpers.callInstanceMethod(a.getWindow().getDecorView().getParent(), "getOnBackInvokedDispatcher"),"getTopCallback");
        assertNotNull(back);
        back.onBackInvoked();shadowOf(android.os.Looper.getMainLooper()).idle();assertTrue(back.getClass().getName(),drawer.isOpen());
        back.onBackInvoked();shadowOf(android.os.Looper.getMainLooper()).idle();cancelExit(a);
    }
    @Test public void textEditor(){
        android.widget.EditText editor=new android.widget.EditText(a);
        a.addContentView(editor,new ViewGroup.LayoutParams(100,100));
        editor.setFocusableInTouchMode(true); assertTrue(editor.requestFocus());
        assertSame(editor,a.getWindow().getDecorView().findFocus());
        down(); send(0,1,KeyEvent.FLAG_LONG_PRESS); assertFalse(drawer.isOpen());
    }
}
