# The list of public holidays

`build.py` makes `holidays.json.gz`, which the hub's calendar offers. `.github/workflows/holidays.yml`
runs it every 3 hours and publishes the result under the release `holidays`; every hub looks there once
a day, or as often as its owner set. `hub/holidays.json.gz` is the copy that comes with the hub, for when GitHub can't be reached.

**Where the days come from**

1. Governments' own lists, which win over everything: GOV.UK, the French government's calendar, the
   Cabinet Office of Japan, Hong Kong's 1823, the US Office of Personnel Management, Singapore's
   Ministry of Manpower.
2. `announced.json`: a government's announcement, read by a person, with its address.
3. The [holidays](https://github.com/vacanza/holidays) collection (MIT, `LICENSE.holidays`), checked
   against [date-holidays](https://github.com/commenthol/date-holidays). Of the second only "it has this
   day too" is used.

**Adding an announcement:** open the authority's own page, not a newspaper's, and put the exact days in
`announced.json` with that page's address. Give every day, also those that didn't move.

**Adding a government's list:** write a function in `build.py` that gives `{place: {day: name}}` and add
it to `OFFICIAL`. A list that differs from the collections by more than four days in a year is refused.

**Try it:**

    pip install -r requirements.txt && npm install --ignore-scripts
    node second.js 2026 2028 > second.json && python -I build.py second.json holidays.json.gz
