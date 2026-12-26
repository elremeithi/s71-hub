package cleaner;

import java.io.File;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Predicate;

import com.android.tools.smali.dexlib2.Opcode;
import com.android.tools.smali.dexlib2.Opcodes;
import com.android.tools.smali.dexlib2.builder.MutableMethodImplementation;
import com.android.tools.smali.dexlib2.builder.instruction.BuilderInstruction21c;
import com.android.tools.smali.dexlib2.builder.instruction.BuilderInstruction31c;
import com.android.tools.smali.dexlib2.builder.instruction.BuilderInstruction35c;
import com.android.tools.smali.dexlib2.builder.instruction.BuilderInstruction3rc;
import com.android.tools.smali.dexlib2.dexbacked.DexBackedDexFile;
import com.android.tools.smali.dexlib2.iface.Annotation;
import com.android.tools.smali.dexlib2.iface.AnnotationElement;
import com.android.tools.smali.dexlib2.iface.ClassDef;
import com.android.tools.smali.dexlib2.iface.Field;
import com.android.tools.smali.dexlib2.iface.Method;
import com.android.tools.smali.dexlib2.iface.MethodImplementation;
import com.android.tools.smali.dexlib2.iface.instruction.Instruction;
import com.android.tools.smali.dexlib2.iface.instruction.OneRegisterInstruction;
import com.android.tools.smali.dexlib2.iface.instruction.ReferenceInstruction;
import com.android.tools.smali.dexlib2.iface.instruction.formats.Instruction35c;
import com.android.tools.smali.dexlib2.iface.instruction.formats.Instruction3rc;
import com.android.tools.smali.dexlib2.iface.reference.MethodReference;
import com.android.tools.smali.dexlib2.iface.reference.StringReference;
import com.android.tools.smali.dexlib2.iface.value.ArrayEncodedValue;
import com.android.tools.smali.dexlib2.iface.value.EncodedValue;
import com.android.tools.smali.dexlib2.iface.value.StringEncodedValue;
import com.android.tools.smali.dexlib2.immutable.ImmutableAnnotation;
import com.android.tools.smali.dexlib2.immutable.ImmutableAnnotationElement;
import com.android.tools.smali.dexlib2.immutable.ImmutableClassDef;
import com.android.tools.smali.dexlib2.immutable.ImmutableField;
import com.android.tools.smali.dexlib2.immutable.ImmutableMethod;
import com.android.tools.smali.dexlib2.immutable.ImmutableMethodImplementation;
import com.android.tools.smali.dexlib2.immutable.instruction.ImmutableInstruction10x;
import com.android.tools.smali.dexlib2.immutable.reference.ImmutableMethodReference;
import com.android.tools.smali.dexlib2.immutable.reference.ImmutableStringReference;
import com.android.tools.smali.dexlib2.immutable.value.ImmutableArrayEncodedValue;
import com.android.tools.smali.dexlib2.immutable.value.ImmutableStringEncodedValue;
import com.android.tools.smali.dexlib2.writer.io.FileDataStore;
import com.android.tools.smali.dexlib2.writer.pool.DexPool;

/** Changes the code of an app. */
final class Dex {
    static final String CUT = "Lraidpilot/cut/Cut;";
    private static final String WEB = "Landroid/webkit/WebView;";

    /** A call to the network -> what it leads to in a tracker. The object it was called on becomes the first value. */
    private static final Map<String, ImmutableMethodReference> LINES = new HashMap<>();
    static {
        String url = "Ljava/net/URL;", con = "Ljava/net/URLConnection;", sock = "Ljava/net/Socket;", addr = "Ljava/net/SocketAddress;", s = "Ljava/lang/String;";
        line(url, "openConnection", con, "open");
        line(url, "openConnection", con, "open", "Ljava/net/Proxy;");
        line(url, "openStream", "Ljava/io/InputStream;", "stream");
        line(sock, "connect", "V", "connect", addr);
        line(sock, "connect", "V", "connect", addr, "I");
        line("Lokhttp3/Call;", "execute", "Lokhttp3/Response;", "execute");
        line("Lokhttp3/Call;", "enqueue", "V", "enqueue", "Lokhttp3/Callback;");
        line(WEB, "loadUrl", "V", "load", s);
        line(WEB, "loadUrl", "V", "load", s, "Ljava/util/Map;");
        line(WEB, "postUrl", "V", "post", s, "[B");
        line(WEB, "loadData", "V", "data", s, s, s);
        line(WEB, "loadDataWithBaseURL", "V", "data", s, s, s, s, s);
    }

    private static void line(String owner, String name, String back, String to, String... values) {
        List<String> with = new ArrayList<>();
        with.add(owner);
        with.addAll(List.of(values));
        LINES.put(owner + sign(name, List.of(values), back), new ImmutableMethodReference(CUT, to, with, back));
    }

    private static String sign(String name, List<? extends CharSequence> values, String back) { return "->" + name + "(" + String.join("", values) + ")" + back; }

