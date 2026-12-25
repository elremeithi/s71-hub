"""python test_hijri.py: how announcements are read, with the real wordings of 2024 to 2026."""
import datetime as dt, unittest
from hijri import BY, DAY, PAGE, base, eids, hijri, malaysia, morocco, uae_headline, uae_news, uae_page, unfit
from hijridate import Hijri

D = dt.date.fromisoformat
SAID = [
    ("2024-03-10", "BREAKING: Monday first day of Ramadan in UAE", (9, "2024-03-11")),
    ("2024-04-08", "UPDATE: UAE announces Wednesday as first day of Eid Al Fitr", (10, "2024-04-10")),
    ("2024-04-08", "BREAKING: Wednesday first day of Eid Al Fitr in UAE", (10, "2024-04-10")),
    ("2025-02-28", "BREAKING: Saturday first day of Ramadan in UAE", (9, "2025-03-01")),
    ("2025-03-29", "BREAKING: Sunday first day of Eid Al-Fitr in UAE: Presidential Court", (10, "2025-03-30")),
    ("2025-05-27", "Friday 6th June first day of Eid Al Adha in UAE: Presidential Court", (12, "2025-05-28")),
    ("2026-02-17", "BREAKING: Wednesday first day of Ramadan in UAE", (9, "2026-02-18")),
    ("2026-03-18", "BREAKING: Thursday completes Ramadan; Friday marks first day of Eid Al-Fitr in UAE: Presidential Court", (10, "2026-03-20")),
    ("2026-05-17", "UAE Council for Fatwa confirms sighting of Dhul Hijjah crescent, Eid Al Adha to begin on 27 May", (12, "2026-05-18")),
]
NOT = [
    ("2024-03-11", "ERC's Ramadan Iftar tents welcome hundreds of fasting people on first day of Ramadan"),
    ("2024-03-31", "UAE Cabinet mandates one-week Eid Al Fitr holiday for federal government starting 8th April"),
    ("2024-06-06", "June 16 first day of Eid Al-Adha: Saudi Arabia"),
    ("2025-02-13", "March 1 likely first day of Ramadan 2025"),
    ("2026-02-05", "18 February astronomically first day of Ramadan: Sharjah Academy for Astronomy"),
    ("2026-03-07", "SAASST: Eid al-Fitr falls on Friday, March 20"),
    ("2026-03-17", "UAE Council for Fatwa calls for Shawwal crescent sighting on Wednesday"),
    ("2026-03-20", "Dubai on first day of Eid Al-Fitr: Vibrant scenes reflect city's dynamism"),
    ("2026-04-22", "Wednesday, May 27, 2026, astronomically projected to be first day of Eid Al Adha: SSAH"),
    ("2026-02-17", "Saudi Arabia announces Wednesday first day of Ramadan, UAE leaders congratulate"),
    ("2026-02-17", "Is Wednesday first day of Ramadan in UAE?"),
    ("2026-02-17", "Wednesday expected first day of Ramadan in UAE"),
    ("2025-05-27", "Friday 7th June first day of Eid Al Adha in UAE"),  # the 7th is a Saturday
    ("2026-02-10", "Wednesday 18th February first day of Ramadan in Britain"),
]


def index(*items):
    return "".join(f"<url><loc>https://www.wam.ae/en/article/x{i}</loc><news:news><news:publication_date>{d}T20:00:00+04:00</news:publication_date><news:title>{t}</news:title></news:news></url>" for i, (d, t) in enumerate(items)).encode()


UAQ = {f"{y}-{m:02}": Hijri(y, m, 1).to_gregorian().isoformat() for y in range(1445, 1452) for m in range(1, 13)}
B = base(range(2026, 2029), UAQ)


