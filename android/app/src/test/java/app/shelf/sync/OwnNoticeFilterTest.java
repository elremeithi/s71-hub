package app.shelf.sync;

import android.app.Notification;
import android.content.Context;
import android.os.Process;
import android.service.notification.StatusBarNotification;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,35})
public class OwnNoticeFilterTest {
    Context c;
    @Before public void setup(){c=RuntimeEnvironment.getApplication();}
    StatusBarNotification notice(String pkg,String channel,String title,int flags,String category){
        Notification n=new Notification.Builder(c,channel).setContentTitle(title).setAutoCancel(true).setCategory(category).build();
        n.flags|=flags;
        return new StatusBarNotification(pkg,pkg,1,"away",1000,0,0,n,Process.myUserHandle(),System.currentTimeMillis());
    }
    JSONObject rule(String pkg,boolean optIn)throws Exception{return new JSONObject().put("pkg",pkg).put("channel","").put("phrase","").put("ownSafeOptIn",optIn);}
    @Test public void optInAndMatchingAreRequired()throws Exception{
        StatusBarNotification s=notice(c.getPackageName(),PhoneRoutines.CHANNEL,"Phone routine",0,null);
        assertTrue(NoticeFilter.eligible(c,s));
        assertFalse(NoticeFilter.matchesRule(c,s,rule(c.getPackageName(),false)));
        assertTrue(NoticeFilter.matchesRule(c,s,rule(c.getPackageName(),true)));
        assertFalse(NoticeFilter.matchesRule(c,s,rule("other",true)));
        assertFalse(NoticeFilter.matchesRule(c,s,rule(c.getPackageName(),true).put("channel","other")));
        assertTrue(NoticeFilter.matchesRule(c,notice(c.getPackageName(),Away.CH,"Welcome back",0,null),rule(c.getPackageName(),true)));
    }
    @Test public void protectedChannelsNeverMatchEvenBroadRule()throws Exception{
        for(String channel:new String[]{"alerts_loud","alerts_quiet","critical","restoreSms","unknown","market_ticker_v1","battery","codes","prompts","places"}){
            StatusBarNotification s=notice(c.getPackageName(),channel,"Phone routine",0,null);
            assertFalse(channel,NoticeFilter.matchesRule(c,s,rule(c.getPackageName(),true)));
        }
        assertFalse(NoticeFilter.eligible(c,notice(c.getPackageName(),PhoneRoutines.CHANNEL,"Unknown",0,null)));
        assertFalse(NoticeFilter.eligible(c,notice(c.getPackageName(),PhoneRoutines.CHANNEL,"Phone routine",0,Notification.CATEGORY_ALARM)));
    }
    @Test public void ongoingAndForegroundAreProtectedButExternalBehaviorUnchanged()throws Exception{
        for(int f:new int[]{Notification.FLAG_ONGOING_EVENT,Notification.FLAG_FOREGROUND_SERVICE,Notification.FLAG_NO_CLEAR,Notification.FLAG_GROUP_SUMMARY})
            assertFalse(NoticeFilter.matchesRule(c,notice(c.getPackageName(),PhoneRoutines.CHANNEL,"Phone routine",f,null),rule(c.getPackageName(),true)));
        StatusBarNotification external=notice("fixture.other","anything","Reminder",Notification.FLAG_ONGOING_EVENT,null);
        assertTrue(NoticeFilter.eligible(c,external));
        assertTrue(NoticeFilter.matchesRule(c,external,rule("fixture.other",false)));
    }
}
