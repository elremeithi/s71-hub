package app.shelf.sync;

import android.content.Context;
import android.database.MatrixCursor;
import java.io.File;
import java.nio.file.Files;
import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk=34)
public class SmsTest {
    @Test public void validatesBackupBeforeRoleChange() throws Exception {
        Context c=RuntimeEnvironment.getApplication();
        assertFalse(SmsWorker.enabled(c));
        assertEquals("",SmsWorker.binding("http://example.test","a"));
        assertNotEquals(SmsWorker.binding("https://example.test","a"),SmsWorker.binding("https://example.test","b"));
        File f=File.createTempFile("sms",".json",c.getCacheDir());
        MatrixCursor rows=new MatrixCursor(SmsWorker.FIELDS);
        rows.addRow(new Object[]{1,"BANK",123,1,"مرحبا"});
        rows.addRow(new Object[]{2,"+1",124,2,"a\nb"});
        JSONArray items=new JSONArray();
        while(rows.moveToNext()) items.put(SmsWorker.row(rows,"id"));
        rows.close();
        assertTrue(items.getJSONObject(1).getBoolean("sent"));
        assertEquals("مرحبا",items.getJSONObject(0).getString("body"));
        JSONObject root=new JSONObject().put("format",SmsWorker.FORMAT).put("messages",items);
        Files.write(f.toPath(),root.toString().getBytes("UTF-8"));
        assertEquals(2,SmsBackup.scan(c,f,false));
        org.robolectric.shadows.ShadowTelephony.ShadowSms.setDefaultSmsPackage(c.getPackageName());
        android.provider.Settings.Global.putInt(c.getContentResolver(),"airplane_mode_on",1);
        org.robolectric.shadows.ShadowContentResolver resolver=org.robolectric.Shadows.shadowOf(c.getContentResolver());
        org.robolectric.fakes.RoboCursor existing=new org.robolectric.fakes.RoboCursor();
        existing.setResults(new Object[][]{{1,"BANK",123L,1,"مرحبا"}});
        resolver.setCursor(android.provider.Telephony.Sms.CONTENT_URI,existing);
        assertEquals(1,SmsBackup.scan(c,f,true));
        assertEquals(1,resolver.getInsertStatements().size());
        android.content.ContentValues sent=resolver.getInsertStatements().get(0).getContentValues();
        assertEquals("a\nb",sent.getAsString("body"));
        assertEquals(2,sent.getAsInteger("type").intValue());
        assertTrue(resolver.getDeleteStatements().isEmpty());
        items.put(new JSONObject());
        Files.write(f.toPath(),root.toString().getBytes("UTF-8"));
        assertThrows(java.io.IOException.class,()->SmsBackup.scan(c,f,false));
    }
}
