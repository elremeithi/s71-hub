package app.shelf.sync;

import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentSender;
import android.content.SharedPreferences;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.net.Uri;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.UUID;

/** Persist only stable route keys and progress. One Android launcher request at a time.
 * The OS only promises a callback for approval, never for rejection. Pending requests are not
 * advanced by a timeout; the owner may skip or retry after returning to the installer. */
final class PinQueue {
    private PinQueue() {}
    private static final String PREFS="launcher_pin_queue", STATE="queue";
    static final String CALLBACK="app.shelf.sync.pin.APPROVED";
    static final class State {
        final List<String> keys=new ArrayList<>();
        int index, added, already, skipped;
        String token="";
        String item() { return index<keys.size()?keys.get(index):null; }
        boolean done() { return item()==null; }
        boolean pending() { return !token.isEmpty(); }
    }

    static SharedPreferences prefs(Context c) { return c.getSharedPreferences(PREFS,Context.MODE_PRIVATE); }
    static synchronized State load(Context c) {
        State s=new State();
        try {
            JSONObject j=new JSONObject(prefs(c).getString(STATE,"{}"));
            JSONArray keys=j.optJSONArray("keys");
            for(int i=0;keys!=null && i<keys.length();i++) s.keys.add(keys.getString(i));
            s.index=j.getInt("index"); s.added=j.getInt("added"); s.already=j.getInt("already"); s.skipped=j.getInt("skipped");
            s.token=j.optString("token");
            if(s.index<0 || s.index>s.keys.size()) return new State();
        } catch(JSONException e) { return new State(); }
        return s;
    }

    private static void save(Context c,State s) {
        try {
            JSONObject j=new JSONObject().put("keys",new JSONArray(s.keys)).put("index",s.index)
                .put("added",s.added).put("already",s.already).put("skipped",s.skipped).put("token",s.token);
            // Commit before sending the request; the launcher may call back before this process
            // is back on screen, or Android may reclaim it while the dialog is open.
            if(!prefs(c).edit().putString(STATE,j.toString()).commit()) throw new IllegalStateException("Could not save shortcut queue");
        } catch(JSONException impossible) { throw new IllegalStateException(impossible); }
    }

    static synchronized State start(Context c,List<String> keys) {
        State existing=load(c);
        if(!existing.done()) return existing; // another installer screen must not overwrite an in-flight queue
        State s=new State();
        for(String key:new LinkedHashSet<>(keys)) if(LauncherShortcuts.find(c,key)!=null) s.keys.add(key);
        save(c,s);
        return s;
    }

    static synchronized void cancel(Context c) { prefs(c).edit().remove(STATE).commit(); }

    static void skip(Context c) { skip(c,LauncherShortcuts.pinned(c)); }
    static synchronized void skip(Context c,List<ShortcutInfo> pins) {
        State s=load(c);
        if(s.done()) return;
        // Reconcile a successful late approval before accounting it as a skip.
        Go.Target t=LauncherShortcuts.find(c,s.item());
        if(t!=null) try {
            if(LauncherShortcuts.pinned(pins,t)) { advance(c,s,s.pending()?0:1); return; }
        } catch(RuntimeException ignored) { }
        advance(c,s,2);
    }

    private static void advance(Context c,State s,int reason) {
        if(reason==0) s.added++; else if(reason==1) s.already++; else s.skipped++;
        s.index++; s.token="";
        save(c,s);
    }

    /** Reconcile approvals after launcher restart/process death before doing anything new. If we
     * can't inspect the pin list, fail closed rather than make a duplicate. */
    static boolean reconcile(Context c) { return reconcile(c,LauncherShortcuts.pinned(c)); }
    static synchronized boolean reconcile(Context c,List<ShortcutInfo> pins) {
        State s=load(c);
        if(s.done()||!s.pending()) return false;
        Go.Target t=LauncherShortcuts.find(c,s.item());
        if(t!=null && LauncherShortcuts.pinned(pins,t)) { advance(c,s,0); return true; }
        return false;
    }

    static synchronized boolean approved(Context c,String token) {
        State s=load(c);
        if(s.done()||token==null||!s.pending()||!s.token.equals(token)) return false;
        advance(c,s,0);
        return true;
    }

    static synchronized void clearPending(Context c) {
        State s=load(c); if(!s.done()&&s.pending()) { s.token=""; save(c,s); }
    }

    enum Outcome { DONE, WAITING, REQUESTED, BLOCKED }

    /** May be invoked only by the foreground installer. Auto-skip already pinned/unavailable
     * routes, then make exactly one pin request and wait for the approved callback or user choice. */
    static Outcome next(Context c) {
        try { return next(c,LauncherShortcuts.pinned(c)); } catch(RuntimeException e) { return Outcome.BLOCKED; }
    }
    static synchronized Outcome next(Context c,List<ShortcutInfo> pins) {
        try {
            State s=load(c);
            if(s.done()) return Outcome.DONE;
            if(s.pending()) return Outcome.WAITING;
            if(!LauncherShortcuts.supported(c)) return Outcome.BLOCKED;
            ShortcutManager m=c.getSystemService(ShortcutManager.class);
            while(!s.done()) {
                Go.Target t=LauncherShortcuts.find(c,s.item());
                if(t==null) { advance(c,s,2); continue; }
                if(LauncherShortcuts.pinned(pins,t)) { advance(c,s,1); continue; }
                ShortcutInfo info=LauncherShortcuts.info(c,t);
                s.token=UUID.randomUUID().toString();
                save(c,s);
                String token=s.token;
                Intent i=new Intent(c,Approved.class).setAction(CALLBACK)
                    .setData(Uri.parse("raidpilot-pin:"+token));
                IntentSender callback=PendingIntent.getBroadcast(c,0,i,
                        PendingIntent.FLAG_ONE_SHOT|PendingIntent.FLAG_IMMUTABLE).getIntentSender();
                boolean requested=false;
                try { requested=m.requestPinShortcut(info,callback); }
                finally {
                    if(!requested) {
                        State latest=load(c);
                        if(token.equals(latest.token)) { latest.token=""; save(c,latest); }
                    }
                }
                return requested?Outcome.REQUESTED:Outcome.BLOCKED;
            }
            return Outcome.DONE;
        } catch(RuntimeException error) { return Outcome.BLOCKED; }
    }

    /** Explicit, non-exported receiver and one-shot immutable PendingIntent. A delayed callback
     * from a cancelled/retried attempt must not advance the new queue. */
    public static final class Approved extends BroadcastReceiver {
        @Override public void onReceive(Context c,Intent i) {
            if(i==null||!CALLBACK.equals(i.getAction())||i.getData()==null||!"raidpilot-pin".equals(i.getData().getScheme())) return;
            approved(c,i.getData().getSchemeSpecificPart());
        }
    }
}
