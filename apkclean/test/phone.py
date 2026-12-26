#!/usr/bin/env python3
"""Do cleaned apps still start, and do they still reach their trackers?

Cleans real apps the way RaidPilot does, and starts the original and the cleaned one on an emulated
phone. Its name server is the one of this machine, which writes down what's asked for (dnsmasq).

  phone.py TOOL LIST DNSLOG WORK app.apk...
"""
import json, os, re, subprocess, sys, time

tool, trackers, dnslog, work = sys.argv[1:5]
known = {t["id"]: t for t in json.load(open(trackers))["trackers"]}
bad = []


def run(*a, **k):
    return subprocess.run(a, capture_output=True, text=True, **k)


def adb(*a, ok=True, wait=240):
    r = run("adb", *a, timeout=wait)
    if ok and r.returncode:
        raise SystemExit(f"adb {' '.join(a)}: {r.stdout}{r.stderr}")
    return r.stdout


def java(*a, key=None):
    r = run(tool + "/java/bin/java", "-Xmx1536m", "-XX:+UseSerialGC", "-cp", tool + "/lib/*", "cleaner.Main", *a, stdin=key and open(key))
    if r.returncode:
        raise SystemExit(f"{a[0]}: {r.stdout[-500:]}{r.stderr[-3000:]}")


def use(apk, package, what):
    """Installs the app, starts it, looks around for a while, and says what happened."""
    adb("uninstall", package, ok=False)
    out = run("adb", "install", "-g", apk, timeout=300)
    if out.returncode:
        return {"installed": False, "why": (out.stdout + out.stderr).strip()[-300:]}
    adb("logcat", "-c")
    start = os.path.getsize(dnslog)
    adb("shell", "monkey", "-p", package, "-c", "android.intent.category.LAUNCHER", "1", ok=False)
    alive = []
    for _ in range(6):
        time.sleep(5)
        alive.append(bool(adb("shell", "pidof", package, ok=False).strip()))
    top = adb("shell", "dumpsys activity activities | grep -m1 -E 'topResumedActivity|mResumedActivity'", ok=False)
    log = adb("logcat", "-d", "-v", "brief")
    crash = re.findall(r"^E/AndroidRuntime.*", log, re.M)
    crash = crash if any(package in c for c in crash) else []
    shot = f"{work}/{package}-{what}.png"
    with open(shot, "wb") as f:
        subprocess.run(["adb", "exec-out", "screencap", "-p"], stdout=f)
    with open(dnslog) as f:
        f.seek(start)
        asked = set(re.findall(r"query\[\w+\] (\S+) from", f.read()))
    adb("shell", "am", "force-stop", package)
    adb("uninstall", package, ok=False)
    return {"installed": True, "alive": all(alive), "in front": package in top, "crash": crash[:12], "asked": sorted(asked),
            "cut": len(re.findall("RaidPilot", log))}


def tracker(host, ids):
    return next((i for i in ids for h in known[i].get("hosts", []) if host == h or host.endswith("." + h)), None)


key = work + "/key.pem"
run("openssl", "req", "-x509", "-newkey", "rsa:3072", "-nodes", "-keyout", work + "/k", "-out", work + "/c", "-days", "9999", "-subj", "/CN=test", check=True)
open(key, "w").write(open(work + "/k").read() + open(work + "/c").read())
for app in sys.argv[5:]:
    d = work + "/" + os.path.basename(app) + ".d"
    os.makedirs(d)
    java("scan", trackers, app, d)
    s = json.load(open(d + "/scan.json"))
    # everything that's ticked by itself; and once more with everything there is
    ids = [t["id"] for t in s["trackers"]]
    plans = {"usual": [i for i in ids if not known[i].get("off")], "all": ids}
    print(f"\n=== {s['name']} {s['version']} ({s['package']}, {s['parts']} part(s)): {', '.join(ids)}\n    signs: {', '.join(s['signs'])}")
    before = None
    if s["parts"] == 1:
        before = use(app, s["package"], "original")
        print("  original:", json.dumps({k: v for k, v in before.items() if k != "asked"}))
        print("    trackers asked for:", sorted({h for h in before.get("asked", []) if tracker(h, ids)}))
    for name, plan in plans.items():
        if name == "all" and plan == plans["usual"]:
            continue
        for f in os.listdir(d):
            if f.endswith(".dex"):
                os.remove(f"{d}/{f}")
        json.dump({"trackers": plan, "hosts": []}, open(d + "/plan.json", "w"))
        out = f"{d}/{name}.apk"
        java("clean", trackers, app, d, d + "/plan.json", out, key=key)
        r = json.load(open(d + "/report.json"))
        after = use(out, s["package"], name)
        still = sorted({h for h in after.get("asked", []) if tracker(h, plan)})
        print(f"  {name} ({len(plan)} cut): {json.dumps({k: v for k, v in r.items() if v})}\n    {json.dumps({k: v for k, v in after.items() if k != 'asked'})}\n    trackers asked for: {still}")
        if r["left"]:
            bad.append(f"{s['name']} {name}: {r['left']} calls left")
        if still:
            bad.append(f"{s['name']} {name}: still asks for {still}")
        good = before is None or before.get("alive")
        if not after["installed"] or good and not after["alive"] or after.get("crash") and not (before or {}).get("crash"):
            (bad if name == "usual" else print("    (this one is only for information)") or []).append(f"{s['name']} {name}: doesn't run")
print("\nPROBLEMS:\n  " + "\n  ".join(bad) if bad else "\nAll fine")
sys.exit(bool(bad))
