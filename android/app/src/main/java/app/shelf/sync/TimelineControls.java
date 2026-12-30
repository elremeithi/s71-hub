package app.shelf.sync;

import android.app.Activity;
import android.content.SharedPreferences;
import android.widget.*;
import java.time.ZoneId;
import java.util.TreeSet;
import java.util.function.BooleanSupplier;

/** Phone-local controls shared by the Timeline page and permission setup. No WebView bridge. */
final class TimelineControls {
    private static final String[] DAYS={"Mon","Tue","Wed","Thu","Fri","Sat","Sun"};

    static void enable(Activity a) {
        boolean navigation = Detail.navigation(a);
        TimelineService.sp(a).edit().putBoolean("denseNavigation",navigation).putBoolean("on", true).putBoolean("paused",false)
                .putLong("since",System.currentTimeMillis()).apply();
    }

    private static Button action(Activity a,String label,boolean chosen,BooleanSupplier allowed,Runnable run) {
        Button b=Ui.button(a,label,chosen);
        b.setSelected(chosen);
        b.setPadding(Ui.dp(a,4),0,Ui.dp(a,4),0);
        b.setOnClickListener(v->{ if (allowed.getAsBoolean()) run.run(); });
        return b;
    }

    static LinearLayout card(Activity a,Runnable start,Runnable refresh,BooleanSupplier allowed) {
        SharedPreferences p=TimelineService.sp(a);
        boolean on=TimelineService.on(a), scheduled=p.getBoolean("scheduled",false), paused=p.getBoolean("paused",false);
        int now=Detail.level(a);
        LinearLayout card=Ui.card(a);
        int pad=Ui.dp(a,8);
        card.setPadding(pad,pad,pad,pad);
        card.addView(Ui.text(a,"Recording on this phone · "+(!on?"Off":paused?"Paused":scheduled?"Scheduled":"Always on"),16,R.color.text,true));
        if (!on) Ui.add(card,Ui.text(a,"Records even when locked and syncs to your hub.",13,R.color.dim,false),2);
        LinearLayout modes=Ui.row(a);
        modes.addView(action(a,"Always on",on&&!scheduled,allowed,()->{
            p.edit().putBoolean("scheduled",false).apply();
            start.run();
        }),Ui.weight(a,0));
        modes.addView(action(a,"Schedule",on&&scheduled,allowed,()->{
            card.removeAllViews();
            editor(a,card,p,start,refresh,allowed);
        }),Ui.weight(a,6));
        Ui.add(card,modes,4);
        Ui.add(card,Ui.text(a,"Tracking frequency"+(on?"":" · "+Detail.NAMES[now]+" saved"),14,R.color.text,true),4);
        int columns=a.getResources().getConfiguration().fontScale>1.2f ||
                a.getResources().getConfiguration().screenWidthDp<310 ? 2 : 4;
        for (int first=0;first<4;first+=columns) {
            LinearLayout row=Ui.row(a);
            for (int i=first;i<first+columns;i++) {
                int level=i;
                Button b=action(a,Detail.NAMES[i],on?level==now:level==Detail.OFF,allowed,()->{
                    Detail.set(a,level);
                    refresh.run();
                });
                b.setContentDescription("Tracking frequency "+Detail.NAMES[i]);
                row.addView(b,Ui.weight(a,i==first?0:4));
            }
            Ui.add(card,row,4);
        }
        if (on && a instanceof BrowseActivity) {
            TextView status=Ui.text(a,"",14,R.color.text,false);
            Runnable update=new Runnable() {
                @Override public void run() {
                    if (!status.isAttachedToWindow() || status.getWindowVisibility()!=android.view.View.VISIBLE) return;
                    String blocked=TimelineBoundary.blocked(a,System.currentTimeMillis());
                    status.setText(blocked==null?TimelineService.state:blocked);
                    status.postDelayed(this,5000);
                }
            };
            status.post(update);
            Ui.add(card,status,4);
        }
        if (scheduled) {
            StringBuilder days=new StringBuilder();
            for (int i=0;i<7;i++) if ((p.getInt("days",127)&(1<<i))!=0) days.append(DAYS[i]).append(" ");
            Ui.add(card,Ui.text(a,days+"· "+p.getString("zone","")+" · "+p.getString("ranges",""),14,R.color.dim,false),6);
        }
        if (on) {
            Ui.add(card,action(a,paused?"Resume":"Pause",false,allowed,()->{
                if (paused) {start.run();return;}
                p.edit().putBoolean("paused",true).apply();
                TimelineService.sync(a);
                refresh.run();
            }),6);
        }
        Ui.add(card,Ui.text(a,Detail.says(now),14,R.color.text,false),6);
        Ui.add(card,Ui.text(a,"Choose Always on or Use schedule to record even when locked. Points sync to your hub. Off stops new points and keeps saved hours. Older points may still sync. Vela imports are separate.",13,R.color.dim,false),6);
        Ui.add(card,Ui.text(a,"Pause lasts until you resume. Android can delay scheduled starts. Global power saving only changes sampling.",13,R.color.dim,false),6);
        return card;
    }

