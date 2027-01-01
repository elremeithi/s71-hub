package app.shelf.sync;

import android.app.*;
import android.appwidget.*;
import android.content.*;
import android.content.pm.*;
import android.net.Uri;
import android.widget.*;
import android.view.*;

import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadow.api.Shadow;
import org.robolectric.shadows.*;

import java.util.*;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class LauncherShortcutTest {
    Application c;
    JSONObject me;
    ShortcutManager manager;
    @Before public void setup() throws Exception {
        c=RuntimeEnvironment.getApplication();
        if(android.os.Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        me=new JSONObject("{user:'fixture',session:'synthetic',assistant:{on:true},menu:[{id:'office',name:'Office'},{id:'homenet',name:'Home network'},{id:'documents',name:'Documents'},{id:'example',name:'Example',path:'/app/example/'}],apps:[{id:'example',state:'running'}]}");
        Hub.saveMe(c,me);manager=c.getSystemService(ShortcutManager.class);
        shadowOf(manager).setIsRequestPinShortcutSupported(true);
    }
    private Go.Target target(String k) { Go.Target t=LauncherShortcuts.find(c,k);assertNotNull(k,t);return t; }
    private List<String> keys(List<Go.Target> all) {
        List<String> keys=new ArrayList<>();for(Go.Target t:all) keys.add(t.key);return keys;
    }

    @Test public void catalogueMatchesDrawerAndLegacyStableDestinations() {
        List<String> keys=keys(LauncherShortcuts.all(c));
        for(String k:List.of(FavoritesPage.KEY,"#/home","#/search","#/clipboard","#/assistant","#/office","#/homenet","app:example","#/documents",
            "do:send","do:scan","do:alarms","do:alerts","do:sync","do:folders","do:clip","do:tv","do:unlock","do:places",
            "do:record","do:notices","do:codes","do:awake","do:apps","do:privacy","do:malware","do:trouble","do:qr",
            "do:wake","do:ticker-settings","do:qr-settings","do:pair","do:settings","do:sms","do:battery","do:widgets",
            "#/backup","#/public","#/server","#/firewall","#/logs","#/guides","#/settings")) assertTrue(k,keys.contains(k));
        assertEquals(keys.size(),new HashSet<>(keys).size());
        Set<String> ids=new HashSet<>();
        for(Go.Target t:LauncherShortcuts.all(c)) assertTrue(t.key,ids.add(LauncherShortcuts.id(t)));
        for(String k:List.of("do:signout","do:logout","do:reboot","win:42","https://fixture.invalid/","#/../api/logout","srv:999"))
            assertNull(k,LauncherShortcuts.find(c,k));
    }

    @Test public void changesHideDisabledStopSensitiveAndPreserveQrGuard() throws Exception {
        Hub.saveMe(c,me.put("person",true).put("menuMode",new JSONObject("{hidden:['office','phone-battery','phone-sync','phone-qr','phone-clip','documents']}"))
                .put("apps",new org.json.JSONArray("[{id:'example',state:'stopped'}]")));
        for(String k:List.of("#/office","#/logs","#/assistant","app:example","do:wake","do:qr","do:qr-settings","do:battery","do:folders","do:sync","do:send","do:scan"))
            assertNull(k,LauncherShortcuts.find(c,k));
        target("do:alerts");
        Hub.forget(c);
        assertNull(LauncherShortcuts.find(c,"#/server"));target("do:signin");
        target("do:qr");QrScanner.setEnabled(c,false);
        assertNull(LauncherShortcuts.find(c,"do:qr"));target("do:qr-settings");
    }

    @Test public void legacyAndDrawerPinsAreRecognizedWithoutDuplicate() {
        Go.Target office=target("#/office"),battery=target("do:battery"),qr=target("do:qr");
        manager.requestPinShortcut(Go.info(c,office,0),null);
        manager.requestPinShortcut(MenuPins.info(c,battery),null);
        manager.requestPinShortcut(Go.info(c,qr,0),null);
        for(Go.Target t:List.of(office,battery,qr)) assertTrue(t.key,LauncherShortcuts.pinned(manager.getPinnedShortcuts(),t));
        assertEquals("menu-v1-do:battery",LauncherShortcuts.info(c,battery).getId());
        assertEquals(Go.QR.id(),LauncherShortcuts.info(c,qr).getId());
        assertFalse(LauncherShortcuts.pinned(manager.getPinnedShortcuts(),target("do:alerts")));
        PinQueue.start(c,List.of(office.key,battery.key,qr.key));
        assertEquals(PinQueue.Outcome.DONE,PinQueue.next(c));assertEquals(3,PinQueue.load(c).already);assertEquals(3,manager.getPinnedShortcuts().size());
    }

    @Test public void individuallyPinnedMenuUsesSameCheckedRoute() {
        Intent i=LauncherShortcuts.info(c,target("do:battery")).getIntent();
        assertEquals("do:battery",i.getStringExtra(MenuPins.EXTRA));
        assertEquals(DoActivity.class.getName(),i.getComponent().getClassName());
        Intent remote=LauncherShortcuts.info(c,target("do:scan")).getIntent();
        assertEquals("do:scan",remote.getStringExtra(MenuPins.EXTRA));
        assertEquals(BrowseActivity.class.getName(),remote.getComponent().getClassName());
    }

    @Test public void widgetRoutesRequireCurrentInstanceChoiceAndValidKey() {
        AppWidgetManager m=c.getSystemService(AppWidgetManager.class);
        AppWidgetProviderInfo p=new AppWidgetProviderInfo();
        p.provider=new ComponentName(c,AllShortcutsWidget.class);
        shadowOf(m).putWidgetInfo(5,p);shadowOf(m).putWidgetInfo(6,p);
        AllShortcutsWidget.save(c,5,false,List.of("do:battery","do:qr"));
        assertEquals(List.of("do:qr","do:battery"),keys(AllShortcutsWidget.items(c,5)));
        assertTrue(AllShortcutsWidget.items(c,6).size()>30);
        Intent tap=LauncherShortcuts.intent(c,"do:battery").setData(Uri.parse("raidpilot-shortcut-widget:5"));
        assertTrue(AllShortcutsWidget.permitted(c,tap,"do:battery"));
        assertFalse(AllShortcutsWidget.permitted(c,tap,"do:unlock"));
        assertFalse(AllShortcutsWidget.permitted(c,tap,"do:reboot"));
        assertFalse(AllShortcutsWidget.permitted(c,tap.setData(Uri.parse("raidpilot-shortcut-widget:999")),"do:battery"));
        // A stale widget row no longer routes after the feature changes.
        QrScanner.setEnabled(c,false);
        assertEquals(List.of("do:battery"),keys(AllShortcutsWidget.items(c,5)));
        QrScanner.setEnabled(c,true);
        assertEquals(2,WidgetList.lines(c,AllShortcutsWidget.KIND,5).size());
        AllShortcutsWidget.save(c,5,false,List.of());
        assertTrue(AllShortcutsWidget.items(c,5).isEmpty());
        assertTrue(AllShortcutsWidget.items(c,6).size()>30);
        new AllShortcutsWidget().onDeleted(c,new int[]{5});
        assertTrue(AllShortcutsWidget.showAll(c,5));assertTrue(AllShortcutsWidget.picks(c,5).isEmpty());
    }

    @Test public void tapWidgetLaunchesActualLocalScreenAndRejectsForgedRoute() {
        AppWidgetManager m=c.getSystemService(AppWidgetManager.class);
        AppWidgetProviderInfo p=new AppWidgetProviderInfo();p.provider=new ComponentName(c,AllShortcutsWidget.class);
        shadowOf(m).putWidgetInfo(17,p);
        AllShortcutsWidget.save(c,17,false,List.of("do:battery"));
        Intent tap=LauncherShortcuts.intent(c,"do:battery").setData(Uri.parse("raidpilot-shortcut-widget:17"));
        ShortcutLaunchActivity route=Robolectric.buildActivity(ShortcutLaunchActivity.class,tap).create().get();
        assertEquals(BatteryActivity.class.getName(),shadowOf(route).getNextStartedActivity().getComponent().getClassName());
        ShortcutLaunchActivity forged=Robolectric.buildActivity(ShortcutLaunchActivity.class,
            LauncherShortcuts.intent(c,"do:unlock").setData(tap.getData())).create().get();
        assertNull(shadowOf(forged).getNextStartedActivity());
        assertTrue(forged.isFinishing());
        ShortcutLaunchActivity bad=Robolectric.buildActivity(ShortcutLaunchActivity.class,LauncherShortcuts.intent(c,"do:reboot")).create().get();
        assertNull(shadowOf(bad).getNextStartedActivity());assertTrue(bad.isFinishing());
    }

    @Test public void sendAndSyncWaitForExplicitSecondConfirmation() {
        for(String key:List.of("do:send","do:sync")) {
            ShortcutLaunchActivity a=Robolectric.buildActivity(ShortcutLaunchActivity.class,LauncherShortcuts.info(c,target(key)).getIntent()).setup().get();
            AlertDialog dialog=ShadowAlertDialog.getLatestAlertDialog();
            assertTrue(dialog.isShowing());
            assertNull(shadowOf(a).getNextStartedActivity());
            assertFalse(a.isFinishing());
            dialog.getButton(DialogInterface.BUTTON_NEGATIVE).performClick();
            shadowOf(android.os.Looper.getMainLooper()).idle();
            assertTrue(a.isFinishing());assertNull(shadowOf(a).getNextStartedActivity());
        }
    }

    @Test public void settingsScreenExposesInstallerAndAllShortcutsWidget() {
        assertTrue(Arrays.asList(Widgets.ALL).contains(AllShortcutsWidget.class));
        assertEquals(R.string.widget_shortcuts,Widgets.about(AllShortcutsWidget.class));
        AddActivity a=Robolectric.buildActivity(AddActivity.class).setup().get();
        View row=Release314Test.find(a.findViewById(android.R.id.content),"Add Add shortcuts in bulk");
        assertNotNull(row);assertTrue(row.performClick());
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(PinQueueActivity.class.getName(),i.getComponent().getClassName());
    }
    @Test public void launcherConfigSavesFavoritesAndRejectsOtherWidgets() {
        AppWidgetManager m=c.getSystemService(AppWidgetManager.class);
        AppWidgetProviderInfo p=new AppWidgetProviderInfo();p.provider=new ComponentName(c,AllShortcutsWidget.class);
        shadowOf(m).putWidgetInfo(42,p);
        Intent i=new Intent(AppWidgetManager.ACTION_APPWIDGET_CONFIGURE).putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID,42);
        AllShortcutsConfigActivity a=Robolectric.buildActivity(AllShortcutsConfigActivity.class,i).setup().get();
        CheckBox follow=(CheckBox)Release314Test.find(a.findViewById(android.R.id.content),"Show all enabled shortcuts (updates automatically)");
        assertNotNull(follow); follow.performClick();assertFalse(follow.isChecked());
        Release314Test.tap(a,"Clear");
        CheckBox battery=(CheckBox)Release314Test.find(a.findViewById(android.R.id.content),"Battery monitor");
        assertNotNull(battery);battery.performClick();assertTrue(battery.isChecked());
        Release314Test.tap(a,"Save");
        assertEquals(Activity.RESULT_OK,shadowOf(a).getResultCode());
        assertEquals(List.of("do:battery"),keys(AllShortcutsWidget.items(c,42)));
        AppWidgetProviderInfo other=new AppWidgetProviderInfo();other.provider=new ComponentName(c,Widgets.Apps.class);
        shadowOf(m).putWidgetInfo(43,other);
        AllShortcutsConfigActivity bad=Robolectric.buildActivity(AllShortcutsConfigActivity.class,
                new Intent(AppWidgetManager.ACTION_APPWIDGET_CONFIGURE).putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID,43)).create().get();
        assertEquals(Activity.RESULT_CANCELED,shadowOf(bad).getResultCode());assertTrue(bad.isFinishing());
    }

}
