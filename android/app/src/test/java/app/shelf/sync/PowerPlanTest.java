package app.shelf.sync;

import android.app.Activity;
import android.app.AlarmManager;
import android.app.AlertDialog;
import android.content.Intent;
import android.os.BatteryManager;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Switch;
import android.widget.TextView;

import androidx.work.Configuration;
import androidx.work.testing.WorkManagerTestInitHelper;

import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;

import java.time.ZonedDateTime;

import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = {26, 34})
public class PowerPlanTest {
    private final App app = (App) RuntimeEnvironment.getApplication();
    private final PowerPlan plan = new PowerPlan(Power.sp(app));
    private final ZonedDateTime monday = ZonedDateTime.parse("2026-12-28T22:00+04:00");

    @Before public void startWork() {
        WorkManagerTestInitHelper.initializeTestWorkManager(app, new Configuration.Builder()
                .setExecutor(Runnable::run).setTaskExecutor(Runnable::run).build());
    }

    @After public void stopWork() { WorkManagerTestInitHelper.closeWorkDatabase(); }

    @Test public void settingsMergeOnlyTouchesPortableFields() throws Exception {
        ClipClient.sp(app).edit().putString("token", "private").putString("hub", "https://private.test").apply();
        org.json.JSONObject values = PhoneSync.snapshot(app);
        assertEquals(14, values.length());
        assertFalse(values.has("token"));
        assertFalse(values.has("hub"));
        values.put("saving.percent", 33).put("small", 0).put("notifyAll", 1);
        PhoneSync.apply(app, values);
        assertTrue(PhoneSync.same(values, PhoneSync.snapshot(app)));
        assertEquals("private", ClipClient.token(app));
        org.json.JSONObject bad = new org.json.JSONObject(values.toString()).put("super.percent", 0);
        try { PhoneSync.apply(app, bad); fail("invalid settings accepted"); }
        catch (org.json.JSONException expected) { }
        assertTrue(PhoneSync.same(values, PhoneSync.snapshot(app)));
    }

    @Test public void disabledByDefaultAndInvalidWindowsRejected() {
        assertFalse(plan.enabled());
        assertEquals(Power.OFF, plan.evaluate(monday, 1, false).mode);
        assertEquals(Long.MAX_VALUE, plan.evaluate(monday, 1, false).next);
        plan.saving.scheduled = true;
        plan.saving.days = 0;
        assertNotNull(plan.error());
        plan.saving.days = 1;
        plan.saving.end = plan.saving.start;
        assertNotNull(plan.error());
        plan.saving.scheduled = false;
        plan.saving.battery = plan.superSaving.battery = true;
        plan.superSaving.percent = plan.saving.percent;
        assertNotNull(plan.error());
        plan.superSaving.percent--;
        assertNull(plan.error());
    }

    @Test public void overnightUsesStartDayAndExactBoundaries() {
        plan.saving.scheduled = true;
        plan.saving.days = 1;
        PowerPlan.State before = plan.evaluate(monday.minusSeconds(1), -1, true);
        assertEquals(Power.OFF, before.mode);
        assertEquals(monday.toInstant().toEpochMilli(), before.next);
        assertEquals(Power.SAVING, plan.evaluate(monday, -1, true).mode);
        ZonedDateTime end = monday.plusHours(9);
        PowerPlan.State morning = plan.evaluate(end.minusSeconds(1), 100, true);
        assertEquals(Power.SAVING, morning.mode);
        assertEquals(end.toInstant().toEpochMilli(), morning.next);
        PowerPlan.State after = plan.evaluate(end, 100, false);
        assertEquals(Power.OFF, after.mode);
        assertEquals(monday.plusWeeks(1).toInstant().toEpochMilli(), after.next);
        assertEquals(Power.OFF, plan.evaluate(monday.plusDays(1), 100, false).mode);
    }

    @Test public void overlappingSchedulesAndBatteryPriority() {
        plan.saving.scheduled = plan.superSaving.scheduled = true;
        plan.saving.battery = plan.superSaving.battery = true;
        assertEquals(Power.SAVING, plan.evaluate(monday, 15, true).mode);
        assertEquals(Power.SUPER, plan.evaluate(monday, 15, false).mode);
        PowerPlan.State night = plan.evaluate(monday, 16, false);
        assertEquals(Power.SAVING, night.mode);
        assertEquals(monday.plusHours(2).toInstant().toEpochMilli(), night.next);
        assertEquals(Power.SUPER, plan.evaluate(monday.plusHours(2), 100, true).mode);
        assertEquals(Power.SAVING, plan.evaluate(monday.plusHours(8), 100, true).mode);
        ZonedDateTime noon = monday.minusHours(10);
        assertEquals(Power.SAVING, plan.evaluate(noon, 30, false).mode);
        assertEquals(Power.OFF, plan.evaluate(noon, 31, false).mode);
        assertEquals(Power.OFF, plan.evaluate(noon, -1, false).mode);
        assertEquals(Power.OFF, plan.evaluate(noon, 0, true).mode);
    }

