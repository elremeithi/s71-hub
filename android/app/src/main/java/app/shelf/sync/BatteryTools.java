package app.shelf.sync;
import java.io.*;
import java.util.*;
import java.util.concurrent.*;
import android.content.pm.PackageManager;

final class BatteryTools {
    static final String NONE="Unavailable · grant Shizuku or check device support";
    static class Usage {
        double mah=-1;
        long foreground=-1,partial=-1,wakes=-1;
        String display(){
            return (mah<0?"":BatteryBook.fmt(mah)+" mAh est.  ")+(foreground<0?"":foreground/1000+" s foreground  ")+
                (partial<0?"":partial+" partial locks  ")+(wakes<0?"":wakes+" wakeups");
        }
    }
    static long value(String v){
        long n=Long.parseLong(v);
        if(n<0||n>10000000000L)throw new NumberFormatException();
        return n;
    }
    static Map<Integer,Usage> parse(InputStream stream)throws IOException{
        Map<Integer,Usage> byUid=new TreeMap<>();
        byte[] data=BatteryTransfer.bounded(stream,4*1024*1024);
        try(BufferedReader reader=new BufferedReader(new InputStreamReader(new ByteArrayInputStream(data)))){
            for(String line;(line=reader.readLine())!=null;){
                if(line.length()>2048)continue;
                String[] f=line.split(",",18);
                if(f.length<6||!f[0].equals("9")||!f[2].equals("l"))continue;
                try{
                    int uid=Integer.parseInt(f[1]);
                    if(uid<10000||uid>99999||byUid.size()>=2000)continue;
                    Usage u=byUid.computeIfAbsent(uid,k->new Usage());
                    switch(f[3]){
                        case "pwi":
                            if("uid".equals(f[4])){
                                double m=Double.parseDouble(f[5]);
                                if(m>=0&&m<100000)u.mah=m;
                            }
                            break;
                        case "fg": u.foreground=value(f[4]);break;
                        case "apk": u.wakes=Math.max(u.wakes,value(f[4]));break;
                        case "wl":
                            if(f.length>=11&&"f".equals(f[6])&&"p".equals(f[9]))
                                u.partial=Math.max(0,u.partial)+value(f[10]);
                            break;
                    }
                }catch(NumberFormatException ignored){}
            }
        }
        return byUid;
    }
    volatile boolean cancelled;
    volatile Process process;
    void stop(){
        cancelled=true;
        Process p=process;
        if(p!=null)try{p.destroy();}catch(RuntimeException ignored){}
    }
    boolean allowed(){return !cancelled&&ClipWatch.shizukuAllowed();}
    String query(PackageManager pm){
        if(!allowed())return NONE;
        try{
            process=ClipWatch.newProcess(new String[]{"/system/bin/dumpsys","-t","5","batterystats","--checkin","--charged"});
            if(!allowed())return NONE;
            Map<Integer,Usage> rows;
            try(InputStream in=process.getInputStream()){rows=parse(in);}
            if(!allowed()||process.waitFor()!=0)return NONE;
            StringBuilder out=new StringBuilder();
            for(Map.Entry<Integer,Usage> e:rows.entrySet()){
                String row=e.getValue().display();
                if(row.isEmpty())continue;
                String[] names=pm.getPackagesForUid(e.getKey());
                String label=names!=null&&names.length==1?names[0]:"UID "+e.getKey();
                out.append(label).append("\n").append(row).append("\n");
                if(out.length()>12000)break;
            }
            return out.length()==0||!allowed()?NONE:"Since charge · foreground time is not screen time. Wakeups show the maximum reported per APK row.\n"+out;
        }catch(Exception ex){return NONE;}
        finally{stop();}
    }
}
