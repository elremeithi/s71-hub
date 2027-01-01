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
        android.widget.ListView items=d.getListView();
        int index=0;
        while(index<items.getCount()&&!items.getItemAtPosition(index).toString().startsWith("Calculator ·"))index++;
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
        tap(b,"Menu");tap(b,"Favorites home");assertEquals(FavoritesPage.KEY,b.where());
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
    @Test @Config(qualifiers="w320dp-h480dp-port") public void compactAndFullList(){
        DrawerGroups.save(c,List.of("do:calculator","do:battery","do:alarms","do:prayer","do:buttons","do:brightness"));
        BrowseActivity a=launch(main());
        FavoritesPage page=page(a);
        assertNull(find(page,"Add a favorite"));
        assertFalse(DrawerGroups.toggle(a,"do:pair"));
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
