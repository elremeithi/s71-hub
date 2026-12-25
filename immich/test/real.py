#!/usr/bin/env python3
"""The photo folder with a real Immich, from its makers' own image and compose file.

  real.py <Immich's compose folder> <Shelf's folder> <hub>

Makes the folder in the hub, starts Immich with it read-only, connects the two with a key that has
only the rights the page lists, drops photos, and looks in Immich for their days and places. One
photo has no place: a Google export brought into the Timeline knows where it was. Then Immich is
thrown away and set up again from the photo folder alone, as the guide in it says.
"""
import http.cookiejar, json, os, re, subprocess, sys, time, urllib.error, urllib.request

COMPOSE, SHELF, HUB = sys.argv[1:4]
IMMICH = "http://127.0.0.1:2283"
BASE = os.path.join(SHELF, "Photos")
PW = os.environ["HUB_PASSWORD"]
bad = []


def ok(what, good, more=""):
    print(("ok   " if good else "FAIL ") + what + (f": {more}" if more != "" else ""), flush=True)
    if not good:
        bad.append(what)
    return good


class Site:
    def __init__(self, base, **headers):
        self.base, self.headers = base, headers
        self.open = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar())).open

    def raw(self, method, path, body=None, type="application/json"):
        if body is not None and not isinstance(body, bytes):
            body = json.dumps(body).encode()
        r = urllib.request.Request(self.base + path, body, {"Content-Type": type, "X-S71": "1", **self.headers}, method=method)
        try:
            with self.open(r, timeout=90) as a:
                return a.status, a.read()
        except urllib.error.HTTPError as e:
            return e.code, e.read()

    def __call__(self, method, path, body=None):
        st, b = self.raw(method, path, body)
        if st >= 300:
            raise RuntimeError(f"{method} {path}: HTTP {st} {b[:400]!r}")
        return json.loads(b) if b[:1] in (b"{", b"[") else None


def until(what, fn, most=120, every=3):
    end, last = time.time() + most, None
    while time.time() < end:
        try:
            v = fn()
            if v:
                return v
        except Exception as e:
            last = e
        time.sleep(every)
    raise RuntimeError(f"{what} didn't happen in {most} s" + (f": {last}" if last else ""))


def compose(*a):
    subprocess.run(["docker", "compose", "--progress", "quiet", *a], cwd=COMPOSE, check=True)


def pic(name, colour, *tags):
    """A photo as a camera makes it, moved in whole"""
    from PIL import Image
    at = os.path.join(SHELF, name)
    Image.effect_noise((800, 600), 90).convert("RGB").resize((1600, 1200)).save(at, quality=90)
    if tags:
        subprocess.run(["exiftool", "-q", "-overwrite_original", *tags, at], check=True)
    os.rename(at, os.path.join(BASE, "Drop here", name))


def place(lat, lon):
    return [f"-GPSLatitude={abs(lat)}", f"-GPSLatitudeRef={'N' if lat >= 0 else 'S'}", f"-GPSLongitude={abs(lon)}", f"-GPSLongitudeRef={'E' if lon >= 0 else 'W'}"]


def taken(when, zone="+04:00"):
    return [f"-DateTimeOriginal={when}", f"-OffsetTimeOriginal={zone}"]


hub = Site(HUB)
hub("POST", "/api/login", {"user": "admin", "password": PW})
hub("PUT", "/api/services/timeline", {"on": True})

# ---- where the phone was, from an old Google export ----
at = lambda h, m, lat, lon: {"latitudeE7": int(lat * 1e7), "longitudeE7": int(lon * 1e7), "accuracy": 15, "timestamp": f"2023-02-11T{h:02d}:{m:02d}:00Z"}
export = {"locations": [at(8, m, 24.4539, 54.3773) for m in range(0, 60, 5)] + [at(9, m, 24.4539, 54.3773) for m in range(0, 60, 5)]}
hub("POST", "/api/timeline/google/file?new=1&one=1", export)
print("Google export:", {k: v for k, v in hub("GET", "/api/timeline/google").items() if k != "dots"})
hub("POST", "/api/timeline/google")
until("the export to be kept", lambda: not hub("GET", "/api/timeline/google")["keeping"], 20, .5)

