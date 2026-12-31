package app.shelf.sync;

import android.annotation.SuppressLint;
import android.app.NotificationManager;
import android.content.Context;
import android.graphics.PixelFormat;
import android.graphics.Typeface;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.view.WindowManager;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * A one-time code in the middle of the screen, over the app that's open, with Copy and Dismiss.
 * Not over RaidPilot itself: its page has its own pop-up. A tap beside it or a swipe to a side sends it away too. The keyboard underneath stays as it is.
 */
@SuppressLint("StaticFieldLeak") // it holds the app's own context, and only while it's on the screen
final class CodePop {
    private CodePop() {}

    private static final long STAYS = 5 * 60_000;
    private static final Handler MAIN = new Handler(Looper.getMainLooper());
    private static final Runnable LATE = CodePop::close;
    static View shown;

    static boolean on(Context c) { return Codes.sp(c).getBoolean("pop", true); }

    /** Shows it from any thread. notice is the notification that goes away with it, or 0. */
    static void show(Context any, String code, String from, String text, boolean copied, int notice) {
        show(any,code,from,text,copied,notice,"",null);
    }

    static void show(Context any, String code, String from, String text, boolean copied, int notice, String source, Runnable ignore) {
        Context c = any.getApplicationContext();
        if (!on(c) || code.isEmpty() || App.inFront()) return;
        Ui.URGENT.execute(() -> {
            if (!ClipWatch.overlayAllowed(c) && !(ClipWatch.shizukuAllowed() && ClipWatch.grantOverlay(c))) return;
            MAIN.post(() -> { if (!App.inFront()) try { open(c, code, from, text, copied, notice, source, ignore); } catch (RuntimeException e) { Log.w(ClipService.TAG, "code pop-up: " + e); } });
        });
    }

    static void close() {
        MAIN.removeCallbacks(LATE);
        View v = shown;
        shown = null;
        if (v != null) try { v.getContext().getSystemService(WindowManager.class).removeViewImmediate(v); } catch (RuntimeException ignored) { }
    }

    /** What the pop-up looks like, and does; gone is called when it's to go away. */
    @SuppressLint("ClickableViewAccessibility") // the swipe has a button that does the same
    static View view(Context c, String code, String from, String text, boolean copied, Runnable copy, Runnable gone) {
        return view(c,code,from,text,copied,copy,gone,"",null);
    }

    static View view(Context c, String code, String from, String text, boolean copied, Runnable copy, Runnable gone, String source, Runnable ignore) {
        FrameLayout all = new FrameLayout(c);
        all.setBackgroundColor(0x99000000);
        long at = System.currentTimeMillis();
        all.setOnClickListener(v -> { if (System.currentTimeMillis() - at > 500) gone.run(); }); // a tap already on its way isn't meant for it
        LinearLayout card = Ui.card(c);
        card.setBackground(Ui.rounded(c, R.color.pane, R.color.accent, 18));
        card.setClickable(true);
        TextView head = Ui.text(c, "One-time code" + (from.isEmpty() ? "" : " from " + from), 14, R.color.accent, true);
        head.setGravity(Gravity.CENTER);
        TextView big = Ui.text(c, ClipService.spaced(code), 38, R.color.text, true);
        big.setGravity(Gravity.CENTER);
        big.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
        big.setMaxLines(1);
        big.setAutoSizeTextTypeUniformWithConfiguration(16, 38, 1, android.util.TypedValue.COMPLEX_UNIT_SP);
        card.addView(head, Ui.fill(c, 0));
        LinearLayout.LayoutParams size = Ui.fill(c, 10);
        size.height = Ui.dp(c, 56);
        card.addView(big, size);
        String more = (copied ? "Copied already" : "") + (copied && !text.isEmpty() ? " · " : "") + (text.length() > 120 ? text.substring(0, 119) + "…" : text);
        if (!more.isEmpty()) {
            TextView t = Ui.text(c, more, 13, R.color.dim, false);
            t.setGravity(Gravity.CENTER);
            card.addView(t, Ui.fill(c, 6));
        }
        LinearLayout row = Ui.row(c);
        Button no = Ui.button(c, "Dismiss", false), yes = Ui.button(c, copied ? "Copy again" : "Copy", true);
        no.setOnClickListener(v -> gone.run());
        yes.setOnClickListener(v -> { copy.run(); gone.run(); });
        row.addView(no, Ui.weight(c, 0));
        row.addView(yes, Ui.weight(c, 10));
        card.addView(row, Ui.fill(c, 16));
        if (ignore != null && !source.isEmpty()) {
            Button skip=Ui.button(c,"Ignore this source",false);
            skip.setContentDescription("Ignore future OTPs from "+source+" in this app");
            skip.setOnClickListener(v->{ ignore.run(); gone.run(); });
            card.addView(skip, Ui.fill(c,6));
            TextView detail=Ui.text(c,"Future OTPs only · "+source,13,R.color.dim,false);
            detail.setGravity(Gravity.CENTER);
            card.addView(detail,Ui.fill(c,2));
        }
        int side = Ui.dp(c, 24), most = Ui.dp(c, 400), wide = c.getResources().getDisplayMetrics().widthPixels - 2 * side;
        FrameLayout.LayoutParams mid = new FrameLayout.LayoutParams(Math.min(most, wide), FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.CENTER);
        all.addView(card, mid);
        float[] from0 = {0};
        card.setOnTouchListener((v, e) -> {
            float dx = e.getRawX() - from0[0];
            switch (e.getActionMasked()) {
                case MotionEvent.ACTION_DOWN: from0[0] = e.getRawX(); break;
                case MotionEvent.ACTION_MOVE: card.setTranslationX(dx); card.setAlpha(Math.max(0.2f, 1 - Math.abs(dx) / card.getWidth())); break;
                case MotionEvent.ACTION_UP:
                    if (Math.abs(dx) > card.getWidth() * 0.3f) { gone.run(); break; }
                    // falls through
                case MotionEvent.ACTION_CANCEL: card.animate().translationX(0).alpha(1).setDuration(150).start(); break;
                default:
            }
            return true;
        });
        return all;
    }

    private static void open(Context app, String code, String from, String text, boolean copied, int notice, String source, Runnable ignore) {
        close(); // only the newest
        Context c = new android.view.ContextThemeWrapper(app, R.style.AppTheme);
        View v = view(c, code, from, text, copied, () -> ClipService.setClip(app, code, true), () -> {
            if (notice != 0) app.getSystemService(NotificationManager.class).cancel(notice);
            close();
        }, source, ignore);
        WindowManager.LayoutParams p = new WindowManager.LayoutParams(WindowManager.LayoutParams.MATCH_PARENT, WindowManager.LayoutParams.MATCH_PARENT,
                WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY, WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE | WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN, PixelFormat.TRANSLUCENT);
        p.setTitle("RaidPilot code");
        c.getSystemService(WindowManager.class).addView(v, p);
        shown = v;
        MAIN.postDelayed(LATE, STAYS);
    }
}