    final Trackers cut;
    private final Predicate<String> hosts;
    private final Map<String, Set<String>> stop = new HashMap<>();
    /** pages of the trackers' own: class -> true when it's a WebView */
    private final Map<String, Boolean> pages = new HashMap<>();

    int lines, stopped, addresses, left;
    boolean used, had;

    Dex(Trackers cut, Predicate<String> hosts) {
        this.cut = cut;
        this.hosts = hosts;
        for (Trackers.Tracker t : cut.all) stop.putAll(t.stop);
    }

    static DexBackedDexFile read(byte[] b, String name) throws Main.Sorry {
        try {
            return new DexBackedDexFile(null, b);
        } catch (RuntimeException e) {
            throw new Main.Sorry("RaidPilot can't read this app's code (" + name + "). It may be locked by its maker, or be made for a newer Android than RaidPilot knows");
        }
    }

    /** Before the first change: which of the trackers' classes are web pages, over all code files. */
    void learn(Iterable<? extends ClassDef> classes, Map<String, String> parents) {
        for (ClassDef c : classes) {
            if (c.getType().equals(CUT)) had = true;
            if (c.getSuperclass() != null && cut.ofClass(c.getType()) != null) parents.put(c.getType(), c.getSuperclass());
        }
    }

    void learned(Map<String, String> parents) {
        for (String c : parents.keySet()) {
            String p = c;
            for (int i = 0; p != null && i < 30; i++) {
                if (p.equals(WEB)) { pages.put(c, true); break; }
                p = parents.get(p);
            }
        }
    }

    /** Changes one code file. Files with the result, or none when nothing had to change: more than one when it no longer fits. */
    List<File> change(DexBackedDexFile dex, File to) throws Exception {
        Map<String, String> texts = new HashMap<>();
        for (StringReference s : dex.getStringReferences()) {
            String was = s.getString(), now = Hosts.cut(was, hosts);
            if (!was.equals(now)) texts.put(was, now);
        }
        List<ClassDef> same = new ArrayList<>(), changed = new ArrayList<>();
        for (ClassDef c : dex.getClasses()) {
            ClassDef n = change(c, texts);
            (n == c ? same : changed).add(n);
        }
        if (changed.isEmpty()) return List.of();
        same.addAll(changed); // so that these are the ones to move when the file is full
        List<File> out = new ArrayList<>();
        while (!same.isEmpty()) {
            File f = out.isEmpty() ? to : new File(to.getPath() + "." + out.size());
            same = write(same, dex.getOpcodes(), f);
            out.add(f);
        }
        return out;
    }

    /** Writes as many classes as fit, and gives back the others. A code file holds 65,536 functions at most. */
    private static List<ClassDef> write(List<ClassDef> classes, Opcodes op, File f) throws Exception {
        DexPool pool = new DexPool(op);
        List<ClassDef> later = new ArrayList<>();
        for (ClassDef c : classes) {
            pool.mark();
            pool.internClass(c);
            if (pool.hasOverflowed()) { pool.reset(); later.add(c); }
        }
        if (later.size() == classes.size()) throw new IllegalStateException("a class doesn't fit in a code file");
        FileDataStore store = new FileDataStore(f);
        try { pool.writeTo(store); } finally { store.close(); }
        return later;
    }

    private ClassDef change(ClassDef c, Map<String, String> texts) {
        String type = c.getType();
        if (type.equals(CUT)) return c;
        Trackers.Tracker t = cut.ofClass(type);
        boolean mine = t != null && !Trackers.kept(t, type);
        Set<String> names = stop.get(type);
        if (!mine && names == null && texts.isEmpty()) return c;

        boolean any = false;
        List<Field> fields = new ArrayList<>();
        for (Field f : c.getFields()) {
            EncodedValue v = f.getInitialValue(), n = v == null || texts.isEmpty() ? v : value(v, texts);
            if (n != v) { any = true; f = new ImmutableField(f.getDefiningClass(), f.getName(), f.getType(), f.getAccessFlags(), n, f.getAnnotations(), f.getHiddenApiRestrictions()); }
            fields.add(f);
        }
        List<Method> methods = new ArrayList<>();
        for (Method m : c.getMethods()) {
            MethodImplementation was = m.getImplementation(), now = was;
            if (was != null) {
                if (names != null && names.contains(m.getName()) && m.getReturnType().equals("V")) {
                    now = new ImmutableMethodImplementation(registers(m), List.of(new ImmutableInstruction10x(Opcode.RETURN_VOID)), null, null);
                    stopped++;
                } else {
                    now = code(was, type, mine ? t : null, texts);
                }
            }
            Set<? extends Annotation> a = m.getAnnotations(), b = texts.isEmpty() ? a : annotations(a, texts);
            if (now != was || b != a) {
                any = true;
                m = new ImmutableMethod(m.getDefiningClass(), m.getName(), m.getParameters(), m.getReturnType(), m.getAccessFlags(), b, m.getHiddenApiRestrictions(), now);
            }
            methods.add(m);
        }
        if (!any) return c;
        return new ImmutableClassDef(type, c.getAccessFlags(), c.getSuperclass(), c.getInterfaces(), c.getSourceFile(), c.getAnnotations(), fields, methods);
    }

