package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.TimePickerDialog;
import android.text.format.DateFormat;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.SeekBar;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import java.time.DayOfWeek;
import java.time.LocalTime;
import java.time.format.DateTimeFormatter;
import java.time.format.TextStyle;
import java.util.Locale;
import java.util.StringJoiner;

/** Edit a private draft so Cancel leaves both the current mode and its alarms alone. */
final class PowerSettings {
    private PowerSettings() { }

    static void show(Activity a, Runnable changed) {
        PowerPlan draft = new PowerPlan(Power.sp(a));
        LinearLayout body = Ui.column(a);
        int p = Ui.dp(a, 16);
        body.setPadding(p, Ui.dp(a, 4), p, p);
        ScrollView scroll = new ScrollView(a);
        scroll.addView(body);
        body.addView(Ui.text(a, "Either rule can turn a mode on. Super saving wins if both modes match. Plugging in pauses battery rules only.", 14, R.color.dim, false));
        Ui.add(body, card(a, Power.SAVING, draft.saving), 12);
        Ui.add(body, card(a, Power.SUPER, draft.superSaving), 12);
        Ui.add(body, Ui.text(a, "Times follow this phone’s clock. Overnight schedules start on the days you choose. When no rule matches, your previous manual mode returns.", 13, R.color.dim, false), 12);
        AlertDialog dialog = Ui.closable(new AlertDialog.Builder(a).setTitle("Schedule & battery")
                .setView(scroll).setNegativeButton("Cancel", null).setPositiveButton("Save", null).create());
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            String error = draft.error();
            if (error != null) {
                Toast.makeText(a, error, Toast.LENGTH_LONG).show();
                return;
            }
            App app = (App) a.getApplication();
            app.power.configure(app, draft, true);
            PhoneSync.changed(a);
            dialog.dismiss();
            changed.run();
            Toast.makeText(a, "Power saving · " + Power.NAMES[Power.level(a)], Toast.LENGTH_SHORT).show();
        });
    }

    private static String threshold(int percent) { return "At or below " + percent + "%"; }

    private static LinearLayout card(Activity a, int mode, PowerPlan.Rule rule) {
        LinearLayout card = Ui.card(a);
        String name = Power.NAMES[mode];
        card.addView(Ui.text(a, name, 17, R.color.accent, true));
        Switch schedule = toggle(a, name, "Schedule", rule.scheduled);
        Ui.add(card, schedule, 4);
        LinearLayout window = Ui.column(a);
        LinearLayout times = Ui.row(a);
        times.addView(time(a, rule, true), Ui.weight(a, 0));
        times.addView(time(a, rule, false), Ui.weight(a, 6));
        Ui.add(window, times, 0);
        Button days = Ui.button(a, days(rule.days), false);
        days.setOnClickListener(v -> pickDays(a, days, rule));
        Ui.add(window, days, 6);
        Ui.add(card, window, 0);
        window.setVisibility(rule.scheduled ? View.VISIBLE : View.GONE);
        schedule.setOnCheckedChangeListener((v, checked) -> {
            rule.scheduled = checked;
            window.setVisibility(checked ? View.VISIBLE : View.GONE);
        });

        Switch battery = toggle(a, name, "Battery level", rule.battery);
        Ui.add(card, battery, 4);
        LinearLayout limit = Ui.column(a);
        TextView label = Ui.text(a, threshold(rule.percent), 15, R.color.text, false);
        limit.addView(label);
        SeekBar bar = new SeekBar(a);
        bar.setMin(1);
        bar.setMax(100);
        bar.setProgress(rule.percent);
        bar.setMinimumHeight(Ui.dp(a, 48));
        bar.setContentDescription(name + " battery percentage");
        bar.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            @Override public void onProgressChanged(SeekBar b, int value, boolean user) {
                rule.percent = value;
                label.setText(threshold(value));
            }
            @Override public void onStartTrackingTouch(SeekBar b) { }
            @Override public void onStopTrackingTouch(SeekBar b) { }
        });
        Ui.add(limit, bar, 0);
        Ui.add(card, limit, 0);
        limit.setVisibility(rule.battery ? View.VISIBLE : View.GONE);
        battery.setOnCheckedChangeListener((v, checked) -> {
            rule.battery = checked;
            limit.setVisibility(checked ? View.VISIBLE : View.GONE);
        });
        return card;
    }

    private static Switch toggle(Activity a, String name, String text, boolean value) {
        Switch control = new Switch(a);
        control.setText(text);
        control.setContentDescription(name + " · " + text);
        control.setTextColor(a.getColor(R.color.text));
        control.setMinHeight(Ui.dp(a, 48));
        control.setChecked(value);
        return control;
    }

    private static Button time(Activity a, PowerPlan.Rule rule, boolean start) {
        boolean full = DateFormat.is24HourFormat(a);
        DateTimeFormatter format = DateTimeFormatter.ofPattern(DateFormat.getBestDateTimePattern(Locale.getDefault(), full ? "Hm" : "hm"));
        Button button = Ui.button(a, "", false);
        button.setPadding(Ui.dp(a, 4), Ui.dp(a, 6), Ui.dp(a, 4), Ui.dp(a, 6));
        Runnable refresh = () -> {
            String label = (start ? "From\n" : "Until\n") + format.format(LocalTime.ofSecondOfDay((start ? rule.start : rule.end) * 60L));
            button.setText(label);
        };
        refresh.run();
        button.setOnClickListener(v -> {
            int minutes = start ? rule.start : rule.end;
            new TimePickerDialog(a, (picker, h, m) -> {
                if (start) rule.start = h * 60 + m;
                else rule.end = h * 60 + m;
                refresh.run();
            }, minutes / 60, minutes % 60, full).show();
        });
        return button;
    }

    private static String days(int mask) {
        if (mask == PowerPlan.EVERY_DAY) return "Every day";
        if (mask == 0) return "Choose days";
        StringJoiner days = new StringJoiner(", ");
        for (int i = 0; i < 7; i++) if ((mask & (1 << i)) != 0)
            days.add(DayOfWeek.of(i + 1).getDisplayName(TextStyle.SHORT, Locale.getDefault()));
        return days.toString();
    }

    private static void pickDays(Activity a, Button button, PowerPlan.Rule rule) {
        String[] labels = new String[7];
        boolean[] selected = new boolean[7];
        for (int i = 0; i < 7; i++) {
            labels[i] = DayOfWeek.of(i + 1).getDisplayName(TextStyle.FULL, Locale.getDefault());
            selected[i] = (rule.days & (1 << i)) != 0;
        }
        Ui.closable(new AlertDialog.Builder(a).setTitle("Start on")
                .setMultiChoiceItems(labels, selected, (d, i, checked) -> selected[i] = checked)
                .setNegativeButton("Cancel", null).setPositiveButton("Done", (d, which) -> {
                    rule.days = 0;
                    for (int i = 0; i < 7; i++) if (selected[i]) rule.days |= 1 << i;
                    button.setText(days(rule.days));
                }).create());
    }
}
