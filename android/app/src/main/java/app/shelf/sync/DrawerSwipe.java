package app.shelf.sync;

import android.os.Build;
import android.view.InputDevice;
import android.view.MotionEvent;
import android.view.ViewConfiguration;
import android.view.WindowInsets;
import java.io.IOException;
import java.nio.charset.StandardCharsets;

/** Observe a single finger without taking the stream away from the page until release.
 * Android owns system Back. A cancelled stream can never open the drawer. */
final class DrawerSwipe {
    private final BrowseActivity activity;
    private HubWeb source;
    private String page, hitTest;
    private int sequence, slop, threshold;
    private float startX, startY;
    private boolean safe;

    DrawerSwipe(BrowseActivity activity) { this.activity=activity; }

    void cancel() {
        sequence++;
        source=null;
        safe=false;
    }

    private void begin(HubWeb web, MotionEvent e) {
        cancel();
        int width=web.getWidth(), height=web.getHeight();
        startX=e.getX();
        startY=e.getY();
        int edge=Ui.dp(activity,24);
        WindowInsets insets=web.getRootWindowInsets();
        if (Build.VERSION.SDK_INT>=29 && insets!=null) {
            // Keep a small reachable strip just inside gesture navigation, without exclusions.
            edge=Math.min(Ui.dp(activity,48),edge+insets.getSystemGestureInsets().left);
        }
        if (width<=0 || height<=0 || startX<0 || startX>=Math.min(edge,width/8f) ||
                startY<0 || startY>=height || !activity.swipeAllowed(web)) return;
        if (hitTest==null) try (java.io.InputStream in=activity.getAssets().open("drawer-surface.js")) {
            hitTest=new String(MalStudy.bytes(in,8192),StandardCharsets.UTF_8);
        } catch (IOException unavailable) { return; }
        source=web;
        page=web.at();
        slop=ViewConfiguration.get(activity).getScaledTouchSlop();
        threshold=Math.max(slop*3,Ui.dp(activity,60));
        int token=sequence;
        // Only a boolean comes back. Never retrieve DOM text or input values.
        web.evaluateJavascript("("+hitTest+")(document.elementFromPoint(innerWidth*"+(startX/width)+
                ",innerHeight*"+(startY/height)+"))",value->{
            if (token==sequence && source==web) safe="true".equals(value);
        });
    }

    private boolean horizontal(float x,float y) {
        float dx=x-startX, dy=Math.abs(y-startY);
        return Math.max(Math.abs(dx),dy)<slop || dx>2*dy;
    }

    boolean finishes(HubWeb web,MotionEvent e) {
        int action=e.getActionMasked();
        if (e.getPointerCount()!=1 || !e.isFromSource(InputDevice.SOURCE_TOUCHSCREEN) ||
                e.getToolType(0)!=MotionEvent.TOOL_TYPE_FINGER || e.getButtonState()!=0 ||
                (e.getFlags() & MotionEvent.FLAG_WINDOW_IS_OBSCURED)!=0) {
            cancel();
            return false;
        }
        if (action==MotionEvent.ACTION_DOWN) { begin(web,e); return false; }
        if (source!=web || (action!=MotionEvent.ACTION_MOVE && action!=MotionEvent.ACTION_UP) ||
                e.getEventTime()-e.getDownTime()>=ViewConfiguration.getLongPressTimeout()) {
            cancel();
            return false;
        }
        for (int i=0;i<e.getHistorySize();i++)
            if (!horizontal(e.getHistoricalX(i),e.getHistoricalY(i))) { cancel(); return false; }
        if (!horizontal(e.getX(),e.getY())) { cancel(); return false; }
        if (action!=MotionEvent.ACTION_UP) return false;
        boolean open=safe && e.getX()-startX>=threshold && page.equals(web.at()) && activity.swipeAllowed(web);
        cancel();
        return open;
    }
}
