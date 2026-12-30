package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.content.pm.*;
import android.os.Looper;
import android.widget.TextView;

import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.annotation.Implementation;
import org.robolectric.annotation.Implements;
import org.robolectric.shadow.api.Shadow;
import org.robolectric.shadows.ShadowShortcutManager;

import java.util.*;
import java.time.Duration;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

/** A synthetic launcher which deliberately waits for an explicit approval; rejection supplies no callback. */
@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35},shadows=PinQueueTest.TestLauncher.class)
public class PinQueueTest {
    public static @Implements(ShortcutManager.class) class TestLauncher extends ShadowShortcutManager {
        List<ShortcutInfo> asks=new ArrayList<>();
        List<IntentSender> callbacks=new ArrayList<>();
        boolean accepts=true;
        @Implementation @Override protected boolean requestPinShortcut(ShortcutInfo info,IntentSender sender) {
            if(!accepts) return false;
            asks.add(info);callbacks.add(sender);
            return true;
        }
        void approve(int n) { super.requestPinShortcut(asks.get(n),callbacks.get(n)); }
        void oldApprove(int n) throws Exception {
            callbacks.get(n).sendIntent(RuntimeEnvironment.getApplication(),0,null,null,null);
        }
        void legacy(ShortcutInfo s) { super.requestPinShortcut(s,null); }
    }
    Application c;
    TestLauncher launcher;
    @Before public void init() {
        c=RuntimeEnvironment.getApplication();
        if(android.os.Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        ShortcutManager m=c.getSystemService(ShortcutManager.class);
        launcher=Shadow.extract(m);launcher.setIsRequestPinShortcutSupported(true);
    }
    @Test public void oneRequestUntilApprovalOrExplicitSkip() {
        PinQueue.start(c,List.of("do:alerts","do:battery","do:qr"));
        assertEquals(PinQueue.Outcome.REQUESTED,PinQueue.next(c));
        assertEquals(1,launcher.asks.size());assertTrue(PinQueue.load(c).pending());
        assertEquals(PinQueue.Outcome.WAITING,PinQueue.next(c));assertEquals(1,launcher.asks.size());
        // Rejecting the launcher confirmation gives no callback. The second request cannot appear.
        assertEquals(0,PinQueue.load(c).index);
        PinQueue.skip(c);assertEquals(1,PinQueue.load(c).skipped);assertEquals(1,launcher.asks.size());
        assertEquals(PinQueue.Outcome.REQUESTED,PinQueue.next(c));
        assertEquals("do:battery",PinQueue.load(c).item());
        launcher.approve(1);shadowOf(Looper.getMainLooper()).idle();
        assertTrue(PinQueue.reconcile(c)||PinQueue.load(c).index==2);
        assertEquals(1,PinQueue.load(c).added);
        assertEquals(PinQueue.Outcome.REQUESTED,PinQueue.next(c));launcher.approve(2);shadowOf(Looper.getMainLooper()).idle();
        if(PinQueue.reconcile(c)) { /* OS list is authoritative if callback is delayed. */ }
        assertTrue(PinQueue.load(c).done());
        assertEquals(2,PinQueue.load(c).added);
    }
    @Test public void staleApprovalTokenCannotAdvanceAfterSkipOrCancel() throws Exception {
        PinQueue.start(c,List.of("do:alerts","do:battery"));PinQueue.next(c);
        String old=PinQueue.load(c).token;
        PinQueue.skip(c);PinQueue.next(c);
        assertFalse(PinQueue.approved(c,old));
        launcher.oldApprove(0);shadowOf(Looper.getMainLooper()).idle();
        assertEquals("do:battery",PinQueue.load(c).item());assertTrue(PinQueue.load(c).pending());
        String retry=PinQueue.load(c).token;
        PinQueue.cancel(c);
        assertFalse(PinQueue.approved(c,retry));assertTrue(PinQueue.load(c).keys.isEmpty());
    }
    @Test public void existingAndNowDisabledItemsNeverRequested() {
        launcher.legacy(Go.info(c,LauncherShortcuts.find(c,"do:alerts"),0));
        PinQueue.start(c,List.of("do:alerts","do:qr","do:battery","do:battery","do:reboot"));
        QrScanner.setEnabled(c,false);
        assertEquals(PinQueue.Outcome.REQUESTED,PinQueue.next(c));
        assertEquals(1,PinQueue.load(c).already);assertEquals(1,PinQueue.load(c).skipped);
        assertEquals(1,launcher.asks.size());assertEquals("menu-v1-do:battery",launcher.asks.get(0).getId());
    }
    @Test public void unsupportedOrRejectedRequestRemainsRetryable() {
        PinQueue.start(c,List.of("do:alerts"));
        launcher.setIsRequestPinShortcutSupported(false);
        assertEquals(PinQueue.Outcome.BLOCKED,PinQueue.next(c));assertFalse(PinQueue.load(c).pending());
        launcher.setIsRequestPinShortcutSupported(true);launcher.accepts=false;
        assertEquals(PinQueue.Outcome.BLOCKED,PinQueue.next(c));assertFalse(PinQueue.load(c).pending());
        assertEquals(0,PinQueue.load(c).index);
        launcher.accepts=true;assertEquals(PinQueue.Outcome.REQUESTED,PinQueue.next(c));
    }
    @Test public void installerResumesButNeverQueuesWhileNotInForeground() {
        PinQueue.start(c,List.of("do:alerts","do:battery"));
        var controller=Robolectric.buildActivity(PinQueueActivity.class).setup();
        PinQueueActivity a=controller.get();a.inspector=Runnable::run;a.onWindowFocusChanged(true);
        Release314Test.tap(a,"Resume installation");
        assertEquals(1,launcher.asks.size());
        a.onWindowFocusChanged(false);controller.pause();
        launcher.approve(0);shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(600));
        assertEquals(1,launcher.asks.size());
        controller.resume();a.onWindowFocusChanged(true);
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(600));
        assertEquals(2,launcher.asks.size());
        assertEquals("do:battery",PinQueue.load(c).item());
        controller.pause().stop().destroy();
        PinQueueActivity reopened=Robolectric.buildActivity(PinQueueActivity.class).setup().get();
        reopened.inspector=Runnable::run;reopened.onWindowFocusChanged(true);shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(600));
        assertEquals(2,launcher.asks.size());
        assertNotNull(Release314Test.find(reopened.findViewById(android.R.id.content),"Retry this shortcut"));
        Release314Test.tap(reopened,"Skip this shortcut");assertTrue(PinQueue.load(c).done());
    }
}
