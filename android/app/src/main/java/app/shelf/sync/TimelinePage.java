package app.shelf.sync;

import android.app.AlertDialog;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.widget.Toast;
import java.time.ZoneId;
import java.util.UUID;
import org.json.JSONObject;

/** App-only controls inside the hub's own scrolling document. No location data or JS interface. */
final class TimelinePage {
    private final BrowseActivity a;
    private final Handler handler=new Handler(Looper.getMainLooper());
    private final Runnable tick=this::refresh;
    private final Runnable afterNavigation=this::refresh;

    // A same-document navigation may update getUrl after the menu callback and
    // never produce onPageFinished. Recheck after the WebView commits its hash.
    void navigation() {
        handler.removeCallbacks(afterNavigation);
        handler.postDelayed(afterNavigation,250);
    }
    private String script;
    private HubWeb current;
    private boolean asking;
    String action="";

    TimelinePage(BrowseActivity a) { this.a=a; }

    private boolean trusted(HubWeb w) {
        if (!a.timelineForeground(w) || !w.hub() || !w.loaded || !w.error.isEmpty() || !w.base.equals(a.base)) return false;
        String url=w.at();
        int hash=url.indexOf('#');
        // WebView canonicalizes host case and default ports. Keep the strict origin and
        // root-page checks even when the hub URL contains a launch query string.
        return hash>0 && HubUrl.inside(a.base,url) && "/".equals(HubUrl.path(url)) &&
                url.substring(hash).matches("#/?timeline(?:/(?:places|settings|[0-9]{4}-[0-9]{2}-[0-9]{2}))?/?");
    }

    private boolean granted(HubWeb w) {
        return trusted(w) && ClipClient.allows(a,"timeline") && HubUrl.inside(ClipClient.hub(a),w.at());
    }

    void stop() {
        handler.removeCallbacks(afterNavigation);
        handler.removeCallbacks(tick);
        action="";
        current=null;
    }

    void refresh() {
        handler.removeCallbacks(tick);
        HubWeb w=a.timelineWeb();
        if (!trusted(w)) { stop(); return; }
        if (asking) return;
        if (current!=w || action.isEmpty()) {
            current=w;
            action="s71hub:timeline-"+UUID.randomUUID()+"-";
        }
        try {
            if (script==null) try (java.io.InputStream in=a.getAssets().open("timeline-page.js")) {
                script=new String(MalStudy.bytes(in,24576),java.nio.charset.StandardCharsets.UTF_8);
            }
            JSONObject d=new JSONObject();
            d.put("origin",a.base).put("action",action).put("access",granted(w));
            if (granted(w)) {
                SharedPreferences p=TimelineService.sp(a);
                String blocked=TimelineBoundary.blocked(a,System.currentTimeMillis());
                d.put("status",blocked==null?TimelineService.state:blocked)
                 .put("on",TimelineService.on(a)).put("paused",p.getBoolean("paused",false))
                 .put("scheduled",p.getBoolean("scheduled",false)).put("days",p.getInt("days",127))
                 .put("hours",p.getString("ranges","08:00-18:00")).put("zone",p.getString("zone",ZoneId.systemDefault().getId()))
                 .put("detail",Detail.level(a)).put("description",Detail.says(Detail.level(a)));
            }
            w.evaluateJavascript(script+"("+d+");",null);
            handler.postDelayed(tick,5000);
        } catch(java.io.IOException | org.json.JSONException e) { stop(); }
    }

    // Accept only the current page's one-use action after a main-frame gesture. All writes
    // require native confirmation and another foreground, origin and grant check.
    void request(HubWeb w,String uri) {
        if (asking || current!=w || action.isEmpty() || !trusted(w) || !uri.startsWith(action) || uri.length()>1400) return;
        String cmd=uri.substring(action.length());
        if ("setup".equals(cmd)) {
            stop();
            a.startActivity(new Intent(a,TimelineActivity.class));
            return;
        }
        if (!granted(w)) return;
        SharedPreferences prefs=TimelineService.sp(a);
        String message;
        Runnable apply;
        boolean start=false;
        if ("always".equals(cmd)) {
            message="Switch to Always on?";
            apply=()->prefs.edit().putBoolean("scheduled",false).apply();
            start=true;
        } else if ("pause".equals(cmd) || "resume".equals(cmd)) {
            boolean resume="resume".equals(cmd);
            if (!TimelineService.on(a) || prefs.getBoolean("paused",false)!=resume) return;
            message=resume?"Resume recording?":"Pause recording?";
            apply=()->prefs.edit().putBoolean("paused",!resume).apply();
            start=resume;
        } else if (cmd.matches("level[0-3]")) {
            int level=cmd.charAt(5)-'0';
            message=level==Detail.OFF?"Stop recording and keep your schedule?":"Set tracking frequency to "+Detail.NAMES[level]+"?";
            apply=()->Detail.set(a,level);
        } else if (cmd.startsWith("schedule/")) {
            String[] parts=cmd.split("/",-1);
            if (parts.length!=4 || !parts[1].matches("[0-9]{1,3}")) return;
            int mask=Integer.parseInt(parts[1]);
            String zone=Uri.decode(parts[2]), hours=Uri.decode(parts[3]);
            try {
                if (!zone.matches("[A-Za-z0-9_+:/.-]{1,80}") || !hours.matches("[0-9:, -]{1,256}"))
                    throw new IllegalArgumentException();
                new TimelineHours(zone,mask,hours);
            } catch (RuntimeException invalid) {
                Toast.makeText(a,"Check days, time zone and hours (HH:mm-HH:mm).",Toast.LENGTH_LONG).show();
                return;
            }
            StringBuilder days=new StringBuilder();
            for (int i=0;i<7;i++) if ((mask&(1<<i))!=0) days.append(java.time.DayOfWeek.of(i+1).name(),0,3).append(' ');
            message="Use this recording schedule?\n"+days+"\n"+hours+" · "+zone;
            apply=()->prefs.edit().putBoolean("scheduled",true).putInt("days",mask).putString("zone",zone).putString("ranges",hours).apply();
            start=true;
        } else return;
        final boolean enable=start;
        String page=w.at();
        action="";
        asking=true;
        new AlertDialog.Builder(a).setTitle("Timeline on this phone")
            .setMessage(message+(start?"\nLocation can be recorded while locked and synced to your hub.":""))
            .setNegativeButton("Cancel",null).setPositiveButton("Confirm",(dialog,id)->{
                if (current!=w || !page.equals(w.at()) || !granted(w) || !w.isShown()) return;
                if (cmd.equals("resume") && (!TimelineService.on(a)||!prefs.getBoolean("paused",false))) return;
                apply.run();
                if (enable) TimelineControls.enable(a);
                if (!cmd.startsWith("level")) TimelineService.sync(a);
                if (enable && (!TimelineService.allowed(a) || !TimelineBoundary.visible(a)))
                    a.startActivity(new Intent(a,TimelineActivity.class));
            }).setOnDismissListener(dialog->{asking=false; refresh();}).show();
    }
}
