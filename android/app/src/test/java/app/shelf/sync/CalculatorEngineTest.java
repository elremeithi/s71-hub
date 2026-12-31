package app.shelf.sync;

import java.math.BigDecimal;
import org.junit.Test;
import static org.junit.Assert.*;

public class CalculatorEngineTest {
    private String result(String s,boolean degrees){return CalculatorEngine.display(CalculatorEngine.evaluate(s,degrees));}
    private void eq(String expected,String expr){assertEquals(expr,expected,result(expr,true));}
    private void near(double expected,String expr,boolean degrees){assertEquals(expr,expected,CalculatorEngine.evaluate(expr,degrees).doubleValue(),1e-12);}
    private void bad(String expr){try{result(expr,true);fail(expr);}catch(CalculatorEngine.Problem expected){}}
    @Test public void decimalOperationsAndPrecedence(){
        eq("0.3","0.1+0.2");
        eq("14","2+3×4");
        eq("20","(2+3)×4");
        eq("64","2^3^2/8");
        eq("-4","-2^2");
        eq("4","(-2)^2");
        eq("0.125","2^-3");
        eq("6","2(1+2)");
        eq("31","(2+3)×6+1");
        eq("0.3333333333333333333333333333333333","1÷3");
        eq("125","2.5E2×50%");
        eq("120","5!");
        eq("1","0!");
        eq("0","-0");
        eq("1000000000000000000000000000000000","1E33");
    }
    @Test public void scientificFunctionsAndUnits(){
        near(0.5,"sin(30)",true); near(0.5,"sin(pi/6)",false);
        eq("0","cos(90)");
        eq("0","sin(180)");
        near(1,"tan(45)",true);
        near(30,"asin(0.5)",true);
        near(Math.PI/6,"asin(0.5)",false);
        near(1,"ln(e)",true);
        near(3,"log(1000)",true);
        near(2,"sqrt(4)",true);
        near(Math.sqrt(2),"sqrt(2)",true);
        eq("9","abs(-9)");
        eq("1","exp(0)");
        eq("1","sqrt(1E-10000)×1E5000");
    }
    @Test public void noCodeExecutionOrUnboundedInput(){
        for(String s:new String[]{"1/0","sqrt(-1)","ln(0)","asin(2)","tan(90)","0^0","-1.5!","1001!",
            "1..2","1 2","1E","1E10001","10^10001","2+","(", "()", "https://example.invalid",
            "java.lang.Runtime.exec(1)","2^1000000000","(".repeat(100)+"1"+")".repeat(100),
            "-".repeat(100)+"1","1".repeat(513)})bad(s);
    }
}
