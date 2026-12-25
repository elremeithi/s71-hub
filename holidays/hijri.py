"""When each Hijri month begins, by the authority that says so. Used by build.py.

Countries begin the same month on different days: most of the authorities here look for the new moon
on the 29th and announce the next month that evening. So every month start says how sure it is:

  announced  the authority said so, or its own page shows the date of a day in that month
  calendar   it's in the authority's published calendar
  expected   (made by the hub) not announced, or the announcement wasn't read: worked out beforehand

What is worked out follows Umm al-Qura, Saudi Arabia's calculated calendar. It is read from two
copies made separately, which must agree. A start that is more than two days from it is refused.

Only what an authority says is in the list ("known"). The hub fills in the rest, so that a month
always has 29 or 30 days: see hub/hijri.go.
"""
import datetime as dt, html, json, re, unicodedata
from zoneinfo import ZoneInfo
from hijridate import Hijri

DAY = dt.timedelta(1)
SIGHTED = (9, 10, 12)  # Ramadan, Shawwal and Dhu al-Hijjah: the months whose start is always announced


def key(y, m):
    return f"{y}-{m:02}"


def base(years, other):
    """Umm al-Qura for whole Hijri years around the years of the list, from both copies."""
    out = {}
    for y in range(years[0] - 579, years[-1] - 577):
        for m in range(1, 13):
            out[key(y, m)] = Hijri(y, m, 1).to_gregorian()
    wrong = [k for k, d in out.items() if other.get(k) != d.isoformat()]
    if wrong:
        raise ValueError(f"the two copies of Umm al-Qura differ: {wrong[:5]}")
    return {k: dt.date(d.year, d.month, d.day) for k, d in out.items()}


def plain(s):
    """Text of a page without tags, Arabic vowel marks and long lines, and with digits as 0-9."""
    s = html.unescape(re.sub(r"<[^>]+>", " ", re.sub(r"(?s)<(script|style)\b.*?</\1>", " ", s)))
    s = "".join(str(unicodedata.digit(c)) if c.isdigit() else c for c in unicodedata.normalize("NFKC", s) if unicodedata.category(c) != "Mn" and c != "\u0640")
    return re.sub(r"\s+", " ", s)


def numbers(words, first=1):
    return {n: i for i, w in enumerate(words, first) for n in w.split("|")}


AR_HIJRI = numbers(["محرم|المحرم", "صفر", "ربيع الأول|ربيع الاول", "ربيع الآخر|ربيع الاخر|ربيع الثاني", "جمادى الأولى|جمادى الاولى", "جمادى الآخرة|جمادى الاخرة|جمادى الثانية", "رجب", "شعبان", "رمضان", "شوال", "ذو القعدة|ذي القعدة", "ذو الحجة|ذي الحجة"])
AR_MONTH = numbers(["يناير", "فبراير", "مارس", "أبريل|ابريل|إبريل", "مايو|ماي", "يونيو", "يوليو|يوليوز", "أغسطس|اغسطس|غشت", "سبتمبر|شتنبر", "أكتوبر|اكتوبر", "نوفمبر|نونبر", "ديسمبر|دجنبر"])
TR_HIJRI = numbers(["Muharrem", "Safer", "Rebiulevvel", "Rebiulahir", "Cemaziyelevvel", "Cemaziyelahir", "Recep", "Şaban", "Ramazan", "Şevval", "Zilkade", "Zilhicce"])
TR_MONTH = numbers(["Ocak", "Şubat", "Mart", "Nisan", "Mayıs", "Haziran", "Temmuz", "Ağustos", "Eylül", "Ekim", "Kasım", "Aralık"])
MY_MONTH = numbers(["Jan", "Feb", "Mac|Mar", "Apr", "Mei|May", "Jun", "Jul", "Ogos|Aug", "Sep", "Okt|Oct", "Nov", "Dis|Dec"])
EN_MONTH = numbers(["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"])
WEEK = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]


def words(names):
    return "(" + "|".join(sorted(map(re.escape, names), key=len, reverse=True)) + ")"


def starts(pairs):
    """{month: start} from (hijri year, month, day, date). Every day must point at the same start."""
    out = {}
    for y, m, d, day in pairs:
        if not 1 <= d <= 30 or out.setdefault(key(y, m), day - (d - 1) * DAY) != day - (d - 1) * DAY:
            raise ValueError(f"{day} as {d}/{m}/{y} doesn't fit the days before it")
    return out


# ---------- each authority ----------

