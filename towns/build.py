#!/usr/bin/env python3
"""Makes hub/towns.tsv.gz: which town a point is in, for the names of photo folders.

  pip download --no-deps geonamescache && unzip geonamescache-*.whl
  python3 build.py geonamescache/data ../hub/towns.tsv.gz

One line for each place with 5,000 people or more, and smaller ones (islands, resorts) where there is
none of those within 12 km: lat, lon, reach (in 100 m), country, time zone, name. A district has the
name of its city, so photos from Dubai Marina are photos from Dubai. The time zones and countries come
first, each with its number or code.
"""
import gzip, io, json, math, os, sys, unicodedata

DATA, OUT = sys.argv[1:3]
# Cities that people name for a wider area than their size says: GeoNames id -> km.
WIDE = {292223: 45, 292968: 40}  # Dubai, Abu Dhabi
CITY = {"AE"}                    # "Al Ain City" is Al Ain


def km(a, b):
    x = math.radians(b[1] - a[1]) * math.cos(math.radians((a[0] + b[0]) / 2))
    return math.hypot(x, math.radians(b[0] - a[0])) * 6371


def plain(name, cc, langs):
    """Arabic, Persian and Urdu names come with marks nobody types: Ḩattā is Hatta"""
    if langs.split("-")[0].split(",")[0] in ("ar", "fa", "ur", "ps"):
        name = "".join(c for c in unicodedata.normalize("NFKD", name) if not unicodedata.combining(c) and c not in "‘’ʿʾ`")
    if cc in CITY and name.endswith(" City") and name.count(" ") > 1:
        name = name[:-5]
    return unicodedata.normalize("NFC", " ".join(name.split()))


countries = json.load(open(os.path.join(DATA, "countries.json")))
towns = [t for t in json.load(open(os.path.join(DATA, "cities500.json"))).values() if t["population"] >= 500]
towns.sort(key=lambda t: (-t["population"], t["geonameid"]))
grid, near, kept = {}, {}, []
zones = {z: i for i, z in enumerate(sorted({t["timezone"] for t in towns}))}
for t in towns:
    at, cc, pop = (t["latitude"], t["longitude"]), t["countrycode"], t["population"]
    if pop < 5000:
        w = max(1, math.ceil(.12 / max(.05, math.cos(math.radians(at[0]))) / .2))
        cy, cx = math.floor(at[0] / .2), math.floor(at[1] / .2)
        if any(km(at, o) < 12 for y in range(-1, 2) for x in range(-w, w + 1) for o in near.get((cy + y, cx + x), ())):
            continue
    near.setdefault((math.floor(at[0] / .2), math.floor(at[1] / .2)), []).append(at)
    kept.append(t)
    best = None
    for y in range(-1, 2):
        for x in range(-1, 2):
            for c in grid.get((math.floor(at[0]) + y, math.floor(at[1]) + x), ()):
                d = km(at, c["at"])
                if c["cc"] == cc and c["admin"] == t["admin1code"] and c["pop"] >= 4 * pop and d <= c["reach"] and (best is None or d / c["reach"] < best[0]):
                    best = (d / c["reach"], c["name"])
    name = best[1] if best else plain(t["name"], cc, countries.get(cc, {}).get("languages", ""))
    if not best:
        c = {"at": at, "cc": cc, "admin": t["admin1code"], "pop": pop, "name": name, "reach": WIDE.get(t["geonameid"], .009 * math.sqrt(pop))}
        grid.setdefault((math.floor(at[0]), math.floor(at[1])), []).append(c)
    t["out"] = f"{at[0]:.4f}\t{at[1]:.4f}\t{round(min(.004 * math.sqrt(pop), 8) * 10)}\t{cc}\t{zones[t['timezone']]}\t{name}"

out = io.StringIO()
for cc, c in sorted(countries.items()):
    out.write(f"{cc}\t{c['name']}\n")
out.write("\n" + "\n".join(zones) + "\n\n")
for t in sorted(kept, key=lambda t: (t["latitude"], t["longitude"], t["geonameid"])):
    out.write(t["out"] + "\n")
with open(OUT, "wb") as f, gzip.GzipFile(fileobj=f, mode="wb", compresslevel=9, mtime=0, filename="") as z:
    z.write(out.getvalue().encode())
print(len(kept), "places,", len({t["out"].split("\t", 5)[5] for t in kept}), "names,", os.path.getsize(OUT), "bytes")
