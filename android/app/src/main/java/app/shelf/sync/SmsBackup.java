package app.shelf.sync;

import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.net.Uri;
import android.provider.Telephony;
import android.util.JsonReader;
import android.util.JsonToken;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.HashSet;
import org.json.JSONObject;

final class SmsBackup {
    static final int MAX = 64*1024*1024;
    static int export(Context c, Uri uri) throws Exception {
        int n=0;
        String phone=SmsWorker.id(c);
        try (Cursor rows=c.getContentResolver().query(Telephony.Sms.CONTENT_URI,SmsWorker.FIELDS,SmsWorker.SMS,null,"_id ASC");
             OutputStream out=new BufferedOutputStream(c.getContentResolver().openOutputStream(uri,"wt"))) {
            if (rows==null) throw new IOException();
            out.write(("{\"format\":\""+SmsWorker.FORMAT+"\",\"messages\":[").getBytes(StandardCharsets.UTF_8));
            int size=128;
            while (rows.moveToNext()) {
                byte[] data=SmsWorker.row(rows,phone).toString().getBytes(StandardCharsets.UTF_8);
                size+=data.length+1;
                if (size>MAX || n>=200000) throw new IOException();
                if (n++>0) out.write(',');
                out.write(data);
            }
            out.write(']'); out.write('}');
        }
        return n;
    }

    // Stage the selected file privately, then validate the very same bytes before requesting the role.
    static int stage(Context c, Uri uri, File target) throws Exception {
        try (InputStream in=c.getContentResolver().openInputStream(uri);
             OutputStream out=new FileOutputStream(target)) {
            int total=0;
            byte[] data=new byte[16384];
            for (int n;(n=in.read(data))!=-1;) {
                if ((total+=n)>MAX) throw new IOException();
                out.write(data,0,n);
            }
        }
        return scan(c,target,false);
    }
    private static String key(String addr,long date,boolean sent,String text) throws Exception {
        String content=date+":"+sent+":"+addr.length()+":"+addr+text;
        return android.util.Base64.encodeToString(MessageDigest.getInstance("SHA-256")
            .digest(content.getBytes(StandardCharsets.UTF_8)),android.util.Base64.NO_WRAP);
    }
    static int scan(Context c,File file,boolean write) throws Exception {
        HashSet<String> seen=new HashSet<>();
        if (write) {
            try (Cursor cur=c.getContentResolver().query(Telephony.Sms.CONTENT_URI,SmsWorker.FIELDS,SmsWorker.SMS,null,null)) {
                if (cur==null) throw new IOException();
                while (cur.moveToNext()) seen.add(key(cur.getString(1),cur.getLong(2),cur.getInt(3)==2,cur.isNull(4)?"":cur.getString(4)));
            }
        }
        int count=0,added=0;
        boolean valid=false,found=false;
        try (JsonReader reader=new JsonReader(new InputStreamReader(new FileInputStream(file),StandardCharsets.UTF_8))) {
            reader.beginObject();
            while (reader.hasNext()) {
                String name=reader.nextName();
                if (name.equals("format") && !valid) {
                    if (!SmsWorker.FORMAT.equals(reader.nextString())) throw new IOException();
                    valid=true;
                    continue;
                }
                if (!name.equals("messages") || found) throw new IOException();
                found=true;
                reader.beginArray();
                while (reader.hasNext()) {
                    String addr=null,body=null,phone=null;
                    Boolean sent=null;
                    long date=0;
                    reader.beginObject();
                    while(reader.hasNext()) {
                        switch(reader.nextName()) {
                            case "address": addr=reader.nextString(); break;
                            case "body": body=reader.nextString(); break;
                            case "sent": sent=reader.nextBoolean(); break;
                            case "date": date=reader.nextLong(); break;
                            case "phone": phone=reader.nextString(); break;
                            case "label": reader.nextString(); break;
                            default: throw new IOException();
                        }
                    }
                    reader.endObject();
                    if (++count>200000 || addr==null || addr.trim().isEmpty() || addr.length()>512 ||
                        body==null || body.length()>262144 || sent==null || date<1 || date>253402300799999L ||
                        phone==null || phone.isEmpty()) throw new IOException();
                    if (!write || !seen.add(key(addr,date,sent,body))) continue;
                    if (!SmsSettings.holds(c) || !SmsSettings.offline(c)) throw new IOException();
                    ContentValues v=new ContentValues();
                    v.put("address",addr); v.put("date",date); v.put("body",body);
                    v.put("type",sent?2:1); v.put("read",1); v.put("seen",1);
                    if (c.getContentResolver().insert(Telephony.Sms.CONTENT_URI,v)==null) throw new IOException();
                    added++;
                }
                reader.endArray();
            }
            reader.endObject();
            if (!valid || !found || reader.peek()!=JsonToken.END_DOCUMENT) throw new IOException();
        }
        return write ? added : count;
    }
}