# ---- the folder, then Immich with it, read-only ----
v = hub("POST", "/api/immich/folder", {"folder": "Photos"})
rights = v["rights"]
compose("up", "-d", "--quiet-pull", "immich-server")
im = Site(IMMICH)
until("Immich", lambda: im("GET", "/api/server/ping"), 240)
print("Immich", im("GET", "/api/server/version"))
im("POST", "/api/auth/admin-sign-up", {"email": "sam@example.com", "name": "Sam", "password": "immich-test-pw"})


def sign_in():
    s = Site(IMMICH)
    s.headers["Authorization"] = "Bearer " + s("POST", "/api/auth/login", {"email": "sam@example.com", "password": "immich-test-pw"})["accessToken"]
    return s


im = sign_in()
key = im("POST", "/api/api-keys", {"name": "RaidPilot", "permissions": rights})["secret"]
ok("a key with the rights on the page", bool(key), ", ".join(rights))

st, b = hub.raw("POST", "/api/immich/connect", {"url": "127.0.0.1:2283", "key": "wrong"})
ok("a wrong key is refused", st >= 400 and b"doesn't accept this key" in b.replace(b"\\u0027", b"'"), b[:120])
hub("POST", "/api/immich/connect", {"url": "127.0.0.1:2283", "key": key})
v = hub("GET", "/api/immich")
ok("connected", v["immich"]["version"] and not v["immich"]["error"], v["immich"]["version"])
st, b = hub.raw("POST", "/api/immich/library", {"path": "/mnt/elsewhere"})
ok("a folder that Immich's container doesn't have", st >= 400 and b"see a folder at /mnt/elsewhere" in b, b[:200])
hub("POST", "/api/immich/library", {"path": "/mnt/photos"})
hub("POST", "/api/immich/library", {"path": "/mnt/photos"})
libs = im("GET", "/api/libraries")
ok("one library in Immich", len(libs) == 1 and libs[0]["importPaths"] == ["/mnt/photos"], [(l["name"], l["importPaths"]) for l in libs])

# ---- photos ----
pic("IMG_2041.jpg", 28, *taken("2026:12:20 17:42:10"), *place(25.1972, 55.2744))
pic("IMG_2050.jpg", 130, *taken("2026:12:22 00:15:00"), *place(24.7966, 56.1175))
pic("beach.jpg", 220, *taken("2026:08:03 11:00:00", "+02:00"), *place(43.7384, 7.4246))
pic("IMG_0007.jpg", 60, *taken("2023:02:11 12:30:00"))  # no place: the export says Abu Dhabi
pic("IMG-20261218-WA0007.jpg", 300)                      # only its name has a day
want = {"2026/2026-12-20 Dubai/IMG_2041.jpg": (25.1972, 55.2744), "2026/2026-12-22 Hatta/IMG_2050.jpg": (24.7966, 56.1175), "2026/2026-08-03 Monaco/beach.jpg": (43.7384, 7.4246),
        "2023/2023-02-11 Abu Dhabi/IMG_0007.jpg": (24.4539, 54.3773), "2026/2026-12-18/IMG-20261218-WA0007.jpg": None}
lib = lambda p: os.path.join(BASE, "Library", p)
until("sorting", lambda: all(os.path.exists(lib(p)) for p in want), 150)
ok("sorted into days and places", True, sorted(want))


def assets(s, n):
    def got():
        l = s("POST", "/api/search/metadata", {"withExif": True, "size": 100})["assets"]["items"]
        return l if len(l) >= n and all((a.get("exifInfo") or {}).get("dateTimeOriginal") for a in l) else None
    return {re.sub("^/mnt/photos/", "", a["originalPath"]): a for a in until(f"{n} photos in Immich", got, 240)}


t = time.time()
seen = assets(im, len(want))  # RaidPilot tells Immich by itself, after a minute without new photos
ok("Immich shows all of them by itself", set(seen) == set(want), f"{time.time() - t:.0f} s after sorting")
for p, spot in want.items():
    a = seen.get(p)
    if not a:
        continue
    e = a["exifInfo"]
    day = re.search(r"\d{4}-\d\d-\d\d", p).group(0)
    ok("the day in Immich is the folder's: " + p, a["localDateTime"].startswith(day), a["localDateTime"])
    if spot:
        ok("the place in Immich: " + p, e["latitude"] is not None and abs(e["latitude"] - spot[0]) < .01 and abs(e["longitude"] - spot[1]) < .01, (e["latitude"], e["longitude"], e.get("city")))

