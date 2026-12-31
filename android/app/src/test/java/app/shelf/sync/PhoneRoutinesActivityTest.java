package app.shelf.sync;

import android.app.*;
import android.content.*;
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
public class PhoneRoutinesActivityTest {
    Application c;
    @Before public void setup(){c=RuntimeEnvironment.getApplication();PhoneRoutines.prefs(c).edit().clear().commit();}
    @Test public void defaultsDisabledAndRouteAvailableOffline(){
        assertFalse(PhoneRoutines.enabled(c));
        assertFalse(PhoneRoutines.shizukuEnabled(c));
        assertFalse(PhoneRoutines.locationEnabled(c));
        Go.Target t=LauncherShortcuts.find(c,"do:routines");assertNotNull(t);assertFalse(MenuPins.remote(t.key));
        Intent i=LauncherShortcuts.info(c,t).getIntent();
        DoActivity a=Robolectric.buildActivity(DoActivity.class,i).create().get();
        assertEquals(PhoneRoutinesActivity.class.getName(),shadowOf(a).getNextStartedActivity().getComponent().getClassName());
        PhoneRoutinesActivity view=Robolectric.buildActivity(PhoneRoutinesActivity.class).setup().get();
        assertNotNull(Release314Test.find(view.findViewById(android.R.id.content),"Enable automations on this phone"));
        assertTrue(PhoneRoutines.rules(c).isEmpty());
    }
    @Test public void createThroughUiPreviewDoesNotExecuteAndSaveDisabled(){
        PhoneRoutinesActivity a=Robolectric.buildActivity(PhoneRoutinesActivity.class).setup().get();
        Release314Test.tap(a,"+ Create routine");
        AlertDialog d=ShadowAlertDialog.getLatestAlertDialog();
        assertTrue(d.isShowing());
        shadowOf(android.os.Looper.getMainLooper()).idle();
        EditText name=(EditText)d.getWindow().getDecorView().findViewWithTag("routine-input-Routine name");
        assertNotNull(name);name.setText("Fixture routine");
        d.getButton(AlertDialog.BUTTON_NEUTRAL).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        AlertDialog preview=ShadowAlertDialog.getLatestAlertDialog();assertTrue(preview.isShowing());assertNotSame(d,preview);
        assertTrue(PhoneRoutines.rules(c).isEmpty());assertEquals(0,PhoneRoutines.history(c).length());
        preview.dismiss();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        d.getButton(AlertDialog.BUTTON_POSITIVE).performClick();
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(1,PhoneRoutines.rules(c).size());
        PhoneRoutineEngine.Rule rule=PhoneRoutines.rules(c).get(0);
        assertEquals("Fixture routine",rule.name);assertFalse(rule.enabled);
        assertEquals("Skipped: changed or disabled",PhoneRoutines.action(c,rule));
        assertEquals(0,PhoneRoutines.history(c).length());
    }
    @Test public void evaluateThroughActualActionAndDeduplicate(){
        PhoneRoutineEngine.Rule r=new PhoneRoutineEngine.Rule();r.enabled=true;r.name="Fixture reminder";
        java.time.ZonedDateTime now=java.time.ZonedDateTime.now();
        r.minute=now.getHour()*60+now.getMinute();
        r.action=PhoneRoutineEngine.Action.REMINDER;
        assertTrue(PhoneRoutines.save(c,r));
        if(android.os.Build.VERSION.SDK_INT>=33)shadowOf(c).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
        NotificationManager manager=c.getSystemService(NotificationManager.class);
        shadowOf(manager).setNotificationsEnabled(true);
        PhoneRoutines.evaluate(c);assertEquals(0,PhoneRoutines.history(c).length());
        PhoneRoutines.prefs(c).edit().putBoolean(PhoneRoutines.KEY_ACTIVE,true).commit();
        PhoneRoutines.evaluate(c);
        assertEquals(1,PhoneRoutines.history(c).length());
        assertEquals("Reminder posted",PhoneRoutines.history(c).optJSONObject(0).optString("result"));
        assertNotNull(manager.getNotificationChannel(PhoneRoutines.CHANNEL));
        PhoneRoutines.evaluate(c);assertEquals(1,PhoneRoutines.history(c).length());
        PhoneRoutines.prefs(c).edit().putBoolean(PhoneRoutines.KEY_ACTIVE,false).commit();
        PhoneRoutines.evaluate(c);assertEquals(1,PhoneRoutines.history(c).length());
    }
    @Test public void stateDedupPersistsAcrossEditAndNoShizukuActionWithoutGlobalOptIn(){
        PhoneRoutineEngine.Rule r=new PhoneRoutineEngine.Rule();r.enabled=true;r.action=PhoneRoutineEngine.Action.SAVER_ON;
        assertTrue(PhoneRoutines.save(c,r));
        PhoneRoutineEngine.State s=new PhoneRoutineEngine.State();s.lastRun=1234;s.dateToken="2026-12-31";
        PhoneRoutines.prefs(c).edit().putString("state-"+r.id,s.json().toString()).commit();
        r.enabled=false;assertTrue(PhoneRoutines.save(c,r));
        assertEquals(1234,PhoneRoutines.state(c,r.id).lastRun);
        assertEquals("2026-12-31",PhoneRoutines.state(c,r.id).dateToken);
        r.enabled=true;PhoneRoutines.save(c,r);
        // Direct fixture preference update avoids starting real workers; action must reject Shizuku before shell.
        PhoneRoutines.prefs(c).edit().putBoolean(PhoneRoutines.KEY_ACTIVE,true).commit();
        assertEquals("Blocked: Shizuku opt-in or permission unavailable",PhoneRoutines.action(c,r));
        assertFalse(PhoneRoutines.shizukuEnabled(c));
        PhoneRoutines.prefs(c).edit().putBoolean(PhoneRoutines.KEY_ACTIVE,false).commit();
    }
}
