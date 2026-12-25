"""Makes holidays.json.gz, the list of public holidays the hub's calendar offers.

    node second.js 2026 2028 > second.json && python build.py second.json holidays.json.gz [the last list [awqaf.json]]

When a government's site can't be read, its days are taken from the last list, for at most KEEP days;
after that they are no longer called official.

Each day says how sure it is, and the hub shows that. In this order:
  official  on the government's own list, read by this program, or in its announcement (announced.json)
  law       a fixed day in the government's own words, without a list for the year: it can still be moved
  expected  depends on the moon or is worked out beforehand, and isn't announced yet
  agree     no list of the government's is read here; two collections made separately have it
  one       only one collection has it, or the second has no such place
A government's list wins over everything: a day that isn't on it isn't in the result.

The list also says when each Hijri month begins: hijri.py.
"""
import csv, datetime as dt, gzip, io, json, os, re, subprocess, sys, warnings
import unicodedata
import holidays
from hijri import eids, hijri

warnings.simplefilter("ignore")
NOW = dt.datetime.now(dt.timezone.utc)
YEARS = range(NOW.year, NOW.year + 3)
KEEP = 45
MOON = re.compile(r"\b(eid|mawlid|mawlood|ashura|arafa[ht]?|ramadan|isra|muharram|hari raya|prophet|islamic new year|hijri|nuzul|laylat|lailat|feast of (the )?sacrifice|tabaski|korite|tasu'?a|arbaeen|bairam|bayram)\b", re.I)


def get(url):
    p = subprocess.run(["curl", "-fsSL", "--proto", "=https", "--proto-redir", "=https", "-m", "40", "--retry", "2", "--max-filesize", "9000000", "-A", "holiday-list", url], capture_output=True, check=True)
    return p.stdout


def day(s):
    s = s.replace("-", "").replace("/", "")
    return dt.date(int(s[:4]), int(s[4:6]), int(s[6:8]))


def ics(b):
    text, out = re.sub(r"\r?\n[ \t]", "", b.decode("utf-8-sig")), {}
    for e in text.split("BEGIN:VEVENT")[1:]:
        a, z = re.search(r"DTSTART[^:\n]*:(\d{8})", e), re.search(r"DTEND[^:\n]*:(\d{8})", e)
        d, name = day(a[1]), re.search(r"SUMMARY[^:\n]*:(.*)", e)[1].strip().replace("\\,", ",")
        for i in range(max(1, (day(z[1]) - d).days if z else 1)):
            out[d + dt.timedelta(i)] = name
    return out


def uk():
    d = json.loads(get("https://www.gov.uk/bank-holidays.json"))
    out = {"GB-" + s: {day(e["date"]): e["title"].replace("\u2019", "'") + (" (substitute day)" if e["notes"] == "Substitute day" else "") for e in d[k]["events"]} for k, s in (("england-and-wales", "ENG"), ("scotland", "SCT"), ("northern-ireland", "NIR"))}
    out["GB-WLS"] = out["GB-ENG"]
    out["GB"] = {k: v for k, v in out["GB-ENG"].items() if k in out["GB-SCT"] and k in out["GB-NIR"]}
    return out


FRANCE = {"": "metropole", "57": "alsace-moselle", "67": "alsace-moselle", "68": "alsace-moselle", "6AE": "alsace-moselle", "GP": "guadeloupe", "971": "guadeloupe", "GF": "guyane", "GY": "guyane", "973": "guyane", "RE": "la-reunion", "974": "la-reunion", "MQ": "martinique", "972": "martinique", "YT": "mayotte", "976": "mayotte", "NC": "nouvelle-caledonie", "PF": "polynesie-francaise", "BL": "saint-barthelemy", "MF": "saint-martin", "PM": "saint-pierre-et-miquelon", "WF": "wallis-et-futuna"}


def france():
    lists = {z: {day(k): v for k, v in json.loads(get(f"https://calendrier.api.gouv.fr/jours-feries/{z}.json")).items()} for z in sorted(set(FRANCE.values()))}
    return {"FR" + ("-" + s if s else ""): lists[z] for s, z in FRANCE.items() if not s or s in holidays.FR.subdivisions}


def japan():
    out = {}
    for r in csv.reader(io.StringIO(get("https://www8.cao.go.jp/chosei/shukujitsu/syukujitsu.csv").decode("shift_jis"))):
        if r and r[0][:1].isdigit():
            y, m, d = map(int, r[0].split("/"))
            out[dt.date(y, m, d)] = r[1]
    return {"JP": out}


def hongkong():
    d = json.loads(get("https://www.1823.gov.hk/common/ical/en.json").decode("utf-8-sig"))
    return {"HK": {day(e["dtstart"][0]): e["summary"] for e in d["vcalendar"][0]["vevent"]}}


