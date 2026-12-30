package app.shelf.sync;
import android.app.*;
import android.app.job.*;
import android.content.*;
import android.os.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import java.util.concurrent.*;
import static app.shelf.sync.CryptoTicker.*;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34})
public class TickerTest {
    Context c=RuntimeEnvironment.getApplication();
    String fixture="[{currency_pair:'SOL_USDT',last:123,change_percentage:-3,low_24h:100,high_24h:135,quote_volume:1000000}]";
    @After public void stop(){cancel();observing=null;}
    @Test public void parsing()throws Exception{
        assertTrue(price("SOL",fixture).contains("-3.00%"));
        try{price("ETH",fixture);fail();}catch(org.json.JSONException expected){}
        assertTrue(sentiment("{data:[{timestamp:'1700000000',value:'29',value_classification:'Fear'}]}",1700000000000L).contains("Alternative.me"));
        for(int status:new int[]{302,403,429,500}){
            try{check(status);fail();}catch(java.io.IOException expected){}
        }
        assertTrue(delay(2)>delay(1));
    }
    @Test public void menuAndSettings(){
        BrowseActivity a=Release314Test.menu();
        assertFalse(enabled(c));
        Release314Test.tap(a,"Crypto ticker settings");
        Intent i=shadowOf(a).getNextStartedActivity();
        assertEquals(TickerActivity.class.getName(),i.getComponent().getClassName());
        TickerActivity t=Robolectric.buildActivity(TickerActivity.class,i).setup().get();
        Release314Test.find(t.findViewById(android.R.id.content),"Enable crypto ticker").performClick();
        assertTrue(enabled(c));
        Release314Test.tap(t,"Crypto market news");
        Intent news=shadowOf(t).getNextStartedActivity();
        assertEquals(BrowseActivity.class.getName(),news.getComponent().getClassName());
        assertEquals("#/marketnews",news.getStringExtra("go"));
        JobInfo job=c.getSystemService(JobScheduler.class).getPendingJob(ID);
        assertTrue(job.isPersisted());assertEquals(900000,job.getIntervalMillis());
        Release314Test.find(t.findViewById(android.R.id.content),"ETH / USDT").performClick();assertFalse(selected(c,"ETH"));
        BrowseActivity again=Release314Test.menu();
        Release314Test.tap(again,"Crypto ticker");
        assertEquals(TickerActivity.class.getName(),shadowOf(again).getNextStartedActivity().getComponent().getClassName());
        Release314Test.find(t.findViewById(android.R.id.content),"Enable crypto ticker").performClick();
        assertFalse(enabled(c));assertNull(c.getSystemService(JobScheduler.class).getPendingJob(ID));
        assertFalse(selected(c,"ETH"));
    }
    @Test public void lateResultCannotReturn()throws Exception{
        prefs(c).edit().putBoolean("enabled",true).putString("SOL","cached").putLong("SOL_at",1).apply();
        assertTrue(display(c,true).contains("stale"));
        CountDownLatch entered=new CountDownLatch(1),release=new CountDownLatch(1);
        Request slow=new Request(){
            String get(String url)throws Exception{entered.countDown();release.await(4,TimeUnit.SECONDS);return fixture;}
        };
        assertTrue(start(c,slow,()->fail()));
        assertTrue(entered.await(4,TimeUnit.SECONDS));
        prefs(c).edit().putBoolean("enabled",false).apply();configure(c);
        assertTrue(slow.cancelled);release.countDown();POOL.submit(()->{}).get();
        shadowOf(Looper.getMainLooper()).idle();
        assertEquals("cached",prefs(c).getString("SOL",""));
        assertEquals("Crypto ticker off",display(c,false));
        assertFalse(Robolectric.buildService(CryptoTicker.class).create().get().onStartJob(null));
        assertNull(current);
    }
    @Test public void notificationIndependent(){
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        shadowOf(nm).setNotificationsEnabled(true);
        nm.createNotificationChannel(new NotificationChannel("fixture","Fixture",2));
        nm.notify(9,new Notification.Builder(c,"fixture").setSmallIcon(R.drawable.ic_market).build());
        prefs(c).edit().putBoolean("enabled",true).putBoolean("notify",true).apply();publish(c);
        assertEquals(2,nm.getActiveNotifications().length);
        assertEquals(2,nm.getNotificationChannel(CHANNEL).getImportance());
        prefs(c).edit().putBoolean("notify",false).apply();publish(c);
        assertTrue(enabled(c));assertEquals(1,nm.getActiveNotifications().length);
        assertEquals(9,nm.getActiveNotifications()[0].getId());
    }
    @Test public void errorKeepsCache()throws Exception{
        prefs(c).edit().putBoolean("enabled",true).putString("SOL","known").putLong("SOL_at",1).apply();
        assertTrue(start(c,new Request(){String get(String u)throws Exception{check(429);return "";}},()->{}));
        POOL.submit(()->{}).get();shadowOf(Looper.getMainLooper()).idle();
        assertEquals(1,prefs(c).getInt("failures",0));
        assertTrue(display(c,true).contains("known"));
        assertFalse(start(c,new Request(),()->fail()));
    }
    @Test public void masterOnSettingsPage(){
        BrowseActivity a=Release314Test.menu();
        Release314Test.tap(a,"Settings");
        assertEquals("#/settings",a.where());
        android.view.View master=Release314Test.find(a.findViewById(android.R.id.content),"Enable crypto ticker");
        assertNotNull(master);assertEquals(0,master.getVisibility());
        master.performClick();assertTrue(enabled(c));
        master.performClick();assertFalse(enabled(c));
        assertNull(c.getSystemService(JobScheduler.class).getPendingJob(ID));
    }
    @Test public void successfulRefreshSurvivesScreenRecreation()throws Exception{
        prefs(c).edit().putBoolean("enabled",true).putBoolean("show_ETH",false).putBoolean("show_BTC",false).putBoolean("show_index",false).apply();
        assertTrue(start(c,new Request(){String get(String u){return fixture;}},()->{}));
        POOL.submit(()->{}).get();shadowOf(Looper.getMainLooper()).idle();
        assertTrue(selected(c,"SOL"));
        assertTrue(display(c,true).contains("123.00"));
        assertFalse(display(c,true).contains("ETH"));
        TickerActivity t=Robolectric.buildActivity(TickerActivity.class).setup().recreate().get();
        assertTrue(t.summary.getText().toString().contains("123.00"));
    }
}
