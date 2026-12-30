package app.shelf.sync;

import android.content.Intent;
import android.webkit.WebChromeClient.FileChooserParams;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class OfficeUploadTest {
    @Test public void pickOneDocument() {
        BrowseActivity a=org.robolectric.Robolectric.buildActivity(BrowseActivity.class).get();
        assertTrue(a.choose(ignored->{},new FileChooserParams(){
            public String[] getAcceptTypes(){return new String[]{".docx,.xlsx,.pptx"};}
            public int getMode(){return MODE_OPEN;}
            public boolean isCaptureEnabled(){return false;}
            public String getFilenameHint(){return null;}
            public CharSequence getTitle(){return null;}
            public Intent createIntent(){return new Intent();}
        }));
        Intent chooser=shadowOf(a).getNextStartedActivity();
        assertEquals(Intent.ACTION_CHOOSER,chooser.getAction());
        Intent open=chooser.getParcelableExtra(Intent.EXTRA_INTENT);
        assertEquals(Intent.ACTION_GET_CONTENT,open.getAction());
        assertTrue(open.hasCategory(Intent.CATEGORY_OPENABLE));
        assertFalse(open.getBooleanExtra(Intent.EXTRA_ALLOW_MULTIPLE,true));
    }
}
