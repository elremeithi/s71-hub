package app.shelf.sync;

import android.Manifest;
import android.app.NotificationManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.os.Build;
import android.provider.Telephony;
import androidx.work.*;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.UUID;
import java.util.concurrent.TimeUnit;
import org.json.JSONArray;
import org.json.JSONObject;

/** An explicit opt-in for a particular HTTPS server and app session. */
public final class SmsWorker extends Worker {
    static final String FORMAT = "raidpilot-sms-v1";
    static final Object LOCK = new Object();
    static final String[] FIELDS = {"_id","address","date","type","body"};
    static final String SMS = "type IN (1,2) AND address IS NOT NULL AND address != '' AND date > 0";
    private static final String NOW = "sms-now", PERIODIC = "sms-catchup";
    public SmsWorker(Context c, WorkerParameters p) { super(c,p); }
    static SharedPreferences prefs(Context c) { return c.getSharedPreferences("smsSync",0); }
    static synchronized String id(Context c) {
        String id = prefs(c).getString("id","");
        if (id.isEmpty()) {
            id = UUID.randomUUID().toString();
            prefs(c).edit().putString("id",id).apply();
        }
        return id;
    }
    static String binding(String hub,String token) {
        if (!hub.startsWith("https://") || token.isEmpty()) return "";
        try {
            return android.util.Base64.encodeToString(MessageDigest.getInstance("SHA-256")
                .digest((hub+"\n"+token).getBytes(StandardCharsets.UTF_8)),android.util.Base64.NO_WRAP);
        } catch (Exception e) { throw new IllegalStateException(e); }
    }
    static String account(Context c) { return binding(ClipClient.hub(c),ClipClient.token(c)); }
    static boolean enabled(Context c) {
        String saved = prefs(c).getString("account","");
        return !saved.isEmpty() && saved.equals(account(c));
    }
    static void toggle(Context c, boolean on) {
        WorkManager wm = WorkManager.getInstance(c);
        prefs(c).edit().putString("account",on ? account(c) : "").remove("cursor").remove("status").apply();
        if (!on) { wm.cancelUniqueWork(NOW); wm.cancelUniqueWork(PERIODIC); return; }
        wm.enqueueUniquePeriodicWork(PERIODIC,ExistingPeriodicWorkPolicy.UPDATE,
            new PeriodicWorkRequest.Builder(SmsWorker.class,15,TimeUnit.MINUTES).setConstraints(network()).build());
        wake(c);
    }
    static Constraints network() {
        return new Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build();
    }
    static void wake(Context c) { wake(c, false); }
    static void wake(Context c, boolean arriving) {
        if (!enabled(c)) return;
        String event = arriving ? UUID.randomUUID().toString() : "";
        if (arriving) prefs(c).edit().putString("latestEvent", event).apply();
        WorkManager.getInstance(c).enqueueUniqueWork(NOW,ExistingWorkPolicy.APPEND_OR_REPLACE,
            new OneTimeWorkRequest.Builder(SmsWorker.class).setConstraints(network())
                .setInputData(new androidx.work.Data.Builder().putString("event", event).build())
                .setExpedited(OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST).build());
    }
    @Override public ForegroundInfo getForegroundInfo() {
        NotificationManager nm = getApplicationContext().getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new android.app.NotificationChannel("smsSync","SMS Sync",NotificationManager.IMPORTANCE_LOW));
        return new ForegroundInfo(819,new BackgroundNotice(getApplicationContext(),"smsSync")
            .setContentTitle("Syncing messages with RaidPilot").setSmallIcon(R.drawable.ic_code).build(),
            android.content.pm.ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
    }
    static JSONObject row(Cursor cur,String id) throws Exception {
        return new JSONObject().put("phone",id).put("label",Build.MODEL).put("address",cur.getString(1))
            .put("date",cur.getLong(2)).put("sent",cur.getInt(3)==2).put("body",cur.isNull(4) ? "" : cur.getString(4));
    }
    @Override public Result doWork() {
        synchronized (LOCK) {
            Context c = getApplicationContext();
            SharedPreferences p = prefs(c);
            String hub=ClipClient.hub(c), token=ClipClient.token(c), key=binding(hub,token);
            if (key.isEmpty() || !key.equals(p.getString("account",""))) return Result.success();
            if (c.checkSelfPermission(Manifest.permission.READ_SMS)!=PackageManager.PERMISSION_GRANTED) {
                p.edit().putString("status","SMS read permission needed").apply();
                return Result.success();
            }
            ClipClient client = new ClipClient(hub,token);
            // Revisit recent rows that may have changed from queued to sent.
            long cursor=Math.max(0,p.getLong("cursor",0)-20);
            String id=id(c);
            try {
                // The broadcast can arrive just before the default app writes to the provider.
                String event = getInputData().getString("event");
                boolean incoming = event != null && !event.isEmpty();
                for (int attempt=0;attempt<(incoming ? 3 : 1);attempt++) {
                    // A later expedited event will cover the whole burst, including earlier rows.
                    if (incoming && !event.equals(p.getString("latestEvent", ""))) return Result.success();
                    if (attempt>0) Thread.sleep(attempt*1000L);
                    try (Cursor cur=c.getContentResolver().query(Telephony.Sms.CONTENT_URI,FIELDS,
                            SMS+" AND _id > ?",new String[]{Long.toString(cursor)},"_id ASC")) {
                        if (cur==null) return Result.retry();
                        JSONArray batch=new JSONArray();
                        int size=0;
                        while (cur.moveToNext()) {
                            if (isStopped() || !enabled(c) || !key.equals(account(c))) return Result.success();
                            JSONObject m=row(cur,id);
                            batch.put(m);
                            size+=m.toString().length();
                            cursor=cur.getLong(0);
                            if (batch.length()>=150 || size>=160000 || cur.isLast()) {
                                JSONObject result=client.smsPush(new JSONObject().put("format",FORMAT).put("messages",batch));
                                if (!result.has("added")) return Result.retry();
                                if (!key.equals(p.getString("account",""))) return Result.success();
                                p.edit().putLong("cursor",cursor).apply();
                                batch=new JSONArray();
                                size=0;
                            }
                        }
                    }
                }
                p.edit().putString("status","Checked "+new java.util.Date()).apply();
                return Result.success();
            } catch (Exception ex) {
                p.edit().putString("status","Sync interrupted. Check sign-in, service and network. Retrying.").apply();
                return Result.retry();
            }
        }
    }
}
