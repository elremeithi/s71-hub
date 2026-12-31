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
    void tick(String sol,String eth,String btc) throws Exception {
        prefs(c).edit().remove("retry").apply();
        assertTrue(start(c,new Request(){
            String get(String url)throws Exception{
                String k=url.contains("SOL_USDT")?"SOL":url.contains("ETH_USDT")?"ETH":"BTC";
                String value=k.equals("SOL")?sol:k.equals("ETH")?eth:btc;
                if(value==null)throw new java.io.IOException();
                return fixture.replace("SOL_USDT",k+"_USDT").replace("last:123","last:'"+value+"'");
            }
        },()->{}));
        POOL.submit(()->{}).get();
        shadowOf(Looper.getMainLooper()).idle();
    }
    @Test public void quoteDirectionThroughPageAndCard()throws Exception{
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        shadowOf(nm).setNotificationsEnabled(true);
        prefs(c).edit().putBoolean("enabled",true).putBoolean("notify",true)
            .putBoolean("show_index",false).putString("SOL","SOL  75.00  +1.00%").apply();
        var screen=Robolectric.buildActivity(TickerActivity.class).setup();
        tick("100.001","999","98765");
        assertFalse(screen.get().summary.getText().toString().matches("(?s).*[↑↓—].*"));
        tick("100.002","995","98765.00");
        android.text.Spanned page=(android.text.Spanned)screen.recreate().get().summary.getText();
        String text=page.toString();
        assertTrue(text,text.contains("SOL  100.00 ↑ Up  -3.00%"));
        assertTrue(text.contains("ETH  995.00 ↓ Down"));
        assertTrue(text.contains("BTC  98,765.00 — Unchanged"));
        assertTrue(text.contains("previous quote"));
        int[] colors={0xff20b86c,0xffed5252,0xff93999f};
        int i=0;
        for(String arrow:new String[]{"↑","↓","—"}){
            int pos=text.indexOf(arrow);
            var spans=page.getSpans(pos,pos+1,android.text.style.ForegroundColorSpan.class);
            assertEquals(1,spans.length);
            assertEquals(colors[i++],spans[0].getForegroundColor());
        }
        Notification card=shadowOf(nm).getNotification(NOTICE_ID);
        assertEquals(GROUP,card.getGroup());
        assertEquals("SOL 100.00 ↑ · ETH 995.00 ↓ · BTC 98,765.00 —",card.extras.getCharSequence(Notification.EXTRA_TITLE).toString());
        assertTrue(card.extras.getCharSequence(Notification.EXTRA_TEXT).toString().contains("SOL -3.00%"));
        String big=card.extras.getCharSequence(Notification.EXTRA_BIG_TEXT).toString();
        assertTrue(big.contains("↓ Down")&&big.contains("— Unchanged")&&big.contains("Vol "));
        tick("101",null,null);
        assertTrue(display(c,false).contains("↑ Up"));
        assertFalse(display(c,false).contains("↓ Down"));
        assertFalse(display(c,false).contains("— Unchanged"));
        tick(null,null,null);
        assertFalse(display(c,true).matches("(?s).*[↑↓—].*"));
        tick("100.1","997","98765");
        assertTrue(display(c,false).contains("SOL  100.10 ↓ Down"));
        assertTrue(display(c,false).contains("ETH  997.00 ↑ Up"));
    }
    @Test public void tokenFirstStates(){
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        shadowOf(nm).setNotificationsEnabled(true);
        prefs(c).edit().putBoolean("enabled",true).putBoolean("notify",true)
            .putBoolean("show_SOL",false).putBoolean("show_BTC",false).putBoolean("show_index",false).apply();
        publish(c);
        assertEquals("ETH …",title(nm));
        long now=System.currentTimeMillis();
        prefs(c).edit().putString("ETH","ETH  2,000.00  +1.00%").putLong("ETH_at",now).apply();
        publish(c);
        assertEquals("ETH 2,000.00",title(nm));
        prefs(c).edit().putLong("ETH_at",now-86400000L).apply();
        publish(c);
        assertEquals("ETH 2,000.00 (stale)",title(nm));
        prefs(c).edit().putBoolean("show_ETH",false).apply();
        publish(c);
        assertNull(shadowOf(nm).getNotification(NOTICE_ID));
        prefs(c).edit().putBoolean("show_index",true).apply();
        publish(c);
        assertEquals("Fear & Greed · waiting for data",title(nm));
        prefs(c).edit().putLong("index_at",now).putString("index","Fear & Greed  50 · Neutral\nAlternative.me · fixture").apply();
        publish(c);
        assertEquals("Fear & Greed  50 · Neutral",title(nm));
    }
    String title(NotificationManager nm){
        return shadowOf(nm).getNotification(NOTICE_ID).extras.getCharSequence(Notification.EXTRA_TITLE).toString();
    }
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
    @Test public void standaloneCardSurvivesRecreationAndDismissesIndependently() throws Exception {
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        shadowOf(nm).setNotificationsEnabled(true);
        nm.createNotificationChannel(new NotificationChannel("fixture","Other services",2));
        for(int i=1;i<=5;i++){
            Notification.Builder other=new Notification.Builder(c,"fixture")
                .setContentTitle("Synthetic "+i).setSmallIcon(R.drawable.ic_market).setOngoing(true);
            if(i==1)other.setGroup("fixture-group").setGroupSummary(true);
            nm.notify(i,other.build());
        }
        prefs(c).edit().putBoolean("enabled",true).putBoolean("notify",true)
            .putBoolean("show_ETH",false).putInt("minutes",60).apply();
        configure(c);
        var controller=Robolectric.buildActivity(TickerActivity.class).setup().recreate();
        TickerActivity t=controller.get();
        assertTrue(t.notificationSwitch.isChecked());
        assertEquals(6,nm.getActiveNotifications().length);
        Notification card=shadowOf(nm).getNotification(NOTICE_ID);
        assertEquals(CHANNEL,card.getChannelId());
        assertEquals(GROUP,card.getGroup());
        assertEquals(0,card.flags & Notification.FLAG_GROUP_SUMMARY);
        assertTrue((card.flags & Notification.FLAG_ONGOING_EVENT)!=0);
        assertTrue((card.flags & Notification.FLAG_ONLY_ALERT_ONCE)!=0);
        assertFalse(nm.getNotificationChannel(CHANNEL).canBypassDnd());
        assertNull(nm.getNotificationChannel(CHANNEL).getSound());
        for(int i=1;i<=5;i++)assertNotEquals(GROUP,shadowOf(nm).getNotification(i).getGroup());
        Intent settings=shadowOf(card.actions[1].actionIntent).getSavedIntent();
        assertEquals(android.provider.Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS,settings.getAction());
        assertEquals(CHANNEL,settings.getStringExtra(android.provider.Settings.EXTRA_CHANNEL_ID));
        assertEquals(c.getPackageName(),settings.getStringExtra(android.provider.Settings.EXTRA_APP_PACKAGE));
        Release314Test.tap(t,"Ticker channel settings");
        assertTrue(settings.filterEquals(shadowOf(t).getNextStartedActivity()));
        card.actions[0].actionIntent.send();
        shadowOf(Looper.getMainLooper()).idle();
        assertFalse(t.notificationSwitch.isChecked());
        assertFalse(prefs(c).getBoolean("notify",true));
        assertTrue(enabled(c));
        assertFalse(selected(c,"ETH"));
        assertEquals(60,minutes(c));
        assertNotNull(c.getSystemService(JobScheduler.class).getPendingJob(ID));
        publish(c);
        assertFalse(controller.recreate().get().notificationSwitch.isChecked());
        assertEquals(5,nm.getActiveNotifications().length);
        for(int i=1;i<=5;i++)assertNotNull(shadowOf(nm).getNotification(i));
    }
    @Test public void blockedTickerChannelStaysBlocked(){
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        shadowOf(nm).setNotificationsEnabled(true);
        nm.createNotificationChannel(new NotificationChannel(CHANNEL,"Crypto ticker",0));
        prefs(c).edit().putBoolean("enabled",true).putBoolean("notify",true).apply();
        TickerActivity t=Robolectric.buildActivity(TickerActivity.class).setup().get();
        assertTrue(t.summary.getText().toString().contains("Ticker channel blocked"));
        assertEquals(0,nm.getNotificationChannel(CHANNEL).getImportance());
        assertNull(shadowOf(nm).getNotification(NOTICE_ID));
        assertTrue(t.notificationSwitch.isChecked());
    }
    @Test public void errorKeepsCache()throws Exception{
        prefs(c).edit().putBoolean("enabled",true).putString("SOL","known").putLong("SOL_at",1).apply();
        assertTrue(start(c,new Request(){String get(String u)throws Exception{check(429);return "";}},()->{}));
        POOL.submit(()->{}).get();shadowOf(Looper.getMainLooper()).idle();
        assertEquals(1,prefs(c).getInt("failures",0));
        assertTrue(display(c,true).contains("known"));
        assertFalse(start(c,new Request(),()->fail()));
    }
    private android.webkit.WebResourceRequest gesture(String action,boolean tapped){
        return new android.webkit.WebResourceRequest(){
            public android.net.Uri getUrl(){return android.net.Uri.parse(action);}
            public boolean isForMainFrame(){return true;}
            public boolean hasGesture(){return tapped;}
            public boolean isRedirect(){return false;}
            public String getMethod(){return "GET";}
            public java.util.Map<String,String> getRequestHeaders(){return java.util.Collections.emptyMap();}
        };
    }
    @Test public void masterOnSettingsPage(){
        String hub="https://fixture.invalid", page=hub+"/#/settings";
        Hub.saveAddresses(c,hub,"");
        var controller=Robolectric.buildActivity(BrowseActivity.class).create().start().visible().windowFocusChanged(true);
        BrowseActivity a=controller.get();
        Release314Test.tap(a,"Menu");
        Release314Test.tap(a,"Settings");
        Release314Test.tap(a,"Hub settings");
        assertEquals("#/settings",a.where());
        var root=a.findViewById(android.R.id.content);
        assertNull(Release314Test.find(root,"Enable crypto ticker"));
        HubWeb web=ActivityCopyTest.find(root);
        web.loadUrl(page);
        var client=web.getWebViewClient();
        client.onPageFinished(web,page);
        String js=shadowOf(web).getLastEvaluatedJavascript();
        assertTrue(js.contains("[data-modes] ~ .svc-grid"));
        var match=java.util.regex.Pattern.compile("s71hub:ticker-[a-f0-9-]+").matcher(js);
        assertTrue(match.find());
        String action=match.group();
        assertFalse(HubWeb.tickerPage("hub",hub,hub+".elsewhere/#/settings"));
        assertFalse(HubWeb.tickerPage("hub",hub,hub+"/#/settings/sms"));
        assertTrue(client.shouldOverrideUrlLoading(web,gesture(action+"on",false)));
        assertFalse(enabled(c));
        assertTrue(client.shouldOverrideUrlLoading(web,gesture(action+"on",true)));
        assertTrue(enabled(c));
        assertNotNull(c.getSystemService(JobScheduler.class).getPendingJob(ID));
        client.onPageFinished(web,page);
        assertTrue(shadowOf(web).getLastEvaluatedJavascript().endsWith(",true);"));
        web.loadUrl(hub+"/#/home");
        client.shouldOverrideUrlLoading(web,gesture(action+"off",true));
        assertTrue(enabled(c));
        web.loadUrl(page);
        client.shouldOverrideUrlLoading(web,gesture(action+"off",true));
        assertFalse(enabled(c));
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
