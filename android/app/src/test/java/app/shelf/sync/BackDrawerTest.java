package app.shelf.sync;
import android.view.*;
import android.app.AlertDialog;
import org.robolectric.shadows.ShadowToast;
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
        assertNull(ReflectionHelpers.getField(a,"exitToast"));
        down();send(1,0,0);assertTrue(drawer.isOpen());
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
    static android.widget.Toast hint(BrowseActivity a){
        android.widget.Toast toast=ReflectionHelpers.getField(a,"exitToast");
        assertNotNull(toast);
        assertEquals("Press Back again to exit",ShadowToast.getTextOfLatestToast());
        assertEquals(android.widget.Toast.LENGTH_SHORT,toast.getDuration());
        assertFalse(a.isFinishing());
        return toast;
    }
    static void cancelExit(BrowseActivity a){
        hint(a);a.closeDrawer();assertNull(ReflectionHelpers.getField(a,"exitToast"));
    }
    void press(){down();send(1,0,0);}
    @Test public void rootToastThenExit(){
        int count=ShadowToast.shownToastCount();
        press();assertTrue(drawer.isOpen());
        press();hint(a);assertTrue(drawer.isOpen());
        assertNull(ShadowAlertDialog.getLatestAlertDialog());
        press();press();assertTrue(a.isFinishing());
        assertEquals(count+1,ShadowToast.shownToastCount());
    }
    @Test public void timeoutRearmsWithoutStacking(){
        press();press();
        android.widget.Toast first=hint(a);
        shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(2100));
        press();assertNotSame(first,hint(a));assertTrue(shadowOf(first).isCancelled());
        shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(1800));
        press();assertTrue(a.isFinishing());
    }
    @Test public void resetAfterClosePauseAndNavigation(){
        press();press();cancelExit(a);
        press();press();hint(a);
        c.pause().resume();press();hint(a);
        Release314Test.tap(a,"Maps");press();assertNull(ReflectionHelpers.getField(a,"exitToast"));
        press();hint(a);
    }
    @Test public void fullscreenAndModalReset(){
        boolean[] hidden={false};
        a.fullscreen(new View(a),()->hidden[0]=true);
        a.onBackPressed();assertTrue(hidden[0]);assertFalse(drawer.isOpen());
        press();press();hint(a);
        AlertDialog d=new AlertDialog.Builder(a).setTitle("Fixture").show();
        c.windowFocusChanged(false);
        d.onBackPressed();c.windowFocusChanged(true);
        assertFalse(d.isShowing());press();hint(a);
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
