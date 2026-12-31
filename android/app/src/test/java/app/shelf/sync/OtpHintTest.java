package app.shelf.sync;

import android.app.Application;
import android.app.Notification;
import java.util.List;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class OtpHintTest {
    private Application c;
    @Before public void setup(){
        c=RuntimeEnvironment.getApplication();
        ClipClient.sp(c).edit().clear().putBoolean("copyCodesHere",true).commit();
        Codes.sp(c).edit().clear().commit();
    }

    @Test public void wrongAndroidCopyHintCannotOverrideVerificationCode() {
        Notification n=new Notification.Builder(c,"synthetic")
                .setContentTitle("Account verification")
                .setContentText("Hi user_123456789,")
                .setStyle(new Notification.BigTextStyle().bigText(
                        "Hi user_123456789,\nPlease enter the verification code below:\n\n012345\n\nThis code is valid for 10 minutes."))
                .build();
        String text=CodeListener.textOf(n);
        assertEquals("012345",CodeSender.find(c,text,List.of("Copy 123456789")));
        assertEquals("012345",CodeSender.find(c,text,List.of("Copy 123456","Copy 012345")));
        assertEquals("012345",CodeSender.find(c,text,List.of()));
    }

    @Test public void truncatedUsernameOnlyNotificationDoesNotProduceASecret() {
        for(String text : List.of("Account verification\nHi user_123456789,",
                "Account verification\nHi user_123456,",
                "Account verification\nUsername: 123456",
                "Account verification\nHi user 123456,")) {
            assertEquals("",CodeSender.find(c,text,List.of("Copy 123456789","Copy 123456")));
        }
    }

    @Test public void hintsRequireWholeCandidatesAndMayNotConflict() {
        assertEquals("",CodeSender.hinted("Welcome user_123456",List.of("Copy 123456")));
        assertEquals("",CodeSender.hinted("Welcome 12345678",List.of("Copy 123456")));
        assertEquals("",CodeSender.hinted("Welcome 123456789",List.of("Copy 123456789")));
        assertEquals("",CodeSender.hinted("Welcome 123456 and 654321",List.of("Copy 123456","Copy 654321")));
        assertEquals("012345",CodeSender.hinted("Welcome 012345",List.of("Copy 012345")));
        assertEquals("123456",CodeSender.hinted("Welcome 123-456",List.of("Copy 123456")));
        assertEquals("123456",CodeSender.hinted("Welcome _123456_",List.of("Copy 123456")));
        assertEquals("123456",CodeSender.hinted("Welcome G-123456",List.of("Copy 123456")));
    }
}
