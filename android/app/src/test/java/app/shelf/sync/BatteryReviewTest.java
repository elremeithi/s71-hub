package app.shelf.sync;
import android.app.*;
import android.content.*;
import android.widget.*;
import android.view.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import java.util.*;
import java.io.*;
import java.util.zip.*;
import static org.junit.Assert.*;
import static app.shelf.sync.BatteryBook.*;
import static app.shelf.sync.BatteryTransfer.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34})
public class BatteryReviewTest {
    Context c=RuntimeEnvironment.getApplication();
    String id=UUID.randomUUID().toString();
    Point point(int j){return new Point(id,1700000000000L+j*180000L,20+j,2,1000000,1000000+50000*j,4000,310,1,40);}
    @Test public void estimates(){
        List<Point> list=new ArrayList<>();
        for(int j=0;j<=20;j++)list.add(point(j));
        Stats stats=new Stats(list);
        assertEquals(5000,stats.integral,0.1);assertEquals(5000,stats.capacity,0.1);
        assertEquals(4,stats.peakW,0.01);assertEquals(1,stats.count);
        assertTrue(stats.report(5100).contains("low confidence"));
        assertEquals(0,new Stats(Arrays.asList(point(0),point(20))).count);
        assertNull(read(c,new Intent()));
        assertEquals(NA,safe(-1,1,1000));
    }
    @Test public void dashboard(){
        BrowseActivity a=Release314Test.menu();
        Release314Test.tap(a,"Battery monitor");
        Intent i=Shadows.shadowOf(a).getNextStartedActivity();
        assertEquals(BatteryActivity.class.getName(),i.getComponent().getClassName());
        var controller=Robolectric.buildActivity(BatteryActivity.class,i).setup();
        BatteryActivity screen=controller.get();
        assertFalse(prefs(c).getBoolean("record",false));
        Release314Test.tap(screen,"Switch 24 hours / 7 days");assertEquals(7,screen.days);
        Release314Test.tap(screen,"Read app power and wake locks");assertEquals(BatteryTools.NONE,screen.usage.getText().toString());
        Release314Test.tap(screen,"Preview import");
        assertEquals(Intent.ACTION_OPEN_DOCUMENT,Shadows.shadowOf(screen).getNextStartedActivity().getAction());
        screen.preview(new Preview(Collections.emptyList(),Arrays.asList(point(0))));
        AlertDialog dialog=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
        assertTrue(dialog.isShowing());dialog.cancel();
        controller.pause().stop().destroy();
    }
    @Test public void widgets(){
        for(boolean compact:new boolean[]{true,false}){
            View v=BatteryWidget.render(c,point(0),compact).apply(c,new FrameLayout(c));
            assertEquals(!compact,((TextView)v).getText().toString().contains("mA"));
        }
        BatteryActivity.Chart chart=new BatteryActivity.Chart(c);
        chart.set(Arrays.asList(point(0)),1);assertEquals("No samples in range",chart.getContentDescription());
        chart.set(Arrays.asList(new Point(id,System.currentTimeMillis()-1000,50,0,NA,NA,NA,NA,0,NA)),1);
        chart.performClick();assertTrue(chart.getContentDescription().toString().contains("50%"));
    }
    @Test public void tools()throws Exception{
        String lines="9,10002,l,pwi,uid,3.5\n9,10002,l,fg,42000,3\n9,10002,l,wl,private,0,f,0,123,p,4\n9,10002,l,apk,7,hidden,secret\n";
        BatteryTools.Usage u=BatteryTools.parse(new ByteArrayInputStream(lines.getBytes())).get(10002);
        assertEquals(3.5,u.mah,0.01);assertEquals(42000,u.foreground);assertEquals(4,u.partial);
        assertFalse(u.display().contains("private"));
        BatteryTools task=new BatteryTools();task.stop();assertEquals(BatteryTools.NONE,task.query(c.getPackageManager()));
    }
    @Test public void alerts(){
        SharedPreferences s=prefs(c);
        s.edit().putBoolean("high",true).putInt("upper",35).apply();
        assertEquals(1,BatteryWatch.flags(point(20),s));
        assertEquals("",BatteryWatch.alert(1,1,true,true,s));
        assertEquals("Charge target reached",BatteryWatch.alert(0,1,true,true,s));
        assertEquals(BatteryWatch.CHANNEL,BatteryWatch.channel(c).getId());
    }
    @Test public void portable()throws Exception{
        List<Point> rows=Arrays.asList(point(1),point(1),point(2),new Point(UUID.randomUUID().toString(),point(2).t,1,0,NA,NA,NA,NA,0,NA));
        ByteArrayOutputStream out=new ByteArrayOutputStream();write(rows,out);
        TimeZone old=TimeZone.getDefault();
        try{
            TimeZone.setDefault(TimeZone.getTimeZone("Asia/Dubai"));
            List<Point> restored=BatteryTransfer.read(new ByteArrayInputStream(out.toByteArray()));
            assertEquals(point(1).t,restored.get(0).t);
            try(BatteryBook db=new BatteryBook(c)){
                Preview p=new Preview(db.rows(),restored);
                assertEquals(2,p.devices.size());assertEquals(1,p.duplicate);p.commit(db);
            }
            try(BatteryBook db=new BatteryBook(c)){
                assertEquals(3,db.rows().size());assertEquals(0,new Preview(db.rows(),rows).add.size());
                Point conflict=new Point(id,point(1).t,18,0,NA,NA,NA,NA,0,NA);
                assertEquals(1,new Preview(db.rows(),Arrays.asList(conflict)).conflict);
                Preview stale=new Preview(Collections.emptyList(),Arrays.asList(point(3),point(1)));
                try{stale.commit(db);fail();}catch(android.database.sqlite.SQLiteException expected){}
                assertEquals(3,db.rows().size());
            }
        }finally{TimeZone.setDefault(old);}
    }
    void reject(byte[] data)throws Exception{
        try{BatteryTransfer.read(new ByteArrayInputStream(data));fail();}catch(IOException expected){}
    }
    @Test public void hostile()throws Exception{
        reject("SQLite format 3\0test".getBytes());reject(new byte[]{42});
        for(String name:new String[]{"../escape",NAME,"other.csv",NAME}){
            ByteArrayOutputStream b=new ByteArrayOutputStream();
            try(ZipOutputStream z=new ZipOutputStream(b)){
                z.putNextEntry(new ZipEntry(name));z.write((COLS+"\nbad\n").getBytes());
                if(name.equals(NAME))z.write(new byte[LIMIT+1]);
            }
            reject(b.toByteArray());
        }
        try{Point.parse("not,valid");fail();}catch(IllegalArgumentException expected){}
    }
    @Test public void screenOffAndRestart()throws Exception{
        Point a=new Point(id,point(0).t,80,0,-100000,4000000,4000,300,0,NA);
        Point b=new Point(id,point(1).t,79,0,-100000,3995000,4000,300,0,NA);
        Point d=new Point(id,point(2).t,78,0,-100000,3990000,4000,300,1,NA);
        Stats stats=new Stats(Arrays.asList(a,b,d));
        assertEquals(5,stats.off,0.001);assertEquals(0,stats.on,0.001);
        try(BatteryBook db=new BatteryBook(c)){insert(db.getWritableDatabase(),a);}
        try(BatteryBook db=new BatteryBook(c)){assertEquals(a.toString(),db.rows().get(0).toString());}
    }
}
