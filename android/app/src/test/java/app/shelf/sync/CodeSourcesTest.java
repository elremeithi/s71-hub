package app.shelf.sync;

import android.app.Application;
import android.app.Notification;
import android.content.Context;
import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class CodeSourcesTest {
    private static final String MAIL="com.fastmail.app";
    private Application c;
    @Before public void setup(){
        c=RuntimeEnvironment.getApplication();
        Codes.sp(c).edit().clear().commit();
    }
    @Test public void domainRuleIsScopedToTransportAppAndExactDomain() throws Exception {
        assertTrue(Codes.ignoreSource(c,MAIL,"Fastmail","Crypto.com <notice@CRYPTO.COM>"));
        assertTrue(Codes.isIgnored(Codes.ignored(c),MAIL,"Crypto.com"));
        assertTrue(Codes.isIgnored(Codes.ignored(c),MAIL,"account@crypto.com"));
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,"other@example.com"));
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,"crypto.com.example.net"));
        assertFalse(Codes.isIgnored(Codes.ignored(c),"org.example.mail","Crypto.com"));
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,"Fastmail"));
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,""));
        assertFalse(CodeSender.arrived(c,"123456","Your verification code is 123456",MAIL,"Fastmail","crypto.com"));
        assertTrue(Codes.recent(c).length()==0);
        Codes.listenAgain(c,0);
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,"crypto.com"));
    }
    @Test public void senderMetadataIsConservativeAndOnlyExact() throws Exception {
        assertTrue(Codes.ignoreSource(c,MAIL,"Fastmail"," Example Bank "));
        assertTrue(Codes.isIgnored(Codes.ignored(c),MAIL,"example   BANK"));
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,"Example Bank Support"));
        assertFalse(Codes.ignoreSource(c,MAIL,"Fastmail","Fastmail"));
        assertFalse(Codes.ignoreSource(c,MAIL,"Fastmail","Your verification code is 762841"));
        assertFalse(Codes.ignoreSource(c,MAIL,"Fastmail",""));
        assertFalse(Codes.ignoreSource(c,MAIL,"Fastmail","security@crypto.com.evil 123456"));
        assertEquals(1,Codes.ignored(c).length());
    }
    @Test public void backupHasOnlyPolicyAndMergeReplaceUndo() throws Exception {
        assertTrue(Codes.ignoreSource(c,MAIL,"Fastmail","Crypto.com"));
        Codes.sp(c).edit().putString("recent","[{\"code\":\"123456\",\"text\":\"synthetic secret text\"}]").commit();
        String file=CodeSources.backup(Codes.ignored(c)).toString();
        assertFalse(file.contains("123456"));
        assertFalse(file.contains("secret text"));
        JSONArray imported=CodeSources.parse(file);
        assertEquals(1, imported.length());
        Codes.listenAgain(c,0);
        assertTrue(Codes.ignoreSource(c,MAIL,"Fastmail","Other Bank"));
        Codes.restoreIgnored(c,imported,false);
        Codes.restoreIgnored(c,imported,false);
        assertEquals(2,Codes.ignored(c).length());
        Codes.restoreIgnored(c,imported,true);
        assertEquals(1,Codes.ignored(c).length());
        assertTrue(Codes.isIgnored(Codes.ignored(c),MAIL,"Crypto.com"));
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,"Other Bank"));
    }
    @Test public void maliciousAndAmbiguousBackupsRejectedWithoutChangingRules() throws Exception {
        assertTrue(Codes.ignoreSource(c,MAIL,"Fastmail","Crypto.com"));
        String before=Codes.ignored(c).toString();
        for(String s:new String[]{
            "{\"format\":\"raidpilot-otp-exclusions\",\"version\":1,\"rules\":[{\"pkg\":\""+MAIL+"\",\"mode\":\"domain\",\"sender\":\"\"}]}",
            "{\"format\":\"raidpilot-otp-exclusions\",\"version\":2,\"rules\":[]}",
            "{\"format\":\"raidpilot-otp-exclusions\",\"version\":1,\"rules\":[{\"pkg\":\""+MAIL+"\",\"mode\":\"sender\",\"sender\":\"123456\"}]}",
            "{\"format\":\"raidpilot-otp-exclusions\",\"version\":1,\"rules\":[{\"pkg\":\""+MAIL+"\",\"mode\":\"sender\",\"sender\":\"bank\",\"code\":\"123456\"}]}",
            "{\"format\":\"raidpilot-otp-exclusions\",\"version\":1,\"rules\":[{\"pkg\":\"*\",\"mode\":\"\",\"sender\":\"\"}]}"}){
            try { Codes.restoreIgnored(c, CodeSources.parse(s),true); fail("accepted invalid rule"); }
            catch(org.json.JSONException expected) {}
            assertEquals(before,Codes.ignored(c).toString());
        }
    }
    @Test public void existingLegacyRulesRetainTheirScope() throws Exception {
        Codes.ignore(c,MAIL,"Fastmail","Old Sender");
        Codes.ignore(c,"sms","Text message","");
        JSONArray imported=CodeSources.parse(CodeSources.backup(Codes.ignored(c)).toString());
        Codes.restoreIgnored(c, imported,true);
        assertTrue(Codes.isIgnored(Codes.ignored(c),MAIL,"old sender"));
        assertTrue(Codes.isIgnored(Codes.ignored(c),MAIL,"structured sender","Old Sender"));
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,"another sender"));
        assertTrue(Codes.isIgnored(Codes.ignored(c),"sms","any sender"));
    }
    @Test public void titleMetadataNotMessageBodyDrivesRule(){
        Notification n=new Notification.Builder(c,"synthetic")
            .setContentTitle("Crypto.com").setContentText("Your code is 123456").build();
        CodeListener.Message m=CodeListener.messageOf(n);
        assertEquals("Crypto.com",m.sender);
        assertTrue(Codes.ignoreSource(c,MAIL,"Fastmail",m.sender));
        Notification ordinary=new Notification.Builder(c,"synthetic")
            .setContentTitle("Example bank").setContentText("Your account notice mentions Crypto.com").build();
        assertFalse(Codes.isIgnored(Codes.ignored(c),MAIL,CodeListener.messageOf(ordinary).sender));
    }
    @Test public void exclusionManagementEntryShowsUnignoreBackupAndRestore() throws Exception {
        ClipClient.sp(c).edit().putBoolean("copyCodesHere",false).commit();
        Codes.ignoreSource(c,MAIL,"Fastmail","Crypto.com");
        CodesActivity a=Robolectric.buildActivity(CodesActivity.class).setup().get();
        android.view.View menu=Release314Test.find(a.findViewById(android.R.id.content),"Ignored OTP sources (1)");
        assertNotNull(menu);
        menu.performClick();
        android.app.AlertDialog d=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
        assertNotNull(d);
        android.widget.ListView list=d.getListView();
        assertEquals(3,list.getAdapter().getCount());
        assertTrue(list.getAdapter().getItem(0).toString().contains("crypto.com in Fastmail"));
        assertEquals("Back up exclusions",list.getAdapter().getItem(1));
        assertEquals("Restore exclusions",list.getAdapter().getItem(2));
        list.performItemClick(list.getAdapter().getView(0,null,list),0,0);
        android.app.AlertDialog confirmation=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
        confirmation.getButton(android.content.DialogInterface.BUTTON_POSITIVE).performClick();
        org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(0,Codes.ignored(c).length());
    }
    @Test public void localPopupExposesExplicitIgnoreActionAndRemoteDoesNot() {
        Context themed=new android.view.ContextThemeWrapper(c,R.style.AppTheme);
        boolean[] pressed={false};
        android.view.View local=CodePop.view(themed,"123456","Crypto.com","",true,()->{},()->{},"crypto.com",()->pressed[0]=true);
        android.view.View skip=Release314Test.find(local,"Ignore this source");
        assertNotNull(skip);
        skip.performClick();
        assertTrue(pressed[0]);
        android.view.View remote=CodePop.view(themed,"123456","Other phone","",true,()->{},()->{});
        assertNull(Release314Test.find(remote,"Ignore this source"));
    }
}
