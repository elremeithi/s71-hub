package app.shelf.sync;

import android.Manifest;
import android.app.*;
import android.app.role.RoleManager;
import android.content.*;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.*;
import android.provider.Settings;
import android.provider.Telephony;
import android.widget.*;
import java.io.File;

public final class SmsSettings extends Activity {
    private static final int SAVE=41, OPEN=42, ROLE=43;
    private LinearLayout page;
    private File staged;
    private boolean busy;
    private String status="";
    private int pending;
    static boolean holds(Context c) {
        return c.getPackageName().equals(Telephony.Sms.getDefaultSmsPackage(c));
    }
    static boolean offline(Context c) {
        return Settings.Global.getInt(c.getContentResolver(),Settings.Global.AIRPLANE_MODE_ON,0)==1;
    }
    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        setTitle("SMS Sync settings");
        if (getActionBar()!=null) getActionBar().setDisplayHomeAsUpEnabled(true);
        if (state!=null && state.getString("staged")!=null)
            staged=new File(getCacheDir(),new File(state.getString("staged")).getName());
    }
    @Override protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        if (staged!=null) out.putString("staged",staged.getName());
    }
    @Override public boolean onNavigateUp() { finish(); return true; }
    @Override protected void onResume() { super.onResume(); draw(); }
    private void note(String s) { Ui.add(page,Ui.text(this,s,15,R.color.text,false),12); }
    private void button(String name,Runnable action) {
        Button b=Ui.button(this,name,false);
        b.setOnClickListener(v -> action.run());
        Ui.add(page,b,12);
    }
    private void draw() {
        if (isDestroyed()) return;
        page=Ui.page(this);
        if (!status.isEmpty()) note(status);
        if (busy) return;
        if (holds(this)) {
            note("Switch back to your usual SMS app before reconnecting. RaidPilot is for offline restore only. It cannot handle MMS or send texts.");
            button("Choose default SMS app",()->startActivity(new Intent(Settings.ACTION_MANAGE_DEFAULT_APPS_SETTINGS)));
            return;
        }
        boolean on=SmsWorker.enabled(this);
        note(on ? "Syncing to "+ClipClient.hub(this)+"\n"+SmsWorker.prefs(this).getString("status","Waiting for sync")
            : ClipClient.allows(this, "sms") && !SmsWorker.account(this).isEmpty()
                ? "Sync is off. Enable it below to link this phone."
                : "Pair this phone over HTTPS with SMS Sync selected.");
        note("SMS Sync in the hub menu shows the shared server archive. This screen manages this phone only.");
        if (on) {
            button("Sync now",()->{SmsWorker.wake(this); status="Sync queued";draw();});
            button("Stop syncing",()->{SmsWorker.toggle(this,false);status="Existing server copies remain.";draw();});
        } else if (ClipClient.allows(this, "sms") && !SmsWorker.account(this).isEmpty()) {
            String account=SmsWorker.account(this);
            button("Enable SMS Sync",()->new AlertDialog.Builder(this).setTitle("Upload this phone’s SMS history?")
                .setMessage("Received and sent SMS including codes will be stored unencrypted at "+ClipClient.hub(this)+" and visible to its owner. Phone deletions do not delete server copies.")
                .setNegativeButton("Cancel",null).setPositiveButton("Enable",(d,i)->{
                    if (account.equals(SmsWorker.account(this))) {approved=account;permit(1);}
                }).show());
        } else button("Pair phone", () -> startActivity(new android.content.Intent(this, PhonePairActivity.class)));
        note("Local backups include sent and received SMS only. Save the unencrypted JSON file somewhere private. You can also restore a Docker backup here. It merges all phones into this inbox as read.");
        button("Back up this phone",()->permit(2));
        note("For restore, stop syncing, turn on airplane mode and turn off Wi-Fi calling first. Use a local file. Switch back to your usual messaging app before going online.");
        button("Restore to this phone",()->{
            if (on || !offline(this)) { status="Stop syncing and turn on airplane mode first.";draw(); }
            else permit(3);
        });
    }
    private String approved="";
    private void permit(int task) {
        if (checkSelfPermission(Manifest.permission.READ_SMS)!=PackageManager.PERMISSION_GRANTED ||
            task==1 && checkSelfPermission(Manifest.permission.RECEIVE_SMS)!=PackageManager.PERMISSION_GRANTED) {
            pending=task;
            requestPermissions(task==1 ? new String[]{Manifest.permission.READ_SMS,Manifest.permission.RECEIVE_SMS}
                : new String[]{Manifest.permission.READ_SMS},45);
            return;
        }
        status="";
        if (task==1) {
            if (!approved.isEmpty() && approved.equals(SmsWorker.account(this))) SmsWorker.toggle(this,true);
            draw();
        } else if (task==2) {
            startActivityForResult(new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                .setType("application/json").putExtra(Intent.EXTRA_TITLE,"RaidPilot-SMS-"+System.currentTimeMillis()+".json"),SAVE);
        } else startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*"),OPEN);
    }
    @Override public void onRequestPermissionsResult(int code,String[] names,int[] results) {
        super.onRequestPermissionsResult(code,names,results);
        if (pending==0 || results.length==0) return;
        for (int result:results) if (result!=PackageManager.PERMISSION_GRANTED) {
            status="SMS permission was not granted.";draw();return;
        }
        permit(pending);
    }
    @Override protected void onActivityResult(int request,int result,Intent data) {
        super.onActivityResult(request,result,data);
        if (request==ROLE) {
            if (holds(this)) SmsRole.remind(this);
            if (holds(this) && offline(this) && staged!=null) run(ROLE,null);
            else { discard(); status="No restore started. Check airplane mode and SMS role.";draw(); }
        } else if (result==RESULT_OK && data!=null && data.getData()!=null && (request==SAVE || request==OPEN)) run(request,data.getData());
    }
    private void discard() { if (staged!=null) staged.delete(); staged=null; }
    private void run(int task,Uri uri) {
        busy=true;status="Working… Keep this screen open.";draw();
        Ui.IO.execute(()->{
            try {
                int n;
                if (task==SAVE) n=SmsBackup.export(this,uri);
                else if (task==OPEN) {
                    discard();
                    staged=File.createTempFile("sms-",".json",getCacheDir());
                    n=SmsBackup.stage(this,uri,staged);
                } else {
                    synchronized (SmsWorker.LOCK) { n=SmsBackup.scan(this,staged,true); }
                    discard();
                }
                runOnUiThread(()->{
                    busy=false;
                    status=task==SAVE ? n+" messages backed up." : task==ROLE ? n+" new messages restored. Duplicates skipped." : "";
                    draw();
                    if (task==OPEN) {
                        if (!isFinishing() && !isDestroyed()) confirm(n);
                        else discard();
                    }
                });
            } catch (Exception e) {
                discard();
                runOnUiThread(()->{
                    busy=false;
                    status=task==ROLE ? "Restore interrupted. Some messages may have been added. You can retry safely." :
                        task==SAVE ? "Backup failed. Discard the incomplete file." : "Cannot open a valid SMS Sync backup (maximum 64 MiB).";
                    draw();
                });
            }
        });
    }
    private void confirm(int count) {
        if (!offline(this) || SmsWorker.enabled(this)) {
            discard(); status="Stop SMS Sync and turn on airplane mode before choosing the file. Disable Wi-Fi calling too.";draw();return;
        }
        new AlertDialog.Builder(this).setTitle("Merge "+count+" SMS into this phone?")
            .setMessage("No existing texts are deleted. Keep airplane mode on and Wi-Fi calling off. Android will ask to temporarily use RaidPilot for SMS. Switch back immediately afterward, before reconnecting.")
            .setOnCancelListener(d->discard()).setNegativeButton("Cancel",(d,i)->discard())
            .setPositiveButton("Continue",(d,i)->{
                try {
                    Intent ask=Build.VERSION.SDK_INT>=29 ? getSystemService(RoleManager.class).createRequestRoleIntent(RoleManager.ROLE_SMS)
                        : new Intent(Telephony.Sms.Intents.ACTION_CHANGE_DEFAULT).putExtra(Telephony.Sms.Intents.EXTRA_PACKAGE_NAME,getPackageName());
                    startActivityForResult(ask,ROLE);
                } catch (Exception ex) { discard();status="This device does not support switching SMS apps.";draw(); }
            }).show();
    }
}
