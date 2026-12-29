package app.shelf.sync;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.provider.Telephony;
import android.telephony.SmsMessage;

import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Reads incoming text messages for one-time codes, the moment they arrive, and sends only those
 * to the PC. This works even when Android hides the code in the messaging app's notification
 * (Android 15 does that for most apps) or that app's notifications are muted. Messages are
 * not stored by the code feature. SMS Sync has a separate opt-in.
 */
public class SmsCodes extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent in) {
        if (!Telephony.Sms.Intents.SMS_RECEIVED_ACTION.equals(in.getAction())) return;
        SmsWorker.wake(c, true);
        SmsMessage[] parts;
        try {
            parts = Telephony.Sms.Intents.getMessagesFromIntent(in);
        } catch (Exception e) {
            return;
        }
        if (parts == null) return;
        // A long message comes in parts: join them per sender.
        Map<String, StringBuilder> bySender = new LinkedHashMap<>();
        for (SmsMessage m : parts) {
            if (m == null || m.getMessageBody() == null) continue;
            String from = m.getOriginatingAddress() == null ? "" : m.getOriginatingAddress();
            bySender.computeIfAbsent(from, k -> new StringBuilder()).append(m.getMessageBody());
        }
        for (Map.Entry<String, StringBuilder> m : bySender.entrySet()) CodeSender.sms(c, m.getValue().toString(), m.getKey());
    }
}
