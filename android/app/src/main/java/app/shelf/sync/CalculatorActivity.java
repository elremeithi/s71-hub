package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.res.Configuration;
import android.os.Build;
import android.os.Bundle;
import android.os.PersistableBundle;
import android.os.SystemClock;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.WindowInsets;
import android.text.TextUtils;
import android.util.TypedValue;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;
import org.json.JSONArray;
import org.json.JSONObject;

import java.math.BigDecimal;

/** Native, entirely local calculator. No WebView, accounts, permissions, telemetry or networking.
 * Explicit copies use the existing local clipboard marker so RaidPilot's instant sync skips them. */
public class CalculatorActivity extends Activity {
    private static final String PREFS="offline-calculator-v1";
    private static final int HISTORY_LIMIT=100;
    private SharedPreferences prefs;
    private TextView expressionView, resultView, priorView;
    private LinearLayout historyPanel;
    private int keyHeight;
    private String expression="", previous="", last="";
    // Preserve the legacy parser and angle preference for pasted expressions and saved history,
    // but expose only a basic keypad.
    private boolean degrees=true, completed=false;
    private boolean retainHistory=false;
    private JSONArray history=new JSONArray();

    @Override public void onCreate(Bundle state){
        super.onCreate(state);
        prefs=getSharedPreferences(PREFS,Context.MODE_PRIVATE);
        degrees=prefs.getBoolean("degrees",true);
        retainHistory=prefs.getBoolean("remember",false);
        if(retainHistory) try { history=new JSONArray(prefs.getString("history","[]")); }
        catch(Exception ignored) { history=new JSONArray(); }
        if(state!=null){
            expression=bounded(state.getString("expr",""));
            previous=bounded(state.getString("previous",""));
            last=bounded(state.getString("last",""));
            completed=state.getBoolean("completed");
        }
        draw();
    }

    @Override protected void onSaveInstanceState(Bundle state){
        state.putString("expr",expression);
        state.putString("previous",previous);
        state.putString("last",last);
        state.putBoolean("completed",completed);
        super.onSaveInstanceState(state);
    }

    private static String bounded(String s){
        return s==null||s.length()>CalculatorEngine.MAX_INPUT?"":s;
    }

    private Button small(String label,String desc,Runnable action){
        Button b=Ui.button(this,label,false);
        b.setTextSize(13);
        b.setMinWidth(0); b.setMinimumWidth(0);
        b.setPadding(Ui.dp(this,4),0,Ui.dp(this,4),0);
        b.setContentDescription(desc);
        b.setOnClickListener(v->action.run());
        return b;
    }
    private LinearLayout row(LinearLayout parent){
        LinearLayout r=Ui.row(this);
        Ui.add(parent,r,3);
        return r;
    }
    private void cell(LinearLayout row,Button b,int height){
        LinearLayout.LayoutParams lp=new LinearLayout.LayoutParams(0,Ui.dp(this,height),1);
        lp.setMargins(Ui.dp(this,2),0,Ui.dp(this,2),0);
        row.addView(b,lp);
    }
    private void keyRow(LinearLayout parent,String... labels){
        LinearLayout r=row(parent);
        for(String label:labels){
            Button b=Ui.button(this,label,label.equals("="));
            b.setMinWidth(0); b.setMinimumWidth(0); b.setPadding(0,0,0,0);
            int size=label.length()>1?23:27;
            b.setTextSize(size);
            b.setAutoSizeTextTypeUniformWithConfiguration(14,size,1,TypedValue.COMPLEX_UNIT_SP);
            b.setMaxLines(1);
            b.setContentDescription(keyDescription(label));
            b.setTag("calculator-key-"+label);
            b.setOnClickListener(v->key(label));
            cell(r,b,keyHeight);
        }
    }
    private static String keyDescription(String label){
        switch(label){
            case "+":return "Add";
            case "−":return "Subtract";
            case "×":return "Multiply";
            case "÷":return "Divide";
            case "=":return "Equals";
            case "AC":return "Clear all";
            case "⌫":return "Delete last character";
            case "%":return "Percent (divide by 100)";
            case "(":return "Open parenthesis";
            case ")":return "Close parenthesis";
            case ".":return "Decimal point";
            case "±":return "Change sign";
            case "00":return "Two zeros";
            case "000":return "Three zeros";
            case "π":return "Pi";
            case "e":return "Euler's number";
            case "x²":return "Square";
            case "xʸ":return "Power";
            case "√":return "Square root";
            case "!":return "Factorial";
            case "E":return "Scientific exponent";
            case "Ans":return "Last answer";
            default:return label;
        }
    }
    /** In the outer scrolling layout, history consumes the flexible space above the display.
     * Its first, unconstrained measurement is short so even 100 rows cannot push the keypad
     * beyond the viewport. On the second exact pass it grows into the available height. */
    private static final class HistoryViewport extends ScrollView {
        HistoryViewport(Context context){super(context);}
        @Override protected void onMeasure(int widthSpec,int heightSpec){
            if(View.MeasureSpec.getMode(heightSpec)==View.MeasureSpec.UNSPECIFIED)
                heightSpec=View.MeasureSpec.makeMeasureSpec(Ui.dp(getContext(),52),View.MeasureSpec.EXACTLY);
            super.onMeasure(widthSpec,heightSpec);
        }
    }