class Reading(unittest.TestCase):
    def test_headlines(self):
        for said, title, (m, day) in SAID:
            self.assertEqual(uae_headline(title, D(said)), (m, D(day)), title)
        for said, title in NOT:
            self.assertIsNone(uae_headline(title, D(said)), title)

    def test_news(self):
        want = {"1448-10": B["1448-10"]}  # worked out for 9 March 2027, a Tuesday
        late = index(("2027-03-01", "Red Crescent opens a clinic"), ("2027-03-08", "BREAKING: Wednesday first day of Eid Al-Fitr in UAE: Presidential Court"))
        got = uae_news(lambda u: late, want, D("2027-03-08"))
        self.assertEqual(got["1448-10"][:2], (D("2027-03-10"), "announced"))
        self.assertEqual(got["1448-10"][3], "https://www.wam.ae/en/article/x1")
        two = index(("2027-03-08", "Tuesday first day of Eid Al-Fitr in UAE"), ("2027-03-08", "Wednesday first day of Eid Al-Fitr in UAE"))
        with self.assertRaises(ValueError):
            uae_news(lambda u: two, want, D("2027-03-08"))

    def test_page(self):
        at = dt.datetime(2026, 12, 25, 6, tzinfo=dt.timezone.utc)
        self.assertEqual(uae_page({"text": "16 رَجَب 1448\n\n25 ديسمبر 2026"}, at), {"1448-07": (D("2026-12-10"), "announced")})
        self.assertEqual(uae_page({"text": "١٦ رجب ١٤٤٨ هـ ٢٥ ديسمبر ٢٠٢٦"}, at), {"1448-07": (D("2026-12-10"), "announced")})
        for text, when in (("16 رجب 1448 24 ديسمبر 2026", at), ("25 ديسمبر 2026", at), ("16 رجب 1448 25 ديسمبر 2026", at.replace(hour=15))):
            with self.assertRaises(ValueError):
                uae_page({"text": text}, when)

    def test_morocco(self):
        page = '<p>خُطْبَةٌ لِيَوْمِ 15 رَجَبٍ 1448هـ الْمُوَافِقِ لِـ 25 دُجَنْبَرَ 2026م</p><img alt="فاتح رجب 1448 هـ: الجمعة 11 دجنبر 2026م">'
        self.assertEqual(morocco(lambda u: page.encode(), D("2026-12-25")), {"1448-07": (D("2026-12-11"), "announced")})
        with self.assertRaises(ValueError):
            morocco(lambda u: page.replace("15 ", "14 ").encode(), D("2026-12-25"))  # the two don't agree
        with self.assertRaises(ValueError):
            morocco(lambda u: b"<p>nothing</p>", D("2026-12-25"))

    def test_malaysia(self):
        import json
        days = [D("2027-01-01") + n * DAY for n in range(365)]
        names = "Jan Feb Mac Apr Mei Jun Jul Ogos Sep Okt Nov Dis".split()

        def row(d):
            h = next((k, s) for k, s in reversed(B.items()) if s <= d)
            return {"date": f"{d.day:02}-{names[d.month - 1]}-{d.year}", "hijri": f"{h[0]}-{(d - h[1]).days + 1:02}"}
        got = malaysia(lambda u: json.dumps({"prayerTime": [row(d) for d in days]}).encode(), D("2027-02-20"))
        self.assertEqual([got[k][1] for k in ("1448-09", "1448-10", "1448-11", "1448-12")], ["calendar", "expected", "calendar", "expected"])

    def run_all(self, last, news, day, seen=None, told=()):
        def get(url):
            if "wam.ae" in url:
                return news
            raise OSError("not here")
        read = {}
        part, wrong = hijri(range(2026, 2029), get, UAQ, told, last, seen, dt.datetime.fromisoformat(day + "T06:00:00+00:00"), read)
        return part, wrong

    def known(self, part, who="AE"):
        return next(a for a in part["by"] if a["id"] == who)["known"]

    def test_ramadan(self):
        """Ramadan 2027 as it could go: announced on time, then an Eid a day later than worked out."""
        one, _ = self.run_all({}, index(("2027-02-07", "BREAKING: Monday first day of Ramadan in UAE")), "2027-02-08")
        self.assertEqual(self.known(one)["1448-09"][:2], ["2027-02-08", "announced"])
        two, _ = self.run_all(one, index(("2027-03-08", "BREAKING: Wednesday first day of Eid Al-Fitr in UAE: Presidential Court")), "2027-03-09")
        self.assertEqual(self.known(two)["1448-10"][:2], ["2027-03-10", "announced"])
        days = {d.isoformat(): v[0] for d, v in eids(two).items()}
        self.assertEqual(days, {"2027-03-09": "Eid al-Fitr Holiday", "2027-03-10": "Eid al-Fitr", "2027-03-11": "Eid al-Fitr Holiday", "2027-03-12": "Eid al-Fitr Holiday"})
        # A day later nothing can be read: what was announced stays.
        three, wrong = self.run_all(two, b"", "2027-03-10")
        self.assertEqual(self.known(three), self.known(two))
        self.assertTrue(any("Morocco" in w for w in wrong))
        # The page is looked at once a day, whatever else was read; when that was, stays.
        read = {}
        hijri(range(2026, 2029), lambda u: b"", UAQ, (), {**two, "read": {PAGE: "2027-03-08"}}, None, dt.datetime.fromisoformat("2027-03-10T06:00:00+00:00"), read)
        self.assertEqual(read, {PAGE: "2027-03-08"})
        # An announcement that would make a month of 31 days isn't believed.
        four, wrong = self.run_all(two, b"", "2027-04-20", told=[{"places": ["AE"], "months": {"1448-11": "2027-04-10"}, "source": "x", "url": "https://example.com"}])
        self.assertNotIn("1448-11", self.known(four))
        self.assertTrue(any("doesn't fit" in w for w in wrong))

    def test_page_too_far_off(self):
        part, wrong = self.run_all({}, b"", "2026-12-25", seen={"text": "10 رجب 1448 25 ديسمبر 2026"})
        self.assertNotIn("1448-07", self.known(part))
        self.assertTrue(any("worked out" in w for w in wrong))

    def test_base(self):
        with self.assertRaises(ValueError):
            base(range(2026, 2029), {**UAQ, "1448-07": "2026-12-11"})
        self.assertIsNone(unfit(B, {k: (d, "calendar") for k, d in B.items()}))
        self.assertEqual(len({a[0] for a in BY}), len(BY))


if __name__ == "__main__":
    unittest.main()
