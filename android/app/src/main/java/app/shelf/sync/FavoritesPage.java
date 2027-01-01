package app.shelf.sync;

import android.app.AlertDialog;
import android.view.*;
import android.widget.*;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/** Device-only home. Share the drawer's ordered stars, never persist names or URLs. */
final class FavoritesPage extends ScrollView {
    static final String KEY="local:favorites";
    private final BrowseActivity a;
    private final LinearLayout list;
    private boolean editing;
    private float edgeX,edgeY;
    private boolean edge;

    FavoritesPage(BrowseActivity host) {
        super(host);
        a=host;
        setTag(KEY);
        setVisibility(GONE);
        list=Ui.column(a);
        int p=Ui.dp(a,16);
        list.setPadding(p,p,p,p);
        addView(list,new ScrollView.LayoutParams(-1,-2));
    }

    @Override public boolean dispatchTouchEvent(MotionEvent e) {
        int action=e.getActionMasked();
        if(action==MotionEvent.ACTION_DOWN){
            edgeX=e.getX();edgeY=e.getY();
            edge=e.getToolType(0)==MotionEvent.TOOL_TYPE_FINGER && edgeX<=Ui.dp(a,24);
        } else if(edge){
            float dx=e.getX()-edgeX,dy=Math.abs(e.getY()-edgeY);
            if(action==MotionEvent.ACTION_CANCEL || e.getPointerCount()!=1 || dx<0 || dy>Ui.dp(a,26))edge=false;
            else if(action==MotionEvent.ACTION_UP){
                edge=false;
                if(dx>=Ui.dp(a,60)&&dx>2*dy&&a.openFavoriteDrawer()){
                    MotionEvent cancel=MotionEvent.obtain(e);
                    cancel.setAction(MotionEvent.ACTION_CANCEL);
                    super.dispatchTouchEvent(cancel);
                    cancel.recycle();
                    return true;
                }
            }
        }
        return super.dispatchTouchEvent(e);
    }

