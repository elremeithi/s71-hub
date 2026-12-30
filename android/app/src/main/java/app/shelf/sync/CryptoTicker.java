package app.shelf.sync;
import android.app.*;
import android.app.job.*;
import android.content.*;
import android.os.*;
import android.text.SpannableString;
import android.text.Spanned;
import android.text.style.ForegroundColorSpan;
import java.math.BigDecimal;
import org.json.*;
import java.io.*;
import java.net.*;
import java.util.*;
import java.util.concurrent.*;
import javax.net.ssl.HttpsURLConnection;

public final class CryptoTicker extends JobService {
    static final String[] COINS={"SOL","ETH","BTC"};
    static final String CHANNEL="market_ticker_v1";
    // Retain the installed channel and ID so upgrades preserve channel choices
    // and replace the previous card. An explicit group avoids app auto-bundling.
    static final String GROUP="raidpilot.crypto.ticker";
    static final int ID=81047;
    static final int NOTICE_ID=81047; // JobScheduler uses a separate namespace.
    static final Handler UI=new Handler(Looper.getMainLooper());
    static final ExecutorService POOL=Executors.newSingleThreadExecutor();
    static SharedPreferences prefs(Context c){return c.getSharedPreferences("local_market",0);}
    static boolean enabled(Context c){return prefs(c).getBoolean("enabled",false);}
    static boolean selected(Context c,String k){return prefs(c).getBoolean("show_"+k,true);}
    static int minutes(Context c){return Math.max(15,prefs(c).getInt("minutes",15));}
    static class Request {
        volatile boolean cancelled;
        volatile HttpsURLConnection connection;
        void stop(){
            cancelled=true;
            HttpsURLConnection h=connection;
            if(h!=null)new Thread(h::disconnect,"market-cancel").start();
        }
        String get(String url)throws Exception{
            if(cancelled)throw new InterruptedIOException();
            HttpsURLConnection h=(HttpsURLConnection)new URL(url).openConnection();
            connection=h;
            try{
                h.setInstanceFollowRedirects(false);h.setConnectTimeout(6000);h.setReadTimeout(6000);
                h.setUseCaches(false);
                if(cancelled)throw new InterruptedIOException();
                check(h.getResponseCode());
                try(InputStream stream=h.getInputStream();ByteArrayOutputStream out=new ByteArrayOutputStream()){
                    byte[] buf=new byte[2048];
                    for(int n;(n=stream.read(buf))!=-1;){
                        if(cancelled||out.size()+n>65536)throw new IOException();
                        out.write(buf,0,n);
                    }
                    return out.toString("UTF-8");
                }
            }finally{h.disconnect();connection=null;}
        }
    }
    static void check(int code)throws IOException{if(code!=200)throw new IOException();}
    static double number(JSONObject o,String key,double min)throws JSONException{
        double v=o.getDouble(key);
        if(!Double.isFinite(v)||v<min||v>1e18)throw new JSONException("Range");
        return v;
    }
    static final class Quote {
        final BigDecimal last;
        final String line;
        Quote(BigDecimal last,String line){this.last=last;this.line=line;}
    }
    static Quote quote(String coin,String raw)throws Exception{
        JSONObject o=new JSONArray(raw).getJSONObject(0);
        if(!o.getString("currency_pair").equals(coin+"_USDT"))throw new JSONException("Pair");
        number(o,"last",1e-9);
        String decimal=o.getString("last");
        if(decimal.length()>64)throw new JSONException("Price");
        BigDecimal last=new BigDecimal(decimal);
        double change=number(o,"change_percentage",-100);
        double low=number(o,"low_24h",0),high=number(o,"high_24h",low),volume=number(o,"quote_volume",0);
        return new Quote(last,String.format(Locale.US,"%s  %,.2f  %+.2f%%\n24h  %.2f–%.2f  ·  Vol %.2fM",coin,last,change,low,high,volume/1e6));
    }
    static String price(String coin,String raw)throws Exception{
        return quote(coin,raw).line;
    }
    // Never infer a baseline from a rounded legacy display string or from the daily change.
    static String direction(String previous,BigDecimal last){
        if(previous==null)return "";
        try{
            int change=last.compareTo(new BigDecimal(previous));
            return change>0?"↑ Up":change<0?"↓ Down":"— Unchanged";
        }catch(NumberFormatException ignored){return "";}
    }
    static SpannableString styled(String text){
        SpannableString result=new SpannableString(text);
        for(String label:new String[]{"↑ Up","↓ Down","— Unchanged"}){
            int color=label.startsWith("↑")?0xff20b86c:label.startsWith("↓")?0xffed5252:0xff93999f;
            for(int i=text.indexOf(label);i>=0;i=text.indexOf(label,i+label.length()))
                result.setSpan(new ForegroundColorSpan(color),i,i+label.length(),Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        }
        return result;
    }
    static String sentiment(String raw,long now)throws Exception{
        JSONObject o=new JSONObject(raw).getJSONArray("data").getJSONObject(0);
        int n=Integer.parseInt(o.getString("value"));
        String label=o.getString("value_classification");
        long t=Math.multiplyExact(Long.parseLong(o.getString("timestamp")),1000L);
        if(t<now-2*86400000L||t>now+300000||n<0||n>100||!Arrays.asList("Extreme Fear","Fear","Neutral","Greed","Extreme Greed").contains(label))throw new JSONException("Index");
        return "Fear & Greed  "+n+" · "+label+"\nAlternative.me · "+new Date(t);
    }
    static Request current;
    static Runnable observing;
    static long delay(int failures){return Math.min(3600000L,60000L<<Math.min(6,failures));}
    static void cancel(){
        if(current!=null)current.stop();
        current=null;
    }
    static void configure(Context c){
        cancel();
        JobScheduler scheduler=c.getSystemService(JobScheduler.class);
        scheduler.cancel(ID);
        if(enabled(c)){
            int ok=scheduler.schedule(new JobInfo.Builder(ID,new ComponentName(c,CryptoTicker.class))
                .setPersisted(true).setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                .setPeriodic(minutes(c)*60000L).build());
            prefs(c).edit().putBoolean("scheduled",ok==JobScheduler.RESULT_SUCCESS).apply();
        }
        publish(c);
        AllShortcutsWidget.refresh(c);
    }
    static boolean start(Context context,Request job,Runnable done){
        Context c=context.getApplicationContext();
        SharedPreferences p=prefs(c);
        long now=System.currentTimeMillis();
        if(!enabled(c)||current!=null||now<p.getLong("retry",0))return false;
        current=job;
        List<String> keys=new ArrayList<>();
        for(String coin:COINS)if(selected(c,coin))keys.add(coin);
        if(selected(c,"index")&&now-p.getLong("index_at",0)>3600000L)keys.add("index");
        p.edit().putLong("retry",now+60000L).apply();
        POOL.execute(()->{
            Map<String,String> data=new HashMap<>();
            Map<String,BigDecimal> prices=new HashMap<>();
            for(String k:keys){
                if(job.cancelled||!enabled(c))break;
                try{
                    if(k.equals("index"))data.put(k,sentiment(job.get("https://api.alternative.me/fng/?limit=1"),now));
                    else {
                        Quote q=quote(k,job.get("https://api.gateio.ws/api/v4/spot/tickers?currency_pair="+k+"_USDT"));
                        data.put(k,q.line);
                        prices.put(k,q.last);
                    }
                }catch(Exception failure){break;}
            }
            UI.post(()->{
                if(current!=job||job.cancelled||!enabled(c))return;
                current=null;
                int failures=data.size()==keys.size()?0:Math.min(7,p.getInt("failures",0)+1);
                SharedPreferences.Editor e=p.edit().putInt("failures",failures).putLong("retry",now+delay(failures));
                for(String k:data.keySet())e.putString(k,data.get(k)).putLong(k+"_at",now);
                // Commit the baseline and marker atomically, only after cancellation checks.
                for(String k:keys){
                    if(k.equals("index"))continue;
                    BigDecimal last=prices.get(k);
                    if(last==null){e.remove(k+"_move");continue;}
                    e.putString(k+"_move",direction(p.getString(k+"_last",null),last))
                        .putString(k+"_last",last.toString());
                }
                e.apply();publish(c);
                done.run();
            });
        });
        return true;
    }
    static String display(Context c,boolean detail){
        if(!enabled(c))return "Crypto ticker off";
        SharedPreferences p=prefs(c);
        StringBuilder out=new StringBuilder();
        boolean movement=false;
        long now=System.currentTimeMillis();
        for(String k:new String[]{"SOL","ETH","BTC","index"}){
            if(!selected(c,k))continue;
            long at=p.getLong(k+"_at",0);
            if(at==0){out.append(k).append(" · waiting for data\n");continue;}
            String value=p.getString(k,"");
            boolean index=k.equals("index");
            String marker=p.getString(k+"_move","");
            int start=value.indexOf("  ");
            int split=start<0?-1:value.indexOf("  ",start+2);
            if(!index && split>0 && !marker.isEmpty()){
                value=value.substring(0,split)+" "+marker+value.substring(split);
                movement=true;
            }
            out.append(detail||index?value:value.split("\n")[0]);
            if(now<at||now-at>(index?90000000L:minutes(c)*90000L))out.append(" · stale");
            if(detail&&!index)out.append("\nUpdated ").append(new Date(at));
            out.append("\n");
        }
        if(p.getInt("failures",0)>0)out.append("Refresh incomplete · cached values\n");
        if(movement)out.append("Direction vs previous quote · % over 24h\n");
        return out.append("Gate.io · USDT · 24h").toString();
    }
    // Put every selected price first so a short shade still shows the directions.
    static String expanded(Context c,String compact){
        SharedPreferences p=prefs(c);
        StringBuilder text=new StringBuilder(compact);
        for(String coin:COINS){
            if(!selected(c,coin))continue;
            String quote=p.getString(coin,"");
            int line=quote.indexOf('\n');
            if(line>0)text.append("\n").append(coin).append(" · ").append(quote.substring(line+1))
                .append("\nUpdated ").append(new Date(p.getLong(coin+"_at",0)));
        }
        return text.toString();
    }
    static PendingIntent open(Context c){
        return PendingIntent.getActivity(c,ID,new Intent(c,TickerActivity.class),PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
    }
    static NotificationChannel tickerChannel(Context c){
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        NotificationChannel channel=nm.getNotificationChannel(CHANNEL);
        if(channel==null){
            channel=new NotificationChannel(CHANNEL,"Crypto ticker",NotificationManager.IMPORTANCE_LOW);
            channel.setDescription("Market prices and Fear & Greed updates");
            channel.setSound(null,null);
            channel.enableVibration(false);
            nm.createNotificationChannel(channel);
            channel=nm.getNotificationChannel(CHANNEL);
        }
        return channel;
    }
    static Intent channelSettings(Context c){
        return new Intent(android.provider.Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
            .putExtra(android.provider.Settings.EXTRA_APP_PACKAGE,c.getPackageName())
            .putExtra(android.provider.Settings.EXTRA_CHANNEL_ID,CHANNEL);
    }
    public static final class Dismiss extends BroadcastReceiver {
        @Override public void onReceive(Context c,Intent intent){
            prefs(c).edit().putBoolean("notify",false).apply();
            c.getSystemService(NotificationManager.class).cancel(NOTICE_ID);
            if(observing!=null)observing.run();
        }
    }
    // Preserve full accessible direction labels and daily changes in the expanded card.
    static SpannableString priceTitle(Context c,StringBuilder subtitle){
        SharedPreferences p=prefs(c);
        StringBuilder title=new StringBuilder();
        long now=System.currentTimeMillis();
        for(String coin:COINS){
            if(!selected(c,coin))continue;
            if(title.length()>0)title.append(" · ");
            title.append(coin);
            long at=p.getLong(coin+"_at",0);
            String[] parts=p.getString(coin,"").split("\n",2)[0].split("  ",3);
            if(at<=0||parts.length!=3||!coin.equals(parts[0])||parts[1].isEmpty()){
                title.append(" …");
                continue;
            }
            title.append(" ").append(parts[1]);
            subtitle.append(subtitle.length()==0?"24h  ":" · ").append(coin).append(" ").append(parts[2]);
            String move=p.getString(coin+"_move","");
            if(!move.isEmpty())title.append(" ").append(move.charAt(0));
            if(now<at||now-at>minutes(c)*90000L)title.append(" (stale)");
        }
        if(title.length()==0){
            long at=p.getLong("index_at",0);
            String index=p.getString("index","").split("\n",2)[0];
            if(at<=0||index.isEmpty())return styled("Fear & Greed · waiting for data");
            subtitle.append("Alternative.me");
            return styled(index+(now<at||now-at>90000000L?" · stale":""));
        }
        SpannableString line=new SpannableString(title);
        for(int i=0;i<title.length();i++){
            int color=switch(title.charAt(i)){case '↑'->0xff20b86c;case '↓'->0xffed5252;case '—'->0xff93999f;default->0;};
            if(color!=0)line.setSpan(new ForegroundColorSpan(color),i,i+1,Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        }
        return line;
    }
    static void publish(Context c){
        TickerWidget.refresh(c);
        if(observing!=null)observing.run();
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        boolean any=selected(c,"index");
        for(String coin:COINS)any|=selected(c,coin);
        if(!any||!enabled(c)||!prefs(c).getBoolean("notify",false)||!nm.areNotificationsEnabled()
                ||tickerChannel(c).getImportance()==NotificationManager.IMPORTANCE_NONE){
            nm.cancel(NOTICE_ID);
            return;
        }
        int flags=PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT;
        PendingIntent dismiss=PendingIntent.getBroadcast(c,NOTICE_ID,new Intent(c,Dismiss.class),flags);
        PendingIntent settings=PendingIntent.getActivity(c,NOTICE_ID,channelSettings(c),flags);
        String body=display(c,false);
        StringBuilder subtitle=new StringBuilder();
        SpannableString title=priceTitle(c,subtitle);
        if(subtitle.length()==0)subtitle.append("Waiting for data");
        Notification n=new Notification.Builder(c,CHANNEL).setSmallIcon(R.drawable.ic_market)
            .setGroup(GROUP)
            .setContentTitle(title).setContentText(subtitle.toString())
            .setStyle(new Notification.BigTextStyle().bigText(styled(expanded(c,body)))).setOnlyAlertOnce(true)
            .addAction(new Notification.Action.Builder(null,"Dismiss",dismiss).build())
            .addAction(new Notification.Action.Builder(null,"Channel settings",settings).build())
            .setContentIntent(open(c)).setOngoing(true).setVisibility(Notification.VISIBILITY_PRIVATE).build();
        try{nm.notify(NOTICE_ID,n);}catch(SecurityException ignored){}
    }
    private Request running;
    @Override public boolean onStartJob(JobParameters params){
        Request job=new Request();
        if(!start(this,job,()->{running=null;jobFinished(params,false);}))return false;
        running=job;return true;
    }
    @Override public boolean onStopJob(JobParameters params){
        if(current==running)cancel();
        running=null;return false;
    }
}
