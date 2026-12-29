package app.shelf.sync;

import android.content.Context;
import android.os.Looper;
import android.view.KeyEvent;
import android.view.View;
import android.view.ViewGroup;
import android.widget.SearchView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.After;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;

import java.util.concurrent.TimeUnit;
import java.util.function.Predicate;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = {26, 34})
public class SearchTest {
    private static final String HUB = "https://raidpilot.example";
    private final Context context = RuntimeEnvironment.getApplication();

    @After public void clearClips() { ClipService.items.clear(); }

    @Test public void searchIsOneFixedShortcutAndNeverReorderedAsAnApp() throws Exception {
        assertNull(Go.find(context, "#/search"));
        Hub.saveAddresses(context, HUB, "");
        Hub.saveMe(context, new JSONObject().put("menu", new JSONArray()
                .put(new JSONObject().put("id", "search").put("name", "Search"))
                .put(new JSONObject().put("id", "documents").put("name", "Documents"))));
        assertEquals(1, Go.all(context).stream().filter(t -> t.key.equals("#/search")).count());
        assertEquals(Go.Kind.PAGE, Go.find(context, "#/search").kind);
        assertEquals(1, Hub.menu(context).size());
        assertEquals("documents", Hub.menu(context).get(0).id);
    }

    private static View find(View root, Predicate<View> matches) {
        if (matches.test(root)) return root;
        if (root instanceof ViewGroup g) {
            for (int i = 0; i < g.getChildCount(); i++) {
                View hit = find(g.getChildAt(i), matches);
                if (hit != null) return hit;
            }
        }
        return null;
    }

    private static KeyEvent key(int modifiers) {
        return new KeyEvent(1, 1, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_K, 0, modifiers);
    }

    @Test public void onlyEnrolledHubCanPresentRemotePhoneApprovals() {
        assertTrue(HubUrl.reviewPage(HUB, HUB + "/#/home"));
        assertFalse(HubUrl.reviewPage(HUB, HUB + "/app/shelf/"));
        assertFalse(HubUrl.reviewPage(HUB, HUB + ".example/#/home"));
        assertFalse(HubUrl.reviewPage(HUB, HUB + ":8443/#/home"));
        assertFalse(HubUrl.reviewPage(HUB, "http://raidpilot.example/#/home"));
        assertFalse(HubUrl.reviewPage(HUB, null));
    }

    @Test public void toolbarAndKeyboardUseTheSignedInHub() {
        Hub.saveAddresses(context, HUB, "");
        BrowseActivity a = Robolectric.buildActivity(BrowseActivity.class).create().get();
        View root = a.findViewById(android.R.id.content);
        View button = find(root, v -> "Search everything".equals(v.getContentDescription()));
        HubWeb hub = (HubWeb) find(root, v -> v instanceof HubWeb);
        assertNotNull(button);
        assertEquals(View.VISIBLE, button.getVisibility());
        hub.loaded = true;
        assertTrue(button.performClick());
        assertTrue(shadowOf(hub).getLastEvaluatedJavascript().contains("/search"));

        hub.loadUrl(HUB + "/#/search/water%20bill");
        assertTrue(a.dispatchKeyShortcutEvent(key(KeyEvent.META_CTRL_ON)));
        assertTrue(shadowOf(hub).getLastEvaluatedJavascript().contains("focus()"));
        assertEquals(HUB + "/#/search/water%20bill", hub.at());
        assertTrue(a.dispatchKeyShortcutEvent(key(KeyEvent.META_META_ON)));
        assertFalse(a.dispatchKeyShortcutEvent(key(KeyEvent.META_CTRL_ON | KeyEvent.META_SHIFT_ON)));

        a.moved(hub, HUB + "/login");
        assertEquals(View.GONE, button.getVisibility());
        assertFalse(a.onSearchRequested());
    }

    @Test public void searchOpensTheSelectedResultAndBackKeepsTheQuery() throws Exception {
        Hub.saveAddresses(context, HUB, "");
        Hub.saveMe(context, new JSONObject().put("menu", new JSONArray().put(new JSONObject()
                .put("id", "flowchat").put("name", "Flowchat").put("path", "/app/flowchat/"))));
        BrowseActivity a = Robolectric.buildActivity(BrowseActivity.class).create().get();
        a.open("app:flowchat", true);
        assertTrue(a.onSearchRequested());
        assertEquals("#/search", a.where());

        View root = a.findViewById(android.R.id.content);
        HubWeb hub = (HubWeb) find(root, v -> v instanceof HubWeb w && w.hub());
        String query = HUB + "/#/search/water%20bill";
        hub.loadUrl(query);
        hub.loaded = true;
        String message = HUB + "/app/flowchat/#msg-123";
        assertTrue(a.route(hub, message));
        assertEquals("app:flowchat", a.where());
        HubWeb chat = (HubWeb) find(root, v -> v instanceof HubWeb w && !w.hub());
        assertEquals(message, chat.at());
        a.onBackPressed();
        assertEquals("#/search", a.where());
        assertEquals(query, hub.at());
    }

    private static JSONObject clip(String id, String text, String from) throws Exception {
        return new JSONObject().put("id", id).put("kind", "text").put("text", text).put("from", from);
    }

    private static boolean visible(View root, String text) {
        View v = find(root, node -> node instanceof TextView t && text.contentEquals(t.getText()));
        if (v == null) return false;
        while (v != root) {
            if (v.getVisibility() != View.VISIBLE) return false;
            v = (View) v.getParent();
        }
        return true;
    }

    @Test public void historyMatchesTextAndDeviceAndKeepsFilteringIncomingItems() throws Exception {
        ClipClient.sp(context).edit().putString("hub", HUB).putString("token", "test").putBoolean("on", false).apply();
        ClipService.items.add(clip("1", "Water bill", "Office PC"));
        ClipService.items.add(clip("2", "فاتورة", "Tablet"));
        ClipActivity a = Robolectric.buildActivity(ClipActivity.class).create().start().resume().get();
        View root = a.findViewById(android.R.id.content);
        SearchView search = (SearchView) find(root, v -> v instanceof SearchView);
        assertNotNull(search);
        search.setQuery("  OFFICE pc  ", false);
        assertTrue(visible(root, "Water bill"));
        assertFalse(visible(root, "فاتورة"));
        search.setQuery("فاتورة", false);
        assertTrue(visible(root, "فاتورة"));
        assertFalse(visible(root, "Water bill"));
        search.setQuery("TRAIN", false);
        assertTrue(visible(root, "Nothing matches."));
        ClipService.items.add(clip("3", "Train ticket", "Laptop"));
        shadowOf(Looper.getMainLooper()).idleFor(2, TimeUnit.SECONDS);
        assertTrue(visible(root, "Train ticket"));
        assertFalse(visible(root, "Nothing matches."));
        assertFalse(visible(root, "Water bill"));
        search.setQuery("", false);
        assertTrue(visible(root, "Water bill"));
        assertTrue(visible(root, "فاتورة"));
        assertTrue(visible(root, "Train ticket"));
    }
}
