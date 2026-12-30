package app.shelf.sync;

import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34,35})
public class AppLinkTest {
    private static final String BASE="https://hub.s71nas.com";
    private static Intent view(String url) {
        return new Intent(Intent.ACTION_VIEW,Uri.parse(url)).addCategory(Intent.CATEGORY_BROWSABLE);
    }
    private static boolean matches(String url) {
        return RuntimeEnvironment.getApplication().getPackageManager()
                .queryIntentActivities(view(url),PackageManager.MATCH_DEFAULT_ONLY).stream()
                .anyMatch(r -> AppLinkActivity.class.getName().equals(r.activityInfo.name));
    }
    @Test public void filters() {
        for (String host : new String[]{"hub.s71nas.com","raidpilot.s71nas.com"}) {
            for(String scheme : new String[]{"http","https"}) {
                String origin=scheme+"://"+host;
                assertTrue(origin,matches(origin));
                assertTrue(matches(origin+"/#/homenet"));
                assertTrue(matches(origin+"/app/raidpilot/#/docker"));
                assertFalse(matches(origin+"/api/login"));
            }
        }
        assertFalse(matches("https://pdf.s71nas.com/"));
        assertFalse(matches("https://hub.s71nas.com.evil.invalid/"));
    }
    @Test public void rejectsSpoofsAndActions() {
        for(String url:new String[]{"file:///","intent://hub.s71nas.com/","javascript:alert(1)",
                "https://hub.s71nas.com.evil.invalid/","https://user@hub.s71nas.com/",
                "https://@hub.s71nas.com/","https://hub.s71nas.com@evil.invalid/",
                "https://hub.s71nas.com:8443/","https://hub.s71nas.com./","https://hub%2es71nas.com/",
                "https://hub.s71nas.com\\@evil.invalid/","https://hub.alremeithi.cloud/",
                BASE+"//evil.invalid",BASE+"/%2f%2fevil",BASE+"/open#xxx",BASE+"/login/approve",
                BASE+"/api/logout",BASE+"/?next=https://evil.invalid",BASE+"/?q=%2F%2Fevil",
                BASE+"/?q=%252f",BASE+"/?token=test",BASE+"/#//evil.invalid",BASE+"/#/homenet/devices/wake",
                BASE+"/#/app/raidpilot/../../api",BASE+"/#/search/%0a",BASE+"/#/search/%xx",
                BASE+"/app/raidpilot/api/",BASE+"/#/logout",BASE+"/#/constructor"})
            assertNull(url,AppLinkActivity.target(view(url),BASE));
        assertNull(AppLinkActivity.target(view(BASE),"https://fixture.invalid"));
        assertNull(AppLinkActivity.target(view(BASE),"http://hub.s71nas.com"));
        assertNull(AppLinkActivity.target(view(BASE).setAction(Intent.ACTION_SEND),BASE));
        AppLinkActivity bad=Robolectric.buildActivity(AppLinkActivity.class,view(BASE+"/api/logout")).create().get();
        assertNull(shadowOf(bad).getNextStartedActivity());
        assertTrue(bad.isFinishing());
    }
    private static Intent launch(String url) {
        Intent link=view(url).putExtra("go","app:other").putExtra("isolate","https://evil.invalid");
        AppLinkActivity entry=Robolectric.buildActivity(AppLinkActivity.class,link).create().get();
        Intent next=shadowOf(entry).getNextStartedActivity();
        assertEquals(BrowseActivity.class.getName(),next.getComponent().getClassName());
        assertNull(next.getExtras());
        assertNull(next.getClipData());
        assertTrue((next.getFlags()&Intent.FLAG_ACTIVITY_SINGLE_TOP)!=0);
        return next;
    }
    private static void check(BrowseActivity a,String path) {
        HubWeb w=ActivityCopyTest.find(a.findViewById(android.R.id.content));
        assertNotNull(w);
        assertEquals(BASE+"/login?next="+Uri.encode(path),w.getUrl());
        assertEquals(path,Uri.parse(w.getUrl()).getQueryParameter("next"));
    }
    @Test public void dedicatedDashboardLogin() {
        String dash="https://raidpilot.s71nas.com";
        Hub.saveAddresses(RuntimeEnvironment.getApplication(),dash,"");
        BrowseActivity a=Robolectric.buildActivity(BrowseActivity.class,launch(dash+"/?tab=1#/docker")).create().start().visible().get();
        HubWeb w=ActivityCopyTest.find(a.findViewById(android.R.id.content));
        assertEquals(dash+"/.s71/login?next="+Uri.encode("/?tab=1#/docker"),w.getUrl());
        assertNull(AppLinkActivity.target(view(BASE+"/#/homenet"),dash));
    }
    @Test public void coldWarmAndLogin() {
        Hub.saveAddresses(RuntimeEnvironment.getApplication(),BASE,"");
        Intent first=launch("http://hub.s71nas.com/?tab=1#/homenet/devices");
        BrowseActivity a=Robolectric.buildActivity(BrowseActivity.class,first).create().start().visible().get();
        check(a,"/?tab=1#/homenet/devices");
        a.onNewIntent(launch("https://raidpilot.s71nas.com/#/docker"));
        check(a,"/app/raidpilot/#/docker");
        a.onNewIntent(launch(BASE+"/app/raidpilot/?view=all#/storage"));
        check(a,"/app/raidpilot/?view=all#/storage");
        a.onNewIntent(launch(BASE+"/#/search/test%20phrase"));
        check(a,"/#/search/test%20phrase");
        a.onNewIntent(view(BASE+"/api/logout").putExtra("go","#/settings"));
        check(a,"/#/search/test%20phrase");
    }
}
