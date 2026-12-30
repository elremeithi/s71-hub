package app.shelf.sync;

import java.time.*;
import java.time.zone.ZoneOffsetTransition;
import java.util.*;

// Wall-clock start day, inclusive start and exclusive end. Evaluate both occurrences
// of repeated minutes and consider clock transitions even inside a window.
final class TimelineHours {
    final ZoneId zone;
    final int days;
    final List<LocalTime[]> spans = new ArrayList<>();

    TimelineHours(String id, int mask, String ranges) {
        zone = ZoneId.of(id);
        if (mask < 1 || mask > 127 || ranges.length() > 256) throw new IllegalArgumentException();
        days = mask;
        for (String range : ranges.split(",", -1)) {
            String s = range.trim();
            if (!s.matches("[0-9]{2}:[0-9]{2}-[0-9]{2}:[0-9]{2}")) throw new IllegalArgumentException();
            LocalTime a = LocalTime.parse(s.substring(0,5)), b = LocalTime.parse(s.substring(6));
            if (a.equals(b)) throw new IllegalArgumentException();
            spans.add(new LocalTime[]{a,b});
        }
    }

    boolean selected(LocalDate d) { return (days & (1 << (d.getDayOfWeek().getValue()-1))) != 0; }

    boolean covers(long ms) {
        ZonedDateTime z = Instant.ofEpochMilli(ms).atZone(zone);
        LocalTime t = z.toLocalTime();
        LocalDate d = z.toLocalDate();
        for (LocalTime[] r : spans) {
            boolean late = !t.isBefore(r[0]), early = t.isBefore(r[1]);
            if (r[0].isBefore(r[1]) ? selected(d) && late && early :
                selected(d) && late || selected(d.minusDays(1)) && early) return true;
        }
        return false;
    }

    long next(long ms) {
        Instant now = Instant.ofEpochMilli(ms);
        LocalDate today = now.atZone(zone).toLocalDate();
        ZoneOffsetTransition shift = zone.getRules().nextTransition(now);
        long next = shift == null ? Long.MAX_VALUE : shift.getInstant().toEpochMilli();
        for (int i=-1; i<=7; i++) {
            LocalDate d = today.plusDays(i);
            if (!selected(d)) continue;
            for (LocalTime[] r : spans) for (int j=0;j<2;j++) {
                LocalDateTime dt=d.plusDays(j==1 && r[1].isBefore(r[0]) ? 1:0).atTime(r[j]);
                for (ZoneOffset offset : zone.getRules().getValidOffsets(dt)) {
                    long candidate=dt.toInstant(offset).toEpochMilli();
                    if (candidate > ms) next=Math.min(next,candidate);
                }
            }
        }
        return next;
    }
}
