package app.shelf.sync;

import android.app.Application;
import android.content.Intent;
import android.os.Build;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;
import org.robolectric.util.ReflectionHelpers;
import java.util.List;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(org.robolectric.RobolectricTestRunner.class)
@Config(sdk={26,35})
public class DownloadCenterRouteTest {
    @Test public void serverAdvertisedDestinationUsesStableWebPageAndOwnerMenu() throws Exception {
        Application c=RuntimeEnvironment.getApplication();
        if (Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        JSONObject fixture=new JSONObject("{user:'fixture',session:'synthetic',apps:[],menu:[{id:'downloadcenter',name:'Download Center'}]}");
        Hub.saveMe(c,fixture);
        Go.Target t=LauncherShortcuts.find(c,"#/downloadcenter");
        assertNotNull(t);
        assertEquals("Download Center",t.name);
        assertEquals(DrawerGroups.Group.MEDIA, DrawerGroups.group(t.key));
        assertEquals(R.drawable.hub_downloadcenter,t.icon);
        assertTrue(MenuPins.remote(t.key));
        assertFalse(MenuPins.local(c,t.key));
        assertTrue(MenuPins.allowed(c,t.key));
        Intent pin=MenuPins.info(c,t).getIntent();
        assertEquals(BrowseActivity.class.getName(),pin.getComponent().getClassName());
        assertEquals("#/downloadcenter",pin.getStringExtra(MenuPins.EXTRA));
        BrowseActivity a=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        a.base="https://fixture.invalid";
        a.signedOut=false;
        a.openVerifiedMenu("#/downloadcenter",fixture);
        assertEquals("#/downloadcenter",a.where());
        HubWeb web=ActivityCopyTest.find(a.findViewById(android.R.id.content));
        assertNotNull(web);
        assertEquals("https://fixture.invalid/#/downloadcenter",web.at());
        BottomMenu.save(a,List.of("#/downloadcenter"));
        BottomMenu bar=ReflectionHelpers.getField(a,"bottomMenu");
        bar.refresh();
        assertNotNull(bar.findViewWithTag("bottom-shortcut-#/downloadcenter"));
        JSONObject delegated=new JSONObject("{user:'fixture-delegate',session:'synthetic',person:true,menu:[]}");
        Hub.saveMe(c,delegated);
        assertFalse(MenuPins.allowed(c,t.key));
        assertNull(LauncherShortcuts.find(c,t.key));
    }
}
