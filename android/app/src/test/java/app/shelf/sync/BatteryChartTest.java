package app.shelf.sync;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import java.util.Arrays;
import java.util.Collections;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;
import static app.shelf.sync.BatteryBook.*;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk={26,34,35})
public class BatteryChartTest {
    static Point sample(int level){
        return new Point("fixture",System.currentTimeMillis()-1000,level,0,NA,NA,NA,NA,0,NA);
    }
    @Test public void invalidStoredLevelsStayUntouched(){
        try(BatteryBook book=new BatteryBook(RuntimeEnvironment.getApplication())){
            long t=System.currentTimeMillis()-5000;
            for(Object level:new Object[]{null,"unknown",-1,101,4294967296L,0}){
                book.getWritableDatabase().execSQL("INSERT INTO samples VALUES(?,?,?,?,?,?,?,?,?,?)",
                    new Object[]{"fixture-device",t++,level,0,NA,NA,NA,NA,0,NA});
            }
            assertEquals(1,book.displayRows().size());
            assertEquals(0,book.displayRows().get(0).level);
            assertEquals(6,book.rows().size());
        }
    }
    @Test public void firstFrameAndMissingHistory(){
        Context context=RuntimeEnvironment.getApplication();
        BatteryActivity.Chart chart=new BatteryActivity.Chart(context);
        Bitmap bitmap=Bitmap.createBitmap(360,180,Bitmap.Config.ARGB_8888);
        try {
            Canvas canvas=new Canvas(bitmap);
            chart.layout(0,0,360,180);
            chart.draw(canvas); // before asynchronous history returns
            assertEquals("No samples in range",chart.getContentDescription());
            chart.set(null,1);
            chart.draw(canvas);
            chart.set(Arrays.asList(null,sample(-1),sample(101),sample(NA)),1);
            chart.performClick();
            chart.draw(canvas);
            assertEquals("No samples in range",chart.getContentDescription());
            chart.set(Arrays.asList(null,sample(0),sample(101),sample(100)),7);
            chart.draw(canvas);
            assertTrue(chart.getContentDescription().toString().endsWith("· 100%"));
            chart.performClick();
            assertTrue(chart.getContentDescription().toString().endsWith("· 0%"));
            chart.setContentDescription(null);
            chart.draw(canvas);
            chart.set(Collections.emptyList(),1);
            chart.draw(canvas);
            assertEquals("No samples in range",chart.getContentDescription());
        } finally { bitmap.recycle(); }
    }
}
