package app.shelf.sync;

import android.content.Context;
import android.content.Intent;
import android.widget.EditText;
import android.view.View;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;
import static app.shelf.sync.Release314Test.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35},qualifiers="w360dp-h800dp")
public class GroupedDrawerTest {
    private final Context c=RuntimeEnvironment.getApplication();
    private BrowseActivity fixture()throws Exception{
        Hub.saveAddresses(c,"https://fixture.invalid","");
        Hub.saveMe(c,new JSONObject("{user:'fixture',menu:[{id:'places',name:'Places'},{id:'timeline',name:'Timeline'},{id:'browser',name:'Isolated browser'},{id:'shelf',name:'Shelf',path:'/app/shelf/'},{id:'office',name:'Office'},{id:'newtool',name:'Future tool'},{id:'homenet',name:'Home network'}],state:{shelf:'running'}}"));
        BrowseActivity a=Robolectric.buildActivity(BrowseActivity.class).create().start().visible().get();
        tap(a,"Menu");return a;
    }
    private Drawer drawer(BrowseActivity a){return ReflectionHelpers.getField(a,"drawer");}
    @Test public void rootGroupsAndExactMapsActions()throws Exception{
        BrowseActivity a=fixture();Drawer d=drawer(a);
        assertNotNull(find(d,"Maps"));assertNotNull(find(d,"Files & sync"));assertNotNull(find(d,"Alerts"));
        assertNull(find(d,"Timeline"));assertNull(find(d,"Places"));
        boolean recorded=TimelineService.on(a);
        tap(a,"Maps");
        assertNotNull(d.findViewWithTag("drawer-hub-title"));
        android.widget.ScrollView pane=ReflectionHelpers.getField(d,"pane");
        assertEquals(a.getResources().getDisplayMetrics().widthPixels,pane.getLayoutParams().width);
        assertNotNull(find(d,"Places"));assertNotNull(find(d,"Timeline"));assertNotNull(find(d,"Timeline recording"));
        assertEquals(recorded,TimelineService.on(a));
        tap(a,"Timeline");assertEquals("#/timeline",a.where());
        tap(a,"Menu");tap(a,"Maps");tap(a,"Timeline recording");
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(TimelineActivity.class.getName(),i.getComponent().getClassName());
        assertEquals(recorded,TimelineService.on(a));
        tap(a,"Menu");tap(a,"Maps");a.onBackPressed();
        assertTrue(d.isOpen());assertNull(find(d,"Timeline"));a.onBackPressed();BackDrawerTest.cancelExit(a);assertFalse(d.isOpen());
    }
    @Test public void pairedPlacesHasNativeOfflineEntryAndKeepsOldPin()throws Exception{
        BrowseActivity a=fixture();Drawer d=drawer(a);
        ClipClient.sp(c).edit().putString("hub","https://fixture.invalid").putString("token","fixture").putBoolean("on",false).apply();
        d.refresh();
        tap(a,"Maps");
        View places=d.findViewWithTag("drawer-leaf-#/places");
        assertNotNull(places);places.performClick();
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(PlacesActivity.class.getName(),i.getComponent().getClassName());
        assertEquals("go-places",Go.find(c,"#/places").id());
        assertEquals("menu-v1-#/places",LauncherShortcuts.id(LauncherShortcuts.find(c,"#/places")));
        assertFalse(LauncherShortcuts.same("#/places","#/timeline"));
        assertFalse(LauncherShortcuts.same("#/timeline","do:record"));
        // Return to host; WebView route stack and native activity stack remain untouched.
        assertFalse(d.isOpen());
        tap(a,"Menu");tap(a,"Maps");tap(a,"Timeline");
        assertEquals("#/timeline",a.where());a.onBackPressed();assertNotEquals("#/timeline",a.where());
    }
    @Test public void favoritesPersistAndRespectHiddenAndAlias()throws Exception{
        BrowseActivity a=fixture();Drawer d=drawer(a);
        tap(a,"Maps");
        View star=d.findViewWithTag("favorite-#/timeline");assertNotNull(star);star.performClick();
        assertEquals(java.util.List.of("#/timeline"),DrawerGroups.favorites(a));
        a.onBackPressed();assertNotNull(find(d,"Timeline"));
        a.onBackPressed();BackDrawerTest.cancelExit(a);tap(a,"Menu");assertNotNull(find(d,"Timeline"));
        JSONObject me=Hub.me(a);me.put("menuMode",new JSONObject("{hidden:['timeline']}"));Hub.saveMe(a,me);
        d.refresh();assertNull(find(d,"Timeline"));assertEquals(java.util.List.of("#/timeline"),DrawerGroups.favorites(a));
        tap(a,"Maps");assertNull(find(d,"Timeline"));assertNotNull(find(d,"Places"));
        assertEquals(java.util.List.of("#/places","#/timeline"),DrawerGroups.clean(java.util.List.of("#/places","do:places","#/timeline","https://bad.invalid","do:wake")));
    }
    @Test public void catalogSearchOldBrowserNameAndParentAlias()throws Exception{
        BrowseActivity a=fixture(); Drawer d=drawer(a);
        tap(a,"All tools");
        EditText filter=d.findViewWithTag("drawer-find-tool");
        filter.setText("isolated browser");assertNotNull(find(d,"Sandboxed Browser"));assertNull(find(d,"Office"));
        assertEquals("Sandboxed Browser",LauncherShortcuts.find(c,"#/browser").name);
        assertEquals("menu-v1-#/browser",LauncherShortcuts.id(LauncherShortcuts.find(c,"#/browser")));
        filter.setText("maps");assertNotNull(find(d,"Timeline"));assertNotNull(find(d,"Places"));assertNull(find(d,"Office"));
        filter.setText("nothing-matches");assertNotNull(find(d,"No matching tools"));
        filter.setText("future");tap(a,"Future tool");assertEquals("#/newtool",a.where());
    }
    @Test public void securityAndUtilitiesLaunchExistingNativeTools()throws Exception{
        BrowseActivity a=fixture();Drawer d=drawer(a);
        tap(a,"Security");tap(a,"One-time codes");
        Intent codes=shadowOf(a).getNextStartedActivity();
        assertEquals(CodesActivity.class.getName(),codes.getComponent().getClassName());
        CodesActivity screen=Robolectric.buildActivity(CodesActivity.class,codes).setup().get();
        assertNotNull(find(screen.findViewById(android.R.id.content),"OTP exclusions"));
        assertFalse(d.isOpen());
        screen.finish();
        tap(a,"Menu");tap(a,"Utilities");tap(a,"Calculator");
        Intent calculator=shadowOf(a).getNextStartedActivity();
        assertEquals(CalculatorActivity.class.getName(),calculator.getComponent().getClassName());
        assertFalse(d.isOpen());
    }
    @Test public void hijriAliasFindsOriginalPrayerEntryAndThirdTab()throws Exception{
        BrowseActivity a=fixture();Drawer d=drawer(a);
        tap(a,"All tools");
        EditText filter=d.findViewWithTag("drawer-find-tool");filter.setText("Hijri Calendar");
        assertNotNull(find(d,"Prayer times & Athan"));
        assertNull(find(d,"Qibla finder"));
        tap(a,"Prayer times & Athan");
        Intent prayer=shadowOf(a).getNextStartedActivity();
        assertEquals(PrayerActivity.class.getName(),prayer.getComponent().getClassName());
        PrayerActivity screen=Robolectric.buildActivity(PrayerActivity.class,prayer).create().get();
        tap(screen,"Hijri Calendar");
        assertNotNull(find(screen.findViewById(android.R.id.content),"UAE Hijri calendar"));
        screen.finish();
    }
    @Test public void delegatedOwnerControlsNotShownAndNoModeChanges()throws Exception{
        BrowseActivity a=fixture();Drawer d=drawer(a);
        JSONObject me=Hub.me(a);me.put("person",true);me.put("menuMode",new JSONObject("{hidden:['phone-battery','browser']}"));
        Hub.saveMe(a,me);d.refresh();tap(a,"All tools");
        assertNull(find(d,"Logs"));assertNull(find(d,"Firewall"));assertNull(find(d,"Battery monitor"));assertNull(find(d,"Sandboxed Browser"));
        assertNotNull(find(d,"Alerts"));
        assertEquals(me.getJSONObject("menuMode").toString(),Hub.me(a).getJSONObject("menuMode").toString());
    }
}
