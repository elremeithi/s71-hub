package app.shelf.sync;

import android.app.Application;
import android.graphics.Color;
import android.graphics.Bitmap;
import android.graphics.drawable.BitmapDrawable;
import android.graphics.drawable.Drawable;
import android.view.View;
import android.widget.ImageView;
import android.widget.TextView;
import android.widget.LinearLayout;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.annotation.GraphicsMode;
import org.robolectric.util.ReflectionHelpers;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35},qualifiers="w360dp-h640dp")
public class BrandIconsTest {
    private Application c;
    @Before public void setup() throws Exception {
        c=RuntimeEnvironment.getApplication();
        if(android.os.Build.VERSION.SDK_INT>=33) shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        Hub.saveAddresses(c,"https://fixture.invalid","");
        Hub.saveMe(c,new JSONObject("{user:'fixture',session:'synthetic',menu:[{id:'pihole',name:'Pi-hole'},{id:'immich',name:'Immich'},{id:'vaultwarden',name:'Vaultwarden'},{id:'timeline',name:'Timeline'},{id:'places',name:'Places'}]}"));
    }
    @Test public void verifiedServiceArtworkRoutesAndNeutralTint() throws Exception {
        String[] ids={"pihole","immich","vaultwarden","fastdav","flowchat","raidpilot","shelf","syncking","dialdeck"};
        String[] assets={"pihole.svg","immich.svg","vaultwarden.svg","NOTICE.txt","pihole-license.txt","agpl-license.txt"};
        java.util.Set<Integer> distinct=new java.util.HashSet<>();
        for(String id:ids) {
            int icon=Hub.icon(c,id);
            assertTrue(id,BrandIcons.isLogo(icon));
            assertTrue(id,distinct.add(icon));
            assertEquals(Color.TRANSPARENT,BrandIcons.tint(icon,Color.YELLOW));
            Drawable d=c.getDrawable(icon);
            assertNotNull(d);
            assertTrue(id,d instanceof BitmapDrawable);
            Bitmap image=((BitmapDrawable)d).getBitmap();
            assertEquals(192,image.getWidth());
            assertEquals(192,image.getHeight());
        }
        assertEquals(R.drawable.hub_app,Hub.icon(c,"unknown-new"));
        assertEquals(Color.YELLOW,BrandIcons.tint(R.drawable.hub_home,Color.YELLOW));
        for(String asset:assets) try(java.io.InputStream in=c.getAssets().open("brand-assets/"+asset)) { assertTrue(in.read()!=-1); }
    }
    @Test public void timelineAndPlacesRemainDistinctAcrossMenusAndShortcuts() {
        assertEquals(R.drawable.hub_timeline,Hub.icon(c,"timeline"));
        assertEquals(R.drawable.hub_places,Hub.icon(c,"places"));
        assertNotEquals(Hub.icon(c,"timeline"),Hub.icon(c,"places"));
        assertEquals(R.drawable.hub_timeline,LauncherShortcuts.find(c,"#/timeline").icon);
        assertEquals(R.drawable.hub_timeline,LauncherShortcuts.find(c,"do:record").icon);
        Go.Target place=LauncherShortcuts.find(c,"#/places");
        if(place==null)place=LauncherShortcuts.find(c,"do:places");
        assertNotNull(place);
        assertEquals(R.drawable.hub_places,place.icon);
        assertFalse(LauncherShortcuts.same("#/timeline",place.key));
        assertEquals(R.drawable.hub_timeline,Go.find(c,"do:record").icon);
    }
    @Test public void realDrawerAndBottomUseUntintedServiceIcons() {
        BrowseActivity host=Robolectric.buildActivity(BrowseActivity.class).setup().get();
        BottomMenu.save(c,java.util.List.of("#/pihole","#/immich"));
        BottomMenu bottom=ReflectionHelpers.getField(host,"bottomMenu");
        bottom.refresh();
        TextView pi=(TextView)bottom.findViewWithTag("bottom-shortcut-#/pihole");
        assertNotNull(pi);Drawable icon=pi.getCompoundDrawables()[1];
        assertTrue(icon instanceof BitmapDrawable);
        assertNull(icon.getColorFilter());
        Release314Test.tap(host,"Menu");
        Release314Test.tap(host,"Devices & network");
        Drawer drawer=ReflectionHelpers.getField(host,"drawer");
        View name=Release314Test.find(drawer,"Pi-hole");
        assertNotNull(name);
        LinearLayout row=(LinearLayout)name.getParent();
        ImageView image=(ImageView)row.getChildAt(0);
        assertTrue(image.getDrawable() instanceof BitmapDrawable);
        assertNull(image.getColorFilter());
    }
    @Test @GraphicsMode(GraphicsMode.Mode.NATIVE) @Config(sdk=35)
    public void realWidgetRowsAndPiholeWidgetKeepOfficialColors() {
        View dedicated=Widgets.pihole(c).apply(c,new android.widget.FrameLayout(c));
        assertColors(((ImageView)dedicated.findViewById(R.id.icon)).getDrawable());
        assertEquals("Pi-hole",((TextView)dedicated.findViewById(R.id.title)).getText().toString());
        boolean found=false;
        for(android.widget.RemoteViews row:WidgetList.lines(c,AllShortcutsWidget.KIND,7)) {
            View v=row.apply(c,new android.widget.FrameLayout(c));
            if("Pi-hole".contentEquals(((TextView)v.findViewById(R.id.name)).getText())) {
                assertColors(((ImageView)v.findViewById(R.id.icon)).getDrawable());
                found=true;break;
            }
        }
        assertTrue(found);
    }
    private void assertColors(Drawable d) {
        Bitmap b=Bitmap.createBitmap(72,72,Bitmap.Config.ARGB_8888);
        d.setBounds(0,0,72,72);
        d.draw(new android.graphics.Canvas(b));
        assertColors(b);
    }
    private void assertColors(Bitmap rendered) {
        boolean red=false,green=false;
        for(int y=0;y<rendered.getHeight();y++) for(int x=0;x<rendered.getWidth();x++) {
            int v=rendered.getPixel(x,y);
            if(Color.red(v)>130&&Color.green(v)<80&&Color.blue(v)<80)red=true;
            if(Color.green(v)>130&&Color.red(v)<80&&Color.blue(v)<100)green=true;
        }
        assertTrue("original red and green visible in rendered logo",red&&green);
    }
    @Test @GraphicsMode(GraphicsMode.Mode.NATIVE) @Config(sdk=35) public void actualLauncherBitmapRetainsPiHoleRedAndGreen() {
        Go.Target target=LauncherShortcuts.find(c,"#/pihole");
        assertNotNull(target);
        Bitmap rendered=Go.picture(c,target);
        assertColors(rendered);
    }
}
