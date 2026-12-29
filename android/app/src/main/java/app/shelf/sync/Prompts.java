package app.shelf.sync;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.IOException;
import java.nio.charset.StandardCharsets;

/** The hub's prompts ("That was me / Block / Panic"): showing them, and answering them. */
final class Prompts {
    private Prompts() {}

    static final String CH = "prompts";

    /** The prompt this app is already showing for its own sign-in: no notification for that one. */
    static volatile String here = "";

    static void channel(Context c) {
        NotificationChannel ch = new NotificationChannel(CH, "Hub prompts", NotificationManager.IMPORTANCE_HIGH);
        ch.setDescription("New sign-ins and ransomware alerts from RaidPilot, with That was me, Block and Panic");
        ch.enableVibration(true);
        c.getSystemService(NotificationManager.class).createNotificationChannel(ch);
    }

    static int notifId(String id) { return 7200 + (id.hashCode() & 0xfff); }

    /** Shows a prompt, with its buttons. Only on a phone set up to unlock the server. */
    static void show(Context c, JSONObject p) {
        if (!Unlocker.setUp(c)) return;
        channel(c);
        String id = p.optString("id");
        if (id.equals(here)) return;
        boolean held = p.optBoolean("held");
        JSONArray ans = p.optJSONArray("answers");
        Notification.Builder b = new Notification.Builder(c, CH).setSmallIcon(R.drawable.ic_clip)
                .setContentTitle(p.optString("title")).setContentText(p.optString("text"))
                .setStyle(new Notification.BigTextStyle().bigText(p.optString("text")))
                .setCategory(Notification.CATEGORY_ALARM).setAutoCancel(true)
                .setTimeoutAfter(Math.max(60_000, p.optLong("expires") - System.currentTimeMillis()))
                .setContentIntent(activity(c, p, "", 0));
        // letting a held sign-in in needs the fingerprint, so it opens the screen; the rest answer here
        b.addAction(new Notification.Action.Builder(null, "That was me", held ? activity(c, p, "me", 1) : broadcast(c, id, "me")).build());
        if (ans != null && ans.toString().contains("block"))
            b.addAction(new Notification.Action.Builder(null, "Block", broadcast(c, id, "block")).build());
        b.addAction(new Notification.Action.Builder(null, "Panic", activity(c, p, "panic", 2)).build());
        c.getSystemService(NotificationManager.class).notify(notifId(id), b.build());
    }

    static void clear(Context c, String id) { c.getSystemService(NotificationManager.class).cancel(notifId(id)); }

    private static PendingIntent activity(Context c, JSONObject p, String answer, int n) {
        Intent i = new Intent(c, PromptActivity.class).putExtra("prompt", p.toString()).putExtra("answer", answer)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TOP);
        return PendingIntent.getActivity(c, notifId(p.optString("id")) * 4 + n, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    private static PendingIntent broadcast(Context c, String id, String answer) {
        Intent i = new Intent(c, PromptReceiver.class).putExtra("id", id).putExtra("answer", answer);
        return PendingIntent.getBroadcast(c, notifId(id) * 4 + (answer.equals("me") ? 0 : 3), i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    static byte[] approveMessage(String id, String answer) {
        return ("s71-hub-approve\n" + id + "\n" + answer).getBytes(StandardCharsets.UTF_8);
    }

    /** Sends an answer: straight to the hub when it can, else through the relay. */
    static String answer(Context c, String id, String answer, byte[] sig) throws IOException {
        String s = sig == null ? "" : Base64.encodeToString(sig, Base64.NO_WRAP);
        IOException direct = null;
        if (ClipClient.allows(c, "clipboard")) {
            try {
                JSONObject out = Unlocker.post(ClipClient.hub(c) + "/api/approvals/" + id,
                        new JSONObject().put("answer", answer).put("key", Unlocker.keyId(c)).put("sig", s), ClipClient.token(c), 20_000);
                return out.optString("result", "Done");
            } catch (IOException e) {
                direct = e;
                if (e.getMessage() != null && !e.getMessage().startsWith("Can't reach") && !e.getMessage().contains("signed out")) throw e; // the hub said no
            } catch (org.json.JSONException e) {
                throw new IOException(e);
            }
        }
        if (Relay.on(c)) {
            try {
                Relay.Answer a = Relay.call(c, "answer", new JSONObject().put("id", id).put("answer", answer).put("sig", s), 60_000);
                if (a.status != 200) throw new IOException(a.error());
                return a.body.optString("result", "Done");
            } catch (org.json.JSONException e) {
                throw new IOException(e);
            }
        }
        throw direct != null ? direct : new IOException("Can't reach the hub");
    }

    static void panic(Context c) throws IOException {
        IOException direct = null;
        if (ClipClient.allows(c, "clipboard")) {
            try {
                Unlocker.post(ClipClient.hub(c) + "/api/approvals/panic", new JSONObject(), ClipClient.token(c), 20_000);
                return;
            } catch (IOException e) {
                direct = e;
                if (e.getMessage() != null && e.getMessage().contains("already locked")) throw e;
            }
        }
        if (Relay.on(c)) {
            Relay.Answer a = Relay.call(c, "panic", null, 60_000);
            if (a.status != 200) throw new IOException(a.error());
            return;
        }
        throw direct != null ? direct : new IOException("Can't reach the hub");
    }

    /** Waits through the relay for prompts (when the phone can't reach the hub itself). */
    static JSONArray waitRelay(Context c) throws IOException {
        Relay.Answer a = Relay.call(c, "wait", null, 50_000);
        if (a.status != 200) throw new IOException(a.error());
        JSONArray list = a.body.optJSONArray("list");
        return list == null ? new JSONArray() : list;
    }
}