    private static void editor(Activity a,LinearLayout form,SharedPreferences p,Runnable start,Runnable refresh,BooleanSupplier allowed) {
        if (TimelineService.on(a)) {
            Ui.add(form,action(a,"Off",false,allowed,()->{
                Detail.set(a,Detail.OFF);
                refresh.run();
            }),0);
        }
        form.addView(Ui.text(a,"Start days · a range can continue past midnight",15,R.color.text,false));
        CheckBox[] boxes=new CheckBox[7];
        LinearLayout row=null;
        for (int i=0;i<7;i++) {
            if (i%3==0) {row=Ui.row(a); Ui.add(form,row,0); }
            CheckBox box=boxes[i]=new CheckBox(a);
            box.setText(DAYS[i]);
            box.setTextColor(a.getColor(R.color.text));
            box.setChecked((p.getInt("days",127)&(1<<i))!=0);
            box.setMinHeight(Ui.dp(a,48));
            row.addView(box,Ui.weight(a,0));
        }
        Ui.add(form,Ui.text(a,"24-hour ranges, e.g. 08:00-12:00, 22:00-06:00",14,R.color.dim,false),8);
        EditText ranges=new EditText(a);
        ranges.setContentDescription("Recording hours");
        ranges.setText(p.getString("ranges","08:00-18:00"));
        ranges.setTextColor(a.getColor(R.color.text));
        form.addView(ranges);
        Ui.add(form,Ui.text(a,"Time zone · stays fixed when you travel",14,R.color.dim,false),8);
        AutoCompleteTextView zone=new AutoCompleteTextView(a);
        zone.setContentDescription("Time zone");
        zone.setAdapter(new ArrayAdapter<>(a,android.R.layout.simple_dropdown_item_1line,
                new TreeSet<>(ZoneId.getAvailableZoneIds()).toArray(new String[0])));
        zone.setText(p.getString("zone",ZoneId.systemDefault().getId()),false);
        zone.setTextColor(a.getColor(R.color.text));
        form.addView(zone);
        Ui.add(form,action(a,"Use schedule",true,allowed,()->{
            int mask=0;
            for (int i=0;i<7;i++) if (boxes[i].isChecked()) mask|=1<<i;
            String id=zone.getText().toString().trim(), hours=ranges.getText().toString().trim();
            try { new TimelineHours(id,mask,hours); }
            catch (RuntimeException invalid) {
                Toast.makeText(a,"Select a day, valid time zone and distinct start and end times (HH:mm-HH:mm)",Toast.LENGTH_LONG).show();
                return;
            }
            p.edit().putInt("days",mask).putString("zone",id).putString("ranges",hours).putBoolean("scheduled",true).apply();
            start.run();
        }),6);
        Ui.add(form,action(a,"Cancel",false,allowed,refresh),4);
    }
}
