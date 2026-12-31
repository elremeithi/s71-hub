package app.shelf.sync;

import android.content.Context;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.text.Normalizer;
import java.time.ZoneId;
import java.util.*;
import java.util.zip.GZIPInputStream;

/** Offline GeoNames cities500 catalog. Streaming top-k search bounds memory; caller uses worker thread. */
final class OfflineCities {
    static final String ASSET="prayer/offline-cities.bin";
    static final String CREDIT="GeoNames contributors · CC BY 4.0 · cities500 (2026-12-30), adapted";
    static final class City {
        final long id,population;
        final String name,country,region,zone;
        final double latitude,longitude;
        City(String[] s) {
            id=Long.parseLong(s[0]); name=s[1]; latitude=Double.parseDouble(s[3]); longitude=Double.parseDouble(s[4]);
            country=s[5]; region=s[6]; population=Long.parseLong(s[7]); zone=s[8];
        }
        String label(){return name+", "+country+(region.isEmpty()?"":" / "+region)+" · "+zone;}
    }
    private static final java.util.regex.Pattern MARKS=java.util.regex.Pattern.compile("\\p{M}");
    static String normalized(String value) {
        return MARKS.matcher(Normalizer.normalize(value,Normalizer.Form.NFKD)).replaceAll("").toLowerCase(Locale.ROOT).trim();
    }
    private static int score(String name,String ascii,String query) {
        if(name.equals(query)||ascii.equals(query)) return 3;
        if(name.startsWith(query)||ascii.startsWith(query)) return 2;
        return name.contains(query)||ascii.contains(query)?1:0;
    }
    private static final class Hit {final City city;final int rank;Hit(City c,int r){city=c;rank=r;}}
    static List<City> search(Context c,String q,int requested) throws IOException {
        String query=normalized(q);
        if(query.length()<2 || query.length()>100)return Collections.emptyList();
        int limit=Math.max(1,Math.min(80,requested));
        Comparator<Hit> best=Comparator.comparingInt((Hit h)->h.rank).thenComparingLong(h->h.city.population).thenComparingLong(h->-h.city.id);
        PriorityQueue<Hit> hits=new PriorityQueue<>(limit,best);
        try(BufferedReader reader=new BufferedReader(new InputStreamReader(new GZIPInputStream(c.getAssets().open(ASSET)),StandardCharsets.UTF_8),65536)){
            String line;
            while((line=reader.readLine())!=null){
                String[] s=line.split("\t",-1);
                if(s.length!=9)continue;
                int rank=score(normalized(s[1]),normalized(s[2]),query); if(rank==0)continue;
                try{
                    City city=new City(s); ZoneId.of(city.zone);
                    if(!PrayerEngine.valid(city.latitude,city.longitude)) continue;
                    Hit hit=new Hit(city,rank);
                    if(hits.size()<limit)hits.offer(hit);
                    else if(best.compare(hit,hits.peek())>0){hits.poll();hits.offer(hit);}
                }catch(RuntimeException bad){/* Zone unavailable on this OS, or malformed source record. */}
            }
        }
        List<Hit> ordered=new ArrayList<>(hits);ordered.sort(best.reversed());
        List<City> result=new ArrayList<>();for(Hit h:ordered)result.add(h.city);return result;
    }
}
