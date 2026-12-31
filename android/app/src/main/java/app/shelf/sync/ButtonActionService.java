package app.shelf.sync;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.AccessibilityServiceInfo;
import android.accessibilityservice.AccessibilityButtonController;
import android.content.SharedPreferences;
import android.view.KeyEvent;
import android.view.ViewConfiguration;
import android.view.accessibility.AccessibilityEvent;

/** Optional Android-supported shortcut. No window content, gesture injection, text or key logging.
 * SystemUI may keep software navigation events to itself; in that case only the shortcut works. */
public final class ButtonActionService extends AccessibilityService implements SharedPreferences.OnSharedPreferenceChangeListener {
    private static ButtonActionService instance;
    private final ButtonActions.Hold hold=new ButtonActions.Hold();
    private static String last="No navigation key received yet"; // process-only, no event history
    static boolean connected(){return instance!=null;}
    static String status(){return last;}
    static boolean navigate(int action){return instance!=null&&ButtonActions.unlocked(instance)&&instance.performGlobalAction(action);}
    private final AccessibilityButtonController.AccessibilityButtonCallback button=new AccessibilityButtonController.AccessibilityButtonCallback(){
        @Override public void onClicked(AccessibilityButtonController controller){
            ButtonActions.run(ButtonActionService.this,ButtonActions.action(ButtonActionService.this,"shortcut"));
        }
    };
    @Override protected void onServiceConnected(){
        super.onServiceConnected(); instance=this;
        ButtonActions.prefs(this).registerOnSharedPreferenceChangeListener(this);
        refreshFilter();
        getAccessibilityButtonController().registerAccessibilityButtonCallback(button);
    }
    private void refreshFilter(){
        AccessibilityServiceInfo info=getServiceInfo();
        if(info==null)return;
        // Never request global key filtering until the owner enables it from the app.
        if(ButtonActions.global(this))info.flags|=AccessibilityServiceInfo.FLAG_REQUEST_FILTER_KEY_EVENTS;
        else info.flags&=~AccessibilityServiceInfo.FLAG_REQUEST_FILTER_KEY_EVENTS;
        setServiceInfo(info);
    }
    @Override public void onSharedPreferenceChanged(SharedPreferences p,String key){if("global".equals(key))refreshFilter();}
    @Override public void onAccessibilityEvent(AccessibilityEvent event){} // no content read
    @Override public void onInterrupt(){hold.clear();}
    @Override public void onDestroy(){
        ButtonActions.prefs(this).unregisterOnSharedPreferenceChangeListener(this);
        try{getAccessibilityButtonController().unregisterAccessibilityButtonCallback(button);}catch(RuntimeException ignored){}
        hold.clear();if(instance==this)instance=null;super.onDestroy();
    }
    @Override protected boolean onKeyEvent(KeyEvent e){
        String button=ButtonActions.rawButton(e.getKeyCode());
        if(button==null)return false; // do not inspect anything else
        if(hold.matches(e.getKeyCode(),e.getDeviceId(),e.getDownTime())){
            if(e.getAction()==KeyEvent.ACTION_UP){
                String a=hold.action;
                boolean valid=!e.isCanceled()&&e.hasNoModifiers()&&ButtonActions.unlocked(this);
                boolean held=hold.longEnough(e.getEventTime(),ViewConfiguration.getLongPressTimeout());
                hold.clear();
                if(valid){
                    // Short press (or a disabled/failed mapping) retains the normal navigation action.
                    boolean ran=held&&ButtonActions.global(this)&&ButtonActions.run(this,a);
                    last=button+(held?" hold":" tap")+(ran?" · custom action":" · system action");
                    if(!ran)performGlobalAction(button.equals("back")?GLOBAL_ACTION_BACK:GLOBAL_ACTION_RECENTS);
                }
            }
            return true;
        }
        if(e.getAction()!=KeyEvent.ACTION_DOWN||e.getRepeatCount()!=0||e.isCanceled()||!e.hasNoModifiers()
            ||!ButtonActions.global(this)||!ButtonActions.unlocked(this)
            ||getSystemService(android.view.accessibility.AccessibilityManager.class).isTouchExplorationEnabled())return false;
        // Recover from a lost UP without trapping a subsequent navigation key.
        if(hold.key!=-1&&e.getEventTime()-hold.down>10_000)hold.clear();
        String a=ButtonActions.action(this,button);
        last=button+" received";
        return ButtonActions.available(this,a)&&hold.start(e.getKeyCode(),e.getDeviceId(),e.getDownTime(),a);
    }
}
