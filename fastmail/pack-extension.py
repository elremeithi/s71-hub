#!/usr/bin/env python3
"""Packs the extension: pack-extension.py <folder> <file.xpi>. Its version is the time, because
Firefox only takes a new copy into a profile it knows when the version is higher."""
import json
import pathlib
import sys
import time
import zipfile

src, out = pathlib.Path(sys.argv[1]), sys.argv[2]
now = time.gmtime()
manifest = json.loads((src / "manifest.json").read_text())
manifest["version"] = f"{now.tm_year}.{now.tm_yday}.{now.tm_hour * 60 + now.tm_min}.{now.tm_sec}"
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for f in sorted(src.iterdir()):
        z.writestr(f.name, json.dumps(manifest) if f.name == "manifest.json" else f.read_bytes())
