package app.shelf.sync;

import android.app.AlertDialog;
import android.content.Context;
import android.content.Intent;
import android.view.View;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import org.robolectric.util.ReflectionHelpers;
import java.util.List;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;
import static app.shelf.sync.Release314Test.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35},qualifiers="w360dp-h800dp-port")
public class FavoritesPageTest {
    Context c;
    @Before public void setup()throws Exception{
        c=RuntimeEnvironment.getApplication();
        if(android.os.Build.VERSION.SDK_INT>=33)shadowOf((android.app.Application)c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        Hub.saveMe(c,new JSONObject("{user:'fixture',menu:[{id:'timeline',name:'Timeline'}]}"));
    }
    Intent main(){return new Intent(c,BrowseActivity.class).setAction(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER);}
    BrowseActivity launch(Intent intent){return Robolectric.buildActivity(BrowseActivity.class,intent).setup().get();}
    FavoritesPage page(BrowseActivity a){return ReflectionHelpers.getField(a,"favorites");}
    @Test public void launchAddOpenReorderRemove(){
        BrowseActivity a=launch(main());
        assertEquals(FavoritesPage.KEY,a.where());
        assertTrue(((java.util.Map<?,?>)ReflectionHelpers.getField(a,"webs")).isEmpty());
        tap(a,"Add a favorite");
        AlertDialog d=ShadowAlertDialog.getLatestAlertDialog();
        android.widget.ListView items=d.getWindow().getDecorView().findViewWithTag("favorites-picker-list");
        android.widget.EditText filter=d.getWindow().getDecorView().findViewWithTag("favorites-picker-search");
        filter.setText("calculator");
        int index=0;
        while(index<items.getCount()&&!items.getItemAtPosition(index).toString().startsWith("Calculator"))index++;
        assertTrue(index<items.getCount());
        items.performItemClick(null,index,index);
        assertTrue(DrawerGroups.favorite(a,"do:calculator"));
        tap(a,"Calculator");
        assertEquals(CalculatorActivity.class.getName(),shadowOf(a).getNextStartedActivity().getComponent().getClassName());
        assertTrue(DrawerGroups.toggle(a,"do:battery"));
        page(a).refresh();
        tap(a,"Edit");tap(a,"Move up Battery monitor");tap(a,"Done");
        BrowseActivity b=launch(main());
        assertEquals(List.of("do:battery","do:calculator"),DrawerGroups.favorites(b));
        tap(b,"Edit");tap(b,"Remove Battery monitor");b.onBackPressed();
        assertEquals(List.of("do:calculator"),DrawerGroups.favorites(b));
        assertNotNull(find(page(b),"Edit"));
    }
    @Test public void settingsDashboardAndBack(){
        BrowseActivity a=launch(main());
        tap(a,"Menu");tap(a,"Settings");tap(a,"Default page");
        ShadowAlertDialog.getLatestAlertDialog().getListView().performItemClick(null,1,1);
        assertFalse(DrawerGroups.favoritesFirst(c));
        BrowseActivity b=launch(main());
        assertEquals("#/home",b.where());
        tap(b,"Menu");tap(b,"Favorites");assertEquals(FavoritesPage.KEY,b.where());
        b.onBackPressed();assertEquals("#/home",b.where());
        a.onBackPressed();
        Drawer drawer=ReflectionHelpers.getField(a,"drawer");
        assertTrue(drawer.isOpen());
        a.onBackPressed();BackDrawerTest.hint(a);
        a.onBackPressed();assertTrue(a.isFinishing());
    }
    @Test public void explicitRouteAndRestore(){
        BrowseActivity a=launch(BrowseActivity.at(c,"#/timeline"));
        assertEquals("#/timeline",a.where());
        var ctl=Robolectric.buildActivity(BrowseActivity.class,main()).setup();
        tap(ctl.get(),"Open Dashboard");
        assertEquals("#/home",ctl.get().where());
        ctl.recreate();
        assertEquals("#/home",ctl.get().where());
        ctl.get().onBackPressed();assertEquals(FavoritesPage.KEY,ctl.get().where());
    }
    @Test public void warmOrdinaryLauncherAndExplicitPinDoNotBreakResume(){
        var ctl=Robolectric.buildActivity(BrowseActivity.class,main()).setup();
        BrowseActivity a=ctl.get();
        assertEquals(FavoritesPage.KEY,a.where());
        tap(a,"Open Dashboard");assertEquals("#/home",a.where());
        ctl.pause().resume();assertEquals("#/home",a.where()); // unrelated resume is not a launcher action
        ctl.newIntent(main());assertEquals(FavoritesPage.KEY,a.where());
        ctl.newIntent(BrowseActivity.at(c,"#/timeline"));assertEquals("#/timeline",a.where());
        ctl.newIntent(BrowseActivity.at(c,FavoritesPage.KEY));assertEquals(FavoritesPage.KEY,a.where());
        ctl.newIntent(BrowseActivity.at(c,"#/home"));assertEquals("#/home",a.where());
        ctl.newIntent(main().putExtra("go","#/timeline"));assertEquals("#/timeline",a.where()); // explicit extra wins
        ctl.newIntent(main());assertEquals(FavoritesPage.KEY,a.where());
    }
    @Test public void pinnedFavoritesColdAndWarmUseSameGrid(){
        Go.Target target=LauncherShortcuts.find(c,FavoritesPage.KEY);assertNotNull(target);
        Intent pin=LauncherShortcuts.info(c,target).getIntent();
        assertEquals(FavoritesPage.KEY,pin.getStringExtra(MenuPins.EXTRA));
        DoActivity router=Robolectric.buildActivity(DoActivity.class,pin).create().get();
        Intent dest=shadowOf(router).getNextStartedActivity();
        assertEquals(BrowseActivity.class.getName(),dest.getComponent().getClassName());
        assertEquals(FavoritesPage.KEY,dest.getStringExtra("go"));
        assertEquals(FavoritesPage.KEY,launch(dest).where());
        var ctl=Robolectric.buildActivity(BrowseActivity.class,BrowseActivity.at(c,"#/timeline")).setup();
        ctl.newIntent(dest);assertEquals(FavoritesPage.KEY,ctl.get().where());
    }
    @Test public void stalePermissionsAndCommands()throws Exception{
        DrawerGroups.save(c,List.of("do:calculator","#/server","do:send","do:sync","do:wake","do:unlock","win:1","https://example.invalid"));
        BrowseActivity a=launch(main());
        View card=page(a).findViewWithTag("favorite-open-do:calculator");
        assertNotNull(card);
        assertNotNull(page(a).findViewWithTag("favorite-open-#/server"));
        assertEquals(2,DrawerGroups.favorites(a).size());
        Hub.saveMe(a,new JSONObject("{user:'other',person:true,menu:[],menuMode:{hidden:['phone-calculator']}}"));
        card.performClick();
        assertNull(shadowOf(a).getNextStartedActivity());
        assertNull(page(a).findViewWithTag("favorite-open-#/server"));
        assertNull(page(a).findViewWithTag("favorite-open-do:calculator"));
        tap(a,"Edit");tap(a,"Remove Unavailable slot 1");
        assertEquals(List.of("#/server"),DrawerGroups.favorites(a));
    }
    @Test public void gridOptionsKeepOrderAndPaginate(){
        BrowseActivity a=launch(main());
        List<String> keys=BottomMenu.available(a).stream().map(t->t.key).filter(DrawerGroups::stable).filter(k->MenuPins.ready(a,k)).distinct().limit(17).toList();
        assertTrue("fixture needs more than one 3x3 page",keys.size()>9);
        DrawerGroups.save(a,keys);page(a).refresh();
        assertEquals(3,DrawerGroups.gridColumns(c));assertEquals(3,DrawerGroups.gridRows(c));
        assertNotNull(page(a).findViewWithTag("favorite-open-"+keys.get(0)));
        assertNull(page(a).findViewWithTag("favorite-open-"+keys.get(9)));
        tap(a,"Next favorites page");assertNotNull(page(a).findViewWithTag("favorite-open-"+keys.get(9)));
        tap(a,"Change favorites grid");AlertDialog d=ShadowAlertDialog.getLatestAlertDialog();
        android.widget.NumberPicker columns=d.getWindow().getDecorView().findViewWithTag("favorite-grid-columns");
        android.widget.NumberPicker rows=d.getWindow().getDecorView().findViewWithTag("favorite-grid-rows");
        columns.setValue(4);rows.setValue(4);assertEquals(4,columns.getValue());assertEquals(4,rows.getValue());d.getButton(AlertDialog.BUTTON_POSITIVE).performClick();shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(4,DrawerGroups.gridColumns(c));assertEquals(4,DrawerGroups.gridRows(c));
        assertEquals(keys,DrawerGroups.favorites(c));
        BrowseActivity b=launch(main());assertEquals(4,DrawerGroups.gridColumns(b));assertEquals(keys,DrawerGroups.favorites(b));
        assertNotNull(page(b).findViewWithTag("favorite-open-"+keys.get(9)));
        DrawerGroups.saveGrid(c,2,5);page(b).refresh();assertEquals(2,DrawerGroups.gridColumns(c));assertEquals(5,DrawerGroups.gridRows(c));
        DrawerGroups.saveGrid(c,-9,99);assertEquals(1,DrawerGroups.gridColumns(c));assertEquals(8,DrawerGroups.gridRows(c));
    }
    @Test @Config(qualifiers="w320dp-h480dp-port") public void compactAndFullList(){
        DrawerGroups.save(c,List.of("do:calculator","do:battery","do:alarms","do:prayer","do:buttons","do:brightness"));
        BrowseActivity a=launch(main());
        FavoritesPage page=page(a);
        assertNotNull(find(page,"Add a favorite"));
        assertTrue(DrawerGroups.toggle(a,"do:pair"));
        assertEquals(7,DrawerGroups.favorites(a).size());
        page.refresh();
        tap(a,"Edit");
        int width=Ui.dp(a,320),height=Ui.dp(a,360);
        page.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(height,View.MeasureSpec.EXACTLY));
        page.layout(0,0,width,height);
        View button=find(page,"Remove Calculator");
        assertTrue(button.getWidth()>=Ui.dp(a,48)&&button.getHeight()>=Ui.dp(a,48));
        android.graphics.Rect r=new android.graphics.Rect(0,0,button.getWidth(),button.getHeight());
        page.offsetDescendantRectToMyCoords(button,r);
        assertTrue(r.right<=width);
        assertTrue(page.canScrollVertically(1));
    }
}
