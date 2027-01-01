package app.shelf.sync;

import android.view.*;
import android.webkit.ValueCallback;
import android.webkit.WebView;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.util.ReflectionHelpers;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35},qualifiers="w320dp-h568dp")
public class DrawerSwipeTest {
    ActivityController<BrowseActivity> controller;
    BrowseActivity a;
    HubWeb web;
    Drawer drawer;
    long t=1000;
    int device=InputDevice.SOURCE_TOUCHSCREEN, tool=MotionEvent.TOOL_TYPE_FINGER;

    @Before public void launch(){
        Db.get(RuntimeEnvironment.getApplication()).getReadableDatabase();
        Hub.saveAddresses(RuntimeEnvironment.getApplication(),ActivityCopyTest.HUB,"");
        controller=Robolectric.buildActivity(BrowseActivity.class).setup().windowFocusChanged(true);
        a=controller.get();
        drawer=ReflectionHelpers.getField(a,"drawer");
        web=ActivityCopyTest.find(a.findViewById(android.R.id.content));
        String url=ActivityCopyTest.HUB+"/#/home";
        web.loadUrl(url);
        web.getWebViewClient().doUpdateVisitedHistory(web,url,false);
        // The shadow WebView has no Chromium layout. Supply its actual touch bounds.
        web.setRight(Ui.dp(a,a.getResources().getConfiguration().screenWidthDp));
        web.setBottom(Ui.dp(a,500));
    }
    void event(int action,int x,int y,int ms){
        if(action==0)t+=1000;
        MotionEvent.PointerProperties prop=new MotionEvent.PointerProperties();
        prop.id=0;prop.toolType=tool;
        MotionEvent.PointerCoords coords=new MotionEvent.PointerCoords();
        coords.x=Ui.dp(a,x);coords.y=Ui.dp(a,y);
        MotionEvent e=MotionEvent.obtain(t,t+ms,action,1,new MotionEvent.PointerProperties[]{prop},
            new MotionEvent.PointerCoords[]{coords},0,0,1,1,1,0,device,0);
        try { web.dispatchTouchEvent(e); } finally { e.recycle(); }
    }
    ValueCallback<String> down(){
        assertTrue(a.swipeAllowed(web) && web.getWidth()>0 && web.getHeight()>0);
        event(0,10,100,0);
        var shadow=shadowOf((WebView)web);
        assertTrue(shadow.getLastEvaluatedJavascript().contains("elementFromPoint"));
        return shadow.getLastEvaluatedJavascriptCallback();
    }
    void begin(){down().onReceiveValue("true");}
    void finish(){event(2,48,106,70); event(1,96,108,150);}
    @Test public void narrowPhone(){
        begin();finish();assertTrue(drawer.isOpen());
        a.onBackPressed();BackDrawerTest.cancelExit(a);assertFalse(drawer.isOpen());
        Release314Test.tap(a,"Menu");assertTrue(drawer.isOpen());
    }
    @Test @Config(qualifiers="w900dp-h1200dp") public void tablet(){
        event(0,90,100,0);finish();assertFalse(drawer.isOpen());
        begin();finish();assertTrue(drawer.isOpen());
    }
    @Test public void directionDistanceAndCancellation(){
        begin();event(2,11,160,20);finish();assertFalse(drawer.isOpen());
        begin();event(1,110,159,100);assertFalse(drawer.isOpen());
        begin();event(1,59,100,100);assertFalse(drawer.isOpen());
        begin();event(2,-10,100,30);finish();assertFalse(drawer.isOpen());
        begin();event(3,75,100,90);finish();assertFalse(drawer.isOpen());
        begin();event(1,110,100,900);assertFalse(drawer.isOpen());
        begin();controller.windowFocusChanged(false).windowFocusChanged(true);finish();assertFalse(drawer.isOpen());
        begin();controller.pause().resume();finish();assertFalse(drawer.isOpen());
    }
    @Test public void blockedAndLateHitTests(){
        down().onReceiveValue("false");finish();assertFalse(drawer.isOpen());
        var old=down();var next=down();old.onReceiveValue("true");finish();next.onReceiveValue("true");
        assertFalse(drawer.isOpen());
        begin();web.loadUrl(ActivityCopyTest.HUB+"/#/timeline");finish();assertFalse(drawer.isOpen());
        begin();a.signedOut=true;finish();assertFalse(drawer.isOpen());
    }
    @Test public void pinchAndDialogDoNotOpen(){
        begin();
        MotionEvent.PointerProperties[] props=new MotionEvent.PointerProperties[2];
        MotionEvent.PointerCoords[] points=new MotionEvent.PointerCoords[2];
        for(int i=0;i<2;i++){
            props[i]=new MotionEvent.PointerProperties();
            props[i].id=i;props[i].toolType=tool;
            points[i]=new MotionEvent.PointerCoords();
            points[i].x=Ui.dp(a,10+60*i);points[i].y=Ui.dp(a,100);
        }
        MotionEvent multi=MotionEvent.obtain(t,t+30,MotionEvent.ACTION_POINTER_DOWN |
                (1<<MotionEvent.ACTION_POINTER_INDEX_SHIFT),2,props,points,0,0,1,1,1,0,device,0);
        try {web.dispatchTouchEvent(multi);} finally {multi.recycle();}
        finish();assertFalse(drawer.isOpen());
        begin();controller.windowFocusChanged(false);finish();assertFalse(drawer.isOpen());
    }
    @Test public void mouseAndStylus(){
        device=InputDevice.SOURCE_MOUSE;tool=MotionEvent.TOOL_TYPE_MOUSE;
        event(0,10,100,0);finish();assertFalse(drawer.isOpen());
        device=InputDevice.SOURCE_STYLUS;tool=MotionEvent.TOOL_TYPE_STYLUS;
        event(0,10,100,0);finish();assertFalse(drawer.isOpen());
    }
}