def turkey(get):
    t = plain(get("https://namazvakitleri.diyanet.gov.tr/tr-TR/9206/ankara-icin-namaz-vakti").decode())
    rows = re.findall(rf"(\d\d) {words(TR_MONTH)} (\d{{4}}) \S+ (\d{{1,2}}) {words(TR_HIJRI)} (\d{{4}})", t)
    if len(rows) < 300:
        raise ValueError(f"only {len(rows)} days")
    got = starts((int(hy), TR_HIJRI[hm], int(hd), dt.date(int(y), TR_MONTH[m], int(d))) for d, m, y, hd, hm, hy in rows)
    return {k: (d, "calendar") for k, d in got.items()}


def malaysia(get, today):
    d = json.loads(get("https://www.e-solat.gov.my/index.php?r=esolatApi/takwimsolat&period=year&zone=WLY01"))["prayerTime"]
    if len(d) < 300:
        raise ValueError(f"only {len(d)} days")
    pairs = []
    for x in d:
        day, m, y = x["date"].split("-")
        hy, hm, hd = map(int, x["hijri"].split("-"))
        pairs.append((hy, hm, hd, dt.date(int(y), MY_MONTH[m], int(day))))
    # The year is out beforehand, but Ramadan and both Eids are settled by the sighting.
    return {k: (s, "expected" if s > today and int(k[5:]) in SIGHTED else "calendar") for k, s in starts(pairs).items()}


def morocco(get, today):
    raw = get("https://www.habous.gov.ma/").decode("utf-8")
    t = plain(raw) + " " + plain(" ".join(re.findall(r'alt="([^"]*)"', raw)))
    out = []
    for d, m, y, gd, gm, gy in re.findall(rf"خطبة ليوم (\d{{1,2}}) {words(AR_HIJRI)} (\d{{4}})\s?ه\S* الموافق ل\S* (\d{{1,2}}) {words(AR_MONTH)} (\d{{4}})", t):
        out.append((int(y), AR_HIJRI[m], int(d), dt.date(int(gy), AR_MONTH[gm], int(gd))))
    for m, y, gd, gm, gy in re.findall(rf"فاتح {words(AR_HIJRI)} (\d{{4}})\s?ه\S*\s?:? \S+ (\d{{1,2}}) {words(AR_MONTH)} (\d{{4}})", t):
        out.append((int(y), AR_HIJRI[m], 1, dt.date(int(gy), AR_MONTH[gm], int(gd))))
    # A sermon can be put there before its Friday, and the month's start isn't known then.
    out = [p for p in out if p[3] <= today]
    if not out:
        raise ValueError("no date on the page")
    return {k: (d, "announced") for k, d in starts(out).items()}


def uae_page(seen, now):
    """The date the authority's home page shows its visitors, read by awqaf.js in a browser."""
    here = now.astimezone(ZoneInfo("Asia/Dubai"))
    t = plain(seen["text"])
    m = re.search(rf"\b(\d{{1,2}}) {words(AR_HIJRI)} (\d{{4}})\s*(?:هـ?)?\s+(\d{{1,2}}) {words(AR_MONTH)} (\d{{4}})", t)
    if not m:
        raise ValueError(f"no date in {t[:80]!r}")
    day = dt.date(int(m[6]), AR_MONTH[m[5]], int(m[4]))
    if day != here.date() or not 5 <= here.hour < 17:  # the Hijri day begins at sunset
        raise ValueError(f"the page says {day}, read at {here:%Y-%m-%d %H:%M}")
    return {k: (d, "announced") for k, d in starts([(int(m[3]), AR_HIJRI[m[2]], int(m[1]), day)]).items()}


NOT_SAID = re.compile(r"astronom|likely|expect|predict|project|calculat|probab|possib|\bmay\b (?!\d)|academy|observator|saudi|qatar|oman|kuwait|bahrain|egypt|\?", re.I)
FIRST = re.compile(rf"\b{words(WEEK)}(?:,? (\d{{1,2}})(?:st|nd|rd|th)? {words(EN_MONTH)})?,? (?:marks |is |as |to be )?(?:the )?first day of (?:the )?(?:holy month of |blessed )?(Ramadan|Eid Al[- ]Fitr|Eid Al[- ]Adha)\b", re.I)
BEGIN = re.compile(rf"\bUAE Council for Fatwa (?:confirms|announces)\b.*\bEid Al[- ]Adha to begin on (\d{{1,2}})(?:st|nd|rd|th)? {words(EN_MONTH)}\b", re.I)


