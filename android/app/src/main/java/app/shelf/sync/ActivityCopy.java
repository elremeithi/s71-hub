package app.shelf.sync;

import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.webkit.WebView;
import android.widget.Toast;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.UUID;
import org.json.JSONArray;
import org.json.JSONObject;

/** Clipboard write only, restricted to visible dashboard diagnostics. */
final class ActivityCopy {
    final String channel = "rp-copy-" + UUID.randomUUID();
    private static String script;

    static boolean allowed(String key, String hub, String url) {
        if (!HubUrl.inside(hub, url)) return false;
        String path = HubUrl.path(url);
        return ("hub".equals(key) && "/".equals(path)) ||
            (("app:raidpilot".equals(key) || "hub".equals(key)) && path.matches("/app/raidpilot/?"));
    }

    void attach(WebView view, String key, String hub, String url) {
        if (!allowed(key, hub, url)) return;
        if (script == null) {
            try (InputStream in = view.getContext().getAssets().open("dashboard-copy.js")) {
                script = new String(MalStudy.bytes(in, 32768), StandardCharsets.UTF_8);
            } catch (Exception e) { return; }
        }
        view.evaluateJavascript(script + "(" + JSONObject.quote(channel) + ");", null);
    }

    // Never trust DOM metadata or unrestricted prose, especially transfer paths and guard errors.
    static String format(String payload) throws Exception {
        if (payload == null || payload.length() > 4096) return "";
        JSONArray parts = new JSONArray(payload);
        if (parts.length() != 2) return "";
        String label = parts.getString(0);
        if (label.matches("(Container|VM|Other): .*")) {
            String name = label.substring(label.indexOf(':') + 2);
            if (!(name.equals("Unraid system") || name.matches("[a-zA-Z0-9_.+-]{1,48}")) ||
                name.matches("(?i).*(token|secret|passw|bearer|api[-_]?key|[a-z0-9]{24}).*"))
                label = label.substring(0,label.indexOf(':'));
        } else if (label.startsWith("Files are being read and rewritten")) {
            label = "Files are being read and rewritten";
        } else if (!label.matches("Parity check (paused|running|running \\(correcting\\))|Mover running|Large file transfer|File transfer|Array busy|Network transfer|Earlier: files were read and rewritten")) {
            return "";
        }
        ArrayList<String> lines = new ArrayList<>();
        for (String bit : parts.getString(1).split(" · ")) {
            String clean = bit.trim().replaceFirst("^Unraid's array driver: ", "");
            if (clean.matches("[0-9]{1,7}(% CPU| processes| errors)|[0-9.]+% done|active|Moving files between cache and array") ||
                clean.matches("(reading |writing |moving about )?[0-9.]+ [KMGTPE]?B/s(, mostly in memory \\(not the disks\\)| now| on average| in)?") ||
                clean.matches("[0-9.]+ [KMGTPE]?B in [0-9dhms ]+") ||
                clean.matches("(probably a library scan or another scheduled task|scanning libraries|transcoding video, or making previews and chapter images|converting video|checking or unpacking downloads|syncing or backing up files)( \\((jellyfin|ffmpeg|ffprobe|rsync|rclone|plex|emby)\\))?")) {
                lines.add(clean);
            }
        }
        return label + (lines.isEmpty() ? "" : "\n" + String.join(" · ", lines));
    }

    static boolean copy(Context context, String payload) {
        try {
            String text = format(payload);
            if (text.isEmpty()) return false;
            context.getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("Activity", text));
            Toast.makeText(context, "Activity copied", Toast.LENGTH_SHORT).show();
            return true;
        } catch (Exception e) { return false; }
    }
}