    private static int registers(Method m) {
        int n = (m.getAccessFlags() & 8) != 0 ? 0 : 1; // 8: static
        for (CharSequence p : m.getParameterTypes()) n += p.toString().equals("J") || p.toString().equals("D") ? 2 : 1;
        return n;
    }

    private MethodImplementation code(MethodImplementation was, String type, Trackers.Tracker mine, Map<String, String> texts) {
        MutableMethodImplementation now = null;
        int i = -1, n = 0, a = 0;
        for (Instruction x : was.getInstructions()) {
            i++;
            if (!(x instanceof ReferenceInstruction)) continue;
            Opcode op = x.getOpcode();
            if (op == Opcode.CONST_STRING || op == Opcode.CONST_STRING_JUMBO) {
                if (texts.isEmpty()) continue;
                String s = texts.get(((StringReference) ((ReferenceInstruction) x).getReference()).getString());
                if (s == null) continue;
                if (now == null && (now = open(was)) == null) return was;
                int r = ((OneRegisterInstruction) x).getRegisterA();
                now.replaceInstruction(i, op == Opcode.CONST_STRING ? new BuilderInstruction21c(op, r, new ImmutableStringReference(s)) : new BuilderInstruction31c(op, r, new ImmutableStringReference(s)));
                a++;
                continue;
            }
            if (mine == null || !(x instanceof Instruction35c || x instanceof Instruction3rc) || !(((ReferenceInstruction) x).getReference() instanceof MethodReference m)) continue;
            ImmutableMethodReference to = line(m);
            if (to == null) continue;
            if (now == null && (now = open(was)) == null) { left++; return was; }
            if (x instanceof Instruction35c y)
                now.replaceInstruction(i, new BuilderInstruction35c(Opcode.INVOKE_STATIC, y.getRegisterCount(), y.getRegisterC(), y.getRegisterD(), y.getRegisterE(), y.getRegisterF(), y.getRegisterG(), to));
            else
                now.replaceInstruction(i, new BuilderInstruction3rc(Opcode.INVOKE_STATIC_RANGE, ((Instruction3rc) x).getStartRegister(), ((Instruction3rc) x).getRegisterCount(), to));
            n++;
        }
        if (now == null) return was;
        lines += n;
        addresses += a;
        if (n > 0) used = true;
        return now;
    }

    /** Where this call leads in a tracker, or null when it isn't to the network. */
    private ImmutableMethodReference line(MethodReference m) {
        String owner = m.getDefiningClass(), name = m.getName();
        if (pages.containsKey(owner)) owner = WEB;
        else if (!(owner.equals(WEB) || owner.startsWith("Ljava/net/") || owner.equals("Lokhttp3/Call;"))) return null;
        return LINES.get(owner + sign(name, m.getParameterTypes(), m.getReturnType()));
    }

    /** null: the code is made in a way that can't be written again, on purpose. It stays as it is. */
    private static MutableMethodImplementation open(MethodImplementation m) {
        try { return new MutableMethodImplementation(m); } catch (RuntimeException e) { return null; }
    }

    private EncodedValue value(EncodedValue v, Map<String, String> texts) {
        if (v instanceof StringEncodedValue s) {
            String n = texts.get(s.getValue());
            if (n == null) return v;
            addresses++;
            return new ImmutableStringEncodedValue(n);
        }
        if (v instanceof ArrayEncodedValue a) {
            List<EncodedValue> l = new ArrayList<>();
            boolean any = false;
            for (EncodedValue x : a.getValue()) { EncodedValue n = value(x, texts); any |= n != x; l.add(n); }
            return any ? new ImmutableArrayEncodedValue(l) : v;
        }
        return v;
    }

    private Set<? extends Annotation> annotations(Set<? extends Annotation> all, Map<String, String> texts) {
        Set<Annotation> out = new HashSet<>();
        boolean any = false;
        for (Annotation a : all) {
            List<AnnotationElement> l = new ArrayList<>();
            boolean here = false;
            for (AnnotationElement e : a.getElements()) {
                EncodedValue n = value(e.getValue(), texts);
                here |= n != e.getValue();
                l.add(n == e.getValue() ? e : new ImmutableAnnotationElement(e.getName(), n));
            }
            any |= here;
            out.add(here ? new ImmutableAnnotation(a.getVisibility(), a.getType(), l) : a);
        }
        return any ? out : all;
    }

    /** How many of the trackers' calls to the network are still there: none, after cleaning. */
    int remaining(DexBackedDexFile dex) {
        int n = 0;
        for (ClassDef c : dex.getClasses()) {
            Trackers.Tracker t = cut.ofClass(c.getType());
            if (t == null || Trackers.kept(t, c.getType())) continue;
            for (Method m : c.getMethods()) {
                if (m.getImplementation() == null) continue;
                for (Instruction x : m.getImplementation().getInstructions())
                    if (x instanceof ReferenceInstruction r && r.getReferenceType() == com.android.tools.smali.dexlib2.ReferenceType.METHOD && line((MethodReference) r.getReference()) != null) n++;
            }
        }
        return n;
    }
}