    private final class CalculatorViewport extends ScrollView {
        final boolean wide;
        LinearLayout keypad;
        CalculatorViewport(boolean wide){super(CalculatorActivity.this);this.wide=wide;}
        @Override protected void onMeasure(int widthSpec,int heightSpec){
            if(keypad!=null && View.MeasureSpec.getMode(heightSpec)!=View.MeasureSpec.UNSPECIFIED){
                int usable=View.MeasureSpec.getSize(heightSpec)-getPaddingTop()-getPaddingBottom();
                int dp=Math.max(0,Math.round(usable/getResources().getDisplayMetrics().density));
                // Measure the actual inset-safe viewport, not the nominal screen dimensions.
                // A compact viewport can scroll; normal phones retain bottom alignment.
                int h=wide?Math.max(48,Math.min(84,(dp-12)/4-4)):
                    Math.max(48,Math.min(84,Math.round(dp*.55f/6)-3));
                int px=Ui.dp(getContext(),h);
                for(int r=0;r<keypad.getChildCount();r++){
                    LinearLayout row=(LinearLayout)keypad.getChildAt(r);
                    for(int c=0;c<row.getChildCount();c++)
                        row.getChildAt(c).getLayoutParams().height=px;
                }
            }
            super.onMeasure(widthSpec,heightSpec);
        }
    }

    private TextView displayLine(String tag,int sp,int minHeight,int color,boolean bold){
        TextView line=Ui.text(this,"",sp,color,bold);
        line.setGravity(Gravity.END|Gravity.CENTER_VERTICAL);
        line.setTag(tag);
        line.setSingleLine(true);
        line.setIncludeFontPadding(false);
        line.setEllipsize(TextUtils.TruncateAt.START);
        line.setMinHeight(Ui.dp(this,minHeight));
        line.setAutoSizeTextTypeUniformWithConfiguration(12,sp,1,TypedValue.COMPLEX_UNIT_SP);
        return line;
    }

