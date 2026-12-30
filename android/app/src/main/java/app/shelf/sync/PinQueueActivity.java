package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.SharedPreferences;
import android.content.pm.ShortcutInfo;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.Executor;

/** Owner-driven multi-pin installer. Never tries to click the launcher's confirmation. */
public final class PinQueueActivity extends Activity {
    private final Handler ui=new Handler(Looper.getMainLooper());
    private boolean foreground,focused,run,asking,blocked,choosing,checking;
    Executor inspector=Ui.IO; // inject a deterministic worker in tests
    private List<ShortcutInfo> snapshot;
    private boolean pinsUnavailable;
    private final Runnable pump=()->refresh(true);
    private final SharedPreferences.OnSharedPreferenceChangeListener changed=(p,k)->schedule();

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b); setTitle("Add shortcuts to home screen"); draw();
    }
    @Override protected void onResume() {
        super.onResume(); foreground=true;
        PinQueue.prefs(this).registerOnSharedPreferenceChangeListener(changed);
        schedule();
    }
    @Override protected void onPause() {
        foreground=false;
        PinQueue.prefs(this).unregisterOnSharedPreferenceChangeListener(changed);
        ui.removeCallbacks(pump); super.onPause();
    }
    @Override public void onWindowFocusChanged(boolean focus) {
        super.onWindowFocusChanged(focus); focused=focus;
        if(focus) schedule();
    }
    @Override protected void onDestroy() { ui.removeCallbacks(pump); super.onDestroy(); }

    private void schedule() { ui.removeCallbacks(pump); ui.postDelayed(pump,300); }

    private void refresh(boolean automatic) {
        if(!foreground || asking || checking || isFinishing() || isDestroyed()) return;
        inspect(pins->{
            try { PinQueue.reconcile(this,pins); } catch(RuntimeException e) { blocked=true; }
            PinQueue.State s=PinQueue.load(this);
            if(s.done()) run=false;
            if(automatic && run && focused && !s.done() && !s.pending() && !blocked) {
                asking=true;
                PinQueue.Outcome outcome=PinQueue.next(this,pins);
                asking=false;
                blocked=outcome==PinQueue.Outcome.BLOCKED;
                if(blocked||outcome==PinQueue.Outcome.DONE) run=false;
                if(run && !PinQueue.load(this).pending()) schedule();
            }
            if(!s.keys.isEmpty()||!choosing) draw();
        });
    }

    /** ShortcutManager's pin enumeration can take seconds: do it off the UI thread.
     * The request itself is made only after we check focus again on the main thread. */
    private void inspect(java.util.function.Consumer<List<ShortcutInfo>> done) {
        if(checking) return;
        checking=true;
        inspector.execute(()->{
            List<ShortcutInfo> found=null;
            try { found=LauncherShortcuts.pinned(this); } catch(RuntimeException ignored) { }
            final List<ShortcutInfo> result=found;
            runOnUiThread(()->{
                checking=false;
                if(!foreground || isFinishing() || isDestroyed()) return;
                if(result==null) {
                    pinsUnavailable=true; blocked=true;run=false;choosing=false;draw();return;
                }
                boolean first=snapshot==null||pinsUnavailable;
                pinsUnavailable=false;snapshot=result;
                if(first) choosing=false;
                done.accept(result);
            });
        });
    }

    private void draw() {
        PinQueue.State s=PinQueue.load(this);
        LinearLayout page=Ui.page(this);
        if(s.keys.isEmpty()) { choosing=true; choose(page); return; }
        choosing=false;
        Ui.add(page,Ui.text(this,s.done()?"Shortcut installation complete":s.index+" of "+s.keys.size()+" completed",19,R.color.text,true),12);
        Ui.add(page,Ui.text(this,s.added+" approved · "+s.already+" already present · "+s.skipped+" skipped",14,R.color.dim,false),6);
        if(s.done()) {
            button(page,"Choose more shortcuts",true,()->{PinQueue.cancel(this);draw();});
            button(page,"Done",false,this::finish);
            return;
        }
        Go.Target t=LauncherShortcuts.find(this,s.item());
        Ui.add(page,Ui.text(this,"Next: "+(t==null?"Unavailable shortcut":t.name),18,R.color.text,true),18);
        if(blocked || !LauncherShortcuts.supported(this)) {
            Ui.add(page,Ui.text(this,"Your launcher cannot accept the request right now. No shortcut was added without approval. Try again, skip, or use the All Shortcuts widget.",14,R.color.dim,false),8);
        }
        if(s.pending()) {
            Ui.add(page,Ui.text(this,"Android has one approval request pending. After approval, the next request appears when this screen has focus. If you declined, close the launcher prompt and choose Skip or Retry.",14,R.color.dim,false),8);
            button(page,"Retry this shortcut",true,()->{
                // A previous confirmation may still be visible in the launcher. Ask the owner
                // explicitly; retry invalidates only the old callback, not an actual OS approval.
                new AlertDialog.Builder(this).setTitle("Retry shortcut?")
                    .setMessage("Close the previous launcher confirmation before retrying. If it was already approved, RaidPilot skips the duplicate.")
                    .setNegativeButton("Cancel",null).setPositiveButton("Retry",(d,w)->{
                        inspect(pins->{PinQueue.reconcile(this,pins);PinQueue.clearPending(this);resume();});
                    }).show();
            });
        } else button(page,run?"Continue":"Resume installation",true,this::resume);
        button(page,"Skip this shortcut",false,()->{run=false;inspect(pins->{PinQueue.skip(this,pins);blocked=false;draw();});});
        button(page,"Pause / come back later",false,()->{run=false;finish();});
        button(page,"Cancel remaining",false,()->new AlertDialog.Builder(this).setTitle("Cancel remaining shortcuts?")
            .setMessage("Already approved shortcuts stay on the home screen. Close any launcher prompt yourself; Android controls it.")
            .setNegativeButton("Keep queue",null).setPositiveButton("Cancel remaining",(d,w)->{run=false;PinQueue.cancel(this);draw();}).show());
    }

    private void resume() { blocked=false;run=true;refresh(true); }

    private void choose(LinearLayout page) {
        boolean supported=LauncherShortcuts.supported(this);
        if(snapshot==null || pinsUnavailable) {
            Ui.add(page,Ui.text(this,pinsUnavailable?"Couldn't check which shortcuts are already pinned. Try again.":"Checking existing pinned shortcuts…",15,R.color.dim,false),12);
            if(pinsUnavailable) button(page,"Try again",true,()->{blocked=false;choosing=false;refresh(true);});
            return;
        }
        List<ShortcutInfo> pins=snapshot;
        Ui.add(page,Ui.text(this,"Select the shortcuts to add. Android or Nova asks for each one; shortcuts Android already reports as pinned are skipped. No Shizuku required.",15,R.color.dim,false),8);
        if(!supported) Ui.add(page,Ui.text(this,"This launcher does not currently support pinning. You can still add the All Shortcuts widget.",14,R.color.danger,false),6);
        List<CheckBox> boxes=new ArrayList<>();
        final boolean can=supported;
        Button start=Ui.button(this,"Add selected shortcuts",true);
        start.setEnabled(false);
        Ui.add(page,start,12);
        LinearLayout selects=Ui.row(this);
        Button all=Ui.button(this,"Select all",false),none=Ui.button(this,"Clear",false);
        selects.addView(all,new LinearLayout.LayoutParams(0,-2,1));selects.addView(none,new LinearLayout.LayoutParams(0,-2,1));Ui.add(page,selects,10);
        Runnable count=()->{
            int n=0;for(CheckBox box:boxes) if(box.isChecked()&&box.isEnabled()) n++;
            start.setText("Add selected ("+n+")");start.setEnabled(can&&n>0);
        };
        for(Go.Target t:LauncherShortcuts.all(this)) {
            boolean pinned=LauncherShortcuts.pinned(pins,t);
            CheckBox box=new CheckBox(this);box.setText(t.name+(pinned?" (already added)":""));
            box.setTextColor(getColor(R.color.text));box.setMinHeight(Ui.dp(this,48));
            box.setTag(t.key);box.setChecked(!pinned);box.setEnabled(!pinned&&can);
            box.setOnCheckedChangeListener((b,c)->count.run());boxes.add(box);Ui.add(page,box,0);
        }
        all.setOnClickListener(v->{for(CheckBox box:boxes) if(box.isEnabled()) box.setChecked(true);count.run();});
        none.setOnClickListener(v->{for(CheckBox box:boxes) if(box.isEnabled()) box.setChecked(false);count.run();});
        start.setOnClickListener(v->{
            List<String> keys=new ArrayList<>();
            for(CheckBox box:boxes) if(box.isEnabled()&&box.isChecked()) keys.add((String)box.getTag());
            PinQueue.start(this,keys);resume();
        });
        count.run();
    }

    private void button(LinearLayout page,String label,boolean primary,Runnable click) {
        Button b=Ui.button(this,label,primary);b.setOnClickListener(v->click.run());Ui.add(page,b,8);
    }
}
