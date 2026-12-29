package app.shelf.sync;

import org.junit.Test;
import static org.junit.Assert.*;

public class NoticeRulesTest {
    @Test public void neverCrossPackages() {
        assertFalse(NoticeRules.matches("android", "", "", "android.other", "status", "ok"));
        assertFalse(NoticeRules.matches("", "", "", "", null, ""));
        assertTrue(NoticeRules.matches("android", "", "", "android", null, ""));
    }

    @Test public void matchChannelAndLiteralPhraseTogether() {
        assertTrue(NoticeRules.matches("pkg", "c", "a.b", "pkg", "c", "Title\nA.B here"));
        assertFalse(NoticeRules.matches("pkg", "c", "a.b", "pkg", "c", "axb"));
        assertFalse(NoticeRules.matches("pkg", "c", "a.b", "pkg", "C", "a.b"));
        assertFalse(NoticeRules.matches("pkg", "c", "", "pkg", null, ""));
        assertTrue(NoticeRules.matches("pkg", "", "مرحبا", "pkg", null, "مرحبا بك"));
    }

    @Test public void parsePackageModeAndRejectUnknownOutput() {
        assertEquals("ignore", NoticeRules.mode("TOAST_WINDOW: ignore; rejectTime=+1m"));
        assertEquals("allow", NoticeRules.mode("  TOAST_WINDOW: allow\n"));
        assertEquals("allow", NoticeRules.mode("No operations.\nDefault mode: allow"));
        assertEquals("ignore", NoticeRules.mode("No operations.\nDefault mode: ignore"));
        assertEquals("default", NoticeRules.mode("No operations."));
        assertNull(NoticeRules.mode("No operations.\nDefault mode: unsupported"));
        assertNull(NoticeRules.mode("Uid mode: TOAST_WINDOW: allow\nTOAST_WINDOW: ignore"));
        assertNull(NoticeRules.mode("TOAST_WINDOW: allowedMaybe"));
        assertNull(NoticeRules.mode("Error: unknown operation"));
        assertNull(NoticeRules.mode(""));
    }
}
