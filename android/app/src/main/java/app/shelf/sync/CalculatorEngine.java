package app.shelf.sync;

import java.math.BigDecimal;
import java.math.MathContext;
import java.math.RoundingMode;

/** Local, deterministic expression parser. Decimal128 arithmetic for ordinary decimal operations;
 * transcendental functions use IEEE double precision. All work and result lengths are bounded. */
final class CalculatorEngine {
    static final int MAX_INPUT = 512;
    static final MathContext MC = MathContext.DECIMAL128;
    static final BigDecimal ONE = BigDecimal.ONE;
    static final BigDecimal HUNDRED = BigDecimal.valueOf(100);
    private CalculatorEngine() {}

    static final class Problem extends IllegalArgumentException {
        Problem(String message) { super(message); }
    }

    static BigDecimal evaluate(String raw, boolean degrees) {
        if (raw == null || raw.length() > MAX_INPUT) throw new Problem("Expression too long");
        String text = raw.replace('×','*').replace('÷','/').replace('−','-').replace('π','p');
        Parser parser = new Parser(text, degrees);
        BigDecimal value;
        try { value = parser.expression(); }
        catch (ArithmeticException ex) { throw new Problem("Result out of range"); }
        parser.spaces();
        if (parser.pos != text.length()) throw new Problem("Invalid expression");
        return checked(value);
    }

    static String display(BigDecimal value) {
        if (value.signum() == 0) return "0";
        BigDecimal n = value.stripTrailingZeros();
        int exponent = n.precision() - n.scale() - 1;
        return exponent >= 34 || exponent < -12 ? n.toString() : n.toPlainString();
    }

    private static BigDecimal checked(BigDecimal n) {
        if (n.signum() != 0 && Math.abs((long)n.precision() - n.scale() - 1) > 10000)
            throw new Problem("Result out of range");
        return n.round(MC);
    }

    private static BigDecimal finite(double n) {
        if (!Double.isFinite(n)) throw new Problem("Undefined or out of range");
        return BigDecimal.valueOf(n).round(new MathContext(15,RoundingMode.HALF_EVEN));
    }

    private static BigDecimal sqrt(BigDecimal n) {
        if (n.signum() < 0) throw new Problem("Square root of a negative number");
        if (n.signum() == 0) return BigDecimal.ZERO;
        int exponent = n.precision() - n.scale() - 1;
        BigDecimal x = BigDecimal.ONE.scaleByPowerOfTen(Math.floorDiv(exponent,2));
        for (int i=0; i<32; i++) {
            BigDecimal next=x.add(n.divide(x,MC),MC).divide(BigDecimal.valueOf(2),MC);
            if (next.compareTo(x) == 0) return next;
            x=next;
        }
        return x;
    }

    private static BigDecimal power(BigDecimal x, BigDecimal y) {
        if (x.signum()==0 && y.signum()<=0) throw new Problem("Undefined power");
        BigDecimal whole=y.stripTrailingZeros();
        if (whole.scale()<=0 && whole.abs().compareTo(BigDecimal.valueOf(10000))<=0) {
            int n=whole.intValueExact();
            // BigDecimal.pow with context is logarithmic in the exponent.
            return checked(x.pow(n,MC));
        }
        if (whole.scale()<=0) throw new Problem("Exponent out of range");
        return finite(Math.pow(x.doubleValue(),y.doubleValue()));
    }

    private static final class Parser {
        final String s; final boolean degrees;
        int pos, depth;
        Parser(String s,boolean degrees){this.s=s;this.degrees=degrees;}
        void spaces(){while(pos<s.length() && Character.isWhitespace(s.charAt(pos))) pos++;}
        char peek(){spaces();return pos<s.length()?s.charAt(pos):'\0';}
        boolean take(char c){if(peek()==c){pos++;return true;}return false;}
        void enter(){if(++depth>64)throw new Problem("Expression nested too deeply");}
        void leave(){depth--;}

        BigDecimal expression(){
            enter();
            try {
                BigDecimal n=product();
                for (;;) {
                    if(take('+')) n=checked(n.add(product(),MC));
                    else if(take('-')) n=checked(n.subtract(product(),MC));
                    else return n;
                }
            } finally {leave();}
        }