def singapore():
    page, out = get("https://www.mom.gov.sg/employment-practices/public-holidays").decode("utf-8", "replace"), {}
    for path in sorted(set(re.findall(r'href="(/-/media/mom/documents/employment-practices/public-holidays/[\w.-]+\.ics)"', page))):
        out.update(ics(get("https://www.mom.gov.sg" + path)))
    return {"SG": out}


OFFICIAL = [
    ("GOV.UK", "https://www.gov.uk/bank-holidays", uk),
    ("The French government's calendar", "https://calendrier.api.gouv.fr/jours-feries/", france),
    ("Cabinet Office of Japan", "https://www8.cao.go.jp/chosei/shukujitsu/gaiyou.html", japan),
    ("Hong Kong government, 1823", "https://www.1823.gov.hk/", hongkong),
    ("US Office of Personnel Management", "https://www.opm.gov/policy-data-oversight/pay-leave/federal-holidays/", lambda: {"US": ics(get("https://www.opm.gov/policy-data-oversight/pay-leave/federal-holidays/holidays.ics"))}),
    ("Singapore Ministry of Manpower", "https://www.mom.gov.sg/employment-practices/public-holidays", singapore),
]

# What a government says about every year, read by a person: fixed days, and what else to know.
LAW = {
    "AE": {
        "days": {(1, 1), (12, 2), (12, 3)},
        "source": "The UAE government's portal, page of 29 October 2026",
        "url": "https://u.ae/en/information-and-services/public-holidays-and-religious-affairs/public-holidays",
        "note": "Eid, Arafah Day, the Hijri New Year and the Prophet's birthday follow the moon and are announced shortly before. If Ramadan has 30 days, its last day is a holiday too.",
    },
}
LAW["AE+gov"] = LAW["AE"]


def collection(code, region, gov):
    """{day: (name, is it only an estimate)} for the years here, from the first collection."""
    c = getattr(holidays, code)
    lang = next((x for x in ("en_US", "en_GB", "en") if x in c.supported_languages), None)
    more = {"language": lang} if lang else {}
    if gov:
        more["categories"] = ("public", "government")
    out = {}
    for d, name in holidays.country_holidays(code, subdiv=region, years=list(YEARS), **more).items():
        if d.year in YEARS:
            plain = re.sub(r"\s*\(([^()]*,\s*)?estimated\)|\s*\(estimated\)", "", name)
            out[d] = (plain, plain != name or (d > NOW.date() and bool(MOON.search(name))))
    return out


def official(last):
    """The governments' lists, each checked: a page that changed or broke must not become holidays."""
    lists, src, read, wrong = {}, {}, {}, []
    for name, url, fn in OFFICIAL:
        try:
            good = {}
            for place, days in fn().items():
                years = {}
                for y in YEARS:
                    mine = {d for d in days if d.year == y}
                    other = set(collection(*split(place)))
                    other = {d for d in other if d.year == y}
                    if not mine and y > NOW.year + (NOW.month > 9):
                        continue  # not published yet
                    if not 5 <= len(mine) <= 40 or len(mine - other) > 4 or len({d for d in other - mine if d.weekday() < 5}) > 4:
                        raise ValueError(f"{place} {y}: {len(mine)} days, {len(mine - other)} of them in no collection, {len(other - mine)} missing")
                    years[y] = {d: days[d] for d in mine}
                good[place] = years
            read[name] = NOW.date().isoformat()
        except Exception as e:  # one source that fails must not stop the others
            wrong.append(f"{name}: {type(e).__name__}: {e}")
            good, read[name] = {}, last.get("read", {}).get(name, "2000-01-01")
            if (NOW.date() - dt.date.fromisoformat(read[name])).days <= KEEP:
                for p in last["places"]:
                    if p.get("official", {}).get("name") == name:
                        told = {a["day"] for a in p.get("announced", ())}
                        years = {}
                        for d, n, how in p["days"]:
                            if how == "official" and d not in told and int(d[:4]) in YEARS:
                                years.setdefault(int(d[:4]), {})[dt.date.fromisoformat(d)] = last["names"][n]
                        good[p["id"]] = years
        lists.update({p: y for p, y in good.items() if y})
        src.update({p: (name, url) for p, y in good.items() if y})
    return lists, src, read, wrong


def split(place):
    gov = place.endswith("+gov")
    code, _, region = place.removesuffix("+gov").partition("-")
    return code, region or None, gov


def plain(place):
    """A place's id in the list: some regions have no code, only a name, which may have spaces and accents."""
    s = unicodedata.normalize("NFKD", place).encode("ascii", "ignore").decode()
    return re.sub(r"[^A-Za-z0-9+-]+|(?<=...)-", "_", s)


