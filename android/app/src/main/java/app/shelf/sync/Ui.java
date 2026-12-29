package app.shelf.sync;

import android.app.Activity;
import android.content.Context;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.content.res.ColorStateList;
import android.text.InputType;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import java.util.concurrent.ExecutorService;

/** Small helpers for building the screens in code, in the hub's colours. */
final class Ui {
    private Ui() {}

    static final ExecutorService IO = pool(6);
    static final ExecutorService FILES = pool(2);
    static final ExecutorService URGENT = pool(4);

    private static ExecutorService pool(int size) {
        java.util.concurrent.ThreadPoolExecutor p = new java.util.concurrent.ThreadPoolExecutor(
                size, size, 30, java.util.concurrent.TimeUnit.SECONDS,
                new java.util.concurrent.LinkedBlockingQueue<>());
        p.allowCoreThreadTimeOut(true);
        return p;
    }

    static int dp(Context c, float v) { return Math.round(TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v, c.getResources().getDisplayMetrics())); }

    static int color(Context c, int res) { return c.getColor(res); }

    static TextView text(Context c, CharSequence s, float sp, int colorRes, boolean bold) {
        TextView t = new TextView(c);
        t.setText(s);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color(c, colorRes));
        if (bold) t.setTypeface(Typeface.DEFAULT_BOLD);
        return t;
    }

    static GradientDrawable rounded(Context c, int fillRes, int strokeRes, float radiusDp) {
        GradientDrawable g = new GradientDrawable();
        g.setColor(color(c, fillRes));
        g.setCornerRadius(dp(c, radiusDp));
        if (strokeRes != 0) g.setStroke(dp(c, 1), color(c, strokeRes));
        return g;
    }

    static Button button(Context c, String label, boolean primary) {
        Button b = new Button(c);
        b.setText(label);
        b.setAllCaps(false);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15);
        b.setTypeface(Typeface.DEFAULT_BOLD);
        b.setTextColor(color(c, primary ? R.color.ink : R.color.text));
        GradientDrawable bg = rounded(c, primary ? R.color.accent : R.color.panel, primary ? 0 : R.color.line, 10);
        b.setBackground(new RippleDrawable(ColorStateList.valueOf(0x33000000), bg, null));
        b.setStateListAnimator(null);
        b.setMinHeight(dp(c, 48));
        b.setPadding(dp(c, 16), 0, dp(c, 16), 0);
        return b;
    }

    static EditText input(Context c, String hint, int type) {
        EditText e = new EditText(c);
        e.setHint(hint);
        e.setSingleLine(true);
        e.setInputType(type); // after setSingleLine, which would show a password as it's typed
        e.setTextColor(color(c, R.color.text));
        e.setHintTextColor(color(c, R.color.dim));
        e.setBackground(rounded(c, R.color.panel, R.color.line, 10));
        e.setPadding(dp(c, 14), dp(c, 12), dp(c, 14), dp(c, 12));
        e.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
        return e;
    }

    static EditText input(Context c, String hint) { return input(c, hint, InputType.TYPE_CLASS_TEXT); }

    static LinearLayout column(Context c) {
        LinearLayout l = new LinearLayout(c);
        l.setOrientation(LinearLayout.VERTICAL);
        return l;
    }

    static LinearLayout row(Context c) {
        LinearLayout l = new LinearLayout(c);
        l.setOrientation(LinearLayout.HORIZONTAL);
        l.setGravity(Gravity.CENTER_VERTICAL);
        return l;
    }

    static LinearLayout card(Context c) {
        LinearLayout l = column(c);
        l.setBackground(rounded(c, R.color.panel, R.color.line, 14));
        int p = dp(c, 16);
        l.setPadding(p, p, p, p);
        return l;
    }

    /**
     * A scrolling page with comfortable margins, which also stays readable on tablets. A screen
     * that draws itself again keeps its scroll view: Android tells only the first one how much of
     * it is under the title bar and the system bars (Android 15 and later draw apps behind those).
     */
    static LinearLayout page(Activity a) {
        ScrollView sv = a.findViewById(android.R.id.content) == null ? null : a.findViewById(android.R.id.content).findViewWithTag("page");
        boolean drawn = sv != null;
        if (drawn) { sv.removeAllViews(); sv.scrollTo(0, 0); } else sv = new ScrollView(a);
        sv.setTag("page");
        sv.setFitsSystemWindows(true);
        sv.setFillViewport(true);
        sv.setBackgroundColor(color(a, R.color.bg));
        LinearLayout outer = column(a);
        outer.setGravity(Gravity.CENTER_HORIZONTAL);
        LinearLayout content = column(a);
        int p = dp(a, 16);
        content.setPadding(p, dp(a, 8), p, dp(a, 32));
        outer.addView(content, new LinearLayout.LayoutParams(Math.min(a.getResources().getDisplayMetrics().widthPixels, dp(a, 640)), ViewGroup.LayoutParams.WRAP_CONTENT));
        sv.addView(outer);
        if (!drawn) a.setContentView(sv);
        return content;
    }

    static LinearLayout.LayoutParams fill(Context c, float topDp) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(c, topDp);
        return lp;
    }

    static LinearLayout.LayoutParams weight(Context c, float leftDp) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1);
        lp.leftMargin = dp(c, leftDp);
        return lp;
    }

    static void add(LinearLayout parent, View v, float topDp) { parent.addView(v, fill(parent.getContext(), topDp)); }

    /** Shows a dialog with an X at its top right, which does what Back does. */
    static android.app.AlertDialog closable(android.app.AlertDialog d) {
        if (!d.isShowing()) d.show();
        android.view.Window w = d.getWindow();
        android.widget.FrameLayout f = w == null ? null : w.findViewById(android.R.id.content);
        if (f == null || f.findViewWithTag("x") != null) return d;
        Context c = d.getContext();
        android.widget.ImageButton x = new android.widget.ImageButton(c);
        x.setTag("x");
        x.setContentDescription("Close");
        x.setImageResource(android.R.drawable.ic_menu_close_clear_cancel);
        android.content.res.TypedArray a = c.obtainStyledAttributes(new int[]{android.R.attr.textColorSecondary, android.R.attr.selectableItemBackgroundBorderless});
        x.setImageTintList(a.getColorStateList(0));
        x.setBackground(a.getDrawable(1));
        a.recycle();
        x.setOnClickListener(v -> d.cancel());
        f.addView(x, new android.widget.FrameLayout.LayoutParams(dp(c, 48), dp(c, 48), android.view.Gravity.TOP | android.view.Gravity.END));
        // a long title or message ends before it
        int id = c.getResources().getIdentifier("alertTitle", "id", "android");
        View t = id == 0 ? null : d.findViewById(id);
        if (t == null || t.getVisibility() != View.VISIBLE || !(t instanceof TextView) || ((TextView) t).length() == 0) t = d.findViewById(android.R.id.message);
        if (t != null) t.setPaddingRelative(t.getPaddingStart(), t.getPaddingTop(), Math.max(t.getPaddingEnd(), dp(c, 32)), t.getPaddingBottom());
        return d;
    }

    static String ago(long t) {
        if (t <= 0) return "never";
        long s = (System.currentTimeMillis() - t) / 1000;
        if (s < 60) return "just now";
        if (s < 3600) return (s / 60) + " min ago";
        if (s < 86400) return (s / 3600) + " h ago";
        return (s / 86400) + " d ago";
    }

    static String size(long n) {
        if (n < 1000) return n + " B";
        String[] u = {"kB", "MB", "GB", "TB"};
        double v = n;
        int i = -1;
        do { v /= 1000; i++; } while (v >= 1000 && i < u.length - 1);
        return (v < 10 ? String.format(java.util.Locale.ROOT, "%.1f", v) : String.valueOf(Math.round(v))) + " " + u[i];
    }
}
