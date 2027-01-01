package app.shelf.sync;

import android.app.AlertDialog;
import android.view.*;
import android.text.TextWatcher;
import android.text.Editable;
import android.text.TextUtils;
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
    private int gridPage;
    private int lastLayoutWidth;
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
            Toast.makeText(a,"No more available apps",Toast.LENGTH_SHORT).show();return;
        }
        LinearLayout panel=Ui.column(a);
        int padding=Ui.dp(a,12);panel.setPadding(padding,0,padding,0);
        EditText search=new EditText(a);search.setSingleLine(true);search.setHint("Search apps or tools");
        search.setTag("favorites-picker-search");panel.addView(search,new LinearLayout.LayoutParams(-1,-2));
        ListView choices=new ListView(a);choices.setTag("favorites-picker-list");
        int height=Math.min(Ui.dp(a,360),Math.max(Ui.dp(a,150),getResources().getDisplayMetrics().heightPixels/2));
        panel.addView(choices,new LinearLayout.LayoutParams(-1,height));
        ArrayList<Go.Target> shown=new ArrayList<>();
        Runnable update=()->{
            shown.clear();String query=search.getText().toString();
            ArrayList<String> labels=new ArrayList<>();
            for(Go.Target t:items)if(DrawerGroups.matches(t.name,t.key,DrawerGroups.group(t.key),query)){
                shown.add(t);labels.add(t.name+" · "+DrawerGroups.group(t.key).label);
            }
            choices.setAdapter(new ArrayAdapter<String>(a,android.R.layout.simple_list_item_1,labels));
        };
        search.addTextChangedListener(new TextWatcher(){public void beforeTextChanged(CharSequence t,int st,int c,int af){} public void onTextChanged(CharSequence t,int st,int before,int count){update.run();} public void afterTextChanged(Editable e){}});
        update.run();
        AlertDialog dialog=new AlertDialog.Builder(a).setTitle("Add a favorite").setView(panel).setNegativeButton("Cancel",null).create();
        choices.setOnItemClickListener((parent,view,i,id)->{
            if(i<0||i>=shown.size())return;
            String key=shown.get(i).key;
            if(find(available(),key)==null || DrawerGroups.favorite(a,key) || !DrawerGroups.toggle(a,key))MenuPins.unavailable(a);
            else gridPage=Integer.MAX_VALUE; // show the new shortcut after clamping
            dialog.dismiss();refresh();
        });
        dialog.show();
    }
    void chooseGrid(){
        LinearLayout panel=Ui.column(a);int pad=Ui.dp(a,12);panel.setPadding(pad,0,pad,0);
        LinearLayout presets=Ui.row(a);
        NumberPicker cols=new NumberPicker(a), rows=new NumberPicker(a);
        cols.setMinValue(1);cols.setMaxValue(6);cols.setValue(DrawerGroups.gridColumns(a));cols.setWrapSelectorWheel(false);cols.setContentDescription("Grid columns");cols.setTag("favorite-grid-columns");
        rows.setMinValue(1);rows.setMaxValue(8);rows.setValue(DrawerGroups.gridRows(a));rows.setWrapSelectorWheel(false);rows.setContentDescription("Grid rows");rows.setTag("favorite-grid-rows");
        for(int n:new int[]{3,4}){Button p=Ui.button(a,n+" × "+n,false);p.setOnClickListener(v->{cols.setValue(n);rows.setValue(n);});presets.addView(p,Ui.weight(a,2));}
        Ui.add(panel,presets,0);
        LinearLayout selectors=Ui.row(a),left=Ui.column(a),right=Ui.column(a);
        left.setGravity(Gravity.CENTER);right.setGravity(Gravity.CENTER);
        left.addView(Ui.text(a,"Columns",14,R.color.text,true));left.addView(cols);
        right.addView(Ui.text(a,"Rows per page",14,R.color.text,true));right.addView(rows);
        selectors.addView(left,Ui.weight(a,0));selectors.addView(right,Ui.weight(a,0));Ui.add(panel,selectors,8);
        Ui.add(panel,Ui.text(a,"More favorites go onto additional pages. Narrow screens keep shortcut touch targets large.",13,R.color.dim,false),6);
        new AlertDialog.Builder(a).setTitle("Favorites grid").setView(panel)
            .setPositiveButton("Save",(d,w)->{cols.clearFocus();rows.clearFocus();DrawerGroups.saveGrid(a,cols.getValue(),rows.getValue());gridPage=0;refresh();})
            .setNegativeButton("Cancel",null).show();
    }
    private int effectiveColumns(){
        int width=getWidth()>0?getWidth():getResources().getDisplayMetrics().widthPixels;
        return Math.min(DrawerGroups.gridColumns(a),Math.max(1,(width-Ui.dp(a,32))/Ui.dp(a,54)));
    }
    @Override protected void onSizeChanged(int w,int h,int oldw,int oldh){
        super.onSizeChanged(w,h,oldw,oldh);
        if(w>0&&w!=lastLayoutWidth){lastLayoutWidth=w;post(this::refresh);}
    }
    private void showGrid(List<String> keys,List<Go.Target> items){
        List<Go.Target> visible=new ArrayList<>();
        for(String key:keys){Go.Target t=find(items,key);if(t!=null)visible.add(t);}
        int columns=effectiveColumns(),rows=DrawerGroups.gridRows(a),capacity=columns*rows;
        int pages=Math.max(1,(visible.size()+capacity-1)/capacity);
        gridPage=Math.max(0,Math.min(gridPage,pages-1));
        LinearLayout grid=Ui.column(a);grid.setTag("favorites-shortcut-grid");
        int first=gridPage*capacity,end=Math.min(first+capacity,visible.size());
        for(int i=first;i<end;i+=columns){
            LinearLayout row=Ui.row(a);row.setGravity(Gravity.TOP);row.setTag("favorites-grid-row");
            for(int j=0;j<columns;j++){
                LinearLayout.LayoutParams lp=new LinearLayout.LayoutParams(0,Ui.dp(a,columns>=5?88:104),1);
                lp.setMargins(Ui.dp(a,2),Ui.dp(a,3),Ui.dp(a,2),Ui.dp(a,3));
                if(i+j>=end){row.addView(new Space(a),lp);continue;}
                Go.Target t=visible.get(i+j);String key=t.key;
                LinearLayout tile=Ui.column(a);tile.setGravity(Gravity.CENTER);tile.setPadding(Ui.dp(a,3),Ui.dp(a,6),Ui.dp(a,3),Ui.dp(a,6));
                tile.setBackground(Ui.rounded(a,R.color.panel,R.color.line,12));tile.setFocusable(true);tile.setClickable(true);
                tile.setTag("favorite-open-"+key);tile.setContentDescription(t.name);
                ImageView icon=new ImageView(a);icon.setImageResource(t.icon);
                if(!BrandIcons.isLogo(t.icon))icon.setColorFilter(a.getColor(R.color.accent));
                int size=Ui.dp(a,columns>=5?25:34);tile.addView(icon,new LinearLayout.LayoutParams(size,size));
                TextView name=Ui.text(a,t.name,columns>=5?11:13,R.color.text,true);name.setGravity(Gravity.CENTER);name.setMaxLines(2);name.setEllipsize(TextUtils.TruncateAt.END);
                LinearLayout.LayoutParams title=new LinearLayout.LayoutParams(-1,-2);title.topMargin=Ui.dp(a,5);tile.addView(name,title);
                tile.setOnClickListener(v->launch(key));tile.setOnLongClickListener(v->{editing=true;refresh();return true;});
                row.addView(tile,lp);
            }
            Ui.add(grid,row,0);
        }
        Ui.add(list,grid,8);
        if(pages>1){
            LinearLayout nav=Ui.row(a);Button prev=Ui.button(a,"Previous",false),next=Ui.button(a,"Next",false);
            prev.setContentDescription("Previous favorites page");next.setContentDescription("Next favorites page");
            prev.setEnabled(gridPage>0);next.setEnabled(gridPage+1<pages);
            prev.setOnClickListener(v->{gridPage--;refresh();});next.setOnClickListener(v->{gridPage++;refresh();});
            nav.addView(prev,Ui.weight(a,0));TextView page=Ui.text(a,(gridPage+1)+" / "+pages,14,R.color.dim,true);page.setGravity(Gravity.CENTER);
            nav.addView(page,Ui.weight(a,0));nav.addView(next,Ui.weight(a,0));Ui.add(list,nav,6);
        }
        int hidden=keys.size()-visible.size();
        if(hidden>0)Ui.add(list,Ui.text(a,hidden+" unavailable shortcut(s). Edit to review.",13,R.color.dim,false),8);
        if(visible.isEmpty())Ui.add(list,Ui.text(a,keys.isEmpty()?"Add apps or tap a star in the side menu. Favorites stay on this device.":"Your favorites are unavailable. Check sign-in or edit the list.",16,R.color.dim,false),14);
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
        bar.addView(Ui.text(a,"Favorites",24,R.color.text,true),new LinearLayout.LayoutParams(0,-2,1));
        Button grid=Ui.button(a,DrawerGroups.gridColumns(a)+" × "+DrawerGroups.gridRows(a),false);
        grid.setContentDescription("Change favorites grid");grid.setOnClickListener(v->chooseGrid());bar.addView(grid);
        if(!keys.isEmpty()){
            Button edit=Ui.button(a,editing?"Done":"Edit",false);
            edit.setOnClickListener(v->{editing=!editing;refresh();});
            bar.addView(edit);
        }
        Ui.add(list,bar,0);
        if(!editing)showGrid(keys,items);
        if(editing)for(int i=0;i<keys.size();i++){
            String key=keys.get(i);
            Go.Target t=find(items,key);
            if(t==null&&!editing)continue;
            String name=t==null?"Unavailable slot "+(i+1):t.name;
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
        if(keys.size()<DrawerGroups.MAX_FAVORITES){
            Button add=Ui.button(a,"Add a favorite",true);
            add.setOnClickListener(v->choose());
            Ui.add(list,add,16);
        }
        if(!BottomMenu.contains(BottomMenu.load(a),KEY)){
            Button bottom=Ui.button(a,"Show Favorites in bottom menu",false);
            bottom.setOnClickListener(v->a.addFavoritesBottomShortcut());
            Ui.add(list,bottom,10);
        }
        Button dashboard=Ui.button(a,a.base.isEmpty()?"Connect to RaidPilot":a.signedOut?"Sign in":"Open Dashboard",false);
        dashboard.setOnClickListener(v->{
            if(a.base.isEmpty())MenuPins.openLocal(a,"do:connect");
            else a.open("#/home",true);
        });
        Ui.add(list,dashboard,10);
    }
}
