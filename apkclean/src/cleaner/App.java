package cleaner;

import java.io.BufferedInputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.zip.ZipEntry;
import java.util.zip.ZipException;
import java.util.zip.ZipFile;

import com.reandroid.apk.ApkBundle;
import com.reandroid.apk.ApkModule;
import com.reandroid.app.AndroidManifest;
import com.reandroid.archive.InputSource;
import com.reandroid.arsc.chunk.xml.AndroidManifestBlock;
import com.reandroid.arsc.chunk.xml.ResXmlAttribute;
import com.reandroid.arsc.chunk.xml.ResXmlElement;

/** Opens an app: one file, or a package with several parts (.apks, .xapk, .apkm), which become one file. */
final class App {
    private App() {}

    private static final long MOST = 4L << 30; // unpacked
    private static final int MOST_FILES = 200_000;

    /** What it was, and the file to work with: IN itself, or DIR/whole.apk. */
    record Opened(File file, int parts, File base, boolean obb) {}

    static Opened open(File in, File dir) throws Exception {
        byte[] start = new byte[4];
        try (InputStream s = new FileInputStream(in)) {
            if (s.read(start) < 4 || start[0] != 'P' || start[1] != 'K')
                throw new Main.Sorry("This isn't an Android app. RaidPilot takes .apk, .apks, .xapk and .apkm files");
        }
        List<String> parts = new ArrayList<>();
        boolean obb = false;
        try (ZipFile z = new ZipFile(in)) {
            long all = 0;
            int n = 0;
            boolean app = false;
            for (ZipEntry e : Collections.list(z.entries())) {
                all += Math.max(0, e.getSize());
                if (++n > MOST_FILES || all > MOST) throw new Main.Sorry("This file is too big once it's unpacked");
                String name = e.getName();
                if (name.equals("AndroidManifest.xml")) app = true;
                if (name.toLowerCase(Locale.ROOT).endsWith(".apk") && !e.isDirectory()) parts.add(name);
                if (name.toLowerCase(Locale.ROOT).endsWith(".obb")) obb = true;
            }
            if (app) return new Opened(in, 1, in, false);
            parts = wanted(parts);
            if (parts.isEmpty()) throw new Main.Sorry("There's no Android app in this file");
            Main.step(3, "Joining " + parts.size() + " parts");
            return new Opened(join(z, parts, dir), parts.size(), new File(dir, "base.apk"), obb);
        } catch (ZipException e) {
            // Android opens some files that are damaged on purpose, but nothing can be said about them
            throw new Main.Sorry("This file is damaged, or it's not a plain Android app. Download it again");
        }
    }

    /** Google's own tool puts several complete sets in one package. */
    private static List<String> wanted(List<String> all) {
        for (String n : all) if (n.equals("universal.apk")) return List.of(n);
        List<String> splits = new ArrayList<>();
        for (String n : all) if (n.startsWith("splits/")) splits.add(n);
        if (splits.isEmpty()) return all;
        // base-en_2.apk is base-en.apk for newer versions of Android, which take the first one too (_64 is a processor)
        splits.removeIf(n -> n.matches(".*_([2-9]|1[0-9])\\.apk") && all.contains(n.replaceFirst("_[0-9]+\\.apk$", ".apk")));
        return splits;
    }

    private static File join(ZipFile z, List<String> names, File dir) throws Exception {
        List<ApkModule> open = new ArrayList<>();
        ApkBundle bundle = new ApkBundle();
        File whole = new File(dir, "whole.apk");
        try {
            boolean base = false;
            int i = 0;
            for (String name : names) {
                File f = new File(dir, "part" + i++ + ".apk"); // never by the name in the file
                try (InputStream s = z.getInputStream(z.getEntry(name)); OutputStream o = Files.newOutputStream(f.toPath())) { s.transferTo(o); }
                ApkModule m = ApkModule.loadApkFile(f);
                open.add(m);
                if (!m.hasAndroidManifest()) continue;
                boolean main = !m.getAndroidManifest().isSplit();
                if (main && base) throw new Main.Sorry("There's more than one app in this file. Upload them one by one");
                if (main) {
                    base = true;
                    Files.deleteIfExists(new File(dir, "base.apk").toPath());
                    Files.createLink(new File(dir, "base.apk").toPath(), f.toPath());
                }
                m.setModuleName(main ? "base" : "part" + i);
                bundle.addModule(m);
            }
            if (!base) throw new Main.Sorry("The main part of the app is missing in this file");
            ApkModule m = names.size() == 1 ? open.get(0) : bundle.mergeModules();
            single(m);
            if (m.hasTableBlock()) m.refreshTable();
            m.refreshManifest();
            m.setExtractNativeLibs(m.getAndroidManifest().isExtractNativeLibs());
            m.writeApk(whole);
        } finally {
            for (ApkModule m : open) try { m.close(); } catch (IOException ignored) { }
        }
        return whole;
    }

