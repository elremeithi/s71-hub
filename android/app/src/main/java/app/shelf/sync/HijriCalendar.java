package app.shelf.sync;

import org.json.*;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.time.*;
import java.util.*;
import java.util.zip.GZIPInputStream;
import android.content.*;

/** UAE calendar projection of the existing RaidPilot public holidays feed, not a new lunar calculation. */
final class HijriCalendar {
    static final ZoneId UAE=ZoneId.of("Asia/Dubai");
    static final String FEED="https://github.com/elremeithi/s71-hub/releases/download/holidays/holidays.json.gz";
    static final String[] MONTHS={"Muharram","Safar","Rabi al-Awwal","Rabi al-Thani","Jumada al-Ula","Jumada al-Akhira","Rajab","Sha'ban","Ramadan","Shawwal","Dhu al-Qi'dah","Dhu al-Hijjah"};
    static final String AUTHORITY="UAE Awqaf authority and Council for Fatwa";
    static final String AUTHORITY_URL="https://www.awqaf.gov.ae/ar";
    static final String[] KNOWN_HOSTS={"www.wam.ae","wam.ae","fatwauae.gov.ae","www.fatwauae.gov.ae","www.awqaf.gov.ae","awqaf.gov.ae","www.mediaoffice.abudhabi","mediaoffice.abudhabi","www.emaratalyoum.com","emaratalyoum.com"};
    static final int FAR=1<<20;
    static final class Month {
        String id,how,source,url; LocalDate start; int length;
        int number(){return Integer.parseInt(id.substring(5));}
        String title(){return MONTHS[number()-1]+" "+id.substring(0,4)+" AH";}
        String status(){return "announced".equals(how)?"Officially confirmed":"calendar".equals(how)?"Published calendar":"Expected · not confirmed";}
    }
    static final class Event {
        final Month month;final int day;final String name;
        Event(Month m,int d,String n){month=m;day=d;name=n;}
        LocalDate date(){return month.start.plusDays(day-1);}
    }
    final Instant made; final List<Month> months; final String json;
    private HijriCalendar(Instant time,List<Month> m,String j){made=time;months=Collections.unmodifiableList(m);json=j;}
    static String read(InputStream in,int limit)throws IOException{
        try(InputStream stream=in;ByteArrayOutputStream out=new ByteArrayOutputStream()){
            byte[] b=new byte[8192];int n,total=0;while((n=stream.read(b))!=-1){if((total+=n)>limit)throw new IOException("Calendar too large");out.write(b,0,n);}
            return out.toString(StandardCharsets.UTF_8.name());
        }
    }
    static boolean trustedSource(String s){
        try{URI u=URI.create(s);return "https".equals(u.getScheme())&&u.getUserInfo()==null&&u.getPort()==-1&&Arrays.asList(KNOWN_HOSTS).contains(u.getHost());}catch(Exception e){return false;}
    }
    static HijriCalendar parse(String raw,Instant now)throws Exception{
        JSONObject root=new JSONObject(raw), h=root.getJSONObject("hijri"), base=h.getJSONObject("base");
        Instant made=OffsetDateTime.parse(root.getString("made")).toInstant();
        if(made.isAfter(now.plusSeconds(600)))throw new IOException("Future publication");
        if(base.length()<24||base.length()>120||base.length()%12!=0)throw new IOException("Calendar length");
        JSONArray all=h.getJSONArray("by");JSONObject ae=null;
        for(int i=0;i<all.length();i++){JSONObject a=all.getJSONObject(i);if(a.getString("id").equals("AE")){if(ae!=null)throw new IOException("Duplicate UAE");ae=a;}}
        if(ae==null||!trustedSource(ae.getString("url")))throw new IOException("Missing UAE source");
        JSONObject known=ae.getJSONObject("known");List<String> keys=new ArrayList<>();base.keys().forEachRemaining(keys::add);Collections.sort(keys);
        int n=keys.size();String previous=null;int[] day=new int[n],want=new int[n];boolean[] firm=new boolean[n];String[] how=new String[n],src=new String[n],url=new String[n];
        for(int i=0;i<n;i++){
            String k=keys.get(i);if(!k.matches("14[0-9]{2}-(0[1-9]|1[0-2])")||Integer.parseInt(k.substring(5))!=i%12+1)throw new IOException("Month ID");
            if(previous!=null&&Integer.parseInt(k.substring(5))==1&&Integer.parseInt(k.substring(0,4))!=Integer.parseInt(previous.substring(0,4))+1)throw new IOException("Year gap");
            previous=k;day[i]=(int)LocalDate.parse(base.getString(k)).toEpochDay();
            if(i>0&&day[i]-day[i-1]!=29&&day[i]-day[i-1]!=30)throw new IOException("Invalid baseline");
            want[i]=day[i];how[i]="expected";
            if(known.has(k)){
                JSONArray v=known.getJSONArray(k);if(v.length()!=2&&v.length()!=4)throw new IOException("Bad evidence");
                want[i]=(int)LocalDate.parse(v.getString(0)).toEpochDay();how[i]=v.getString(1);
                if(Math.abs(want[i]-day[i])>2||!Arrays.asList("announced","calendar","expected").contains(how[i]))throw new IOException("Invalid observation");
                firm[i]=!how[i].equals("expected");
                src[i]=v.length()==4?v.getString(2):AUTHORITY;url[i]=v.length()==4?v.getString(3):AUTHORITY_URL;
                if(src[i].length()>240||!trustedSource(url[i]))throw new IOException("Untrusted evidence source");
                // A current-day authority date or a reported historical announcement may establish the month.
                if(how[i].equals("announced")&&LocalDate.ofEpochDay(want[i]).isAfter(made.atZone(UAE).toLocalDate().plusDays(1)))throw new IOException("Future announcement");
            }
        }
        Iterator<String> ks=known.keys();while(ks.hasNext())if(!base.has(ks.next()))throw new IOException("Unknown observation month");
        // Same bounded dynamic programming as hub/hijri.go: prefer the computed baseline and 29/30 days.
        int[][] cost=new int[n][5],from=new int[n][5];
        for(int i=0;i<n;i++)for(int j=0;j<5;j++){
            int d=day[i]+j-2,c=2*Math.abs(d-want[i])+(d<want[i]?1:0);
            if(firm[i]&&d!=want[i])c=FAR;
            if(i>0){int best=2*FAR;for(int p=0;p<5;p++){int days=d-(day[i-1]+p-2);if((days==29||days==30)&&cost[i-1][p]<best){best=cost[i-1][p];from[i][j]=p;}}c+=best;}
            cost[i][j]=Math.min(c,2*FAR);
        }
        int at=0;for(int j=1;j<5;j++)if(cost[n-1][j]<cost[n-1][at])at=j;
        if(cost[n-1][at]>=FAR)throw new IOException("Irreconcilable observations");
        int[] solution=new int[n];for(int i=n-1;i>=0;i--){solution[i]=day[i]+at-2;at=from[i][at];}
        List<Month> list=new ArrayList<>();
        for(int i=0;i<n;i++){
            Month m=new Month();m.id=keys.get(i);m.start=LocalDate.ofEpochDay(solution[i]);m.how=how[i];m.source=firm[i]?src[i]:null;m.url=firm[i]?url[i]:null;
            m.length=i<n-1?solution[i+1]-solution[i]:0;list.add(m);
        }
        // Persist only factual UAE entries and baseline, not unrelated countries or personal data.
        JSONObject subset=new JSONObject().put("made",root.getString("made")).put("hijri",new JSONObject().put("base",base).put("by",new JSONArray().put(ae)));
        return new HijriCalendar(made,list,subset.toString());
    }
    static void newer(HijriCalendar old,HijriCalendar fresh)throws IOException{
        if(fresh.made.isBefore(old.made))throw new IOException("Older calendar");
        for(Month was:old.months)if(was.how.equals("announced"))for(Month m:fresh.months)if(m.id.equals(was.id)&&(!m.how.equals("announced")||!m.start.equals(was.start)))throw new IOException("Conflicting confirmed date");
        for(Month was:old.months)if(!was.start.isBefore(LocalDate.now(UAE).minusDays(40))&&fresh.months.stream().noneMatch(m->m.id.equals(was.id))&&was.how.equals("announced"))throw new IOException("Missing recent confirmed month");
    }
    int index(LocalDate date){
        for(int i=0;i<months.size()-1;i++){Month m=months.get(i);if(!date.isBefore(m.start)&&date.isBefore(m.start.plusDays(m.length)))return i;}return -1;
    }
    List<Event> events(){
        ArrayList<Event> out=new ArrayList<>();
        for(Month m:months){
            switch(m.number()){
                case 1:out.add(new Event(m,1,"Hijri New Year"));out.add(new Event(m,10,"Ashura"));break;
                case 3:out.add(new Event(m,12,"Mawlid (Prophet's birthday)"));break;
                case 7:out.add(new Event(m,27,"Isra & Mi'raj (traditional date)"));break;
                case 8:out.add(new Event(m,15,"Mid-Sha'ban (traditional date)"));break;
                case 9:out.add(new Event(m,1,"Ramadan begins"));out.add(new Event(m,21,"Last ten nights (from preceding sunset)"));break;
                case 10:out.add(new Event(m,1,"Eid Al Fitr"));break;
                case 12:out.add(new Event(m,9,"Day of Arafah"));out.add(new Event(m,10,"Eid Al Adha"));out.add(new Event(m,11,"Days of Tashreeq (11–13)"));break;
            }
        }
        return out;
    }
    boolean watch(LocalDate day){
        for(Month m:months)if(!m.how.equals("announced")&&Math.abs(java.time.temporal.ChronoUnit.DAYS.between(day,m.start))<=2)return true;
        return false;
    }
    static long interval(HijriCalendar data,Instant time){
        ZonedDateTime z=time.atZone(UAE);if((data.watch(z.toLocalDate())||data.watch(z.toLocalDate().minusDays(1)))&&(z.getHour()>=17||z.getHour()<12))return 15*60_000L;
        return 24*60*60_000L;
    }
    static SharedPreferences prefs(Context c){return c.getSharedPreferences("hijriCalendarAE",Context.MODE_PRIVATE);}
    static HijriCalendar load(Context c)throws Exception{
        try{return parse(prefs(c).getString("cache",""),Instant.now());}catch(Exception unavailable){return parse(read(c.getAssets().open("prayer/hijri-ae.json"),100000),Instant.now());}
    }
    static boolean redirect(URL u){
        return "https".equals(u.getProtocol())&&u.getUserInfo()==null&&u.getPort()==-1&&(
            (u.getHost().equals("github.com")&&u.getPath().equals("/elremeithi/s71-hub/releases/download/holidays/holidays.json.gz"))
            ||Arrays.asList("release-assets.githubusercontent.com","objects.githubusercontent.com").contains(u.getHost()));
    }
    static HijriCalendar download(Instant now)throws Exception{
        URL u=new URL(FEED);
        for(int i=0;i<4;i++){
            if(!redirect(u))throw new IOException("Unsafe redirect");
            HttpURLConnection h=(HttpURLConnection)u.openConnection();h.setInstanceFollowRedirects(false);h.setConnectTimeout(12000);h.setReadTimeout(12000);
            h.setRequestProperty("Accept","application/octet-stream");h.setRequestProperty("User-Agent","RaidPilot-Hijri");
            try{
                int response=h.getResponseCode();
                if(response>=300&&response<400){String to=h.getHeaderField("Location");if(to==null)throw new IOException("No redirect");u=new URL(u,to);continue;}
                if(response!=200||h.getContentLengthLong()>1024*1024)throw new IOException("Calendar unavailable");
                ByteArrayOutputStream compressed=new ByteArrayOutputStream();
                try(InputStream in=h.getInputStream()){byte[] b=new byte[8192];int r,total=0;while((r=in.read(b))!=-1){if((total+=r)>1024*1024)throw new IOException("Compressed file too large");compressed.write(b,0,r);}}
                return parse(read(new GZIPInputStream(new ByteArrayInputStream(compressed.toByteArray())),8*1024*1024),now);
            }finally{h.disconnect();}
        }
        throw new IOException("Too many redirects");
    }
}