        BigDecimal product(){
            BigDecimal n=unary();
            for (;;) {
                if(take('*')) n=checked(n.multiply(unary(),MC));
                else if(take('/')) {
                    BigDecimal d=unary();
                    if(d.signum()==0)throw new Problem("Cannot divide by zero");
                    n=checked(n.divide(d,MC));
                } else {
                    char c=peek();
                    if(c=='(' || c=='√' || c>='a'&&c<='z') n=checked(n.multiply(unary(),MC));
                    else return n;
                }
            }
        }

        BigDecimal unary(){
            enter();
            try {
                if(take('+')) return unary();
                if(take('-')) return unary().negate(MC);
                BigDecimal n=postfix();
                if(take('^')) n=power(n,unary());
                return n;
            } finally{leave();}
        }

        BigDecimal postfix(){
            BigDecimal n=primary();
            while(true) {
                if(take('%')) n=n.divide(HUNDRED,MC);
                else if(take('!')) {
                    BigDecimal i=n.stripTrailingZeros();
                    if(i.scale()>0 || i.signum()<0 || i.compareTo(BigDecimal.valueOf(1000))>0)
                        throw new Problem("Factorial requires an integer from 0 to 1000");
                    n=ONE;
                    for(int j=2;j<=i.intValueExact();j++) n=n.multiply(BigDecimal.valueOf(j),MC);
                    n=checked(n);
                } else return n;
            }
        }

        BigDecimal primary(){
            if(take('(')) {
                BigDecimal n=expression();
                if(!take(')')) throw new Problem("Close the parenthesis");
                return n;
            }
            if(take('√')) return function("sqrt", unary());
            char c=peek();
            if(c>='0'&&c<='9' || c=='.')return number();
            if(c>='a'&&c<='z'){
                int start=pos;
                while(pos<s.length()&&s.charAt(pos)>='a'&&s.charAt(pos)<='z')pos++;
                String name=s.substring(start,pos);
                if(name.equals("p")||name.equals("pi"))return new BigDecimal("3.141592653589793238462643383279503",MC);
                if(name.equals("e"))return new BigDecimal("2.718281828459045235360287471352662",MC);
                if(!take('('))throw new Problem("Use parentheses after a function");
                BigDecimal args=expression();
                if(!take(')'))throw new Problem("Close the parenthesis");
                return function(name,args);
            }
            throw new Problem("Enter a number");
        }

        BigDecimal number(){
            int a=pos;
            while(pos<s.length() && s.charAt(pos)>='0'&&s.charAt(pos)<='9')pos++;
            if(pos<s.length()&&s.charAt(pos)=='.'){
                pos++;
                while(pos<s.length() && s.charAt(pos)>='0'&&s.charAt(pos)<='9')pos++;
            }
            if(pos<s.length() && s.charAt(pos)=='E'){
                pos++;
                if(pos<s.length()&&(s.charAt(pos)=='+'||s.charAt(pos)=='-'))pos++;
                int digits=pos;
                while(pos<s.length() && s.charAt(pos)>='0'&&s.charAt(pos)<='9')pos++;
                if(digits==pos)throw new Problem("Enter an exponent");
            }
            try{return checked(new BigDecimal(s.substring(a,pos),MC));}
            catch(NumberFormatException ex){throw new Problem("Invalid number");}
        }

        BigDecimal function(String name,BigDecimal n){
            if(name.equals("sqrt"))return sqrt(n);
            if(name.equals("abs"))return n.abs(MC);
            double d=n.doubleValue();
            if(!Double.isFinite(d))throw new Problem("Function input out of range");
            double angle=degrees?Math.toRadians(d%360):d;
            if(!Double.isFinite(angle))throw new Problem("Angle out of range");
            switch(name) {
                case "sin": return finite(degrees&&Math.abs(d%180)<1e-13?0:Math.sin(angle));
                case "cos": return finite(degrees&&Math.abs(Math.abs(d%180)-90)<1e-13?0:Math.cos(angle));
                case "tan":
                    if(Math.abs(Math.cos(angle))<1e-15)throw new Problem("Tangent is undefined at this angle");
                    return finite(degrees&&Math.abs(d%180)<1e-13?0:Math.tan(angle));
                case "asin": return inverse(Math.asin(d));
                case "acos": return inverse(Math.acos(d));
                case "atan": return inverse(Math.atan(d));
                case "ln": return finite(Math.log(d));
                case "log": return finite(Math.log10(d));
                case "exp": return finite(Math.exp(d));
                default: throw new Problem("Unknown function");
            }
        }
        BigDecimal inverse(double rad){return finite(degrees?Math.toDegrees(rad):rad);}
    }
}