    /** Takes out of the manifest that the app comes in parts, or Android would ask for them. */
    private static void single(ApkModule m) {
        AndroidManifestBlock man = m.getAndroidManifest();
        for (ResXmlElement e : new ResXmlElement[]{man.getManifestElement(), man.getApplicationElement()}) {
            if (e == null) continue;
            for (int id : new int[]{AndroidManifest.ID_requiredSplitTypes, AndroidManifest.ID_splitTypes, AndroidManifest.ID_isSplitRequired, AndroidManifest.ID_isFeatureSplit})
                e.removeAttributesWithId(id);
            for (String n : new String[]{AndroidManifest.NAME_requiredSplitTypes, AndroidManifest.NAME_splitTypes, AndroidManifest.NAME_isSplitRequired})
                e.removeAttributesWithName(n);
        }
        ResXmlElement app = man.getApplicationElement();
        if (app != null) app.removeElementsIf(o -> {
            ResXmlElement e = o;
            String n = name(e);
            return "meta-data".equals(e.getName()) && n != null && (n.startsWith("com.android.vending.splits") || n.equals("com.android.vending.derived.apk.id"));
        });
        man.refresh();
    }

    /** Says whether this one file is only a part of an app: Android refuses it alone. */
    static boolean partOnly(AndroidManifestBlock man) {
        if (man.isSplit()) return true;
        for (ResXmlElement e : new ResXmlElement[]{man.getManifestElement(), man.getApplicationElement()}) {
            if (e == null) continue;
            ResXmlAttribute a = e.searchAttributeByResourceId(AndroidManifest.ID_isSplitRequired);
            if (a != null && a.getValueAsBoolean()) return true;
            a = e.searchAttributeByResourceId(AndroidManifest.ID_requiredSplitTypes);
            if (a != null && a.getValueAsString() != null && !a.getValueAsString().isEmpty()) return true;
        }
        for (ResXmlElement e : children(man.getApplicationElement(), "meta-data"))
            if ("com.android.vending.splits.required".equals(name(e))) {
                ResXmlAttribute v = e.searchAttributeByResourceId(AndroidManifest.ID_value);
                if (v != null && v.getValueAsBoolean()) return true;
            }
        return false;
    }

    static String name(ResXmlElement e) { return AndroidManifestBlock.getAndroidNameValue(e); }

    static List<ResXmlElement> children(ResXmlElement of, String tag) {
        List<ResXmlElement> l = new ArrayList<>();
        if (of == null) return l;
        for (Iterator<?> i = of.getElements(tag); i.hasNext(); ) l.add((ResXmlElement) i.next());
        return l;
    }

    static byte[] bytes(InputSource s) throws IOException {
        try (InputStream in = new BufferedInputStream(s.openStream(), 1 << 16)) { return in.readAllBytes(); }
    }

    /** A code file outside the usual place, which some SDKs load by themselves. */
    static boolean otherDex(String name) { return name.endsWith(".dex") && !name.matches("classes[0-9]*\\.dex"); }

    /** Files that can hold servers' names: programs, scripts and texts. */
    static boolean text(String name) {
        String n = name.toLowerCase(Locale.ROOT);
        if (n.startsWith("lib/")) return n.endsWith(".so");
        if (!(n.startsWith("assets/") || n.startsWith("res/raw/"))) return false;
        for (String x : new String[]{".js", ".mjs", ".bundle", ".html", ".htm", ".json", ".txt", ".properties", ".xml", ".plist", ".yaml", ".yml", ".hbc", ".env"})
            if (n.endsWith(x)) return true;
        return false;
    }
}