    private void draw(){
        Configuration config=getResources().getConfiguration();
        boolean wide=config.screenWidthDp>=600 && config.screenHeightDp>0 && config.screenWidthDp>config.screenHeightDp;
        int height=config.screenHeightDp>0?config.screenHeightDp:640;
        // Taller displays get substantially larger keys; compact windows remain scrollable.
        keyHeight=wide?Math.max(48,Math.min(84,(height-36)/4-4)):
            Math.max(48,Math.min(84,Math.round(height*.55f/6)-3));
        CalculatorViewport scroll=new CalculatorViewport(wide);
        scroll.setTag("calculator-layout");
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(getColor(R.color.bg));
        LinearLayout root=wide?Ui.row(this):Ui.column(this);
        root.setGravity(Gravity.BOTTOM);
        root.setPadding(Ui.dp(this,6),Ui.dp(this,6),Ui.dp(this,6),Ui.dp(this,4));
        scroll.addView(root,new ScrollView.LayoutParams(-1,-2));
        if(Build.VERSION.SDK_INT>=30){
            getWindow().setDecorFitsSystemWindows(false);
            scroll.setOnApplyWindowInsetsListener((view,insets)->{
                android.graphics.Insets edge=insets.getInsets(WindowInsets.Type.systemBars()|WindowInsets.Type.displayCutout());
                view.setPadding(edge.left,edge.top,edge.right,edge.bottom);
                return WindowInsets.CONSUMED;
            });
        }else scroll.setFitsSystemWindows(true);
        LinearLayout top=Ui.column(this);
        if(wide){
            LinearLayout.LayoutParams lp=new LinearLayout.LayoutParams(0,-1,2);
            lp.rightMargin=Ui.dp(this,6);
            root.addView(top,lp);
        }else root.addView(top,new LinearLayout.LayoutParams(-1,0,1));

        LinearLayout head=row(top);
        Button back=small("‹","Back",this::finish);
        head.addView(back,new LinearLayout.LayoutParams(Ui.dp(this,48),Ui.dp(this,48)));
        TextView title=Ui.text(this,"Calculator",22,R.color.text,true);
        title.setSingleLine(true);
        title.setEllipsize(TextUtils.TruncateAt.END);
        head.addView(title,new LinearLayout.LayoutParams(0,-2,1));
        Button historyButton=small("History","Calculation history",this::showHistory);
        head.addView(historyButton,new LinearLayout.LayoutParams(Ui.dp(this,76),Ui.dp(this,48)));

        HistoryViewport historyScroll=new HistoryViewport(this);
        historyScroll.setTag("calculator-history-scroll");
        historyScroll.setFillViewport(true);
        historyScroll.setMinimumHeight(Ui.dp(this,52));
        historyScroll.setVerticalScrollBarEnabled(true);
        historyPanel=Ui.column(this);
        historyPanel.setTag("calculator-history-panel");
        historyPanel.setPadding(Ui.dp(this,2),Ui.dp(this,4),Ui.dp(this,2),Ui.dp(this,4));
        historyScroll.addView(historyPanel,new ScrollView.LayoutParams(-1,-2));
        top.addView(historyScroll,new LinearLayout.LayoutParams(-1,0,1));

        LinearLayout screen=Ui.card(this);
        screen.setPadding(Ui.dp(this,10),Ui.dp(this,4),Ui.dp(this,10),Ui.dp(this,4));
        priorView=displayLine("calculator-previous",14,wide?18:22,R.color.dim,false);
        Ui.add(screen,priorView,0);
        expressionView=displayLine("calculator-expression",wide?27:29,wide?32:38,R.color.text,false);
        Ui.add(screen,expressionView,0);
        resultView=displayLine("calculator-result",wide?34:36,wide?42:48,R.color.text,true);
        resultView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        Ui.add(screen,resultView,0);
        Ui.add(top,screen,3);
        LinearLayout actions=row(top);
        cell(actions,small("Copy","Copy result to device clipboard",this::copyResult),48);
        cell(actions,small("Paste","Paste local arithmetic expression",this::paste),48);

        LinearLayout keypad=Ui.column(this);
        keypad.setTag("calculator-keypad");
        scroll.keypad=keypad;
        keypad.setGravity(Gravity.BOTTOM);
        if(wide){
            root.addView(keypad,new LinearLayout.LayoutParams(0,-1,3));
            // Four rows keep keys at least 48dp on ordinary landscape phones.
            keyRow(keypad,"7","8","9","%","(",")");
            keyRow(keypad,"4","5","6","±","AC","⌫");
            keyRow(keypad,"1","2","3","÷","×","−");
            keyRow(keypad,"0","00","000",".","+","=");
        }else{
            root.addView(keypad,new LinearLayout.LayoutParams(-1,-2));
            keyRow(keypad,"(",")","AC","⌫");
            keyRow(keypad,"7","8","9","÷");
            keyRow(keypad,"4","5","6","×");
            keyRow(keypad,"1","2","3","−");
            keyRow(keypad,"±","0",".","+");
            keyRow(keypad,"%","00","000","=");
        }
        setContentView(scroll);
        scroll.requestApplyInsets();
        refreshInlineHistory();
        update();
    }

