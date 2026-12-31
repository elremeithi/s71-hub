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
    @Test public void decimalButtonsContinueNewEntryErrorsAndScientific(){
        CalculatorActivity a=Robolectric.buildActivity(CalculatorActivity.class).setup().get();
        for(String k:new String[]{"0",".","1","+","0",".","2","="})key(a,k);
        assertEquals("0.3",result(a));
        for(String k:new String[]{"×","1","0","="})key(a,k);
        assertEquals("3",result(a));
        key(a,"4");assertEquals("4",expression(a));
        for(String k:new String[]{"÷","0","="})key(a,k);
        assertEquals("Cannot divide by zero",result(a));
        key(a,"⌫");key(a,"2");key(a,"=");assertEquals("2",result(a));
        control(a,"Toggle scientific keypad");key(a,"AC");
        for(String k:new String[]{"sin","3","0",")","="})key(a,k);
        assertEquals("0.5",result(a));key(a,"AC");control(a,"Degrees, tap for radians");
        for(String k:new String[]{"sin","π","÷","6",")","="})key(a,k);
        assertEquals("0.5",result(a));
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
