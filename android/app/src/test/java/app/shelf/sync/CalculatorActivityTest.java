package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.os.*;
import android.widget.*;
import android.view.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class CalculatorActivityTest {
    Application c;
    @Before public void setup(){
        c=RuntimeEnvironment.getApplication();
        c.getSharedPreferences("offline-calculator-v1",Context.MODE_PRIVATE).edit().clear().commit();
        if(Build.VERSION.SDK_INT>=33)shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
    }
    private void key(CalculatorActivity a,String label){
        View v=a.findViewById(android.R.id.content).findViewWithTag("calculator-key-"+label);
        assertNotNull(label,v);assertTrue(v.performClick());
    }
    private void control(CalculatorActivity a,String desc){
        View v=Release314Test.find(a.findViewById(android.R.id.content),desc);
        assertNotNull(desc,v);assertTrue(v.performClick());
    }
    private String result(CalculatorActivity a){
        return ((TextView)a.findViewById(android.R.id.content).findViewWithTag("calculator-result")).getText().toString();
    }
    private String expression(CalculatorActivity a){
        return ((TextView)a.findViewById(android.R.id.content).findViewWithTag("calculator-expression")).getText().toString();
    }
    @Test public void routeIsLocalAndAvailableWithoutAuthentication(){
        Hub.forget(c);
        Go.Target target=LauncherShortcuts.find(c,"do:calculator");
        assertNotNull(target);
        assertTrue(MenuPins.local(c,target.key));assertFalse(MenuPins.remote(target.key));
        assertNotNull(Go.find(c,target.key));
        Intent pin=LauncherShortcuts.info(c,target).getIntent();
        assertEquals("do:calculator",pin.getStringExtra(MenuPins.EXTRA));
        DoActivity a=Robolectric.buildActivity(DoActivity.class,pin).create().get();
        Intent launch=shadowOf(a).getNextStartedActivity();
        assertEquals(CalculatorActivity.class.getName(),launch.getComponent().getClassName());
    }
    @Test public void drawerAndWidgetActuallyOpenCalculator(){
        BrowseActivity browse=Release314Test.menu();
        Release314Test.tap(browse,"Calculator");
        Intent route=shadowOf(browse).getNextStartedActivity();
        assertEquals(CalculatorActivity.class.getName(),route.getComponent().getClassName());
        android.appwidget.AppWidgetManager wm=c.getSystemService(android.appwidget.AppWidgetManager.class);
        android.appwidget.AppWidgetProviderInfo provider=new android.appwidget.AppWidgetProviderInfo();
        provider.provider=new ComponentName(c,AllShortcutsWidget.class);
        shadowOf(wm).putWidgetInfo(63,provider);
        AllShortcutsWidget.save(c,63,false,java.util.List.of("do:calculator"));
        Intent tap=LauncherShortcuts.intent(c,"do:calculator").setData(android.net.Uri.parse("raidpilot-shortcut-widget:63"));
        ShortcutLaunchActivity activity=Robolectric.buildActivity(ShortcutLaunchActivity.class,tap).create().get();
        assertEquals(CalculatorActivity.class.getName(),shadowOf(activity).getNextStartedActivity().getComponent().getClassName());
        assertNotNull(LauncherShortcuts.find(c,"do:calculator"));
        org.json.JSONObject menu=Hub.me(c);
        try{menu.put("menuMode",new org.json.JSONObject("{hidden:['phone-calculator']}"));}catch(Exception e){throw new AssertionError(e);}
        Hub.saveMe(c,menu);
        assertNull(LauncherShortcuts.find(c,"do:calculator"));
        ShortcutLaunchActivity disabled=Robolectric.buildActivity(ShortcutLaunchActivity.class,tap).create().get();
        assertNull(shadowOf(disabled).getNextStartedActivity());
    }
    @Test public void decimalButtonsContinueNewEntryAndErrors(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        for(String k:new String[]{"0",".","1","+","0",".","2","="})key(a,k);
        assertEquals("0.3",result(a));
        for(String k:new String[]{"×","1","0","="})key(a,k);
        assertEquals("3",result(a));
        key(a,"4");assertEquals("4",expression(a));
        for(String k:new String[]{"÷","0","="})key(a,k);
        assertEquals("Cannot divide by zero",result(a));
        key(a,"⌫");key(a,"2");key(a,"=");assertEquals("2",result(a));
        View root=a.findViewById(android.R.id.content);
        assertNull(Release314Test.find(root,"Toggle scientific keypad"));
        assertNull(Release314Test.find(root,"Degrees, tap for radians"));
        assertNull(Release314Test.find(root,"Radians, tap for degrees"));
        assertNull(root.findViewWithTag("calculator-key-sin"));
        key(a,"AC");
        for(String k:new String[]{"(","2","+","3",")","×","4","="})key(a,k);
        assertEquals("20",result(a));
    }
    @Test public void multiZerosAtStartAfterOperatorsFractionalAndCompleted(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        key(a,"000");key(a,"00");assertEquals("0",expression(a));
        key(a,"7");key(a,"00");key(a,"000");assertEquals("700000",expression(a));
        key(a,"+");key(a,"00");key(a,"3");key(a,"000");key(a,"=");assertEquals("703000",result(a));
        key(a,"=");assertEquals("703000",result(a));
        key(a,"×");key(a,"2");key(a,"=");assertEquals("1406000",result(a));
        key(a,"000");assertEquals("0",expression(a));
        key(a,".");key(a,"00");key(a,"000");key(a,"1");
        assertEquals("0.000001",expression(a));
        key(a,"=");assertEquals("0.000001",result(a));
        key(a,"AC");key(a,"−");key(a,"000");key(a,"1");key(a,"00");
        assertEquals("−100",expression(a));key(a,"=");assertEquals("-100",result(a));
    }
    @Test public void multiZeroInsertionIsAtomicAtExpressionLimit(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        ClipboardManager cm=c.getSystemService(ClipboardManager.class);
        StringBuilder full=new StringBuilder();
        for(int i=0;i<510;i++)full.append('1');
        cm.setPrimaryClip(ClipData.newPlainText("fixture",full.toString()));
        control(a,"Paste local arithmetic expression");
        key(a,"000");assertEquals(full.toString(),expression(a));
        key(a,"00");assertEquals(full+"00",expression(a));
        key(a,"0");assertEquals(full+"00",expression(a));
    }
    private ScrollView layout(CalculatorActivity a,int width,int height){
        ScrollView scroll=a.findViewById(android.R.id.content).findViewWithTag("calculator-layout");
        if(Build.VERSION.SDK_INT>=30){
            scroll.dispatchApplyWindowInsets(new WindowInsets.Builder()
                .setInsets(WindowInsets.Type.statusBars(),android.graphics.Insets.of(0,24,0,0))
                .setInsets(WindowInsets.Type.navigationBars(),android.graphics.Insets.of(0,0,10,28))
                .setVisible(WindowInsets.Type.systemBars(),true).build());
            assertEquals(28,scroll.getPaddingBottom());
        }
        scroll.measure(View.MeasureSpec.makeMeasureSpec(Ui.dp(a,width),View.MeasureSpec.EXACTLY),
            View.MeasureSpec.makeMeasureSpec(Ui.dp(a,height),View.MeasureSpec.EXACTLY));
        scroll.layout(0,0,Ui.dp(a,width),Ui.dp(a,height));
        return scroll;
    }
    private android.graphics.Rect bounds(ScrollView sv,View v){
        android.graphics.Rect r=new android.graphics.Rect(0,0,v.getWidth(),v.getHeight());
        sv.offsetDescendantRectToMyCoords(v,r);
        return r;
    }
    private void checkClearPair(CalculatorActivity a,ScrollView sv){
        View ac=sv.findViewWithTag("calculator-key-AC");
        View back=sv.findViewWithTag("calculator-key-⌫");
        assertSame(ac.getParent(),back.getParent());
        ViewGroup row=(ViewGroup)ac.getParent();
        assertEquals(row.indexOfChild(ac)+1,row.indexOfChild(back));
        assertEquals("Clear all",ac.getContentDescription());
        assertEquals("Delete last character",back.getContentDescription());
        assertTrue(bounds(sv,back).left-bounds(sv,ac).right>=Ui.dp(a,3));
        for(View v:new View[]{ac,back}){
            assertTrue(v.getWidth()>=Ui.dp(a,48));
            assertTrue(v.getHeight()>=Ui.dp(a,48));
        }
    }
    @Test public void adjacentKeysDeleteOneOrClearAll(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        key(a,"1");key(a,"2");key(a,"3");key(a,"⌫");
        assertEquals("12",expression(a));
        key(a,"AC");assertEquals("0",expression(a));
        key(a,"(");key(a,"5");key(a,"+");key(a,"5");key(a,")");key(a,"%");key(a,"=");
        assertEquals("0.1",result(a));
    }
    @Test @Config(qualifiers="w360dp-h800dp-port")
    public void tallPhoneKeypadIsLargeAndBottomAlignedEvenWithFullHistory(){
        org.json.JSONArray rows=new org.json.JSONArray();
        try{for(int i=0;i<100;i++)rows.put(new org.json.JSONObject().put("input",i+"+1").put("output",""+(i+1)));}
        catch(Exception e){throw new AssertionError(e);}
        c.getSharedPreferences("offline-calculator-v1",0).edit().putBoolean("remember",true)
            .putString("history",rows.toString()).commit();
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        ScrollView sv=layout(a,360,800);
        checkClearPair(a,sv);
        View eq=sv.findViewWithTag("calculator-key-=");
        View history=sv.findViewWithTag("calculator-history-scroll");
        View keypad=sv.findViewWithTag("calculator-keypad");
        assertTrue("large keys "+eq.getHeight(),eq.getHeight()>=Ui.dp(a,60));
        assertTrue("history viewport "+history.getHeight(),history.getHeight()>=Ui.dp(a,52));
        assertTrue(bounds(sv,history).bottom<bounds(sv,keypad).top);
        int bottom=bounds(sv,eq).bottom;
        assertTrue("bottom = "+bottom+", screen "+sv.getHeight(),Math.abs(sv.getHeight()-sv.getPaddingBottom()-bottom)<=Ui.dp(a,6));
        assertTrue("keypad near bottom child="+sv.getChildAt(0).getHeight()+" viewport="+sv.getHeight()+" padTop="+sv.getPaddingTop()+" padBottom="+sv.getPaddingBottom()+" scrollY="+sv.getScrollY()+" eq="+bounds(sv,eq),sv.getChildAt(0).getHeight()<=sv.getHeight()-sv.getPaddingTop()-sv.getPaddingBottom());
        assertNotNull(Release314Test.find(history,"Use result 1 from 0+1"));
    }
    @Test @Config(qualifiers="w800dp-h360dp-land")
    public void landscapeKeepsLargeKeysBottomAndHistoryAtSide(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        ScrollView sv=layout(a,800,360);
        checkClearPair(a,sv);
        View eq=sv.findViewWithTag("calculator-key-=");
        View history=sv.findViewWithTag("calculator-history-scroll");
        View keypad=sv.findViewWithTag("calculator-keypad");
        assertTrue(eq.getHeight()>=Ui.dp(a,48));
        assertTrue(eq.getWidth()>=Ui.dp(a,48));
        assertTrue(bounds(sv,history).right<=bounds(sv,keypad).left);
        assertTrue("landscape keypad available child="+sv.getChildAt(0).getHeight()+" viewport="+sv.getHeight()+" padTop="+sv.getPaddingTop()+" padBottom="+sv.getPaddingBottom()+" scrollY="+sv.getScrollY()+" eq="+bounds(sv,eq)+" keyheight="+eq.getHeight(),bounds(sv,eq).bottom<=sv.getHeight()-sv.getPaddingBottom());
        assertTrue(Math.abs(sv.getHeight()-sv.getPaddingBottom()-bounds(sv,eq).bottom)<=Ui.dp(a,6));
    }
    @Test @Config(qualifiers="w320dp-h480dp-port")
    public void shortPhoneCanScrollToEveryKeyWithoutShrinkingTouchTargets(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        ScrollView sv=layout(a,320,480);
        checkClearPair(a,sv);
        View eq=sv.findViewWithTag("calculator-key-=");
        assertTrue(eq.getHeight()>=Ui.dp(a,48));
        assertTrue(eq.getWidth()>=Ui.dp(a,48));
        sv.scrollTo(0,sv.getChildAt(0).getHeight());
        assertTrue("last row reachable",bounds(sv,eq).bottom-sv.getScrollY()<=sv.getHeight()-sv.getPaddingBottom());
    }
    @Test public void privateHistoryOptInAndLocalClipboard(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        ClipboardManager cm=c.getSystemService(ClipboardManager.class);
        cm.setPrimaryClip(ClipData.newPlainText("fixture","fixture value"));
        for(String k:new String[]{"2","+","3","="})key(a,k);
        assertEquals("fixture value",cm.getPrimaryClip().getItemAt(0).getText().toString());
        assertFalse(c.getSharedPreferences("offline-calculator-v1",0).contains("history"));
        control(a,"Copy result to device clipboard");
        assertEquals("5",cm.getPrimaryClip().getItemAt(0).getText().toString());
        assertTrue(cm.getPrimaryClipDescription().getExtras().getBoolean(QrScanner.LOCAL_CLIP));
        assertTrue(cm.getPrimaryClipDescription().getExtras().getBoolean("android.content.extra.IS_SENSITIVE"));
        control(a,"Calculation history");
        AlertDialog dialog=ShadowAlertDialog.getLatestAlertDialog();
        View switchView=Release314Test.find(dialog.getWindow().getDecorView(),"Remember history");
        // Some Robolectric versions return no content-description match for an unlabelled switch.
        if(switchView==null)switchView=findSwitch(dialog.getWindow().getDecorView());
        assertNotNull(switchView);switchView.performClick();
        ShadowAlertDialog.getLatestAlertDialog().dismiss();
        for(String k:new String[]{"AC","9","="})key(a,k);
        assertTrue(c.getSharedPreferences("offline-calculator-v1",0).getString("history","").contains("9"));
        View inline=a.findViewById(android.R.id.content).findViewWithTag("calculator-history-panel");
        assertNotNull(Release314Test.find(inline,"Use result 9 from 9"));
        key(a,"AC");
        assertTrue(Release314Test.find(inline,"Use result 9 from 9").performClick());
        assertEquals("9",result(a));
        CalculatorActivity b=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        control(b,"Calculation history");
        Switch sw=findSwitch(ShadowAlertDialog.getLatestAlertDialog().getWindow().getDecorView());
        assertTrue(sw.isChecked());sw.performClick();
        assertFalse(c.getSharedPreferences("offline-calculator-v1",0).contains("history"));
    }
    private Switch findSwitch(View v){
        if(v instanceof Switch)return (Switch)v;
        if(v instanceof ViewGroup){ViewGroup g=(ViewGroup)v;for(int i=0;i<g.getChildCount();i++){Switch s=findSwitch(g.getChildAt(i));if(s!=null)return s;}}
        return null;
    }
    @Test public void pasteRejectsNonMathAndNeverOpensContent(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        ClipboardManager cm=c.getSystemService(ClipboardManager.class);
        cm.setPrimaryClip(ClipData.newPlainText("fixture","2*(3+4)"));
        control(a,"Paste local arithmetic expression");
        assertEquals("14",result(a));
        cm.setPrimaryClip(ClipData.newPlainText("fixture","https://example.invalid"));
        control(a,"Paste local arithmetic expression");
        assertEquals("14",result(a));
        cm.setPrimaryClip(ClipData.newRawUri("fixture",android.net.Uri.parse("content://example.invalid/secret")));
        control(a,"Paste local arithmetic expression");
        assertEquals("14",result(a));
        assertNull(shadowOf(a).getNextStartedActivity());
    }
}
