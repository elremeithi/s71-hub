package app.shelf.sync;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.os.Build;
import android.os.Bundle;
import android.os.PersistableBundle;
import android.os.SystemClock;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.WindowInsets;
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
    private Button angleButton, scienceButton;
    private LinearLayout sciencePanel;
    private String expression="", previous="", last="";
    private boolean degrees=true, science=false, completed=false;
    private boolean retainHistory=false;
    private JSONArray history=new JSONArray();

    @Override public void onCreate(Bundle state){
        super.onCreate(state);
        prefs=getSharedPreferences(PREFS,Context.MODE_PRIVATE);
        degrees=prefs.getBoolean("degrees",true);
        science=prefs.getBoolean("science",false);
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
        Ui.add(parent,r,4);
        return r;
    }
    private void cell(LinearLayout row,Button b){
        LinearLayout.LayoutParams lp=new LinearLayout.LayoutParams(0,Ui.dp(this,52),1);
        lp.setMargins(Ui.dp(this,3),0,Ui.dp(this,3),0);
        row.addView(b,lp);
    }
    private void keyRow(LinearLayout parent,String... labels){
        LinearLayout r=row(parent);
        for(String label:labels){
            Button b=Ui.button(this,label,label.equals("="));
            b.setMinWidth(0); b.setMinimumWidth(0); b.setPadding(0,0,0,0);
            b.setTextSize(labels.length==5?16:21);
            b.setContentDescription(keyDescription(label));
            b.setTag("calculator-key-"+label);
            b.setOnClickListener(v->key(label));
            cell(r,b);
        }
    }
    private static String keyDescription(String label){
        switch(label){
            case "+":return "Add";
            case "−":return "Subtract";
            case "×":return "Multiply";
            case "÷":return "Divide";
            case "=":return "Equals";
            case "AC":return "Clear";
            case "⌫":return "Delete last character";
            case "%":return "Percent (divide by 100)";
            case "(":return "Open parenthesis";
            case ")":return "Close parenthesis";
            case ".":return "Decimal point";
            case "±":return "Change sign";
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
    private void draw(){
        ScrollView scroll=new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(getColor(R.color.bg));
        LinearLayout root=Ui.column(this);
        root.setPadding(Ui.dp(this,8),Ui.dp(this,8),Ui.dp(this,8),Ui.dp(this,12));
        scroll.addView(root,new ScrollView.LayoutParams(-1,-2));
        if(Build.VERSION.SDK_INT>=30){
            getWindow().setDecorFitsSystemWindows(false);
            scroll.setOnApplyWindowInsetsListener((view,insets)->{
                android.graphics.Insets edge=insets.getInsets(WindowInsets.Type.systemBars()|WindowInsets.Type.displayCutout());
                view.setPadding(edge.left,edge.top,edge.right,edge.bottom);
                return WindowInsets.CONSUMED;
            });
        }else scroll.setFitsSystemWindows(true);
        LinearLayout head=row(root);
        Button back=small("‹","Back",this::finish);
        head.addView(back,new LinearLayout.LayoutParams(Ui.dp(this,48),Ui.dp(this,48)));
        TextView title=Ui.text(this,"Calculator",22,R.color.text,true);
        head.addView(title,new LinearLayout.LayoutParams(0,-2,1));
        Button historyButton=small("History","Calculation history",this::showHistory);
        head.addView(historyButton,new LinearLayout.LayoutParams(Ui.dp(this,76),Ui.dp(this,48)));
        Ui.add(root,Ui.text(this,"Offline • no sign-in or tracking",13,R.color.dim,false),4);
        LinearLayout screen=Ui.card(this);
        priorView=Ui.text(this,"",14,R.color.dim,false);
        priorView.setGravity(Gravity.END);
        priorView.setTag("calculator-previous");
        Ui.add(screen,priorView,0);
        expressionView=Ui.text(this,"",27,R.color.text,false);
        expressionView.setGravity(Gravity.END);
        expressionView.setTag("calculator-expression");
        expressionView.setMinHeight(Ui.dp(this,48));
        Ui.add(screen,expressionView,3);
        resultView=Ui.text(this,"",34,R.color.text,true);
        resultView.setGravity(Gravity.END);
        resultView.setTag("calculator-result");
        resultView.setMinHeight(Ui.dp(this,58));
        resultView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        Ui.add(screen,resultView,0);
        Ui.add(root,screen,12);
        LinearLayout options=row(root);
        angleButton=small("DEG","Angle unit",()->{
            degrees=!degrees;prefs.edit().putBoolean("degrees",degrees).apply(); update();
        });
        scienceButton=small("Scientific","Toggle scientific keypad",()->{
            science=!science;prefs.edit().putBoolean("science",science).apply();update();
        });
        cell(options,scienceButton);
        cell(options,angleButton);
        cell(options,small("Copy","Copy result to device clipboard",this::copyResult));
        cell(options,small("Paste","Paste local arithmetic expression",this::paste));
        sciencePanel=Ui.column(this);
        keyRow(sciencePanel,"sin","cos","tan","π","e");
        keyRow(sciencePanel,"asin","acos","atan","ln","log");
        keyRow(sciencePanel,"√","x²","xʸ","!","E");
        keyRow(sciencePanel,"abs","exp","Ans","(",")");
        Ui.add(root,sciencePanel,2);
        keyRow(root,"AC","(",")","⌫");
        keyRow(root,"7","8","9","÷");
        keyRow(root,"4","5","6","×");
        keyRow(root,"1","2","3","−");
        keyRow(root,"±","0",".","+");
        keyRow(root,"%","=");
        setContentView(scroll);
        scroll.requestApplyInsets();
        update();
    }

    private void key(String key){
        switch(key){
            case "AC":expression="";previous="";completed=false;break;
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
        if(sciencePanel==null)return;
        sciencePanel.setVisibility(science?View.VISIBLE:View.GONE);
        angleButton.setText(degrees?"DEG":"RAD");
        angleButton.setContentDescription(degrees?"Degrees, tap for radians":"Radians, tap for degrees");
        scienceButton.setText(science?"Basic":"Scientific");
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
    }
    private void clearHistory(){
        history=new JSONArray();
        prefs.edit().remove("history").apply();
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
            if(!checked)clearHistory();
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
                previous=input+" ="; expression=output; last=output; completed=true;
                AlertDialog old=(AlertDialog)panel.getTag(); if(old!=null)old.dismiss(); update();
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
