package app.shelf.sync;

import android.os.Binder;
import android.os.Bundle;
import android.os.IBinder;
import android.os.IInterface;
import android.os.Parcel;

import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

/**
 * Joins a Wi-Fi network that the phone already knows, by its number, the way a tap in the Wi-Fi
 * settings does. Android has no command for that, only one that wants the password again. So this
 * small program is started as Android's shell through Shizuku (Hotspot.join), and asks Android
 * itself. It never sees a password.
 */
public final class WifiJoin {
    private WifiJoin() { }

    public static void main(String[] args) {
        try {
            System.out.println(join(Integer.parseInt(args[0])));
        } catch (Throwable t) {
            Throwable why = t.getCause() != null ? t.getCause() : t;
            System.out.println("failed: " + why);
        }
        System.out.flush();
        System.exit(0); // Binder's own threads would keep it going
    }

    private static String join(int id) throws Exception {
        IBinder b = (IBinder) Class.forName("android.os.ServiceManager").getMethod("getService", String.class).invoke(null, "wifi");
        Object wifi = Class.forName("android.net.wifi.IWifiManager$Stub").getMethod("asInterface", IBinder.class).invoke(null, b);
        for (Method m : Class.forName("android.net.wifi.IWifiManager").getMethods()) {
            if (!m.getName().equals("connect")) continue;
            Answer answer = new Answer();
            m.invoke(wifi, arguments(m.getParameterTypes(), id, answer));
            return !answer.came.await(8, TimeUnit.SECONDS) ? "asked" : answer.ok ? "joining" : "refused";
        }
        return "failed: this Android has no such call";
    }

    /** What the call takes differs from one Android to the next: 11 wants a token, 13 the caller's name, 14 a bundle. */
    static Object[] arguments(Class<?>[] types, int id, IBinder answer) {
        Object[] a = new Object[types.length];
        boolean given = false;
        for (int i = 0; i < types.length; i++) {
            Class<?> t = types[i];
            if (t == int.class) { a[i] = given ? 0 : id; given = true; }
            else if (t == String.class) a[i] = "com.android.shell";
            else if (t == Bundle.class) a[i] = new Bundle();
            else if (t == IBinder.class) a[i] = new Binder();
            else if (t.isInterface() && IInterface.class.isAssignableFrom(t))
                a[i] = Proxy.newProxyInstance(t.getClassLoader(), new Class<?>[]{t}, (p, m, x) -> m.getName().equals("asBinder") ? answer : null);
        }
        return a;
    }

    /** Android says how it went: the first call is "it worked", the second "it didn't". */
    private static final class Answer extends Binder {
        final CountDownLatch came = new CountDownLatch(1);
        volatile boolean ok;

        @Override
        protected boolean onTransact(int code, Parcel data, Parcel reply, int flags) throws android.os.RemoteException {
            if (code != FIRST_CALL_TRANSACTION && code != FIRST_CALL_TRANSACTION + 1) return super.onTransact(code, data, reply, flags);
            ok = code == FIRST_CALL_TRANSACTION;
            came.countDown();
            return true;
        }
    }
}
