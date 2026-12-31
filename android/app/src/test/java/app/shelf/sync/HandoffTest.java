package app.shelf.sync;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.widget.Toast;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowToast;
import org.robolectric.util.ReflectionHelpers;
import java.util.List;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class HandoffTest {
    final Context c=RuntimeEnvironment.getApplication();
    @Test public void privateLegacyPayloadsAreRecognisedBeforeGenericQrHandling() {
        Hub.saveAddresses(c,"https://fixture.invalid","");
        for(String x:List.of("partscan-pair:v1:00000000:expired","  PARTSCAN-PAIR:malformed  ","s71hub:partscan-open","s71hub:partscan-pair","partscan://pair?pin=fixture", "https://partscan.s71nas.com/pair?pin=fixture","https://fixture.invalid/#/partscan/pair?pin=fixture","https://hub.s71nas.com/app/partscan/","https://hub.s71nas.com/api/partscan/pair","intent://pair#Intent;package=com.s71nas.partscan;end")) assertTrue(x,RetiredPartScan.payload(c,x));
        for(String x:List.of("ordinary text about PartScan","https://example.org/partscan","https://partscan.s71nas.com.example.org/x","https://fixture.invalid/#/documents/scan","s71hub:go?fixture")) assertFalse(x,RetiredPartScan.payload(c,x));
    }
    @Test public void staleMenuFavoritesWidgetsAndShortcutsCannotReenablePartScan() throws Exception {
        Hub.saveAddresses(c,"https://fixture.invalid","");
        Hub.saveMe(c,new JSONObject("{user:'fixture',menu:[{id:'partscan',name:'PartScan',path:'/app/partscan/'},{id:'documents',name:'Documents'},{id:'downloadcenter',name:'Download Center'}],apps:[{id:'partscan',state:'running'}]}"));
        assertNull(Go.find(c,"app:partscan")); assertNull(LauncherShortcuts.find(c,"#/partscan"));
        assertFalse(MenuPins.allowed(c,"app:partscan")); assertFalse(MenuPins.remote("#/partscan"));
        assertFalse(Hub.capability(c,"partscan")); assertEquals(List.of("#/documents","#/downloadcenter"),DrawerGroups.clean(List.of("app:partscan","#/documents","#/partscan","#/downloadcenter")));
        assertEquals(List.of("#/documents","#/downloadcenter"),BottomMenu.clean(List.of("#/partscan","#/documents","app:partscan","#/downloadcenter")));
        c.getSharedPreferences("drawer-presentation-v1",0).edit().putString("favorites","[\"#/partscan\",\"#/documents\"]").commit();
        assertEquals(List.of("#/documents"),DrawerGroups.favorites(c));
        Widgets.sp(c).edit().putBoolean("shortcuts-all:9",false).putString("shortcuts-picks:9","[\"app:partscan\",\"#/downloadcenter\"]").putString("pick:8","[\"app:partscan\"]").commit();
        assertEquals(1,AllShortcutsWidget.items(c,9).size());assertEquals("#/downloadcenter",AllShortcutsWidget.items(c,9).get(0).key);assertTrue(Widgets.apps(c,8).isEmpty());
        assertNotNull(Go.find(c,"#/documents"));assertNotNull(LauncherShortcuts.find(c,"#/downloadcenter"));
        assertNotNull(Go.find(c,"do:qr"));
    }
    @Test public void oldDirectActivityLaunchesRetireLocallyWithoutHubOrAppIntent() {
        Hub.saveAddresses(c,"https://fixture.invalid","");
        var browse=Robolectric.buildActivity(BrowseActivity.class,BrowseActivity.at(c,"#/partscan")).setup().get();
        assertTrue(browse.isFinishing());assertNull(shadowOf(browse).getNextStartedActivity());assertNull(ReflectionHelpers.getField(browse,"root"));assertEquals(RetiredPartScan.MESSAGE,ShadowToast.getTextOfLatestToast());
        var legacy=Robolectric.buildActivity(DoActivity.class,DoActivity.of(c,"app:partscan")).setup().get();
        assertTrue(legacy.isFinishing());assertNull(shadowOf(legacy).getNextStartedActivity());
        var pin=Robolectric.buildActivity(ShortcutLaunchActivity.class,LauncherShortcuts.intent(c,"#/partscan")).setup().get();
        assertTrue(pin.isFinishing());assertNull(shadowOf(pin).getNextStartedActivity());
        var link=Robolectric.buildActivity(AppLinkActivity.class,new Intent(Intent.ACTION_VIEW,Uri.parse("https://hub.s71nas.com/#/partscan/pair?pin=fixture"))).setup().get();
        assertTrue(link.isFinishing());assertNull(shadowOf(link).getNextStartedActivity());
        assertEquals(RetiredPartScan.MESSAGE,ShadowToast.getTextOfLatestToast());
    }
    @Test public void actualWebViewBlocksOldPairAndPartScanNavigation() {
        Hub.saveAddresses(c,"https://fixture.invalid","");
        if(android.os.Build.VERSION.SDK_INT>=33) shadowOf((android.app.Application)c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        var a=Robolectric.buildActivity(BrowseActivity.class).create().start().visible().get();
        HubWeb web=ActivityCopyTest.find(a.findViewById(android.R.id.content));
        assertNotNull(web);
        String original=web.at();
        for(String url:List.of("s71hub:partscan-pair","s71hub:partscan-open","https://fixture.invalid/#/partscan/pair?pin=fixture","https://partscan.s71nas.com/pair?pin=fixture")) {
            var r=new android.webkit.WebResourceRequest(){
                public Uri getUrl(){return Uri.parse(url);}
                public boolean isForMainFrame(){return true;}
                public boolean hasGesture(){return true;}
                public boolean isRedirect(){return false;}
                public String getMethod(){return "GET";}
                public java.util.Map<String,String> getRequestHeaders(){return java.util.Collections.emptyMap();}
            };
            assertTrue(web.getWebViewClient().shouldOverrideUrlLoading(web,r));
            assertEquals(410,web.getWebViewClient().shouldInterceptRequest(web,r).getStatusCode());
            web.go(url);assertEquals(original,web.at());
        }
        assertNull(shadowOf(a).getNextStartedActivity());
        assertEquals(RetiredPartScan.MESSAGE,ShadowToast.getTextOfLatestToast());
        Intent ordinary=new Intent(Intent.ACTION_VIEW,Uri.parse("https://hub.s71nas.com/#/documents")).putExtra("go","#/partscan");
        assertFalse(RetiredPartScan.intent(c,ordinary)); // inbound data links continue to ignore arbitrary extras
    }
    @Test public void oldPinnedShortcutDisabledWithoutDisablingOtherPins() {
        var sm=c.getSystemService(android.content.pm.ShortcutManager.class);
        shadowOf(sm).setIsRequestPinShortcutSupported(true);
        var old=new android.content.pm.ShortcutInfo.Builder(c,"go-partscan").setShortLabel("PartScan").setIntent(BrowseActivity.at(c,"#/partscan")).build();
        var ordinary=new android.content.pm.ShortcutInfo.Builder(c,"go-documents").setShortLabel("Documents").setIntent(BrowseActivity.at(c,"#/documents")).build();
        assertTrue(sm.requestPinShortcut(old,null));assertTrue(sm.requestPinShortcut(ordinary,null));
        RetiredPartScan.disablePins(c);
        // Robolectric 4.14 moves disabled pins to a separate map but does not change ShortCutInfo's isEnabled flag.
        java.util.Map<String,android.content.pm.ShortcutInfo> disabled=ReflectionHelpers.getStaticField(org.robolectric.shadows.ShadowShortcutManager.class,"disabledPinnedShortcuts");
        java.util.Map<String,android.content.pm.ShortcutInfo> active=ReflectionHelpers.getStaticField(org.robolectric.shadows.ShadowShortcutManager.class,"activePinnedShortcuts");
        assertTrue(disabled.containsKey("go-partscan"));assertFalse(active.containsKey("go-partscan"));
        assertTrue(active.containsKey("go-documents"));assertFalse(disabled.containsKey("go-documents"));
    }
    @Test public void legacyHistoryIsNeverReturnedOrCopied() {
        QrHistory.record(c,"ordinary fixture QR");
        QrHistory.record(c,"partscan-pair:v1:synthetic");
        assertEquals(1,QrHistory.entries(c).size());assertEquals("ordinary fixture QR",QrHistory.entries(c).get(0).text);
        c.getSharedPreferences("qr_local_history",0).edit().putLong("last",2).putLong("time2",2).putString("text2",android.util.Base64.encodeToString("partscan-pair:malformed".getBytes(java.nio.charset.StandardCharsets.UTF_8),android.util.Base64.NO_WRAP)).commit();
        assertEquals(1,QrHistory.entries(c).size());assertFalse(c.getSharedPreferences("qr_local_history",0).contains("text2"));
        var a=Robolectric.buildActivity(Activity.class).setup().get();
        assertFalse(QrScanner.copy(a,"partscan-pair:fixture"));assertFalse(QrScanner.openLink(a,"https://partscan.s71nas.com"));assertNull(shadowOf(a).getNextStartedActivity());
    }
}