    @Test public void skippedAndRepeatedClockTimesHaveOneBoundary() {
        plan.saving.scheduled = true;
        plan.saving.start = 150;
        plan.saving.end = 240;
        ZonedDateTime spring = ZonedDateTime.parse("2026-03-29T01:59:59+01:00[Europe/Berlin]");
        assertEquals(spring.plusSeconds(1).toInstant().toEpochMilli(), plan.evaluate(spring, 90, false).next);
        assertEquals(Power.SAVING, plan.evaluate(spring.plusSeconds(1), 90, false).mode);
        ZonedDateTime autumn = ZonedDateTime.parse("2026-10-25T02:00+01:00[Europe/Berlin]");
        assertEquals(Power.SAVING, plan.evaluate(autumn, 90, false).mode);
    }

    private Intent battery(int level, boolean plugged) {
        return new Intent(Intent.ACTION_BATTERY_CHANGED).putExtra(BatteryManager.EXTRA_SCALE, 200)
                .putExtra(BatteryManager.EXTRA_LEVEL, level).putExtra(BatteryManager.EXTRA_PLUGGED, plugged ? 1 : 0);
    }

    @Test public void batteryEventsHonorManualOverrideAndRestoreTheOriginalLevel() {
        assertEquals(-1, PowerAutomation.percent(null));
        assertEquals(-1, PowerAutomation.percent(battery(-1, false)));
        assertEquals(-1, PowerAutomation.percent(battery(201, false)));
        assertEquals(15, PowerAutomation.percent(battery(30, false)));
        Power.sp(app).edit().putInt("level", Power.SAVING).apply();
        plan.saving.battery = plan.superSaving.battery = true;
        Power.automatic(app, Power.OFF, plan);
        app.power.onReceive(app, battery(50, false));
        assertEquals(Power.SAVING, Power.target(app));
        Power.set(app, Power.OFF);
        app.power.onReceive(app, battery(48, false));
        assertEquals(Power.OFF, Power.level(app));
        app.power.onReceive(app, battery(30, false));
        assertEquals(Power.SUPER, Power.level(app));
        app.power.onReceive(app, battery(30, true));
        assertEquals(Power.OFF, Power.target(app));
        assertEquals(Power.SAVING, Power.level(app));
    }

    private long alarms() {
        return shadowOf(app.getSystemService(AlarmManager.class)).getScheduledAlarms().stream()
                .filter(a -> a.operation != null)
                .map(a -> shadowOf(a.operation).getSavedIntent().getComponent())
                .filter(c -> c != null && c.getClassName().equals(PowerAutomation.class.getName())).count();
    }

    @Test public void alarmsAreReplacedOnClockChangeAndCancelledOnDisable() {
        plan.saving.scheduled = plan.superSaving.battery = true;
        app.power.configure(app, plan, true);
        assertEquals(2, alarms());
        new PowerAutomation().onReceive(app, new Intent(Intent.ACTION_TIMEZONE_CHANGED));
        assertEquals(2, alarms());
        plan.saving.scheduled = plan.superSaving.battery = false;
        app.power.configure(app, plan, true);
        assertEquals(0, alarms());
        assertFalse(new PowerPlan(Power.sp(app)).enabled());
        assertEquals(Power.OFF, Power.level(app));
    }

    private static View find(View view, String text) {
        if (text.contentEquals(String.valueOf(view.getContentDescription()))
                || (view instanceof TextView t && text.contentEquals(t.getText()))) return view;
        if (view instanceof ViewGroup g) {
            for (int i = 0; i < g.getChildCount(); i++) {
                View result = find(g.getChildAt(i), text);
                if (result != null) return result;
            }
        }
        return null;
    }

    @Test public void dialogCancelDiscardsDraftAndSavePersistsBothModes() {
        Activity a = Robolectric.buildActivity(Activity.class).setup().get();
        Power.choose(a, () -> {});
        AlertDialog chooser = ShadowAlertDialog.getLatestAlertDialog();
        find(chooser.getWindow().getDecorView(), "Schedule & battery").performClick();
        AlertDialog settings = ShadowAlertDialog.getLatestAlertDialog();
        find(settings.getWindow().getDecorView(), "Saving · Schedule").performClick();
        settings.getButton(AlertDialog.BUTTON_NEGATIVE).performClick();
        assertFalse(new PowerPlan(Power.sp(app)).enabled());
        PowerSettings.show(a, () -> {});
        settings = ShadowAlertDialog.getLatestAlertDialog();
        View root = settings.getWindow().getDecorView();
        assertFalse(((Switch) find(root, "Saving · Schedule")).isChecked());
        find(root, "Saving · Battery level").performClick();
        find(root, "Super saving · Schedule").performClick();
        settings.getButton(AlertDialog.BUTTON_POSITIVE).performClick();
        PowerPlan saved = new PowerPlan(Power.sp(app));
        assertTrue(saved.saving.battery);
        assertTrue(saved.superSaving.scheduled);
        assertFalse(saved.saving.scheduled);
        assertFalse(saved.superSaving.battery);
    }
}
