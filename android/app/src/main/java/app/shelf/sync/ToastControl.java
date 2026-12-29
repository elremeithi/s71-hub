package app.shelf.sync;

import android.content.Context;
import android.content.SharedPreferences;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.util.concurrent.TimeUnit;

final class ToastControl {
    private static final String USER = Integer.toString(android.os.Process.myUid() / 100000);

    private static String mode(String pkg) throws Exception {
        Process p = ClipWatch.newProcess(new String[]{"appops", "get", "--user", USER, pkg, "TOAST_WINDOW"});
        try {
            if (!((rikka.shizuku.ShizukuRemoteProcess) p).waitForTimeout(5, TimeUnit.SECONDS)
                    || p.exitValue() != 0) throw new IOException();
            try (BufferedReader in = new BufferedReader(new InputStreamReader(p.getInputStream()))) {
                StringBuilder b = new StringBuilder();
                String line;
                while ((line = in.readLine()) != null) b.append(line).append('\n');
                String result = NoticeRules.mode(b.toString());
                if (result == null) throw new IOException();
                return result;
            }
        } finally { p.destroy(); }
    }

    // Save before changing the device so even a process death leaves a way to undo it.
    static synchronized String change(Context c, String pkg, boolean restore) throws Exception {
        if (!pkg.matches("[a-zA-Z][a-zA-Z0-9_.]*") || pkg.equals(c.getPackageName()))
            return "Invalid app";
        c.getPackageManager().getApplicationInfo(pkg, 0);
        SharedPreferences p = NoticeFilter.prefs(c);
        String key = "toast:" + pkg;
        String before = mode(pkg);
        String target;
        if (restore) {
            target = p.getString(key, null);
            if (target == null) return "Already removed";
            if (!before.equals("ignore")) {
                p.edit().remove(key).apply();
                return "Android’s setting already changed. Left it untouched.";
            }
        } else {
            if (p.contains(key)) return "Already listed";
            if (!before.equals("allow") && !before.equals("default")) return "Android already restricts toasts for this app";
            if (!p.edit().putString(key, before).commit()) throw new IOException();
            target = "ignore";
        }
        if (ClipWatch.shell("appops", "set", "--user", USER, pkg, "TOAST_WINDOW", target) != 0)
            throw new IOException();
        String after = mode(pkg);
        if (!after.equals(target) && !(target.equals("default") && after.equals("allow"))) throw new IOException();
        if (restore) p.edit().remove(key).apply();
        return restore ? "Previous toast setting restored" : "Toast restriction set. Test it in the app.";
    }
}
