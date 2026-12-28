package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.os.*;
import android.provider.*;
import android.telephony.SmsMessage;
import android.widget.Toast;

/** Android's temporary SMS role during an offline merge. Never send a text. */
public final class SmsRole extends BroadcastReceiver {
    static void remind(Context c) {
        NotificationManager nm=c.getSystemService(NotificationManager.class);
        if (!SmsSettings.holds(c)) { nm.cancel(820); return; }
        nm.createNotificationChannel(new NotificationChannel("restoreSms","SMS restore",NotificationManager.IMPORTANCE_HIGH));
        PendingIntent settings=PendingIntent.getActivity(c,820,new Intent(Settings.ACTION_MANAGE_DEFAULT_APPS_SETTINGS),PendingIntent.FLAG_IMMUTABLE);
        nm.notify(820,new Notification.Builder(c,"restoreSms").setSmallIcon(R.drawable.ic_code)
            .setContentTitle("Switch back to your SMS app after restore")
            .setContentText("Tap to choose your regular messaging app before reconnecting.")
            .setOngoing(true).setContentIntent(settings).build());
    }
    @Override public void onReceive(Context c,Intent in) {
        if (Telephony.Sms.Intents.SMS_DELIVER_ACTION.equals(in.getAction()) && SmsSettings.holds(c)) {
            SmsMessage[] parts=Telephony.Sms.Intents.getMessagesFromIntent(in);
            if (parts!=null && parts.length>0) {
                StringBuilder body=new StringBuilder();
                for (SmsMessage m:parts) if (m.getMessageBody()!=null) body.append(m.getMessageBody());
                ContentValues values=new ContentValues();
                values.put("address",parts[0].getOriginatingAddress());
                values.put("body",body.toString());
                values.put("date",System.currentTimeMillis());
                values.put("read",0);
                c.getContentResolver().insert(Telephony.Sms.Inbox.CONTENT_URI,values);
            }
        }
        remind(c);
    }
    public static final class Mms extends BroadcastReceiver {
        @Override public void onReceive(Context c,Intent in) { remind(c); }
    }
    public static final class Compose extends Activity {
        @Override protected void onCreate(Bundle state) {
            super.onCreate(state);
            Toast.makeText(this,"Choose your normal messaging app to compose a message.",Toast.LENGTH_LONG).show();
            startActivity(new Intent(Settings.ACTION_MANAGE_DEFAULT_APPS_SETTINGS));
            finish();
        }
    }
    public static final class Reply extends Service {
        @Override public IBinder onBind(Intent in) { return null; }
        @Override public int onStartCommand(Intent in,int flags,int id) {
            Toast.makeText(this,"Reply not sent. Restore your regular SMS app first.",Toast.LENGTH_LONG).show();
            remind(this);stopSelf(id);return START_NOT_STICKY;
        }
    }
}
