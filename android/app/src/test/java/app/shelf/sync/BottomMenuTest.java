package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.view.*;
import android.widget.*;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.util.ReflectionHelpers;
import java.util.*;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class BottomMenuTest {
    Application c;
    JSONObject me;
    BrowseActivity a;
    BottomMenu bar;
    @Before public void setup() throws Exception {
        c=RuntimeEnvironment.getApplication();
        if(android.os.Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        me=new JSONObject("{user:'fixture',session:'synthetic',menu:[{id:'office',name:'Office'}]}");
        Hub.saveMe(c,me);
        a=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        a.base="https://fixture.invalid";
        a.signedOut=false;
        bar=ReflectionHelpers.getField(a,"bottomMenu");
        bar.refresh();
    }
    private View view(String tag) { return bar.findViewWithTag(tag); }
    @Test public void actualBrowseRootHasDefaultMenuAndFourShortcuts() {
        assertNotNull(bar.getParent());
        assertNotNull(view("bottom-menu-button"));
        assertEquals(List.of(BottomMenu.MENU,FavoritesPage.KEY,"#/home","#/search","do:alerts"),BottomMenu.load(a));
        for(String k:BottomMenu.load(a)) assertNotNull(view(BottomMenu.MENU.equals(k)?"bottom-menu-button":"bottom-shortcut-"+k));
        view("bottom-menu-button").performClick();
        Drawer drawer=ReflectionHelpers.getField(a,"drawer");
        assertTrue(drawer.isOpen());
        a.onBackPressed();
        assertTrue(drawer.isOpen());BackDrawerTest.cancelExit(a);
    }
    @Test public void favoritesBottomOpensSameGridAndCustomMigration(){
        assertTrue(BottomMenu.available(a).stream().anyMatch(x->FavoritesPage.KEY.equals(x.key)));
        assertNotNull(view("bottom-shortcut-"+FavoritesPage.KEY));
        view("bottom-shortcut-"+FavoritesPage.KEY).performClick();
        assertEquals(FavoritesPage.KEY,a.where());
        assertNotNull(a.findViewById(android.R.id.content).findViewWithTag(FavoritesPage.KEY));
        SharedPreferences p=c.getSharedPreferences("bottom-menu-v1",Context.MODE_PRIVATE);
        p.edit().remove("favorites-defaults-v3").putString("destinations-v2","[\"nav:menu\",\"#/home\",\"#/search\",\"do:alerts\",\"do:qr\"]").apply();
        assertEquals(BottomMenu.defaults(a),BottomMenu.load(a)); // untouched older default
        BottomMenu.save(a,List.of(BottomMenu.MENU,"#/home","#/search","do:alerts","do:qr"));
        assertFalse(BottomMenu.contains(BottomMenu.load(a),FavoritesPage.KEY)); // explicit saved preferences stay
        p.edit().remove("favorites-defaults-v3").putString("destinations-v2","[\"do:qr\",\"#/home\",\"do:alerts\",\"#/search\",\"nav:menu\"]").apply();
        List<String> custom=List.of("do:qr","#/home","do:alerts","#/search",BottomMenu.MENU);
        assertEquals(custom,BottomMenu.load(a));
        bar.addFavorites(()->{});
        AlertDialog confirm=ShadowAlertDialog.getLatestAlertDialog();
        confirm.getButton(DialogInterface.BUTTON_NEGATIVE).performClick();
        assertEquals(custom,BottomMenu.load(a));
        bar.addFavorites(()->{});
        confirm=ShadowAlertDialog.getLatestAlertDialog();
        confirm.getListView().performItemClick(null,0,0);
        assertEquals(List.of(FavoritesPage.KEY,"#/home","do:alerts","#/search",BottomMenu.MENU),BottomMenu.load(a));
        assertNotNull(view("bottom-shortcut-"+FavoritesPage.KEY));
    }
    @Test @Config(qualifiers="w320dp-h640dp") public void customBackCanBeTappedThreeTimesThroughRoot(){
        BottomMenu.save(a,List.of(BottomMenu.BACK,"do:battery"));
        bar.refresh();
        Drawer drawer=ReflectionHelpers.getField(a,"drawer");
        ViewGroup root=ReflectionHelpers.getField(a,"root");
        for(int i=0;i<3;i++){
            root.measure(View.MeasureSpec.makeMeasureSpec(640,View.MeasureSpec.EXACTLY),
                    View.MeasureSpec.makeMeasureSpec(1280,View.MeasureSpec.EXACTLY));
            root.layout(0,0,640,1280);
            View target=view("bottom-shortcut-"+BottomMenu.BACK);
            android.graphics.Rect rect=new android.graphics.Rect();
            target.getDrawingRect(rect);root.offsetDescendantRectToMyCoords(target,rect);
            assertTrue(rect.width()>0 && rect.height()>0);
            if(i==1) assertTrue(drawer.getBottom()<=rect.top);
            long now=android.os.SystemClock.uptimeMillis();
            for(int action:new int[]{MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP}){
                MotionEvent e=MotionEvent.obtain(now,now+action,action,rect.centerX(),rect.centerY(),0);
                try {assertTrue(root.dispatchTouchEvent(e));} finally {e.recycle();}
            }
            shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(250));
            assertTrue(drawer.isOpen());
            if(i==1) BackDrawerTest.hint(a);
        }
        assertTrue(a.isFinishing());
    }
    @Test public void persistenceOrderEmptyAndValidation() {
        assertEquals(List.of("do:places","do:qr","do:battery","#/home","#/search"),
                BottomMenu.clean(List.of("do:places","#/places","https://fixture.invalid","do:qr","do:qr","do:battery","#/home","#/search")));
        BottomMenu.save(a,List.of("do:battery","do:qr"));
        bar.refresh();
        assertNotNull(view("bottom-shortcut-do:battery"));
        assertNull(view("bottom-shortcut-#/home"));
        assertEquals(List.of("do:battery","do:qr"),BottomMenu.load(a));
        BottomMenu.save(a,List.of());
        bar.refresh();
        assertTrue(BottomMenu.load(a).isEmpty());
        assertNull(view("bottom-menu-button"));
        assertEquals(View.GONE,bar.getVisibility());
        assertNotNull(Release314Test.find(a.findViewById(android.R.id.content),"Menu"));
        assertNull(view("bottom-shortcut-do:qr"));
    }
    @Test public void editorCancelAndSaveAndReset() {
        BottomMenu.save(a,List.of("do:battery","do:qr"));
        bar.refresh();
        view("bottom-shortcut-do:battery").performLongClick();
        AlertDialog d=ShadowAlertDialog.getLatestAlertDialog();
        d.getWindow().getDecorView().findViewWithTag("bottom-up-do:qr").performClick();
        d.getButton(DialogInterface.BUTTON_NEGATIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(List.of("do:battery","do:qr"),BottomMenu.load(a));
        view("bottom-shortcut-do:battery").performLongClick();
        d=ShadowAlertDialog.getLatestAlertDialog();
        d.getWindow().getDecorView().findViewWithTag("bottom-up-do:qr").performClick();
        d.getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(List.of("do:qr","do:battery"),BottomMenu.load(a));
        view("bottom-shortcut-do:battery").performLongClick();
        d=ShadowAlertDialog.getLatestAlertDialog();
        d.getWindow().getDecorView().findViewWithTag("bottom-edit-reset").performClick();
        d.getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(BottomMenu.defaults(a),BottomMenu.load(a));
    }
    @Test public void disabledAndSignedOutAreNotVisibleAndStaleTapIsDenied() throws Exception {
        BottomMenu.save(a,List.of("#/office","do:battery","do:send","do:unlock"));
        bar.refresh();
        View office=view("bottom-shortcut-#/office");
        assertNotNull(office);
        assertNotNull(view("bottom-shortcut-do:battery"));
        assertNull(view("bottom-shortcut-do:send"));
        assertNull(view("bottom-shortcut-do:unlock"));
        a.signedOut=true;
        while(shadowOf(a).getNextStartedActivity()!=null) {}
        office.performClick();
        assertNull(shadowOf(a).getNextStartedActivity());
        bar.refresh();
        assertNull(view("bottom-shortcut-#/office"));
        assertEquals(4,BottomMenu.load(a).size());
        a.signedOut=false;
        Hub.saveMe(c,me.put("menuMode",new JSONObject("{hidden:['phone-battery','office']}")));
        bar.refresh();
        assertNull(view("bottom-shortcut-#/office"));
        assertNull(view("bottom-shortcut-do:battery"));
    }
    @Test public void menuLayoutAt360AndKeyboardInsets() {
        int width=Ui.dp(a,360);
        bar.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(0,View.MeasureSpec.UNSPECIFIED));
        bar.layout(0,0,width,bar.getMeasuredHeight());
        View menu=view("bottom-menu-button");
        assertTrue(menu.getMeasuredWidth()>=Ui.dp(a,48));
        assertTrue(menu.getMeasuredHeight()>=Ui.dp(a,48));
        assertEquals(0,menu.getLeft());
        for(String k:BottomMenu.load(a)) {
            View v=view(BottomMenu.MENU.equals(k)?"bottom-menu-button":"bottom-shortcut-"+k);
            assertTrue(k,v.getMeasuredWidth()>=Ui.dp(a,48));
            assertTrue(k,v.getMeasuredHeight()>=Ui.dp(a,48));
        }
        if(android.os.Build.VERSION.SDK_INT>=30) {
            View root=ReflectionHelpers.getField(a,"root");
            View content=ReflectionHelpers.getField(a,"content");
            root.dispatchApplyWindowInsets(new WindowInsets.Builder()
                .setInsets(WindowInsets.Type.navigationBars(),android.graphics.Insets.of(0,0,24,36))
                .setVisible(WindowInsets.Type.navigationBars(),true).build());
            assertEquals(36,content.getPaddingBottom());
            assertEquals(View.VISIBLE,bar.getVisibility());
            root.dispatchApplyWindowInsets(new WindowInsets.Builder()
                .setInsets(WindowInsets.Type.ime(),android.graphics.Insets.of(0,0,0,180)).setVisible(WindowInsets.Type.ime(),true).build());
            assertEquals(180,content.getPaddingBottom());
            assertEquals(View.GONE,bar.getVisibility());
        }
    }
    @Test public void upgradeKeepsOldChoicesAndLeftSlotCanBeReplaced() {
        SharedPreferences p=c.getSharedPreferences("bottom-menu-v1",Context.MODE_PRIVATE);
        p.edit().remove("destinations-v2").putString("destinations","[\"do:battery\",\"do:qr\"]").apply();
        assertEquals(List.of(BottomMenu.MENU,"do:battery","do:qr"),BottomMenu.load(a));
        assertTrue(p.contains("destinations-v2"));
        bar.refresh();
        view("bottom-menu-button").performLongClick();
        AlertDialog editor=ShadowAlertDialog.getLatestAlertDialog();
        editor.getWindow().getDecorView().findViewWithTag("bottom-replace-"+BottomMenu.MENU).performClick();
        AlertDialog choices=ShadowAlertDialog.getLatestAlertDialog();
        ListView options=choices.getListView();
        int position=-1;
        for(int i=0;i<options.getCount();i++) if("Back".equals(options.getItemAtPosition(i))) position=i;
        assertTrue(position>=0);
        options.performItemClick(null,position,options.getItemIdAtPosition(position));
        shadowOf(android.os.Looper.getMainLooper()).idle();
        editor.getButton(DialogInterface.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(List.of(BottomMenu.BACK,"do:battery","do:qr"),BottomMenu.load(a));
        assertNull(view("bottom-menu-button"));
        View back=view("bottom-shortcut-"+BottomMenu.BACK);
        assertNotNull(back); assertEquals(0,((ViewGroup)back.getParent()).indexOfChild(back));
        Drawer drawer=ReflectionHelpers.getField(a,"drawer");
        assertFalse(back.isLongClickable());
        back.performLongClick();assertFalse(drawer.isOpen()); // Android may display its standard tooltip.
        back.performClick();assertTrue(drawer.isOpen());
        back.performClick();assertTrue(drawer.isOpen());
        BackDrawerTest.cancelExit(a);
        Release314Test.tap(a,"Menu"); assertTrue(drawer.isOpen());
        LinearLayout list=ReflectionHelpers.getField(drawer,"list");
        assertNotNull(list.findViewWithTag("drawer-group-SETTINGS"));
        Release314Test.tap(a,"Settings");
        assertNotNull(Release314Test.find(list,"Customize bottom menu"));
    }
    @Test public void onlyHomeOffersCustomNavigationHold(){
        BottomMenu.save(a,List.of(BottomMenu.BACK,BottomMenu.HOME,BottomMenu.RECENTS));
        ButtonActions.prefs(a).edit().putString("back","menu").putString("recents","device_settings").putString("home","device_settings").apply();
        bar.refresh();
        View back=view("bottom-shortcut-"+BottomMenu.BACK);
        View home=view("bottom-shortcut-"+BottomMenu.HOME);
        View recents=view("bottom-shortcut-"+BottomMenu.RECENTS);
        assertNotNull(back);assertNotNull(home);assertNotNull(recents);
        assertFalse(back.isLongClickable());assertFalse(recents.isLongClickable());
        assertTrue(home.isLongClickable());
        assertEquals("Recents",recents.getContentDescription());
        while(shadowOf(a).getNextStartedActivity()!=null){}
        recents.performLongClick();
        assertNull(shadowOf(a).getNextStartedActivity());
        assertEquals("device_settings",ButtonActions.action(a,"home"));
    }
    @Test public void secondBottomSearchTapFocusesExistingQuery(){
        View search=view("bottom-shortcut-#/search");
        assertNotNull(search);
        HubWeb hub=((Map<String,HubWeb>)ReflectionHelpers.getField(a,"webs")).get("hub");
        hub.loaded=true;
        assertTrue(search.performClick());
        assertTrue(shadowOf(hub).getLastEvaluatedJavascript().contains("/search"));
        String query=a.base+"/#/search/water%20bill";
        hub.loadUrl(query);
        a.moved(hub,query);
        bar.refresh();
        search=view("bottom-shortcut-#/search");
        assertTrue(search.performClick());
        assertTrue(shadowOf(hub).getLastEvaluatedJavascript().contains("q.focus()"));
        assertEquals(query,hub.at());
        assertEquals("#/search",a.where());
        android.view.inputmethod.InputMethodManager ime=a.getSystemService(android.view.inputmethod.InputMethodManager.class);
        shadowOf(hub).getLastEvaluatedJavascriptCallback().onReceiveValue("true");
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertTrue(shadowOf(ime).isSoftInputVisible());
        a.moved(hub,a.base+"/login");
        bar.refresh();
        assertNull(view("bottom-shortcut-#/search"));
    }
    @Test public void shelfAtTopRemovesDuplicateServerSectionAndKeepsSavedConnection() throws Exception {
        Prefs.Server s = new Prefs.Server();
        s.name = "s71"; s.url = "https://standalone-fixture.invalid";
        long id=Prefs.save(c,s); Prefs.setCurrent(c,id);
        Hub.saveMe(c,me.put("menu",new org.json.JSONArray("[{id:'shelf',name:'Shelf',path:'/app/shelf/'},{id:'office',name:'Office'}]")));
        Drawer drawer=ReflectionHelpers.getField(a,"drawer");
        drawer.open();
        Release314Test.tap(a,"Files & sync");
        assertNotNull(Release314Test.find(drawer,"Shelf"));
        assertNull(Release314Test.find(drawer,"Shelf servers"));
        assertNull(Release314Test.find(drawer,"s71"));
        a.onBackPressed();
        assertNotNull(Release314Test.find(drawer,"Server")); // unrelated administration stays visible
        assertNotNull(Prefs.server(c,id));
        assertEquals(id,Prefs.current(c).id);
        assertEquals("https://standalone-fixture.invalid",Prefs.server(c,id).url);
        assertNotNull(LauncherShortcuts.find(c,"srv:"+id)); // existing routes/shortcuts remain usable
    }

    @Test public void standaloneShelfFallbackRemainsWhenTopShelfUnavailable() throws Exception {
        Prefs.Server s = new Prefs.Server();
        s.name = "Standalone fixture"; s.url = "https://standalone-fixture.invalid";
        Prefs.save(c,s);
        Drawer drawer=ReflectionHelpers.getField(a,"drawer");
        drawer.open();
        Release314Test.tap(a,"Files & sync");
        assertNotNull(Release314Test.find(drawer,"Shelf servers"));
        assertNotNull(Release314Test.find(drawer,"Standalone fixture"));
        drawer.close();
        Hub.saveMe(c,me.put("menu",new org.json.JSONArray("[{id:'shelf',name:'Shelf',path:'/app/shelf/'}]")));
        a.signedOut=true;
        drawer.open();
        Release314Test.tap(a,"Files & sync");
        assertNotNull(Release314Test.find(drawer,"Shelf servers"));
        assertNotNull(Release314Test.find(drawer,"Standalone fixture"));
    }

    @Test public void launchesViaCheckedDispatcher() {
        BottomMenu.save(a,List.of("#/office","do:battery"));
        bar.refresh();
        while(shadowOf(a).getNextStartedActivity()!=null) {}
        view("bottom-shortcut-do:battery").performClick();
        assertEquals(BatteryActivity.class.getName(),shadowOf(a).getNextStartedActivity().getComponent().getClassName());
        view("bottom-shortcut-#/office").performClick();
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(BrowseActivity.class.getName(),i.getComponent().getClassName());
        assertEquals("#/office",i.getStringExtra(MenuPins.EXTRA));
    }
}
