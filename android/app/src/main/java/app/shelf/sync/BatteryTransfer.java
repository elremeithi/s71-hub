package app.shelf.sync;
import java.io.*;
import java.util.*;
import java.util.zip.*;
import java.nio.charset.StandardCharsets;
import android.database.sqlite.SQLiteDatabase;
import static app.shelf.sync.BatteryBook.*;

final class BatteryTransfer {
    static final String NAME="raidpilot-battery-v1.csv";
    static final int LIMIT=3*1024*1024;
    static byte[] bounded(InputStream in,int max)throws IOException{
        ByteArrayOutputStream out=new ByteArrayOutputStream();
        byte[] buf=new byte[8192];
        for(int n;(n=in.read(buf))!=-1;){
            if(n==0||out.size()+n>max)throw new IOException("Archive too large or invalid");
            out.write(buf,0,n);
        }
        return out.toByteArray();
    }
    static void write(List<Point> data,OutputStream out)throws IOException{
        try(ZipOutputStream zip=new ZipOutputStream(out)){
            zip.putNextEntry(new ZipEntry(NAME));
            zip.write((COLS+"\n").getBytes(StandardCharsets.US_ASCII));
            for(Point p:data)zip.write((p+"\n").getBytes(StandardCharsets.US_ASCII));
            zip.closeEntry();
        }
    }
    static List<Point> read(InputStream in)throws IOException{
        byte[] bytes=bounded(in,LIMIT);
        if(new String(bytes,0,Math.min(16,bytes.length),StandardCharsets.US_ASCII).startsWith("SQLite format 3"))
            throw new IOException("SQLite database detected. Battery One table versions and units are unverified. Nothing imported.");
        int end=bytes.length-22;
        if(end<0||bytes[end]!=80||bytes[end+1]!=75||bytes[end+2]!=5||bytes[end+3]!=6)
            throw new IOException("Unknown or incomplete ZIP");
        try(ZipInputStream zip=new ZipInputStream(new ByteArrayInputStream(bytes))){
            ZipEntry e=zip.getNextEntry();
            if(e==null||!NAME.equals(e.getName()))throw new IOException("Unrecognized ZIP schema. Battery One CSV support needs verified headers and units.");
            byte[] csv=bounded(zip,LIMIT);
            if(zip.getNextEntry()!=null||bytes[end+10]!=1||bytes[end+11]!=0)throw new IOException("Unexpected entries");
            List<Point> rows=new ArrayList<>();
            try(BufferedReader r=new BufferedReader(new InputStreamReader(new ByteArrayInputStream(csv),StandardCharsets.US_ASCII))){
                if(!COLS.equals(r.readLine()))throw new IOException("Missing or unknown columns");
                for(String s;(s=r.readLine())!=null;){
                    if(rows.size()>=MAX||s.length()>200)throw new IOException("Too many or invalid samples");
                    rows.add(Point.parse(s));
                }
            }
            if(rows.isEmpty())throw new IOException("No samples");
            return rows;
        }catch(IllegalArgumentException x){throw new IOException("Invalid sample or archive");}
    }
    static class Preview {
        final List<Point> add=new ArrayList<>();
        int duplicate,conflict;
        final Set<String> devices=new TreeSet<>();
        long first=Long.MAX_VALUE,last;
        Preview(List<Point> old,List<Point> rows){
            Map<String,Point> seen=new HashMap<>();
            for(Point p:old)seen.put(p.id+p.t,p);
            for(Point p:rows){
                devices.add(p.id.substring(0,8));
                first=Math.min(first,p.t);last=Math.max(last,p.t);
                Point was=seen.putIfAbsent(p.id+p.t,p);
                if(was==null)add.add(p);
                else if(was.toString().equals(p.toString()))duplicate++;
                else conflict++;
            }
            if(seen.size()>MAX)throw new IllegalStateException("History full");
        }
        String summary(){
            return "UTC timestamps displayed locally\n"+new Date(first)+" – "+new Date(last)+"\nDevices "+devices.toString().substring(0,Math.min(120,devices.toString().length()))+
                "\nNew "+add.size()+" · duplicates "+duplicate+" · conflicts skipped "+conflict;
        }
        void commit(BatteryBook db){
            SQLiteDatabase d=db.getWritableDatabase();
            d.beginTransaction();
            try{
                if(db.rows().size()+add.size()>MAX)throw new IllegalStateException();
                for(Point p:add)insert(d,p);
                d.setTransactionSuccessful();
            }finally{d.endTransaction();}
        }
    }
}