    private void key(String key){
        switch(key){
            case "AC":expression="";previous="";completed=false;break;
            case "0":case "00":case "000":case "1":case "2":case "3":case "4":case "5":
            case "6":case "7":case "8":case "9":
                appendDigits(key);break;
            case "⌫":completed=false;if(!expression.isEmpty())expression=expression.substring(0,expression.length()-1);break;
            case "=":finishCalculation();return;
            case "±":
                if(expression.isEmpty())expression="-";
                else if(expression.startsWith("-(")&&expression.endsWith(")")) expression=expression.substring(2,expression.length()-1);
                else if(expression.length()<=CalculatorEngine.MAX_INPUT-3) expression="-("+expression+")";
                completed=false;break;
            case "Ans":if(!last.isEmpty())append("("+last+")",false);break;
            case "x²":append("^2",true);break;
            case "xʸ":append("^",true);break;
            case "√":append("sqrt(",false);break;
            case "sin":case "cos":case "tan":case "asin":case "acos":case "atan":
            case "ln":case "log":case "abs":case "exp":append(key+"(",false);break;
            case "+":case "−":case "×":case "÷":case "%":case "!":case "E":
                append(key,true);break;
            default:append(key,false);
        }
        update();
    }
    private static boolean integerStart(String s,int pos){
        return pos==0 || "+−-×÷*/^(E".indexOf(s.charAt(pos-1))>=0;
    }
    private void appendDigits(String digits){
        String base=completed?"":expression;
        int start=base.length();
        while(start>0 && base.charAt(start-1)>='0' && base.charAt(start-1)<='9')start--;
        // Never accumulate meaningless leading zeros on an integer operand, but preserve
        // fractional zeros. The multi-zero keys insert all digits atomically or none.
        if(integerStart(base,start)){
            boolean zeroRun=true;
            for(int i=start;i<base.length();i++)if(base.charAt(i)!='0'){zeroRun=false;break;}
            if(zeroRun){
                base=base.substring(0,start);
                if(digits.charAt(0)=='0')digits="0";
            }
        }
        if(base.length()+digits.length()>CalculatorEngine.MAX_INPUT){
            Toast.makeText(this,"Expression too long",Toast.LENGTH_SHORT).show();
            return;
        }
        if(completed)previous="";
        completed=false;
        expression=base+digits;
    }
    private void append(String text,boolean continuation){
        if(completed&&!continuation){expression="";previous="";}
        if(!continuation && expression.isEmpty() && text.equals(")"))return;
        completed=false;
        if(expression.length()+text.length()>CalculatorEngine.MAX_INPUT){
            Toast.makeText(this,"Expression too long",Toast.LENGTH_SHORT).show();
            return;
        }
        expression+=text;
    }
    private String balanced(String s){
        int open=0;
        for(int i=0;i<s.length();i++){
            if(s.charAt(i)=='(')open++;
            if(s.charAt(i)==')')open--;
            if(open<0)return s;
        }
        if(open>0 && s.length()+open<=CalculatorEngine.MAX_INPUT){
            StringBuilder b=new StringBuilder(s);
            while(open-->0)b.append(')');
            return b.toString();
        }
        return s;
    }
    private void update(){
        if(expressionView==null)return;
        priorView.setText(previous);
        expressionView.setText(expression.trim().isEmpty()?"0":expression);
        String result="";
        if(!expression.trim().isEmpty())try{
            result=CalculatorEngine.display(CalculatorEngine.evaluate(balanced(expression),degrees));
        }catch(CalculatorEngine.Problem ignored){}
        resultView.setText(result);
    }
    private void finishCalculation(){
        if(expression.trim().isEmpty()||completed)return;
        String input=balanced(expression);
        try{
            BigDecimal result=CalculatorEngine.evaluate(input,degrees);
            last=CalculatorEngine.display(result);
            previous=input+" =";
            expression=last;
            completed=true;
            record(input,last);
            update();
        }catch(CalculatorEngine.Problem ex){
            resultView.setText(ex.getMessage());
            resultView.announceForAccessibility(ex.getMessage());
        }
    }
    private void record(String input,String output){
        if(!retainHistory)return;
        JSONArray next=new JSONArray();
        try{
            next.put(new JSONObject().put("input",input).put("output",output).put("degrees",degrees));
            for(int i=0;i<Math.min(history.length(),HISTORY_LIMIT-1);i++)next.put(history.getJSONObject(i));
        }catch(Exception ignored){return;}
        history=next;
        prefs.edit().putString("history",history.toString()).apply();
        refreshInlineHistory();
    }
    private void clearHistory(){
        history=new JSONArray();
        prefs.edit().remove("history").apply();
        refreshInlineHistory();
    }
    private void refreshInlineHistory(){
        if(historyPanel==null)return;
        historyPanel.removeAllViews();
        TextView heading=Ui.text(this,"History",14,R.color.dim,true);
        Ui.add(historyPanel,heading,0);
        if(!retainHistory){
            Ui.add(historyPanel,Ui.text(this,"Not saved. Enable local history in History settings.",14,R.color.dim,false),4);
            return;
        }
        if(history.length()==0){
            Ui.add(historyPanel,Ui.text(this,"No saved calculations.",14,R.color.dim,false),4);
            return;
        }
        for(int i=0;i<Math.min(history.length(),HISTORY_LIMIT);i++){
            JSONObject h=history.optJSONObject(i);
            if(h==null)continue;
            String input=bounded(h.optString("input")),output=bounded(h.optString("output"));
            if(input.isEmpty()||output.isEmpty())continue;
            Button item=Ui.button(this,input+" = "+output,false);
            item.setGravity(Gravity.END|Gravity.CENTER_VERTICAL);
            item.setSingleLine(true);
            item.setEllipsize(TextUtils.TruncateAt.START);
            item.setContentDescription("Use result "+output+" from "+input);
            item.setOnClickListener(v->useHistory(input,output));
            Ui.add(historyPanel,item,3);
        }
    }
    private void useHistory(String input,String output){
        previous=input+" =";
        expression=output;
        last=output;
        completed=true;
        update();
    }
    private void showHistory(){
        LinearLayout panel=Ui.column(this);
        int margin=Ui.dp(this,16);
        panel.setPadding(margin,0,margin,margin);
        Ui.add(panel,Ui.text(this,"Only on this device. History is optional; turning it off clears it.",14,R.color.dim,false),6);
        android.widget.Switch store=new android.widget.Switch(this);
        store.setText("Remember history");
        store.setChecked(retainHistory);
        store.setOnCheckedChangeListener((b,checked)->{
            retainHistory=checked;prefs.edit().putBoolean("remember",checked).apply();
            if(!checked)clearHistory();else refreshInlineHistory();
            // Reopen after toggle to redraw the list without retaining references to old rows.
            AlertDialog old=(AlertDialog)panel.getTag();
            if(old!=null)old.dismiss();
            showHistory();
        });
        Ui.add(panel,store,8);
        if(history.length()==0)Ui.add(panel,Ui.text(this,"No saved calculations.",14,R.color.dim,false),8);
        for(int i=0;i<Math.min(history.length(),HISTORY_LIMIT);i++){
            JSONObject h=history.optJSONObject(i);
            if(h==null)continue;
            String input=bounded(h.optString("input")),output=bounded(h.optString("output"));
            if(input.isEmpty()||output.isEmpty())continue;
            Button item=Ui.button(this,input+" = "+output,false);
            item.setContentDescription("Use result "+output+" from "+input);
            item.setOnClickListener(v->{
                useHistory(input,output);
                AlertDialog old=(AlertDialog)panel.getTag(); if(old!=null)old.dismiss();
            });
            Ui.add(panel,item,5);
        }
        ScrollView sc=new ScrollView(this);
        sc.addView(panel);
        AlertDialog dialog=new AlertDialog.Builder(this).setTitle("Calculation history")
            .setView(sc).setNegativeButton("Close",null)
            .setNeutralButton("Clear history",(d,w)->clearHistory()).create();
        panel.setTag(dialog);
        dialog.show();
    }
    private void copyResult(){
        if(expression.trim().isEmpty())return;
        String result;
        try {result=CalculatorEngine.display(CalculatorEngine.evaluate(balanced(expression),degrees));}
        catch(CalculatorEngine.Problem bad){Toast.makeText(this,bad.getMessage(),Toast.LENGTH_SHORT).show();return;}
        ClipData clip=ClipData.newPlainText("Calculator result",result);
        PersistableBundle privacy=new PersistableBundle();
        privacy.putBoolean("android.content.extra.IS_SENSITIVE",true);
        privacy.putBoolean(QrScanner.LOCAL_CLIP,true);
        clip.getDescription().setExtras(privacy);
        try{
            ClipWatch.appliedAt=SystemClock.elapsedRealtime();
            getSystemService(ClipboardManager.class).setPrimaryClip(clip);
            Toast.makeText(this,"Copied locally",Toast.LENGTH_SHORT).show();
        }catch(RuntimeException ignored){Toast.makeText(this,"Clipboard unavailable",Toast.LENGTH_SHORT).show();}
    }
    private void paste(){
        try{
            ClipData clip=getSystemService(ClipboardManager.class).getPrimaryClip();
            if(clip==null||clip.getItemCount()!=1)return;
            CharSequence chars=clip.getItemAt(0).getText();
            if(chars==null)return;
            // Do not coerce URI/Intent, call providers, launch links or read long data.
            if(chars.length()>CalculatorEngine.MAX_INPUT)throw new CalculatorEngine.Problem("Expression too long");
            String input=chars.toString().trim();
            CalculatorEngine.evaluate(balanced(input),degrees);
            previous="";expression=input;completed=false; update();
        }catch(RuntimeException e){Toast.makeText(this,"Clipboard is not a valid calculation",Toast.LENGTH_SHORT).show();}
    }
    @Override public boolean onKeyDown(int keyCode,KeyEvent event){
        if(event.isCtrlPressed()||event.isAltPressed()||event.isMetaPressed())return super.onKeyDown(keyCode,event);
        if(keyCode==KeyEvent.KEYCODE_ENTER || keyCode==KeyEvent.KEYCODE_NUMPAD_ENTER){key("=");return true;}
        if(keyCode==KeyEvent.KEYCODE_DEL){key("⌫");return true;}
        if(keyCode==KeyEvent.KEYCODE_ESCAPE){key("AC");return true;}
        int u=event.getUnicodeChar();
        if(u>0 && "0123456789.+-*/%^!()E=".indexOf(u)>=0){
            String k=Character.toString((char)u);
            if(k.equals("*"))k="×";if(k.equals("/"))k="÷";if(k.equals("-"))k="−";
            if(k.equals("^"))k="xʸ";
            key(k);return true;
        }
        return super.onKeyDown(keyCode,event);
    }
}
