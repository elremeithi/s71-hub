package app.shelf.sync;

import android.content.Intent;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Switch;
import android.widget.TextView;
import java.io.File;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.*;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = 34, instrumentedPackages = "app.shelf.sync.ClipWatch", shadows = TroubleActivityTest.Allowed.class)
public class TroubleActivityTest {
    @Implements(value = ClipWatch.class, isInAndroidSdk = false)
    public static class Allowed {
        @Implementation protected static boolean shizukuAllowed() { return true; }
    }

    private Switch full;
    private View share;
    private void inspect(View v) {
        String label = String.valueOf(v.getContentDescription());
        assertFalse(label.contains("Claude"));
        if (v instanceof Switch s && label.equals("Full report for ChatGPT or Codex")) full = s;
        if (v instanceof TextView t) {
            String text = t.getText().toString();
            assertFalse(text.contains("Claude"));
            if (text.equals("Share with ChatGPT or Codex")) share = t;
        }
        if (v instanceof ViewGroup g)
            for (int i = 0; i < g.getChildCount(); i++) inspect(g.getChildAt(i));
    }

    @Test public void reportOptionsAndSharing() throws Exception {
        var controller = Robolectric.buildActivity(TroubleActivity.class).create();
        TroubleActivity a = controller.get();
        File dir = new File(a.getCacheDir(), "trouble");
        dir.mkdirs();
        File report = new File(dir, "phone-problem.txt");
        report.createNewFile();
        try {
            controller.start().resume().visible();
            inspect(a.findViewById(android.R.id.content));
            assertNotNull(full);
            full.setChecked(true);
            assertTrue(TroubleActivity.sp(a).getBoolean("full", false));
            assertNotNull(share);
            share.performClick();
            Intent chooser = shadowOf(a).getNextStartedActivity();
            assertEquals(Intent.ACTION_CHOOSER, chooser.getAction());
            Intent send = chooser.getParcelableExtra(Intent.EXTRA_INTENT);
            assertEquals(Intent.ACTION_SEND, send.getAction());
            assertEquals("text/plain", send.getType());
            assertTrue(send.hasExtra(Intent.EXTRA_STREAM));
        } finally {
            report.delete();
            controller.pause().stop().destroy();
        }
    }
}
