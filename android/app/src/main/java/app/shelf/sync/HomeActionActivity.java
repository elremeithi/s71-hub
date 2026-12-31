package app.shelf.sync;

import android.app.Activity;
import android.app.role.RoleManager;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.os.Bundle;
import android.widget.Toast;

/** System assistant entry point. No assist extras, screenshots, microphone or screen logging. */
public final class HomeActionActivity extends Activity {
    static boolean selected(Context c) {
        if(Build.VERSION.SDK_INT<29)return false;
        RoleManager role=c.getSystemService(RoleManager.class);
        return role!=null&&role.isRoleAvailable(RoleManager.ROLE_ASSISTANT)&&role.isRoleHeld(RoleManager.ROLE_ASSISTANT);
    }
    static boolean allowed(Context c,Intent i){
        return i!=null&&Intent.ACTION_ASSIST.equals(i.getAction())&&selected(c)&&ButtonActions.unlocked(c);
    }
    @Override protected void onCreate(Bundle state){
        super.onCreate(state);
        if(state==null&&allowed(this,getIntent())){
            String action=ButtonActions.action(this,"home");
            if("default".equals(action)){
                startActivity(new Intent(this,ButtonActionsActivity.class));
            }else if(!ButtonActions.run(this,action)){
                Toast.makeText(this,"Selected Home action unavailable. Check Button Actions.",Toast.LENGTH_SHORT).show();
            }
        }
        finish();
    }
}
