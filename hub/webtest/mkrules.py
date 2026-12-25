# Writes what python-dateutil makes of many repeat rules into rules.json, for cal-core.test.mjs to
# compare with. Only needed to change that list: python3 mkrules.py rules.json
import json, random, sys
from datetime import datetime, timedelta
from dateutil.rrule import rrulestr
random.seed(71)
fixed = """FREQ=DAILY
FREQ=DAILY;INTERVAL=3;COUNT=10
FREQ=DAILY;BYMONTH=1,2
FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR
FREQ=WEEKLY
FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE,FR
FREQ=WEEKLY;INTERVAL=2;WKST=SU;BYDAY=TU,SU
FREQ=WEEKLY;INTERVAL=2;WKST=MO;BYDAY=TU,SU
FREQ=WEEKLY;INTERVAL=3;WKST=SA;BYDAY=FR,SA;COUNT=25
FREQ=MONTHLY
FREQ=MONTHLY;BYMONTHDAY=31
FREQ=MONTHLY;BYMONTHDAY=-1
FREQ=MONTHLY;BYMONTHDAY=1,15,-3
FREQ=MONTHLY;BYDAY=2TU
FREQ=MONTHLY;BYDAY=-1FR
FREQ=MONTHLY;INTERVAL=18;BYMONTHDAY=10,11,12
FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1
FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=1,-2
FREQ=MONTHLY;BYDAY=FR;BYMONTHDAY=13
FREQ=MONTHLY;BYDAY=5MO
FREQ=YEARLY
FREQ=YEARLY;INTERVAL=2;BYMONTH=1,2,3
FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29
FREQ=YEARLY;BYDAY=20MO
FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10
FREQ=YEARLY;BYWEEKNO=20;BYDAY=MO
FREQ=YEARLY;BYWEEKNO=53;BYDAY=MO
FREQ=YEARLY;BYWEEKNO=1,-1;BYDAY=SU
FREQ=YEARLY;BYYEARDAY=1,100,200,-1
FREQ=YEARLY;BYMONTH=11;BYDAY=TU;BYMONTHDAY=2,3,4,5,6,7,8
FREQ=YEARLY;BYMONTH=6;BYDAY=1SU,-1MO
FREQ=DAILY;BYHOUR=9,12;BYMINUTE=0,30
FREQ=WEEKLY;BYDAY=MO;BYHOUR=8,20
FREQ=HOURLY;INTERVAL=5
FREQ=HOURLY;INTERVAL=3;BYHOUR=9,12,15
FREQ=MINUTELY;INTERVAL=90;COUNT=60
FREQ=MINUTELY;INTERVAL=45;BYDAY=SA
FREQ=DAILY;COUNT=1""".split('\n')
def rnd():
    f = random.choice(['DAILY','WEEKLY','MONTHLY','YEARLY'])
    p = ['FREQ='+f]
    if random.random() < .5: p.append('INTERVAL=%d' % random.randint(1,5))
    if random.random() < .3: p.append('COUNT=%d' % random.randint(1,40))
    if random.random() < .3: p.append('BYMONTH=' + ','.join(map(str, sorted(random.sample(range(1,13), random.randint(1,4))))))
    if random.random() < .3 and f != 'WEEKLY': p.append('BYMONTHDAY=' + ','.join(map(str, random.sample([1,5,12,28,29,30,31,-1,-2,-31], random.randint(1,3)))))
    if random.random() < .5:
        days = random.sample(['MO','TU','WE','TH','FR','SA','SU'], random.randint(1,4))
        if f in ('MONTHLY','YEARLY') and random.random() < .5: days = [str(random.choice([1,2,3,4,5,-1,-2])) + d for d in days]
        p.append('BYDAY=' + ','.join(days))
    if f == 'YEARLY' and random.random() < .2 and not any('BYMONTHDAY' in x or 'BYDAY=' in x and any(c.isdigit() for c in x) for x in p): p.append('BYWEEKNO=%s' % random.choice(['1','53','-1','10,20,52']))
    if len(p) > 1 and any(x.startswith('BY') for x in p) and random.random() < .2: p.append('BYSETPOS=%s' % random.choice(['1','-1','2','1,-1','3']))
    if random.random() < .2: p.append('WKST=' + random.choice(['SU','SA','MO','TH']))
    return ';'.join(p)
out = []
seen = set()
for r in fixed + [rnd() for _ in range(360)]:
    if r in seen: continue
    if 'WEEKLY' in r and 'BYSETPOS' in r: continue # dateutil starts the first week with the first date, the standard with WKST
    seen.add(r)
    start = random.choice([datetime(2024,2,29,9,30), datetime(2025,12,31,23,0), datetime(2026,1,1,0,0), datetime(2026,3,15,18,45)]) if r in fixed else datetime(2024,1,1,9,0) + timedelta(days=random.randint(0,800), minutes=15*random.randint(0,60))
    a = start + timedelta(days=random.choice([-20, 0, 40, 700]))
    b = a + timedelta(days=random.choice([60, 400, 1500]))
    try: it = rrulestr(r, dtstart=start)
    except Exception as e: print(r, e, file=sys.stderr); continue
    got = []
    # the start always counts as the first, and as one of COUNT
    n = it._count
    if n is not None and it.replace(count=1)[0:1] != [start]:
        it = it.replace(count=n-1) if n > 1 else []
    for x in it:
        if x >= b: break
        if x >= a: got.append(x)
    if a <= start < b and start not in got: got.insert(0, start)
    f = lambda d: d.strftime('%Y%m%dT%H%M')
    out.append([r, f(start), f(a), f(b), [f(x) for x in got[:20]], len(got)])
json.dump(out, open(sys.argv[1],'w'), separators=(',',':'))
print(len(out))
