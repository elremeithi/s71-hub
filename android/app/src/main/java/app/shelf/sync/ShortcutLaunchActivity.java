package app.shelf.sync;

import android.app.Activity;
import android.os.Bundle;

/** A non-exported, checked widget/pin router. Never accepts a URL, command or external intent. */
public final class ShortcutLaunchActivity extends Activity {
    @Override protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        if (RetiredPartScan.intent(this,getIntent())) { RetiredPartScan.tell(this); finish(); return; }
        String key;
        try { key=getIntent().getStringExtra(LauncherShortcuts.EXTRA); }
        catch(RuntimeException malformed) { finish(); return; }
        if(getIntent().getData()!=null && !AllShortcutsWidget.permitted(this,getIntent(),key)) {
            MenuPins.unavailable(this); finish(); return;
        }
        if(!LauncherShortcuts.open(this,key,this::finish)) finish();
    }
}
