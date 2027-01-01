package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.content.pm.*;
import android.view.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.json.JSONObject;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.*;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class MenuPinsTest {
    private final Application c=RuntimeEnvironment.getApplication();
    private ShortcutManager manager;
    private JSONObject fixture;
    @Before public void init() throws Exception {
        if (android.os.Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        fixture=new JSONObject("{user:'fixture',assistant:{on:true},menu:[{id:'office',name:'Office'},{id:'homenet',name:'Home network'},{id:'example',name:'Example',path:'/app/example/'}],apps:[{id:'example',state:'running'}]}");
        Hub.saveMe(c,fixture);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        manager=c.getSystemService(ShortcutManager.class);
        shadowOf(manager).setIsRequestPinShortcutSupported(true);
    }

    private View row(BrowseActivity a,String name) {
        Drawer drawer=org.robolectric.util.ReflectionHelpers.getField(a,"drawer");
        View v=clickable(drawer,name);
        assertNotNull(name,v);
        return v;
    }
    private View clickable(View v,String name) {
        if (v.isClickable() && Release314Test.find(v,name)!=null && v instanceof android.widget.LinearLayout) return v;
        if (v instanceof ViewGroup g) for (int n=0;n<g.getChildCount();n++) {
            View found=clickable(g.getChildAt(n),name);
            if (found!=null) return found;
        }
        return null;
    }
    private AlertDialog hold(BrowseActivity a,String name) {
        assertTrue(name,row(a,name).performLongClick());
        AlertDialog d=ShadowAlertDialog.getLatestAlertDialog();
        assertNotNull(name,d);
        assertTrue(name,d.isShowing());
        return d;
    }

    @Test public void everyMenuDestinationPromptsAndCancelDoesNothing() {
        BrowseActivity a=Release314Test.menu();
        for(String name:new String[]{"Search everything","Dashboard","Clipboard","Assistant","Office","Home network","Example",
            "Crypto ticker settings","QR Scanner","QR Scanner settings","Alarms","Alerts","Wake a PC","Sync folders",
            "Clipboard sync","Pair phone","Sync phone settings","SMS Sync settings","Notifications & toasts","One-time codes",
            "Battery monitor","Keep apps awake","Phone apps","Timeline recording","Play on a TV","Unlock the server","Privacy check",
            "Malware check","Troubleshooter","Widgets and shortcuts","Backup & restore","Public page","Server","Firewall","Logs",
            "Setup guides","Settings"}) {
            hold(a,name).getButton(DialogInterface.BUTTON_NEGATIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
            assertTrue(name,manager.getPinnedShortcuts().isEmpty());
        }
        assertFalse(row(a,"Sign out").isLongClickable());
        assertFalse(row(a,"Check for updates").isLongClickable());
        assertNull(shadowOf(a).getNextStartedActivity());
        Release314Test.tap(a,"Alerts");
        assertEquals(AlertsActivity.class.getName(),shadowOf(a).getNextStartedActivity().getComponent().getClassName());
    }

    @Test public void confirmRoutesExactDestinationAndOnlyKey() {
        BrowseActivity a=Release314Test.menu();
        hold(a,"Battery monitor").getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        ShortcutInfo pin=manager.getPinnedShortcuts().get(0);
        assertEquals("menu-v1-do:battery",pin.getId());
        assertEquals("Battery monitor",pin.getShortLabel().toString());
        Intent i=pin.getIntent();
        assertEquals(DoActivity.class.getName(),i.getComponent().getClassName());
        assertNull(i.getData());
        assertEquals(1,i.getExtras().size());
        assertEquals("do:battery",i.getStringExtra(MenuPins.EXTRA));
        DoActivity d=Robolectric.buildActivity(DoActivity.class,i).create().get();
        assertEquals(BatteryActivity.class.getName(),shadowOf(d).getNextStartedActivity().getComponent().getClassName());
        hold(a,"Office").getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertTrue(manager.getPinnedShortcuts().stream().anyMatch(s->s.getId().equals("menu-v1-#/office") &&
            s.getIntent().getComponent().getClassName().equals(BrowseActivity.class.getName()) &&
            "#/office".equals(s.getIntent().getStringExtra(MenuPins.EXTRA))));
    }

    @Test public void favoritesDrawerHoldPinsOnceAndDoesNotStarFavorites(){
        BrowseActivity a=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        Release314Test.tap(a,"Menu");
        Drawer drawer=org.robolectric.util.ReflectionHelpers.getField(a,"drawer");
        View favorites=drawer.findViewWithTag("drawer-favorites-page");assertNotNull(favorites);
        assertTrue(favorites.performLongClick());
        AlertDialog prompt=ShadowAlertDialog.getLatestAlertDialog();assertTrue(prompt.isShowing());
        assertTrue(favorites.performLongClick());
        assertSame(prompt,ShadowAlertDialog.getLatestAlertDialog()); // do not open another prompt
        prompt.getButton(DialogInterface.BUTTON_NEGATIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();assertTrue(manager.getPinnedShortcuts().isEmpty());
        assertTrue(favorites.performLongClick());
        prompt=ShadowAlertDialog.getLatestAlertDialog();prompt.getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(1,manager.getPinnedShortcuts().size());
        assertEquals("menu-v1-"+FavoritesPage.KEY,manager.getPinnedShortcuts().get(0).getId());
        assertTrue(DrawerGroups.favorites(a).isEmpty());
        favorites.performLongClick();shadowOf(android.os.Looper.getMainLooper()).idle();
        assertFalse(prompt.isShowing());assertEquals(1,manager.getPinnedShortcuts().size());
        assertEquals("Already pinned on a launcher",ShadowToast.getTextOfLatestToast());
    }
    @Test public void verifyAtOpenEvenIfPinWasApprovedEarlier() throws Exception {
        BrowseActivity a=Release314Test.menu();
        a.openVerifiedMenu("#/logs",fixture.put("session","synthetic").put("person",true));
        assertEquals(MenuPins.UNAVAILABLE,ShadowToast.getTextOfLatestToast());
        assertNotEquals("#/logs",a.where());
        a.openVerifiedMenu("do:wake",fixture.put("person",false));
        Intent pick=shadowOf(a).getNextStartedActivity();
        assertEquals(WakeActivity.class.getName(),pick.getComponent().getClassName());
        assertTrue(pick.getBooleanExtra("confirmWake",false));
        a.openVerifiedMenu("do:wake",new JSONObject());
        assertNull(shadowOf(a).getNextStartedActivity());
        a.signedOut=true;
        a.openVerifiedMenu("do:wake",fixture);
        assertNull(shadowOf(a).getNextStartedActivity());
    }

    @Test public void launcherUnavailableOrPermissionRevoked() throws Exception {
        BrowseActivity a=Release314Test.menu();
        shadowOf(manager).setIsRequestPinShortcutSupported(false);
        hold(a,"Battery monitor").getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertTrue(ShadowToast.getTextOfLatestToast().contains("launcher"));
        assertTrue(manager.getPinnedShortcuts().isEmpty());
        shadowOf(manager).setIsRequestPinShortcutSupported(true);
        AlertDialog d=hold(a,"Office");
        Hub.saveMe(c,fixture.put("menuMode",new JSONObject("{hidden:['office','phone-battery']}")));
        d.getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertTrue(manager.getPinnedShortcuts().isEmpty());
        assertFalse(MenuPins.allowed(c,"#/office"));
        MenuPins.openLocal(a,"do:battery");
        assertNull(shadowOf(a).getNextStartedActivity());
        assertEquals(MenuPins.UNAVAILABLE,ShadowToast.getTextOfLatestToast());
        assertTrue(MenuPins.allowed(c,"app:example"));
        Hub.saveMe(c,fixture.put("person",true).put("apps",new org.json.JSONArray("[{id:'example',state:'stopped'}]")));
        assertFalse(MenuPins.allowed(c,"app:example"));
        assertFalse(MenuPins.allowed(c,"#/logs"));
        assertFalse(MenuPins.allowed(c,"#/clipboard"));
        assertFalse(MenuPins.allowed(c,"do:wake"));
        for (String s:new String[]{"app:missing","#/logs?token=secret","#/../api/logout","do:sync","do:send","do:signout","https://fixture.invalid/","win:42","srv:999999"}) {
            assertFalse(MenuPins.allowed(c,s));
            assertFalse(MenuPins.local(c,s));
        }
        Hub.saveMe(c,new JSONObject());
        assertFalse(MenuPins.allowed(c,"#/home"));
    }
}
