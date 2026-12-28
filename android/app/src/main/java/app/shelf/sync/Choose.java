package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.text.InputType;
import android.view.View;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.RadioButton;
import android.widget.RadioGroup;

import java.util.function.IntConsumer;

/** How often, and for how long: asked the same way for the hotspot and for WireGuard. In minutes. */
final class Choose {
    private Choose() { }

    static void often(Activity a, int is, IntConsumer chosen) {
        int at = Hotspot.EVERY.length;
        String[] s = new String[Hotspot.EVERY.length + 1];
        for (int i = 0; i < Hotspot.EVERY.length; i++) { s[i] = Hotspot.everySays(Hotspot.EVERY[i]); if (Hotspot.EVERY[i] == is) at = i; }
        s[s.length - 1] = at == s.length - 1 ? "Another time (" + Hotspot.time(is) + ")…" : "Another time…";
        Ui.closable(new AlertDialog.Builder(a).setTitle("How often to try").setSingleChoiceItems(s, at, (d, i) -> {
            d.dismiss();
            if (i < Hotspot.EVERY.length) { chosen.accept(Hotspot.EVERY[i]); } else own(a, is, chosen);
        }).setNegativeButton("Close", null).show());
    }

    private static void own(Activity a, int is, IntConsumer chosen) {
        boolean hours = is % 60 == 0;
        LinearLayout l = Ui.column(a);
        int p = Ui.dp(a, 20);
        l.setPadding(p, Ui.dp(a, 8), p, 0);
        EditText n = Ui.input(a, "Number", InputType.TYPE_CLASS_NUMBER);
        n.setText(String.valueOf(hours ? is / 60 : is));
        n.selectAll();
        l.addView(n);
        RadioGroup g = new RadioGroup(a);
        g.setOrientation(LinearLayout.HORIZONTAL);
        RadioButton m = new RadioButton(a), h = new RadioButton(a);
        m.setText("Minutes");
        h.setText("Hours");
        m.setId(View.generateViewId());
        h.setId(View.generateViewId());
        g.addView(m);
        g.addView(h);
        g.check(hours ? h.getId() : m.getId());
        Ui.add(l, g, 8);
        AlertDialog d = new AlertDialog.Builder(a).setTitle("Try every…").setView(l).setNegativeButton("Cancel", null).setPositiveButton("Save", null).create();
        Ui.closable(d);
        d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            int k = 0;
            try { k = Integer.parseInt(n.getText().toString().trim()); } catch (NumberFormatException ignored) { }
            long min = g.getCheckedRadioButtonId() == h.getId() ? k * 60L : k;
            if (min < 1 || min > Hotspot.LONGEST) { n.setError("From 1 minute to 24 hours"); return; }
            d.dismiss();
            chosen.accept((int) min);
        });
    }

    static void lasts(Activity a, int is, IntConsumer chosen) {
        int at = 0;
        String[] s = new String[Hotspot.LASTS.length];
        for (int i = 0; i < s.length; i++) { s[i] = Hotspot.lastsSays(Hotspot.LASTS[i]); if (Hotspot.LASTS[i] == is) at = i; }
        Ui.closable(new AlertDialog.Builder(a).setTitle("For how long").setSingleChoiceItems(s, at, (d, i) -> { d.dismiss(); chosen.accept(Hotspot.LASTS[i]); }).setNegativeButton("Close", null).show());
    }
}
