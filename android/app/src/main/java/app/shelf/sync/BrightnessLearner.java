package app.shelf.sync;

/** Tiny bounded online regression model; 11 monotonic light-level weights (<100 bytes).
 * No external model, inference runtime, history, network, or identifying features. */
final class BrightnessLearner {
    static final double[] LUX={0,1,3,10,30,100,300,1000,3000,10000,50000};
    private static final double[] DEFAULT={8,12,18,29,42,65,90,135,180,220,255};
    static final int MIN=5, MAX=255;
    private final double[] weights=DEFAULT.clone();
    private int corrections;
    BrightnessLearner(String encoded,int count){
        if(encoded!=null) try {
            String[] tokens=encoded.split(",",-1);
            if(tokens.length!=weights.length) throw new IllegalArgumentException();
            double prev=MIN;
            for(int i=0;i<weights.length;i++){
                double v=Double.parseDouble(tokens[i]);
                if(!Double.isFinite(v)||v<prev||v>MAX)throw new IllegalArgumentException();
                weights[i]=v;prev=v;
            }
            corrections=Math.max(0,Math.min(1000000,count));
        }catch(RuntimeException e){reset();}
    }
    static boolean validLux(double lux){return Double.isFinite(lux)&&lux>=0&&lux<=1000000;}
    static int bound(int value){return Math.max(MIN,Math.min(MAX,value));}
    private static double ln(double v){return Math.log1p(Math.max(0,v));}
    private int slot(double lux){int i=0;while(i<LUX.length-2&&lux>LUX[i+1])i++;return i;}
    int predict(double lux){
        if(!validLux(lux))return -1;
        int i=slot(lux);
        double f=Math.max(0,Math.min(1,(ln(lux)-ln(LUX[i]))/(ln(LUX[i+1])-ln(LUX[i]))));
        return bound((int)Math.round(weights[i]*(1-f)+weights[i+1]*f));
    }
    boolean learn(double lux,int desired){
        if(!validLux(lux)||desired<MIN||desired>MAX)return false;
        double error=desired-predict(lux);
        if(Math.abs(error)<3)return false;
        // Nearby log-lux knots receive the correction; bounded steps resist accidental slider moves.
        double delta=Math.max(-28,Math.min(28,error*.55));
        double center=ln(lux);
        for(int i=0;i<weights.length;i++){
            double distance=Math.abs(ln(LUX[i])-center);
            double kernel=Math.exp(-distance*distance/2.4);
            weights[i]=Math.max(MIN,Math.min(MAX,weights[i]+delta*kernel));
        }
        // Project onto a nondecreasing curve to avoid dimming when light increases.
        // Average violating neighbours until the entire curve is monotonic.
        for(int pass=0;pass<100;pass++){
            boolean changed=false;
            for(int i=1;i<weights.length;i++) if(weights[i]<weights[i-1]-1e-6){
                double middle=(weights[i]+weights[i-1])*.5;
                weights[i]=weights[i-1]=middle;changed=true;
            }
            if(!changed)break;
        }
        for(int i=1;i<weights.length;i++) weights[i]=Math.max(weights[i],weights[i-1]);
        corrections=Math.min(1000000,corrections+1);return true;
    }
    int corrections(){return corrections;}
    void reset(){System.arraycopy(DEFAULT,0,weights,0,weights.length);corrections=0;}
    String encode(){StringBuilder s=new StringBuilder();for(double w:weights){if(s.length()>0)s.append(',');s.append(w);}return s.toString();}
    static int next(int current,int target){
        if(target<0||Math.abs(target-current)<4)return current;
        return bound(current+Math.max(-8,Math.min(16,target-current)));
    }
}
