package app.shelf.sync;
import android.view.*;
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
        Hub.saveAddresses(RuntimeEnvironment.getApplication(),"https://fixture.invalid","");
        c=Robolectric.buildActivity(BrowseActivity.class).setup().windowFocusChanged(true);
        a=c.get();
        drawer=ReflectionHelpers.getField(a,"drawer");
    }
    boolean send(int action,int repeat,int flags){
        return a.dispatchKeyEvent(new KeyEvent(start,start+repeat*600+action,action,KeyEvent.KEYCODE_BACK,repeat,0,1,0,flags));
    }
    void down(){start+=2000; send(0,0,0);}
    void hold(){down(); assertTrue(send(0,1,KeyEvent.FLAG_LONG_PRESS)); assertTrue(send(0,2,0)); assertTrue(send(1,0,0));}
    @Test public void onceThenShortBack(){
        hold(); assertTrue(drawer.isOpen());
        hold(); assertTrue(drawer.isOpen());
        down(); send(1,0,0); assertFalse(drawer.isOpen());
    }
    @Test public void cancelAndBlur(){
        down(); send(1,0,KeyEvent.FLAG_CANCELED); send(0,1,KeyEvent.FLAG_LONG_PRESS);
        assertFalse(drawer.isOpen());
        down(); c.windowFocusChanged(false).windowFocusChanged(true);
        send(0,1,KeyEvent.FLAG_LONG_PRESS); send(1,0,0); assertFalse(drawer.isOpen());
        down(); c.pause().resume(); send(0,1,KeyEvent.FLAG_LONG_PRESS); send(1,0,0); assertFalse(drawer.isOpen());
    }
    @Test public void holdWithoutRepeatedKeyEvents(){
        down();
        org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(ViewConfiguration.getLongPressTimeout()+20));
        assertTrue(drawer.isOpen());
        assertTrue(send(1,0,0));
        assertTrue(drawer.isOpen());
        down();send(1,0,0);assertFalse(drawer.isOpen());
        down();send(1,0,KeyEvent.FLAG_CANCELED);
        org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(ViewConfiguration.getLongPressTimeout()+20));
        assertFalse(drawer.isOpen());
    }
    @Test public void textEditor(){
        android.widget.EditText editor=new android.widget.EditText(a);
        a.addContentView(editor,new ViewGroup.LayoutParams(100,100));
        editor.setFocusableInTouchMode(true); assertTrue(editor.requestFocus());
        assertSame(editor,a.getWindow().getDecorView().findFocus());
        down(); send(0,1,KeyEvent.FLAG_LONG_PRESS); assertFalse(drawer.isOpen());
    }
}
