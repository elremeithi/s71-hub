package app.shelf.sync;
import android.content.*;
import android.view.*;
import android.webkit.JsPromptResult;
import org.json.JSONArray;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowToast;
import java.lang.reflect.Proxy;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34})
public class ActivityCopyTest {
    static final String HUB="https://fixture.invalid";
    static HubWeb find(View v) {
        if (v instanceof HubWeb w && w.hub()) return w;
        if (v instanceof ViewGroup g) for(int i=0;i<g.getChildCount();i++){
            HubWeb w=find(g.getChildAt(i)); if(w!=null)return w;
        }
        return null;
    }
    static JsPromptResult prompt() throws Exception {
        Class<?> receiver=Class.forName("android.webkit.JsResult$ResultReceiver");
        var ctor=JsPromptResult.class.getDeclaredConstructor(receiver);
        ctor.setAccessible(true);
        return ctor.newInstance(Proxy.newProxyInstance(receiver.getClassLoader(),new Class[]{receiver},(o,m,args)->null));
    }
    @Test public void dashboardClipboard() throws Exception {
        Hub.saveAddresses(RuntimeEnvironment.getApplication(), HUB, "");
        var c=Robolectric.buildActivity(BrowseActivity.class).create().start().visible().windowFocusChanged(true);
        BrowseActivity a=c.get();
        HubWeb w=find(a.findViewById(android.R.id.content));
        assertNotNull(w);
        String page=HUB+"/#/home";
        w.loadUrl(page);
        w.getWebViewClient().onPageFinished(w,page);
        assertTrue(shadowOf(w).getLastEvaluatedJavascript().contains("#v-activity .act-row"));
        String js=shadowOf(w).getLastEvaluatedJavascript();
        assertTrue(js.contains("56px") && js.contains("--unraid-orange"));
        assertEquals("Other\n13% CPU", ActivityCopy.format("[\"Other: /private/hidden-scan.jpg\",\"13% CPU · hidden-scan.jpg\"]"));
        String text="probably a library scan or another scheduled task (jellyfin) · moving about 1.1 GB/s, mostly in memory (not the disks) · 13% CPU";
        String payload=new JSONArray().put("Container: Jellyfin").put(text).toString();
        ClipboardManager cb=a.getSystemService(ClipboardManager.class);
        assertTrue(w.getWebChromeClient().onJsPrompt(w,page,w.activityCopy.channel,payload,prompt()));
        assertEquals("Container: Jellyfin\n"+text,cb.getPrimaryClip().getItemAt(0).getText().toString());
        assertEquals("Activity copied",ShadowToast.getTextOfLatestToast());
        assertEquals("Other: inotifywait\n13% CPU · 2 processes",ActivityCopy.format("[\"Other: inotifywait\",\"13% CPU · 2 processes\"]"));
        assertEquals("Container\n13% CPU",ActivityCopy.format("[\"Container: /private/disk\",\"--token=abc · 13% CPU\"]"));
        assertFalse(ActivityCopy.allowed("hub",HUB,HUB+"/app/other/"));
        assertFalse(ActivityCopy.allowed("hub",HUB,HUB+".elsewhere/"));
        assertTrue(ActivityCopy.allowed("app:raidpilot",HUB,HUB+"/app/raidpilot/"));
    }
}
