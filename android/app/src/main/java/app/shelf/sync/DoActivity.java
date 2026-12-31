package app.shelf.sync;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;

/** Shows nothing: a widget or a shortcut was tapped, and this opens what it stands for. */
public class DoActivity extends Activity {
    static Intent of(Context c, String key) {
        return new Intent(c, DoActivity.class).setAction(Intent.ACTION_VIEW).putExtra("go", key)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_NO_ANIMATION);
    }

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        if (RetiredPartScan.intent(this,getIntent())) { RetiredPartScan.tell(this); finish(); return; }
        String go = getIntent().getStringExtra("go");
        String menu=getIntent().getStringExtra(MenuPins.EXTRA);
        if (menu!=null) MenuPins.openLocal(this,menu);
        else if (go != null) Go.run(this, go);
        finish();
    }
}
