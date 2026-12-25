# Towns

`hub/towns.tsv.gz` is the list of towns that names the photo folders (Immich in the menu). It comes
with the hub, so nobody is asked where a photo was taken.

It's made from [GeoNames](https://www.geonames.org) data, which is under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/), as packed in the Python package
[geonamescache](https://pypi.org/project/geonamescache/). `build.py` picks about 92,000 towns, gives
districts the name of their city, and adds how far a town reaches, by the people who live there.

To make it again:

```bash
pip download --no-deps geonamescache -d /tmp/gc
```

```bash
unzip -q /tmp/gc/geonamescache-*.whl -d /tmp/gc/out
```

```bash
python3 towns/build.py /tmp/gc/out/geonamescache/data hub/towns.tsv.gz
```

Then run the test that knows a few places by heart: `go test -run TestTowns .` in `hub`.