def uae_headline(title, said):
    """(month number, its first day) from a headline of the UAE's news agency, or None. Only the
    wordings its announcements have, and only for the days right after: anything else is left alone."""
    if "UAE" not in title or NOT_SAID.search(title):
        return None
    day = None
    if m := FIRST.search(title):
        near = [said + n * DAY for n in (range(1, 15) if m[2] else range(1, 3))]
        fit = [d for d in near if WEEK[d.weekday()].lower() == m[1].lower() and (not m[2] or (d.day, d.month) == (int(m[2]), EN_MONTH[m[3].title()]))]
        what, day = m[4].lower().replace("-", " "), fit[0] if len(fit) == 1 else None
    elif m := BEGIN.search(title):
        what = "eid al adha"
        day = next((d for d in (said + n * DAY for n in range(1, 15)) if (d.day, d.month) == (int(m[1]), EN_MONTH[m[2].title()])), None)
    if not day:
        return None
    return {"ramadan": (9, day), "eid al fitr": (10, day), "eid al adha": (12, day - 9 * DAY)}[what]


def uae_index(get, y, m):
    items = re.findall(r"(?s)<url>.*?</url>", get(f"https://www.wam.ae/sitemap/news/en/{y}/{m}/english.xml").decode())
    if items and "<news:title>" not in items[0]:
        raise ValueError("the news agency's index has no headlines any more")
    return items


def uae_reach(get, today):
    """Once a day, so that a news agency that can't be read any more shows long before Ramadan."""
    day = today - 2 * DAY
    if len(uae_index(get, day.year, day.month)) < 5:
        raise ValueError("the news agency's index is nearly empty")
    return {}


def uae_news(get, wanted, today):
    """Ramadan and the Eids from the news agency's index of its articles, for the months wanted: {key: its expected start}."""
    out = {}
    for y, m in sorted({(d.year, d.month) for s in wanted.values() for d in (s - 2 * DAY, s + DAY) if d <= today + DAY}):
        for item in uae_index(get, y, m):
            title, said, link = re.search(r"(?s)<news:title>(.*?)</news:title>", item), re.search(r"publication_date>(\d{4}-\d\d-\d\d)", item), re.search(r"<loc>(https://www\.wam\.ae/en/article/[^<\s]+)</loc>", item)
            got = title and said and uae_headline(html.unescape(title[1]), dt.date.fromisoformat(said[1]))
            for k, s in wanted.items():
                if got and int(k[5:]) == got[0] and abs((got[1] - s).days) <= 2:
                    if out.setdefault(k, (got[1], link and html.unescape(link[1])))[0] != got[1]:
                        raise ValueError(f"two headlines give {k} different days")
    return {k: (d, "announced", "Emirates News Agency", link or "https://www.wam.ae/en") for k, (d, link) in out.items()}


def saudi(get, base, last, today):
    """Umm al-Qura is the calendar of the state. The months of Muharram, Ramadan, Shawwal and Dhu al-Hijjah
    begin when the High Judiciary Council says so, and AlAdhan keeps those."""
    out = {}
    for k, d in base.items():
        if int(k[5:]) not in (1, *SIGHTED):
            out[k] = (d, "calendar")
        elif k in last and d + 5 * DAY < today:
            out[k] = last[k]
        elif today - 500 * DAY < d and d + 3 * DAY < today:  # a few days on, AlAdhan has it
            y, m = k.split("-")
            g = json.loads(get(f"https://api.aladhan.com/v1/hToG/01-{m}-{y}?calendarMethod=HJCoSA"))["data"]["gregorian"]["date"]
            out[k] = (dt.date(int(g[6:]), int(g[3:5]), int(g[:2])), "calendar")
    return out


# ---------- all together ----------

PAGE = "UAE Awqaf authority's home page"  # awqaf.js looks at when that was
BY = [
    ("AE", "United Arab Emirates", "UAE Awqaf authority and Council for Fatwa", "https://www.awqaf.gov.ae/ar"),
    ("SA", "Saudi Arabia", "Umm al-Qura calendar, with the High Judiciary Council's months as AlAdhan has them", "https://aladhan.com/calculation-methods"),
    ("MA", "Morocco", "Ministry of Habous and Islamic Affairs", "https://www.habous.gov.ma/"),
    ("MY", "Malaysia", "Department of Islamic Development (JAKIM)", "https://www.e-solat.gov.my/"),
    ("TR", "T\u00fcrkiye", "Presidency of Religious Affairs (Diyanet)", "https://namazvakitleri.diyanet.gov.tr/"),
]


