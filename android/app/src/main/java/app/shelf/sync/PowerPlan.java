package app.shelf.sync;

import android.content.SharedPreferences;

import java.time.LocalDate;
import java.time.LocalDateTime;
import java.time.ZoneId;
import java.time.ZonedDateTime;
import java.time.zone.ZoneOffsetTransition;

/** Rules are local to this phone. A day selects the start of a window, even across midnight. */
final class PowerPlan {
    static final int EVERY_DAY = 127; // Monday first
    final Rule saving, superSaving;

    PowerPlan(SharedPreferences prefs) {
        saving = new Rule(prefs, "saving.", 22 * 60, 7 * 60, 30);
        superSaving = new Rule(prefs, "super.", 0, 6 * 60, 15);
    }

    static final class Rule {
        final String key;
        boolean scheduled, battery;
        int start, end, days, percent;

        Rule(SharedPreferences prefs, String key, int start, int end, int percent) {
            this.key = key;
            scheduled = prefs.getBoolean(key + "scheduled", false);
            battery = prefs.getBoolean(key + "battery", false);
            this.start = prefs.getInt(key + "start", start);
            this.end = prefs.getInt(key + "end", end);
            days = prefs.getInt(key + "days", EVERY_DAY);
            this.percent = prefs.getInt(key + "percent", percent);
        }

        void write(SharedPreferences.Editor edit) {
            edit.putBoolean(key + "scheduled", scheduled).putBoolean(key + "battery", battery)
                    .putInt(key + "start", start).putInt(key + "end", end)
                    .putInt(key + "days", days).putInt(key + "percent", percent);
        }

        String error(String name) {
            if (scheduled && start == end) return "Choose different start and end times for " + name + ".";
            if (scheduled && days == 0) return "Choose at least one day for " + name + ".";
            return null;
        }

        // Move a skipped time to the first valid instant. For a repeated time use its first occurrence.
        private static long instant(LocalDate day, int minute, ZoneId zone) {
            LocalDateTime time = day.atTime(minute / 60, minute % 60);
            ZoneOffsetTransition jump = zone.getRules().getTransition(time);
            return jump != null && jump.isGap() ? jump.getInstant().toEpochMilli() : time.atZone(zone).toInstant().toEpochMilli();
        }

        void evaluate(State state, int mode, ZonedDateTime now, int charge, boolean plugged) {
            if (battery && !plugged && charge >= 0 && charge <= percent) state.mode = mode;
            if (!scheduled) return;
            long at = now.toInstant().toEpochMilli();
            for (int offset = start > end ? -1 : 0; offset <= 7; offset++) {
                LocalDate day = now.toLocalDate().plusDays(offset);
                if ((days & (1 << (day.getDayOfWeek().getValue() - 1))) == 0) continue;
                long from = instant(day, start, now.getZone());
                long until = instant(start > end ? day.plusDays(1) : day, end, now.getZone());
                if (until <= at || until <= from) continue;
                if (from <= at) state.mode = mode;
                state.next = Math.min(state.next, from > at ? from : until);
                break;
            }
        }
    }

    boolean watchesBattery() { return saving.battery || superSaving.battery; }
    boolean enabled() { return watchesBattery() || saving.scheduled || superSaving.scheduled; }

    String error() {
        String error = saving.error(Power.NAMES[Power.SAVING]);
        if (error == null) error = superSaving.error(Power.NAMES[Power.SUPER]);
        if (error == null && saving.battery && superSaving.battery && superSaving.percent >= saving.percent)
            return "Set Super saving to a lower battery percentage than Saving.";
        return error;
    }

    static final class State {
        int mode = Power.OFF;
        long next = Long.MAX_VALUE;
    }

    State evaluate(ZonedDateTime now, int charge, boolean plugged) {
        State state = new State();
        saving.evaluate(state, Power.SAVING, now, charge, plugged);
        superSaving.evaluate(state, Power.SUPER, now, charge, plugged);
        return state;
    }
}
