package app.shelf.sync;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.pm.PackageManager;
import android.webkit.GeolocationPermissions;
import android.webkit.PermissionRequest;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** A hub page wants the camera, the microphone or the location: the app asks you, then Android does. */
final class WebAsks {
    static final int REQ = 31;

    private final Activity a;
    private final Set<String> allowed = new HashSet<>();
    private AlertDialog dialog;
    private PermissionRequest media;
    private String[] perms;
    private boolean any; // one of the permissions is enough (precise or approximate location)
    private Runnable yes, no;

    WebAsks(Activity a) { this.a = a; }

    /** at: the section it's for. Once you allowed the camera or microphone there, it's not asked again until the app closes. */
    void media(PermissionRequest r, String at) {
        List<String> what = new ArrayList<>(), need = new ArrayList<>(), res = new ArrayList<>();
        for (String x : r.getResources()) {
            boolean cam = x.equals(PermissionRequest.RESOURCE_VIDEO_CAPTURE);
            if (!cam && !x.equals(PermissionRequest.RESOURCE_AUDIO_CAPTURE)) continue;
            res.add(x);
            what.add(cam ? "camera" : "microphone");
            need.add(cam ? Manifest.permission.CAMERA : Manifest.permission.RECORD_AUDIO);
        }
        if (res.isEmpty() || yes != null) { r.deny(); return; }
        String had = at + " " + what;
        if (allowed.contains(had) && need.stream().allMatch(p -> a.checkSelfPermission(p) == PackageManager.PERMISSION_GRANTED)) { r.grant(res.toArray(new String[0])); return; }
        media = r;
        ask("use the " + String.join(" and the ", what), need.toArray(new String[0]), false, () -> { allowed.add(had); r.grant(res.toArray(new String[0])); }, r::deny);
    }

    void location(String origin, GeolocationPermissions.Callback cb) {
        if (yes != null) { cb.invoke(origin, false, false); return; }
        ask("see where this phone is", new String[]{Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION}, true,
                () -> cb.invoke(origin, true, false), () -> cb.invoke(origin, false, false));
    }

    /** The page gave up asking. */
    void cancel(PermissionRequest r) {
        if (r != media) return;
        no = () -> { };
        if (dialog != null) dialog.dismiss();
        done(false);
    }

    private void ask(String what, String[] p, boolean anyOf, Runnable ok, Runnable refuse) {
        perms = p;
        any = anyOf;
        yes = ok;
        no = refuse;
        dialog = Ui.closable(new AlertDialog.Builder(a).setTitle("Let this page " + what + "?")
                .setMessage("A page of your hub asks for it. It's allowed until you close the app.")
                .setPositiveButton("Allow", (d, w) -> { if (granted()) done(true); else a.requestPermissions(perms, REQ); })
                .setNegativeButton("Don't allow", (d, w) -> done(false))
                .setOnCancelListener(d -> done(false)).show());
    }

    private boolean granted() {
        int n = 0;
        for (String p : perms) if (a.checkSelfPermission(p) == PackageManager.PERMISSION_GRANTED) n++;
        return any ? n > 0 : n == perms.length;
    }

    /** Android's own question was answered. */
    void result() {
        if (yes == null) return;
        boolean ok = granted();
        if (!ok) Toast.makeText(a, "Android doesn't allow it. You can change that in the app's App info, under Permissions.", Toast.LENGTH_LONG).show();
        done(ok);
    }

    private void done(boolean ok) {
        Runnable r = ok ? yes : no;
        yes = null;
        no = null;
        media = null;
        dialog = null;
        if (r != null) r.run();
    }
}