# ---- an album and a favourite, then a try to delete ----
two = [seen["2026/2026-08-03 Monaco/beach.jpg"]["id"], seen["2023/2023-02-11 Abu Dhabi/IMG_0007.jpg"]["id"]]
im("POST", "/api/albums", {"albumName": "Seaside", "assetIds": two})
im("PUT", "/api/assets", {"ids": two[:1], "isFavorite": True})
gone = seen["2026/2026-12-18/IMG-20261218-WA0007.jpg"]["id"]
print("     deleting for good in Immich: HTTP", im.raw("DELETE", "/api/assets", {"ids": [gone], "force": True})[0])
time.sleep(10)
ok("a photo deleted in Immich is still in the folder", os.path.exists(lib("2026/2026-12-18/IMG-20261218-WA0007.jpg")))

# ---- the copy of Immich's database ----
im("POST", "/api/jobs", {"name": "backup-database"})


def dumped():
    hub("POST", "/api/immich/dump", {})
    l = [n for n in os.listdir(os.path.join(BASE, "Immich backup")) if n.endswith(".sql.gz")]
    return l and max(l)


dump = until("a copy of the database", dumped, 60)
size = os.path.getsize(os.path.join(BASE, "Immich backup", dump))
ok("a copy of Immich's database is in the photo folder", size > 10_000, f"{dump}, {size:,} bytes")
ok("with the guide", os.path.exists(os.path.join(BASE, "Immich backup", "Moving to another PC.txt")))
v = hub("GET", "/api/immich")
ok("the page counts Immich's photos", v["immich"]["library"]["assets"] in (len(want), len(want) - 1), v["immich"]["library"]["assets"])
ok("the page shows no error", not (v["error"] or v["immich"]["error"] or v["immich"]["scanError"] or v["immich"]["dumpError"]), v["immich"])

# ---- another PC: everything of Immich's is gone, only the photo folder is left ----
compose("down", "-v")
subprocess.run(["sudo", "rm", "-rf", os.path.join(COMPOSE, "library"), os.path.join(COMPOSE, "postgres")], check=True)
compose("up", "-d", "immich-server")
new = Site(IMMICH)
until("the new Immich", lambda: new("GET", "/api/server/ping"), 240)
new("POST", "/api/admin/database-backups/start-restore")  # "Restore from backup" on the welcome page
until("the restore page", lambda: new("GET", "/api/admin/maintenance/status").get("active"), 90)
with open(os.path.join(BASE, "Immich backup", dump), "rb") as f:
    body = (b'--x\r\nContent-Disposition: form-data; name="file"; filename="' + dump.encode() + b'"\r\nContent-Type: application/gzip\r\n\r\n' + f.read() + b"\r\n--x--\r\n")
st, b = new.raw("POST", "/api/admin/database-backups/upload", body, "multipart/form-data; boundary=x")
ok("the new Immich takes the file", st < 300, (st, b[:200]))
l = [x["filename"] for x in new("GET", "/api/admin/database-backups")["backups"]]
new("POST", "/api/admin/maintenance", {"action": "restore_database", "restoreBackupFilename": next(n for n in l if dump in n)})


def back():
    s = new("GET", "/api/admin/maintenance/status")
    print("    ", s, flush=True)
    return not s["active"] or s.get("error")


try:
    until("the restore", back, 180, 5)
except RuntimeError as e:
    print("    ", e)
im = until("signing in with the old password", sign_in, 120)
for l in im("GET", "/api/libraries"):
    im("POST", f"/api/libraries/{l['id']}/scan")
time.sleep(30)
again = assets(im, len(want) - 1)
ok("the same photos, not new ones", all(again.get(p, {}).get("id") == seen[p]["id"] and not again[p]["isOffline"] for p in want if seen[p]["id"] != gone), len(again))
albums = im("GET", "/api/albums")
ok("the album is back", [(a["albumName"], a["assetCount"]) for a in albums] == [("Seaside", 2)], [(a["albumName"], a["assetCount"]) for a in albums])
ok("and the favourite", again["2026/2026-08-03 Monaco/beach.jpg"]["isFavorite"])
hub("POST", "/api/immich/scan", {})
v = hub("GET", "/api/immich")
ok("RaidPilot's key works there too", not v["immich"]["error"] and v["immich"]["library"], v["immich"])

print("\n" + ("FAILED: " + "; ".join(bad) if bad else "all fine"))
sys.exit(bool(bad))