def hijri(years, get, other, told, last, seen, now, read):
    """The "hijri" part of the list, and what went wrong. told: announcements read by a person."""
    today, wrong = now.astimezone(ZoneInfo("Asia/Dubai")).date(), []
    b = base(years, other)
    before = {a["id"]: {k: (dt.date.fromisoformat(v[0]), *v[1:]) for k, v in a["known"].items() if k in b} for a in last.get("by", ())}
    out = []
    for id, country, who, url in BY:
        old, known = before.get(id, {}), {}
        near = {k: s for k, s in b.items() if int(k[5:]) in SIGHTED and s - 2 * DAY <= today <= s + 20 * DAY and old.get(k, (0, ""))[1] != "announced"}
        ways = {
            "AE": [lambda: uae_page(seen, now)] * bool(seen) + [lambda: uae_news(get, near, today)] * bool(near) + [lambda: uae_reach(get, today)] * (bool(seen) and not near),
            "SA": [lambda: saudi(get, b, old, today)],
            "MA": [lambda: morocco(get, today)],
            "MY": [lambda: malaysia(get, today)],
            "TR": [lambda: turkey(get)],
        }[id]
        fine = True
        for n, way in enumerate(ways):
            try:
                got = {k: v for k, v in way().items() if k in b}
                off = [k for k, v in got.items() if abs((v[0] - b[k]).days) > 2]
                if off:
                    raise ValueError(f"{off[0]} on {got[off[0]][0]}, but it's worked out for {b[off[0]]}")
                known.update(got)
                if id == "AE" and seen and n == 0:
                    read[PAGE] = today.isoformat()
            except Exception as e:  # one that fails must not stop the others
                fine = False
                wrong.append(f"the Hijri months of {country}: {type(e).__name__}: {e}")
        # What was read before stays, and so does an announcement when something less sure comes after it.
        for k, v in old.items():
            if k not in known or v[1] == "announced" and known[k][1] != "announced":
                known[k] = v
        for a in told:
            if id in a["places"]:
                known.update({k: (dt.date.fromisoformat(d), "announced", a["source"], a["url"]) for k, d in a.get("months", {}).items() if k in b})
        known = {k: v for k, v in sorted(known.items())}
        while bad := unfit(b, known):  # the newest that doesn't fit goes
            wrong.append(f"the Hijri months of {country}: {bad} on {known[bad][0]} doesn't fit the months around it")
            del known[bad]
        if fine and ways:
            read[who] = now.date().isoformat()
        elif who in last.get("read", {}):
            read[who] = last["read"][who]
        if id == "AE" and PAGE not in read and PAGE in last.get("read", {}):
            read[PAGE] = last["read"][PAGE]
        out.append({"id": id, "country": country, "who": who, "url": url, "known": {k: [v[0].isoformat(), *v[1:]] for k, v in known.items()}})
    return {"base": {k: d.isoformat() for k, d in b.items()}, "by": out}, wrong


def unfit(b, known):
    """The first known month that can't be so when every month has 29 or 30 days."""
    keys, had = list(b), None
    for i, k in enumerate(keys):
        if k in known:
            if had is not None and not 29 * (i - had) <= (known[k][0] - known[keys[had]][0]).days <= 30 * (i - had):
                return k
            had = i
    return None


def eids(part):
    """The UAE's Eid holidays, once the month is announced: the law says which days of the month they
    are. {day: (name, source, url)}"""
    uae = next(a for a in part["by"] if a["id"] == "AE")
    known = {k: dt.date.fromisoformat(v[0]) for k, v in uae["known"].items() if v[1] == "announced"}
    out = {}
    for k, s in known.items():
        y, m = k.split("-")
        if m == "10":
            out[k] = {s: "Eid al-Fitr", s + DAY: "Eid al-Fitr Holiday", s + 2 * DAY: "Eid al-Fitr Holiday"}
            if known.get(y + "-09") == s - 30 * DAY:
                out[k][s - DAY] = "Eid al-Fitr Holiday"
        if m == "12":
            out[k] = {s + 8 * DAY: "Day of Arafah", s + 9 * DAY: "Eid al-Adha", s + 10 * DAY: "Eid al-Adha Holiday", s + 11 * DAY: "Eid al-Adha Holiday"}
    return {d: (name, *(uae["known"][k][2:] or (uae["who"], uae["url"]))) for k, days in out.items() for d, name in days.items()}
