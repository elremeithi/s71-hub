package app.shelf.sync;

import android.view.View;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34})
public class MenuModeTest {
    @Test public void cloudBlocksColdQrAndMobileDoesNotEnableNetworkJobs() throws Exception {
        android.content.Context c=RuntimeEnvironment.getApplication();
        Hub.saveMe(c,new JSONObject("{menuMode:{hidden:['phone-qr']}}"));
        assertFalse(QrScanner.enabled(c));
        assertTrue(Robolectric.buildActivity(QrScanner.class).create().get().isFinishing());
        Hub.saveMe(c,new JSONObject("{menuMode:{hidden:['phone-ticker']}}"));
        assertTrue(QrScanner.enabled(c));
        TickerActivity t=Robolectric.buildActivity(TickerActivity.class).setup().get();
        assertFalse(Release314Test.find(t.findViewById(android.R.id.content),"Enable crypto ticker").isEnabled());
        assertFalse(CryptoTicker.enabled(c));
        Hub.saveMe(c,new JSONObject("{menuMode:{hidden:[]}}"));
        assertFalse(CryptoTicker.enabled(c));
    }

    @Test public void drawerUsesCachedOwnerPreferencesWithoutActivation() throws Exception {
        android.content.Context c=RuntimeEnvironment.getApplication();
        Hub.saveAddresses(c,"https://fixture.invalid","");
        for (String hidden : new String[]{"phone-battery","phone-sync",""}) {
            Hub.saveMe(c,new JSONObject("{menu:[],menuMode:{hidden:['"+hidden+"']}}"));
            BrowseActivity a=Release314Test.menu();
            View root=a.findViewById(android.R.id.content);
            assertEquals(!hidden.equals("phone-battery"),Release314Test.find(root,"Battery monitor")!=null);
            assertEquals(!hidden.equals("phone-sync"),Release314Test.find(root,"Sync folders")!=null);
            assertNotNull(Release314Test.find(root,"Settings"));
            assertNotNull(Release314Test.find(root,"Alerts"));
            assertFalse(CryptoTicker.enabled(a));
            Release314Test.tap(a,"Settings");
            assertEquals("#/settings",a.where());
        }
    }
}
