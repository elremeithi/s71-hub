package app.shelf.sync;
import org.junit.Test;
import static org.junit.Assert.*;
public class BrightnessLearnerTest {
    @Test public void monotonicAndBounded(){
        BrightnessLearner model=new BrightnessLearner(null,0);
        for(int j=0;j<20;j++){model.learn(10,200);model.learn(1000,15);}
        int prev=0;
        for(int lux=0;lux<100000;lux+=10){int v=model.predict(lux);assertTrue(v>=prev&&v>=5&&v<=255);prev=v;}
    }
    @Test public void learnsAndPersists(){
        BrightnessLearner model=new BrightnessLearner(null,0);
        int original=model.predict(30);assertTrue(model.learn(30,90));assertTrue(model.predict(30)>original);
        BrightnessLearner restored=new BrightnessLearner(model.encode(),model.corrections());
        assertEquals(model.predict(30),restored.predict(30));assertEquals(1,restored.corrections());restored.reset();assertEquals(original,restored.predict(30));
    }
    @Test public void invalidInputNoLearning(){
        BrightnessLearner model=new BrightnessLearner("NaN",123);
        assertEquals(0,model.corrections());assertEquals(-1,model.predict(Double.NaN));assertFalse(model.learn(-2,30));assertFalse(model.learn(1,0));assertEquals(0,model.corrections());
    }
    @Test public void slewLimitedAndDeadband(){
        assertEquals(26,BrightnessLearner.next(10,250));assertEquals(242,BrightnessLearner.next(250,10));
        assertEquals(100,BrightnessLearner.next(100,103));assertEquals(100,BrightnessLearner.next(100,-1));
    }
}
