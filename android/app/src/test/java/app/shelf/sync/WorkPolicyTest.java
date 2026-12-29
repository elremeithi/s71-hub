package app.shelf.sync;

import org.junit.Test;
import static org.junit.Assert.assertEquals;

public class WorkPolicyTest {
    @Test public void stableConnectionsRespectUserCheckDeadline() {
        assertEquals(45000, WorkPolicy.heartbeat(1000000, 0, 600000));
        assertEquals(120000, WorkPolicy.heartbeat(1000000, 1, 600000));
        assertEquals(300000, WorkPolicy.heartbeat(1000000, 2, 600000));
        assertEquals(7000, WorkPolicy.heartbeat(1000000, 2, 7000));
    }
    @Test public void movingAndChargingRespectProfile() {
        assertEquals(30000, WorkPolicy.location(60000, true, true, 0, false));
        assertEquals(120000, WorkPolicy.location(120000, true, true, 1, false));
        assertEquals(1800000, WorkPolicy.location(600000, false, false, 2, false));
        assertEquals(300000, WorkPolicy.location(300000, false, false, 0, true));
    }
    @Test public void settingsRefreshCadence() {
        assertEquals(1, WorkPolicy.hours(0));
        assertEquals(3, WorkPolicy.hours(1));
        assertEquals(6, WorkPolicy.hours(2));
    }
}