    private List<Go.Target> available(){
        List<Go.Target> items=new ArrayList<>();
        for(Go.Target t:BottomMenu.available(a))
            if(DrawerGroups.stable(t.key)&&MenuPins.ready(a,t.key))items.add(t);
        return items;
    }
    private Go.Target find(List<Go.Target> items,String key){
        for(Go.Target t:items)if(LauncherShortcuts.same(t.key,key))return t;
        return null;
    }
    private void launch(String key){
        Go.Target t=find(available(),key);
        if(t==null){MenuPins.unavailable(a);refresh();return;}
        if("do:tv".equals(t.key))a.tv.pick();
        else if("do:qr-settings".equals(t.key))QrScanner.settings(a);
        else if("do:settings".equals(t.key))PhoneSync.show(a);
        else if(MenuPins.remote(t.key))a.openFavoriteRemote(t.key);
        else MenuPins.openLocal(a,t.key);
    }
    private void choose(){
        List<Go.Target> items=available();
        items.removeIf(t->DrawerGroups.favorite(a,t.key));
        if(items.isEmpty()){
            Toast.makeText(a,"No more available apps",Toast.LENGTH_SHORT).show();
            return;
        }
        String[] labels=new String[items.size()];
        for(int i=0;i<labels.length;i++){
            Go.Target t=items.get(i);
            labels[i]=t.name+" · "+DrawerGroups.group(t.key).label;
        }
        new AlertDialog.Builder(a).setTitle("Add a favorite").setItems(labels,(d,i)->{
            String key=items.get(i).key;
            if(find(available(),key)==null || DrawerGroups.favorite(a,key) || !DrawerGroups.toggle(a,key))
                MenuPins.unavailable(a);
            refresh();
        }).setNegativeButton("Cancel",null).show();
    }
    private void change(String key,int delta){
        List<String> keys=DrawerGroups.favorites(a);
        int i=keys.indexOf(key);
        if(i<0)return;
        if(delta==0)keys.remove(i);
        else if(i+delta>=0&&i+delta<keys.size())Collections.swap(keys,i,i+delta);
        DrawerGroups.save(a,keys);
        refresh();
    }
    private void action(LinearLayout row,String symbol,String desc,boolean enabled,Runnable run){
        Button b=Ui.button(a,symbol,false);
        b.setPadding(0,0,0,0);
        b.setContentDescription(desc);
        b.setEnabled(enabled);
        b.setAlpha(enabled?1f:.35f);
        b.setOnClickListener(v->run.run());
        row.addView(b,new LinearLayout.LayoutParams(Ui.dp(a,48),Ui.dp(a,48)));
    }
    boolean endEdit(){
        if(!editing)return false;
        editing=false;refresh();return true;
    }
    void refresh(){
        if(getVisibility()!=VISIBLE){editing=false;return;}
        List<String> keys=DrawerGroups.favorites(a);
        if(keys.isEmpty())editing=false;
        List<Go.Target> items=available();
        list.removeAllViews();
        LinearLayout bar=Ui.row(a);
        bar.addView(Ui.text(a,"My apps",24,R.color.text,true),new LinearLayout.LayoutParams(0,-2,1));
        if(!keys.isEmpty()){
            Button edit=Ui.button(a,editing?"Done":"Edit",false);
            edit.setOnClickListener(v->{editing=!editing;refresh();});
            bar.addView(edit);
        }
        Ui.add(list,bar,0);
        int visible=0;
        for(int i=0;i<keys.size();i++){
            String key=keys.get(i);
            Go.Target t=find(items,key);
            if(t==null&&!editing)continue;
            String name=t==null?"Unavailable slot "+(i+1):t.name;
            if(t!=null)visible++;
            LinearLayout card=Ui.row(a);
            card.setMinimumHeight(Ui.dp(a,68));
            card.setGravity(Gravity.CENTER_VERTICAL);
            card.setBackground(Ui.rounded(a,R.color.panel,R.color.line,14));
            int p=Ui.dp(a,10);
            card.setPadding(p,p,p,p);
            if(!editing){
                ImageView icon=new ImageView(a);
                icon.setImageResource(t.icon);
                if(!BrandIcons.isLogo(t.icon))icon.setColorFilter(a.getColor(R.color.accent));
                card.addView(icon,new LinearLayout.LayoutParams(Ui.dp(a,32),Ui.dp(a,32)));
                card.setTag("favorite-open-"+key);
                card.setOnClickListener(v->launch(key));
                card.setFocusable(true);
            }
            LinearLayout label=Ui.column(a);
            label.addView(Ui.text(a,name,17,R.color.text,true));
            if(!editing)label.addView(Ui.text(a,DrawerGroups.group(t.key).label,13,R.color.dim,false));
            card.addView(label,Ui.weight(a,editing?0:14));
            if(editing){
                action(card,"↑","Move up "+name,i>0,()->change(key,-1));
                action(card,"↓","Move down "+name,i<keys.size()-1,()->change(key,1));
                action(card,"×","Remove "+name,true,()->change(key,0));
            }else card.addView(Ui.text(a,"›",24,R.color.dim,false));
            Ui.add(list,card,10);
        }
        if(visible==0&&!editing)Ui.add(list,Ui.text(a,keys.isEmpty()?
            "Choose up to six apps, or tap a star in the side menu. Your favorites stay on this device.":
            "Your favorites are unavailable. Check your sign-in or edit the list.",16,R.color.dim,false),14);
        if(keys.size()<DrawerGroups.MAX_FAVORITES){
            Button add=Ui.button(a,"Add a favorite",true);
            add.setOnClickListener(v->choose());
            Ui.add(list,add,16);
        }
        Button dashboard=Ui.button(a,a.base.isEmpty()?"Connect to RaidPilot":a.signedOut?"Sign in":"Open Dashboard",false);
        dashboard.setOnClickListener(v->{
            if(a.base.isEmpty())MenuPins.openLocal(a,"do:connect");
            else a.open("#/home",true);
        });
        Ui.add(list,dashboard,10);
    }
}
