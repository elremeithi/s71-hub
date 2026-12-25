# The list of public holidays and Hijri months

`build.py` makes `holidays.json.gz`, which the hub's calendar offers. `.github/workflows/holidays.yml`
runs it every 3 hours, hourly in the evening of the Gulf, and publishes the result under the release `holidays`; every hub looks there once
a day, or as often as its owner set. `hub/holidays.json.gz` is the copy that comes with the hub, for when GitHub can't be reached.

**Where the days come from**

1. Governments' own lists, which win over everything: GOV.UK, the French government's calendar, the
   Cabinet Office of Japan, Hong Kong's 1823, the US Office of Personnel Management, Singapore's
   Ministry of Manpower.
2. `announced.json`: a government's announcement, read by a person, with its address.
3. The [holidays](https://github.com/vacanza/holidays) collection (MIT, `LICENSE.holidays`), checked
   against [date-holidays](https://github.com/commenthol/date-holidays). Of the second only "it has this
   day too" is used.

**When a Hijri month begins** (`hijri.py`), by the authority that says so. Each start is `announced`, on
its published `calendar`, or left out; the hub fills in the rest (`hub/hijri.go`).

| Country | Read from |
|---|---|
| United Arab Emirates | the headlines of the state news agency (WAM) for Ramadan, Shawwal and Dhu al-Hijjah; the date on the Awqaf authority's home page, opened in a browser (`awqaf.js`), for the other months |
| Saudi Arabia | the Umm al-Qura calendar, from two copies that must agree (hijridate and Unicode's); the three months above only count as expected until they're announced |
| Morocco | the Ministry of Habous' home page |
| Malaysia | JAKIM's e-Solat calendar |
| Türkiye | Diyanet's published calendar |

A start more than two days from Umm al-Qura, or one that would give a month 28 or 31 days, is refused and
shown as a warning in the run. When a page can't be read, what was known stays. Once the UAE's month is
announced, its Eid days are taken from it as official.

**Adding an announcement:** open the authority's own page, not a newspaper's, and put the exact days in
`announced.json` with that page's address. Give every day, also those that didn't move. The start of a
Hijri month goes in the same file, as `"months": {"1448-09": "2027-02-08"}`.

**Adding a government's list:** write a function in `build.py` that gives `{place: {day: name}}` and add
it to `OFFICIAL`. A list that differs from the collections by more than four days in a year is refused.

**Try it:**

    pip install -r requirements.txt && npm install --ignore-scripts
    python test_hijri.py
    node second.js 2026 2028 > second.json && python build.py second.json holidays.json.gz
