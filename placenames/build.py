"""Makes the files of place names for RaidPilot's Timeline, one per country.

They come from the places of Overture Maps (overturemaps.org), an open collection put out once a
month under the CDLA Permissive 2.0 licence, with parts under Apache 2.0 and CC0. A hub fetches the
whole file of each country its owner picks, so that a name is looked up at home and nobody is asked
what is at a place someone went to.

    python build.py <folder for the files> [AE SA ...]

A file is one line of JSON and then the squares, each packed on its own with gzip:

    {"v": 1, "id": "AE", "made": "2026-12-17", "count": 3, "cell": 0.02, "cells": {"1255,2760": [0, 120]}}

"cells" says where in the rest of the file a square of 0.02 degrees is, and how long. A square has a
line for each place: latitude and longitude in 1/100000 of a degree, kind, name, and its name in
another script or language if there is one, with a tab between them. hub/timeline_names.go reads it.
"""

import gzip
import hashlib
import json
import math
import os
import re
import sys
import urllib.request

import duckdb

BUCKET = "https://overturemaps-us-west-2.s3.us-west-2.amazonaws.com"
CELL = 0.02
MOST = 700 << 20  # the hub takes no larger file (namesMaxFile); the United States have about 420 MB
SURE = 0.5  # Overture's own figure for how sure it is that a place is there


def newest():
    """The newest release: 2026-12-17.0."""
    with urllib.request.urlopen(BUCKET + "/?list-type=2&prefix=release/&delimiter=/", timeout=60) as r:
        found = re.findall(r"<Prefix>release/(\d{4}-\d\d-\d\d\.\d+)/</Prefix>", r.read().decode())
    if not found:
        sys.exit("no release of Overture Maps was found")
    return max(found)


def text(s, most=100):
    s = re.sub(r"[\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069\ufffd]+", " ", s or "").strip()
    return s[:most].strip()


def arabic(s):
    return any("\u0600" <= c <= "\u06ff" for c in s)


def other_name(name, common):
    """The same name in another script: the English one for an Arabic name, or the other way round."""
    names = {k: v for k, v in (common or []) if v and v != name} if isinstance(common, list) else {k: v for k, v in (common or {}).items() if v and v != name}
    for k in (["en"] if arabic(name) else ["ar"]) + ["en"]:
        if k in names:
            return names[k]
    return ""


def write(folder, country, made, rows):
    """rows come sorted by square: (y, x, lat, lon, kind, name, common)."""
    tmp = os.path.join(folder, "body.tmp")
    cells, at, n = {}, 0, 0
    with open(tmp, "wb") as body:
        square, lines = None, []

        def close():
            nonlocal at
            if lines:
                z = gzip.compress("".join(lines).encode(), 9, mtime=0)
                body.write(z)
                cells[square] = [at, len(z)]
                at += len(z)
                lines.clear()

        for y, x, lat, lon, kind, name, common in rows:
            name = text(name)
            if not name:
                continue
            here = f"{y},{x}"
            if here != square:
                close()
                square = here
            lines.append("\t".join((str(round(lat * 1e5)), str(round(lon * 1e5)), text(kind, 40), name, text(other_name(name, common)))) + "\n")
            n += 1
        close()
    if not n:
        os.remove(tmp)
        return None
    head = json.dumps({"v": 1, "id": country, "made": made, "count": n, "cell": CELL, "cells": cells}, separators=(",", ":")).encode() + b"\n"
    path = os.path.join(folder, country.lower() + ".names")
    sha = hashlib.sha256()
    with open(path, "wb") as out, open(tmp, "rb") as body:
        out.write(head)
        sha.update(head)
        while part := body.read(1 << 20):
            out.write(part)
            sha.update(part)
    os.remove(tmp)
    size = os.path.getsize(path)
    if size > MOST:
        print(f"{country} is left out: {size >> 20} MB")
        os.remove(path)
        return None
    return {"id": country, "count": n, "size": size, "made": made, "sha256": sha.hexdigest()}


def expressions(columns):
    """Overture renames columns now and then: what to read for the kind of a place and its state."""
    kind = [e for c, e in (("basic_category", "basic_category"), ("taxonomy", 'taxonomy."primary"'), ("categories", 'categories."primary"')) if c in columns]
    if not kind:
        sys.exit("no column for the kind of a place in " + ", ".join(columns))
    still = "coalesce(operating_status, 'open') <> 'permanently_closed'" if "operating_status" in columns else "true"
    return f"coalesce({', '.join(kind)}, '')", still


def main():
    folder, wanted = sys.argv[1], [c.upper() for c in sys.argv[2:]]
    os.makedirs(folder, exist_ok=True)
    release = newest()
    made = release[:10]
    db = duckdb.connect(os.path.join(folder, "work.duckdb"))
    db.execute("INSTALL httpfs; LOAD httpfs; SET s3_region='us-west-2'; SET preserve_insertion_order=false")
    src = f"read_parquet('s3://overturemaps-us-west-2/release/{release}/theme=places/type=place/*')"
    columns = [r[0] for r in db.execute(f"DESCRIBE SELECT * FROM {src}").fetchall()]
    print("release", release, "columns", *columns)
    kind, still = expressions(columns)
    only = "" if not wanted else "AND country IN (" + ",".join(f"'{c}'" for c in wanted if re.fullmatch("[A-Z]{2}", c)) + ")"
    # A place is a point, so its bounding box is where it is.
    db.execute(f"""
        CREATE TABLE p AS SELECT * FROM (
            SELECT addresses[1].country AS country, (bbox.ymin + bbox.ymax) / 2 AS lat, (bbox.xmin + bbox.xmax) / 2 AS lon,
                   {kind} AS kind, names."primary" AS name, names.common AS common
            FROM {src} WHERE confidence >= {SURE} AND {still}
        ) WHERE length(country) = 2 AND name IS NOT NULL {only}""")
    index = []
    for (country,) in db.execute("SELECT DISTINCT country FROM p ORDER BY 1").fetchall():
        if not re.fullmatch("[A-Z]{2}", country):
            continue
        cur = db.cursor().execute(f"""SELECT floor(lat / {CELL})::INT AS y, floor(lon / {CELL})::INT AS x, lat, lon, kind, name, common
            FROM p WHERE country = ? ORDER BY y, x, name, lat, lon""", [country])

        def rows():
            while part := cur.fetchmany(20000):
                yield from part

        if entry := write(folder, country, made, rows()):
            index.append(entry)
    db.close()
    os.remove(os.path.join(folder, "work.duckdb"))
    if not index:
        sys.exit("no places were found")
    with open(os.path.join(folder, "index.json"), "w") as f:
        json.dump({"v": 1, "countries": index}, f)
    total = sum(e["count"] for e in index)
    print(f"{len(index)} countries, {total:,} places, {sum(e['size'] for e in index) >> 20} MB")
    biggest = sorted(index, key=lambda e: -e["size"])[:5]
    print("largest:", ", ".join(f"{e['id']} {e['size'] >> 20} MB" for e in biggest))
    assert math.isclose(CELL, 0.02)  # a change needs a new "v" in both places


if __name__ == "__main__":
    main()