def main(second_file, out_file, last_file="", seen_file=""):
    both = json.load(open(second_file))
    second, countries = both["days"], both["countries"]
    last = json.loads(gzip.decompress(open(last_file, "rb").read())) if last_file and os.path.exists(last_file) else {}
    lists, src, read, wrong = official(last)
    told, said = {}, json.load(open("announced.json"))
    seen = json.load(open(seen_file)) if seen_file and os.path.exists(seen_file) and os.path.getsize(seen_file) else None
    moon, more = hijri(YEARS, get, both["umalqura"], said, {**last.get("hijri", {}), "read": last.get("read", {})}, seen, NOW, read)
    wrong += more
    for p in ("AE", "AE+gov"):
        told[p] = eids(moon)
    for a in said:
        for p in a["places"]:
            for d, name in a.get("days", {}).items():
                told.setdefault(p, {})[dt.date.fromisoformat(d)] = (name, a["source"], a["url"])
    names, index, places = [], {}, []

    def num(name):
        return index.setdefault(name, len(names)) if name in index else (names.append(name), index.setdefault(name, len(names) - 1))[1]

    for code in holidays.list_supported_countries(include_aliases=False):
        c = getattr(holidays, code)
        labels = {}
        for alias, s in (c.subdivisions_aliases or {}).items():
            labels.setdefault(s, alias)
        ids = [code] + ([code + "+gov"] if "government" in c.supported_categories else []) + [f"{code}-{s}" for s in c.subdivisions]
        for place in ids:
            _, region, gov = split(place)
            have, law, said = collection(code, region, gov), LAW.get(place, {}), told.get(place, {})
            b = second.get(place.removesuffix("+gov"), second.get(code))
            days = {}
            for y in YEARS:
                listed = lists.get(place, {}).get(y)
                if listed:
                    for d, name in listed.items():
                        days[d] = (have[d][0] if d in have and not name.isascii() or place == "FR" and d in have else name, "official")
                    continue
                for d, (name, guess) in have.items():
                    if d.year == y:
                        how = "expected" if guess else "law" if (d.month, d.day) in law.get("days", ()) else "agree" if b and d.isoformat() in b else "one"
                        days[d] = (name, how)
            said = {d: v for d, v in said.items() if d.year in YEARS}
            for d, v in said.items():  # what was only worked out for the same holiday gives way
                stem = v[0].removesuffix(" Holiday")
                days = {x: n for x, n in days.items() if not (n[1] == "expected" and n[0].removesuffix(" Holiday") == stem and abs((x - d).days) < 7)}
            days.update({d: (v[0], "official") for d, v in said.items()})
            p = {"id": plain(place), "country": countries[code], "days": [[d.isoformat(), num(n), how] for d, (n, how) in sorted(days.items())]}
            if region:
                p["region"] = labels.get(region, region)
            if place in src:
                p["official"] = {"name": src[place][0], "url": src[place][1], "to": max(lists[place])}
            elif law:
                p["law"] = {"name": law["source"], "url": law["url"]}
                p["note"] = law["note"]
            if said:
                p["announced"] = [{"day": d.isoformat(), "name": v[1], "url": v[2]} for d, v in sorted(said.items())]
            if b is None:
                p["alone"] = True
            places.append(p)
    out = {"made": NOW.isoformat(timespec="seconds"), "from": YEARS[0], "to": YEARS[-1], "names": names, "places": places, "hijri": moon, "read": read}
    body = json.dumps(out, ensure_ascii=False, separators=(",", ":")).encode()
    open(out_file, "wb").write(gzip.compress(body, 9, mtime=0))
    count = {}
    for p in places:
        for d in p["days"]:
            count[d[2]] = count.get(d[2], 0) + 1
    print(len(places), "places,", count)
    print("official lists for", ", ".join(sorted(lists)))
    for a in moon["by"]:
        print("Hijri months,", a["id"], *(f"{k}={v[0]}/{v[1]}" for k, v in a["known"].items() if abs((dt.date.fromisoformat(v[0]) - NOW.date()).days) < 110))
    for w in wrong:
        print("::warning::couldn't read", w)
    old = {(p["id"], d[0], last["names"][d[1]], d[2]) for p in last.get("places", ()) for d in p["days"] if "-" not in p["id"]}
    new = {(p["id"], d[0], names[d[1]], d[2]) for p in places for d in p["days"] if "-" not in p["id"]}
    if old:
        for word, some in (("new", new - old), ("gone", old - new)):
            for x in sorted(some)[:200]:
                print(word, *x, sep=" | ")


if __name__ == "__main__":
    main(*sys.argv[1:5])
