package app.shelf.sync;
import android.content.*;
import android.database.*;
import android.database.sqlite.*;
import android.os.*;
import java.util.*;

final class BatteryBook extends SQLiteOpenHelper {
    static final int NA=Integer.MIN_VALUE, MAX=12000;
    static final String COLS="device,utc_ms,percent,source,current_ua,charge_uah,mv,temp_dc,interactive,cycles";
    static SharedPreferences prefs(Context c){return c.getSharedPreferences("battery_local",0);}
    static String device(Context c){
        SharedPreferences p=prefs(c);
        synchronized(BatteryBook.class){
            if(!p.contains("device")) p.edit().putString("device",UUID.randomUUID().toString()).apply();
            return p.getString("device","");
        }
    }
    BatteryBook(Context c){super(c,"battery_local.db",null,1);}
    public void onCreate(SQLiteDatabase d){
        d.execSQL("CREATE TABLE samples(device TEXT,utc_ms INTEGER,percent INTEGER,source INTEGER,current_ua INTEGER,charge_uah INTEGER,mv INTEGER,temp_dc INTEGER,interactive INTEGER,cycles INTEGER,PRIMARY KEY(device,utc_ms))");
    }
    public void onUpgrade(SQLiteDatabase d,int a,int b){throw new IllegalStateException();}
    static class Point {
        final String id;
        final long t;
        final int level,plug,ua,q,mv,temp,screen,cycles;
        Point(String id,long t,int level,int plug,int ua,int q,int mv,int temp,int screen,int cycles){
            this.id=id;this.t=t;this.level=level;this.plug=plug;this.ua=ua;this.q=q;
            this.mv=mv;this.temp=temp;this.screen=screen;this.cycles=cycles;
        }
        public String toString(){return id+","+t+","+level+","+plug+","+ua+","+q+","+mv+","+temp+","+screen+","+cycles;}
        static Point parse(String line){
            String[] v=line.split(",",-1);
            if(v.length!=10||!UUID.fromString(v[0]).toString().equals(v[0]))throw new IllegalArgumentException();
            int[] n=new int[8];
            for(int i=0;i<8;i++) n[i]=Integer.parseInt(v[i+2]);
            Point p=new Point(v[0],Long.parseLong(v[1]),n[0],n[1],n[2],n[3],n[4],n[5],n[6],n[7]);
            if(!p.toString().equals(line)||!p.valid())throw new IllegalArgumentException();
            return p;
        }
        boolean valid(){
            return t>=946684800000L && t<=System.currentTimeMillis()+86400000L && level>=0&&level<=100 &&
                (plug==0||plug==1||plug==2||plug==4||plug==8)&&range(ua,-30000000,30000000)&&
                range(q,1,50000000)&&range(mv,1000,20000)&&range(temp,-500,1200)&&(screen==0||screen==1)&&range(cycles,0,100000);
        }
        static boolean range(int x,int lo,int hi){return x==NA||x>=lo&&x<=hi;}
        String source(){return switch(plug){case 1->"AC";case 2->"USB";case 4->"Wireless";case 8->"Dock";default->"Battery";};}
        String now(){
            return level+"%  ·  "+source()+"\n"+(ua==NA?"Current unavailable":fmt(ua/1000.)+" mA")+
                (mv==NA?"":"  ·  "+mv+" mV"+(ua==NA?"":"  ·  "+fmt(ua*1e-9*mv)+" W"))+
                (temp==NA?"":"\n"+fmt(temp/10.)+" °C")+(cycles==NA?"":"  ·  "+cycles+" cycles");
        }
    }
    static String fmt(double x){return String.format(Locale.US,"%.1f",x);}
    static int safe(int x,int lo,int hi){return Point.range(x,lo,hi)?x:NA;}
    static int property(BatteryManager b,int key){
        try{return b.getIntProperty(key);}catch(RuntimeException e){return NA;}
    }
    static Point read(Context c,Intent i){
        if(i==null)i=c.registerReceiver(null,new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
        int pct=PowerAutomation.percent(i);
        if(pct<0)return null;
        BatteryManager b=c.getSystemService(BatteryManager.class);
        Point p=new Point(device(c),System.currentTimeMillis(),pct,i.getIntExtra(BatteryManager.EXTRA_PLUGGED,-1),
            safe(property(b,BatteryManager.BATTERY_PROPERTY_CURRENT_NOW),-30000000,30000000),
            safe(property(b,BatteryManager.BATTERY_PROPERTY_CHARGE_COUNTER),1,50000000),
            safe(i.getIntExtra(BatteryManager.EXTRA_VOLTAGE,NA),1000,20000),
            safe(i.getIntExtra(BatteryManager.EXTRA_TEMPERATURE,NA),-500,1200),
            c.getSystemService(PowerManager.class).isInteractive()?1:0,
            Build.VERSION.SDK_INT>=34?safe(i.getIntExtra(BatteryManager.EXTRA_CYCLE_COUNT,NA),0,100000):NA);
        return p.valid()?p:null;
    }
    static void insert(SQLiteDatabase d,Point p){
        d.execSQL("INSERT INTO samples VALUES(?,?,?,?,?,?,?,?,?,?)",new Object[]{p.id,p.t,p.level,p.plug,p.ua,p.q,p.mv,p.temp,p.screen,p.cycles});
    }
    // Keep display validation separate from import, conflict checks and export.
    // Cursor.getInt would turn missing or non-numeric percentages into false zeroes.
    List<Point> displayRows(){return rows(true);}
    List<Point> rows(){return rows(false);}
    private List<Point> rows(boolean display){
        List<Point> r=new ArrayList<>();
        try(Cursor c=getReadableDatabase().rawQuery("SELECT "+COLS+" FROM samples ORDER BY device,utc_ms",null)){
            while(c.moveToNext()){
                if(display&&(c.getType(0)!=Cursor.FIELD_TYPE_STRING||c.getString(0).length()<8||
                    c.getType(1)!=Cursor.FIELD_TYPE_INTEGER||c.getType(2)!=Cursor.FIELD_TYPE_INTEGER||
                    c.getLong(2)<0||c.getLong(2)>100))continue;
                Point p=new Point(c.getString(0),c.getLong(1),c.getInt(2),c.getInt(3),c.getInt(4),c.getInt(5),c.getInt(6),c.getInt(7),c.getInt(8),c.getInt(9));
                if(!display||p.valid())r.add(p);
            }
        }
        return r;
    }
    static boolean contiguous(Point a,Point b){
        return a!=null&&a.id.equals(b.id)&&a.plug==b.plug&&b.t>a.t&&b.t-a.t<=1200000&&Math.abs(a.level-b.level)<=10;
    }
    static class Stats {
        int samples,temps,watts,min=NA,max=NA,count,integrals;
        double u,peak,w,peakW,temp,capacity,integral,on,off;
        long duration;
        String history="";
        Stats(List<Point> rows){
            Point prev=null,start=null;
            double mah=0;
            boolean good=true;
            for(int i=0;i<=rows.size();i++){
                Point p=i==rows.size()?null:rows.get(i);
                if(p==null||!contiguous(prev,p)){
                    if(prev!=null&&prev.t>start.t){
                        int delta=prev.level-start.level;
                        history=new java.util.Date(start.t)+"  ·  "+start.source()+"  "+start.level+" → "+prev.level+"%\n"+history.substring(0,Math.min(650,history.length()));
                        if(delta>=20&&start.plug!=0){
                            double cap=(prev.q*1.-start.q)/10/delta;
                            if(start.q!=NA&&prev.q!=NA&&cap>=300&&cap<=50000){capacity+=cap; count++;}
                            double alt=mah*100/delta;
                            if(good&&alt>=300&&alt<=50000){integral+=alt;integrals++;}
                        }
                    }
                    if(p==null)break;
                    start=p; mah=0;good=true;
                }else{
                    long dt=p.t-prev.t;
                    if(prev.ua==NA||p.ua==NA||dt>300000)good=false;
                    else mah+=(prev.ua+p.ua)*.5*dt/3.6e9;
                    if(prev.screen==p.screen&&prev.plug==0&&prev.q!=NA&&p.q!=NA&&prev.q>p.q){
                        double loss=(prev.q-p.q)/1000.;
                        if(p.screen==1)on+=loss;else off+=loss;
                    }
                }
                if(p.temp!=NA){
                    min=temps==0?p.temp:Math.min(min,p.temp);max=Math.max(max,p.temp);temp+=p.temp;temps++;
                }
                prev=p;
            }
            if(start==null||prev==null)return;
            for(int i=rows.size()-1;i>=0;i--){
                Point p=rows.get(i);
                if(p.ua!=NA){
                    samples++;u+=p.ua;peak=Math.max(peak,Math.abs(p.ua));
                    if(p.mv!=NA){watts++;w+=p.ua*1e-9*p.mv;peakW=Math.max(peakW,Math.abs(p.ua*1e-9*p.mv));}
                }
                if(p==start)break;
            }
            duration=prev.t-start.t;
            int change=prev.level-start.level;
            if(duration>=300000&&Math.abs(change)>=2)
                forecast="Estimated "+(change>0?"to full":"remaining")+"  "+fmt(duration/3600000.*(change>0?100-prev.level:prev.level)/Math.abs(change))+" h";
        }
        String forecast="Forecast unavailable";
        static String estimate(double total,int n){
            return n==0?"unavailable":fmt(total/n)+" mAh · "+n+" sessions · "+(n<3?"low":"moderate")+" confidence";
        }
        String report(int rated){
            return forecast+"\nLatest session mean / absolute peak\n"+(samples==0?"Current unavailable":fmt(u/samples/1000)+" / "+fmt(peak/1000)+" mA")+
                (watts==0?"":"   "+fmt(w/watts)+" / "+fmt(peakW)+" W")+
                (temps==0?"":"\nTemperature min / mean / max   "+fmt(min/10.)+" / "+fmt(temp/temps/10)+" / "+fmt(max/10.)+" °C")+
                "\nEstimated screen on / off drain   "+(on+off==0?"unavailable":fmt(on)+" / "+fmt(off)+" mAh")+
                "\n\nCapacity estimates · charge spans ≥20%\nCharge counter   "+estimate(capacity,count)+
                "\nIntegrated current   "+estimate(integral,integrals)+
                (rated>0&&count>0?"\nEstimated wear vs "+rated+" mAh   "+fmt(Math.max(0,100-capacity/count*100/rated))+"%":"");
        }
    }
}
