#!/usr/bin/env python3
"""Uses the hub's calendars and contacts with the real DAVx5 app, on a real Android (an emulator).

  davx5.py sync|many <folder for the pictures>

The hub runs on this computer at port 8080 (HUB_PASSWORD), which the emulator reaches as 10.0.2.2.
DAVx5 and jtx Board, a tasks app, are installed already, with their permissions. What arrives on
the phone is read from Android's own calendar and contacts stores, where every other app finds it,
and what is made on the phone is written there, as every other app does. Every step is tried even
when one before it failed, and each leaves a picture. Only adb and Python are needed.
"""
import base64, datetime as dt, json, os, re, shlex, subprocess, sys, time, traceback, urllib.error, urllib.request
import xml.etree.ElementTree as ET
from zoneinfo import ZoneInfo

PART, SHOTS = sys.argv[1:3]
APP, HUB, HOST, PASS = "at.bitfire.davdroid", "http://127.0.0.1:8080", "10.0.2.2:8080", os.environ["HUB_PASSWORD"]
UTC, DUBAI, LONDON = dt.timezone.utc, ZoneInfo("Asia/Dubai"), ZoneInfo("Europe/London")
os.makedirs(SHOTS, exist_ok=True)
results, notes, shots = [], [], 0


# ---------- the phone ----------

def adb(*a, timeout=60, check=True):
    p = subprocess.run(["adb", *a], capture_output=True, timeout=timeout)
    if check and p.returncode:
        raise RuntimeError(f"adb {' '.join(a)}: {(p.stderr or p.stdout).decode(errors='replace')[:400]}")
    return p.stdout.decode(errors="replace")


def sh(cmd, **k):
    return adb("shell", cmd, **k)


class Node:
    def __init__(self, e):
        self.text, self.desc, self.cls = e.get("text", ""), e.get("content-desc", ""), e.get("class", "").split(".")[-1]
        self.checkable, self.checked = e.get("checkable") == "true", e.get("checked") == "true"
        self.box = list(map(int, re.findall(r"-?\d+", e.get("bounds", "0 0 0 0"))))

    def __repr__(self):
        return f"{self.cls} {self.text or self.desc!r} {self.box}"

    @property
    def mid(self):
        return (self.box[1] + self.box[3]) // 2


def screen():
    for _ in range(8):
        out = adb("exec-out", "uiautomator dump /dev/tty 2>&1", check=False, timeout=40)
        m = re.search(r"<\?xml.*</hierarchy>", out, re.S)
        if m:
            return [n for n in map(Node, ET.fromstring(m.group(0)).iter("node")) if n.box[2] > n.box[0] and n.box[3] > n.box[1]]
        time.sleep(1)
    raise RuntimeError("the screen couldn't be read: " + out[:200])


def match(n, what):
    return any(re.fullmatch(what, s.strip()) for s in (n.text, n.desc) if s)


def texts(nodes):
    return "; ".join(dict.fromkeys(n.text or n.desc for n in nodes if n.text or n.desc))


def wait(what, t=40):
    end = time.time() + t
    while True:
        nodes = screen()
        for n in nodes:
            if match(n, what):
                return n
        if time.time() > end:
            raise RuntimeError(f"{what!r} isn't on the screen, which has: {texts(nodes)[:900]}")
        time.sleep(1)


def tap(n, rest=1.5):
    sh(f"input tap {(n.box[0] + n.box[2]) // 2} {n.mid}")
    time.sleep(rest)


def key(k, rest=1.5):
    sh("input keyevent " + k)
    time.sleep(rest)


def shot(name):
    global shots
    shots += 1
    with open(f"{SHOTS}/{PART}-{shots:02d}-{name}.png", "wb") as f:
        f.write(subprocess.run(["adb", "exec-out", "screencap", "-p"], capture_output=True, timeout=30).stdout)


def query(uri, cols, where="", extra=""):
    """Rows of one of Android's stores, as another app reads them."""
    out = sh(f"content query --uri {shlex.quote(uri)} --projection {':'.join(cols)}" + (f" --where {shlex.quote(where)}" if where else "") + extra)
    if out.startswith("No result found"):
        return []
    rows = []
    for r in re.split(r"(?m)^Row: \d+ ", out)[1:]:
        at = [r.index(f"{c}=") if i == 0 else r.index(f", {c}=") + 2 for i, c in enumerate(cols)]
        vals = [r[a + len(c) + 1:(at[i + 1] - 2 if i + 1 < len(at) else len(r) - 1)] for i, (a, c) in enumerate(zip(at, cols))]
        rows.append({c: None if v == "NULL" else v for c, v in zip(cols, vals)})
    if not rows and "Error" in out + " ":
        raise RuntimeError(out[:300])
    return rows


def bind(vals):
    return " ".join("--bind " + shlex.quote(f"{k}:{'l' if isinstance(v, int) else 's'}:{v}") for k, v in vals.items())


def insert(uri, vals):
    out = sh(f"content insert --uri {shlex.quote(uri)} {bind(vals)}")
    if "Error" in out:
        raise RuntimeError(out[:400])


def change(uri, vals, where=""):
    out = sh(f"content update --uri {shlex.quote(uri)} {bind(vals)}" + (f" --where {shlex.quote(where)}" if where else ""))
    if "Error" in out:
        raise RuntimeError(out[:400])


def delete(uri):
    out = sh(f"content delete --uri {shlex.quote(uri)}")
    if "Error" in out:
        raise RuntimeError(out[:400])


def look(uri, name):
    """A picture of an event or a contact in the phone's own app, if it has one."""
    if "Error" not in sh(f"am start -W -a android.intent.action.VIEW -d {shlex.quote(uri)} 2>&1", check=False, timeout=90):
        time.sleep(3)
        welcome = 0
        for _ in range(8):  # what the app shows and asks at its first start
            n = next((n for n in screen() if match(n, "(?i)skip|not now|no thanks|got it|don.t allow|cancel|dismiss|next( page)?|right arrow|arrow.*")), None)
            if not n:
                break
            welcome += 1
            tap(n, 2)
        if welcome:  # it may have ended at its own first page
            sh(f"am start -W -a android.intent.action.VIEW -d {shlex.quote(uri)} 2>&1", check=False, timeout=90)
            time.sleep(3)
        print(f"     the phone's app shows: {texts(screen())[:300]}")
        shot(name)


CAL, PEOPLE = "content://com.android.calendar", "content://com.android.contacts"
OWN = 300  # seconds for what the phone sends by itself: Android picks the moment, mostly within a minute
JTX = "content://at.techbee.jtx.provider/icalobject"


def calendars(account="admin"):
    rows = query(CAL + "/calendars", ["_id", "account_name", "calendar_displayName", "calendar_color", "calendar_access_level", "sync_events"], "account_type='bitfire.at.davdroid'")
    return {r["calendar_displayName"]: r for r in rows if r["account_name"] == account}


def events(cal, account="admin", cols=("title", "dtstart", "dtend", "duration", "allDay", "eventTimezone", "eventLocation", "description", "rrule", "hasAlarm", "dirty")):
    c = calendars(account).get(cal)
    if not c:
        return []
    return query(CAL + "/events", ["_id", *cols], f"calendar_id={c['_id']} AND deleted=0")


def event(cal, title, account="admin"):
    return next((e for e in events(cal, account) if e["title"] == title), None)


def contacts():
    return query(PEOPLE + "/raw_contacts", ["_id", "contact_id", "display_name", "account_name", "account_type"], "account_type LIKE 'at.bitfire%' AND deleted=0")


def contact(name):
    return next((c for c in contacts() if c["display_name"] == name), None)


def data(raw, mime):
    return query(PEOPLE + "/data", ["data1", "data2", "data3"], f"raw_contact_id={raw} AND mimetype='vnd.android.cursor.item/{mime}'")


def until(what, f, t=60):
    """Waits until f gives something true, and says how long it took."""
    start = time.time()
    while True:
        got = f()
        if got:
            return got, time.time() - start
        if time.time() - start > t:
            raise RuntimeError(f"{what}: not within {t} s")
        time.sleep(1.5)


# ---------- DAVx5's own screens ----------

def login(link, name):
    """Opens the hub's link, as scanning it does, and goes through DAVx5's screens."""
    sh(f"am start -W -a android.intent.action.VIEW -d {shlex.quote(link)} -p {APP}", timeout=90)
    time.sleep(2)
    n = wait("Login|Continue", 60)
    if match(n, "Continue"):  # a caldav:// link has one more page than davx5://, with "Login with URL" picked
        tap(n, 2)
        n = wait("Login", 20)
    fields = [x.text for x in screen() if x.cls == "EditText"]
    assert fields[:2] == [f"http://{HOST}/cal/", name], f"the link should fill in the address and the name: {fields}"
    shot(f"login-{name}")
    tap(n, 3)
    n = wait("Finish|Create account", 60)
    shot(f"account-{name}")
    tap(n, 4)
    wait("CalDAV", 60)


def account(name):
    """DAVx5's page of an account."""
    for _ in range(4):
        nodes = screen()
        if any(match(n, "CalDAV") for n in nodes) and any(n.text == name for n in nodes):
            return
        sh(f"am start -W -n {APP}/.ui.AccountsActivity", timeout=90)
        time.sleep(2)
        nodes = screen()
        for _ in range(8):  # what it shows once, at its first start
            n = next((x for x in nodes if match(x, "(?i)next|done|skip|not now")), None)
            if any(x.text == name for x in nodes):
                break
            if n:
                tap(n, 1.5)
            else:
                key("KEYCODE_BACK")
            nodes = screen()
        n = next((x for x in nodes if x.text == name), None)
        if n:
            tap(n, 2)
    raise RuntimeError(f"DAVx5's page of {name!r} doesn't open: {texts(screen())[:600]}")


def tick(names):
    """Switches on the collections on the page that is open."""
    for name in names:
        for _ in range(6):
            nodes = screen()
            n = next((x for x in nodes if x.text == name), None)
            sw = [x for x in nodes if x.checkable or x.desc == "synchronize this collection"]
            if n and sw:
                s = min(sw, key=lambda x: abs(x.mid - n.mid))
                if s.checked:
                    break
                tap(s, 2)
            elif not n:
                sh("input swipe 540 1700 540 900 600")
                time.sleep(1)
        else:
            raise RuntimeError(f"{name!r} can't be switched on: {texts(screen())[:600]}")


def sync(name="admin"):
    account(name)
    tap(wait("Synchronize now", 20), 1)


# ---------- the hub ----------

cookie = ""


def api(method, path, body=None, raw=None):
    global cookie
    r = urllib.request.Request(HUB + path, method=method, data=raw if raw is not None else None if body is None else json.dumps(body).encode(),
                               headers={"X-S71": "1", "Host": HOST, "Content-Type": "application/json", **({"Cookie": cookie} if cookie else {})})
    try:
        with urllib.request.urlopen(r, timeout=300) as a:
            c = a.headers.get("Set-Cookie", "").split(";")[0]
            cookie = c or cookie
            return json.loads(a.read() or b"{}")
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"{method} {path}: {e.code} {e.read().decode(errors='replace')[:300]}")


def dav(method, path, body="", **head):
    """Another of the owner's devices: a PC."""
    r = urllib.request.Request(HUB + "/cal/s71/" + path, method=method, data=body.encode() if body else None,
                               headers={"Authorization": "Basic " + base64.b64encode(f"admin:{pc}".encode()).decode(), "Content-Type": "text/vcard" if ".vcf" in path else "text/calendar",
                                        **{k.replace("_", "-"): v for k, v in head.items()}})
    try:
        with urllib.request.urlopen(r, timeout=60) as a:
            return a.status, a.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(errors="replace")


def unfold(s):
    return re.sub(r"\r?\n[ \t]", "", s)


def whole(cal):
    """Everything in one of the hub's calendars or address books, with unfolded lines."""
    code, b = dav("GET", ids[cal] + "/")
    assert code == 200, (cal, code, b[:200])
    return unfold(b)


def put(cal, name, body, want=(200, 201, 204)):
    code, b = dav("PUT", f"{ids[cal]}/{name}", body)
    assert code in want, (cal, name, code, b[:300])


def ical(*lines, zone=""):
    return "\r\n".join(["BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//RaidPilot//Test//EN", *([zone] if zone else []), *lines, "END:VCALENDAR", ""])


LONDON_ZONE = "\r\n".join(["BEGIN:VTIMEZONE", "TZID:Europe/London", "BEGIN:DAYLIGHT", "DTSTART:19810329T010000", "RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "TZOFFSETFROM:+0000", "TZOFFSETTO:+0100", "TZNAME:BST", "END:DAYLIGHT",
                           "BEGIN:STANDARD", "DTSTART:19961027T020000", "RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU", "TZOFFSETFROM:+0100", "TZOFFSETTO:+0000", "TZNAME:GMT", "END:STANDARD", "END:VTIMEZONE"])
DUBAI_ZONE = "\r\n".join(["BEGIN:VTIMEZONE", "TZID:Asia/Dubai", "BEGIN:STANDARD", "DTSTART:19700101T000000", "TZOFFSETFROM:+0400", "TZOFFSETTO:+0400", "TZNAME:+04", "END:STANDARD", "END:VTIMEZONE"])

today = dt.datetime.now(UTC).replace(hour=0, minute=0, second=0, microsecond=0, tzinfo=None)
day = lambda n, h=0, m=0: today + dt.timedelta(days=n, hours=h, minutes=m)
L = lambda t: t.strftime("%Y%m%dT%H%M%S")
D = lambda t: t.strftime("%Y%m%d")
ms = lambda t, tz: int(t.replace(tzinfo=tz).timestamp() * 1000)
stamp = "DTSTAMP:" + L(today) + "Z"

PC, FAMILY, BOOK = "Work", "العائلة", "People"
ids, pc, phone = {}, "", {}


def meeting(title, place="دبي"):
    return ical("BEGIN:VEVENT", "UID:meeting", stamp, f"SUMMARY:{title}", f"DTSTART;TZID=Asia/Dubai:{L(day(3, 9, 30))}", f"DTEND;TZID=Asia/Dubai:{L(day(3, 11))}", f"LOCATION:{place}", "DESCRIPTION:سطر أول\\nSecond line\\, with a comma",
                "X-S71-TEST:keep me", "BEGIN:VALARM", "ACTION:DISPLAY", "DESCRIPTION:Reminder", "TRIGGER:-PT15M", "END:VALARM", "END:VEVENT", zone=DUBAI_ZONE)


WEEKLY = [day(1 + 7 * i, 10) for i in range(30)]  # 30 weeks always have a change of the clocks in them
PHOTO = os.environ.get("PHOTO", "")


def simple(uid, title, start, *more):
    return ical("BEGIN:VEVENT", f"UID:{uid}", stamp, f"SUMMARY:{title}", f"DTSTART:{L(start)}Z", f"DTEND:{L(start + dt.timedelta(hours=1))}Z", *more, "END:VEVENT")


def ready(names):
    """The hub: signed in, the server on, and a password for the PC."""
    global pc
    api("POST", "/api/login", {"user": "admin", "password": PASS})
    api("PUT", "/api/services/calendars", {"on": True})
    until("the calendar server", lambda: api("GET", "/api/calendars")["state"] == "running", 60)
    for name, kind, color in names:
        v = api("POST", "/api/calendars/items", {"kind": kind, "name": name, "color": color})
        ids[name] = next(x["id"] for x in v["items"] if x["name"] == name)
    pc = api("POST", "/api/calendars/devices", {"name": "PC"})["password"]


# ---------- the steps ----------

def on_the_hub():
    """On the hub: switch it on, make two calendars and an address book with a birthdays calendar, and fill them"""
    ready([(PC, "calendar", "#ff8800"), (FAMILY, "calendar", "#0082c9"), (BOOK, "contacts", "#7a7a7a")])
    api("PUT", f"/api/calendars/items/{ids[BOOK]}/birthdays", {"on": True})
    put(PC, "meeting.ics", meeting("اجتماع مع أحمد"))
    put(PC, "days.ics", ical("BEGIN:VEVENT", "UID:days", stamp, "SUMMARY:Two days off", f"DTSTART;VALUE=DATE:{D(day(5))}", f"DTEND;VALUE=DATE:{D(day(7))}", "END:VEVENT"))
    tz = ";TZID=Europe/London:"
    put(PC, "weekly.ics", ical("BEGIN:VEVENT", "UID:weekly", stamp, "SUMMARY:Weekly call", f"DTSTART{tz}{L(WEEKLY[0])}", f"DTEND{tz}{L(WEEKLY[0] + dt.timedelta(minutes=45))}", "RRULE:FREQ=WEEKLY;COUNT=30", f"EXDATE{tz}{L(WEEKLY[1])}", "END:VEVENT",
                               "BEGIN:VEVENT", "UID:weekly", stamp, "SUMMARY:Weekly call\\, later", f"RECURRENCE-ID{tz}{L(WEEKLY[2])}", f"DTSTART{tz}{L(WEEKLY[2] + dt.timedelta(hours=4))}", f"DTEND{tz}{L(WEEKLY[2] + dt.timedelta(hours=5))}", "END:VEVENT", zone=LONDON_ZONE))
    put(PC, "old.ics", simple("old", "200 days ago", day(-200, 8)))
    put(PC, "task.ics", ical("BEGIN:VTODO", "UID:task", stamp, "SUMMARY:Buy milk حليب", f"DUE;VALUE=DATE:{D(day(2))}", "PRIORITY:1", "END:VTODO"))
    put(FAMILY, "dinner.ics", simple("dinner", "عشاء عائلي", day(4, 16)))
    card = ["BEGIN:VCARD", "VERSION:3.0", "UID:ann", "FN:Ann Lee", "N:Lee;Ann;;;", "ORG:Example Ltd;Sales", "TITLE:Manager", "TEL;TYPE=CELL:+971 50 123 4567", "TEL;TYPE=WORK:+971 4 765 4321", "EMAIL;TYPE=HOME:ann@example.com", "BDAY:1990-03-05",
            "ADR;TYPE=HOME:;;1 Palm Street;Dubai;;;UAE", "NOTE:Met in 2020\\, in London", "X-S71-TEST:keep me", *(["PHOTO;ENCODING=b;TYPE=JPEG:" + PHOTO] if PHOTO else []), "END:VCARD", ""]
    put(BOOK, "ann.vcf", "\r\n".join(card))
    put(BOOK, "mohammed.vcf", "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:mohammed\r\nFN:محمد الهاشمي\r\nN:الهاشمي;محمد;;;\r\nTEL;TYPE=CELL:+971551112233\r\nEND:VCARD\r\n")


def connect():
    """On the phone: the hub's setup link opens DAVx5 with everything filled in, and it signs in"""
    global phone
    phone = api("POST", "/api/calendars/devices", {"name": "My phone"})
    assert phone["link"] == f"caldav://admin:{phone['password']}@{HOST}/cal/", phone["link"]
    login(phone["link"], "admin")


def choose():
    """It finds the calendars and the address book, and syncs the ones that are switched on"""
    tap(wait("CalDAV"), 2)
    tick([PC, FAMILY, "Birthdays: " + BOOK])
    nodes = screen()
    shot("calendars")
    assert any(match(n, "read-only") for n in nodes), "the birthdays should be marked as read-only"
    tap(wait("CardDAV"), 2)
    tick([BOOK])
    sync()
    _, t = until("the first sync", lambda: len(events(PC)) >= 4 and contact("Ann Lee") and events(FAMILY) and events("Birthdays: " + BOOK), 90)
    print(f"     the first sync took {t:.0f} s")


def names_and_colours():
    """Names and colours of the calendars are as on the hub, and the birthdays can only be read"""
    c = calendars()
    assert set(c) == {PC, FAMILY, "Birthdays: " + BOOK}, list(c)
    got = {k: "#%06x" % (int(v["calendar_color"]) & 0xffffff) for k, v in c.items()}
    assert got[PC] == "#ff8800" and got[FAMILY] == "#0082c9", got
    level = {k: int(v["calendar_access_level"]) for k, v in c.items()}
    assert level[PC] >= 500 and level[FAMILY] >= 500 and level["Birthdays: " + BOOK] == 200, level
    books = {x["account_name"] for x in contacts()}
    assert len(books) == 1 and BOOK in books.pop(), books


def on_the_phone():
    """In Android's calendar: Arabic, place, notes, reminder, time zone and all-day are right"""
    e = event(PC, "اجتماع مع أحمد")
    assert e, [x["title"] for x in events(PC)]
    assert int(e["dtstart"]) == ms(day(3, 9, 30), DUBAI) and int(e["dtend"]) == ms(day(3, 11), DUBAI) and e["eventTimezone"] == "Asia/Dubai", e
    assert e["eventLocation"] == "دبي" and e["description"] == "سطر أول\nSecond line, with a comma", e
    r = query(CAL + "/reminders", ["minutes", "method"], f"event_id={e['_id']}")
    assert [x["minutes"] for x in r] == ["15"], r
    look(f"{CAL}/events/{e['_id']}", "meeting")
    e = event(PC, "Two days off")
    assert e["allDay"] == "1" and int(e["dtstart"]) == ms(day(5), UTC) and int(e["dtend"] or 0) in (0, ms(day(7), UTC)), e
    assert event(FAMILY, "عشاء عائلي")


def weekly_dates():
    """A weekly event keeps its hour in London when the clocks change, with one date skipped and one moved"""
    a, b = ms(day(0), UTC), ms(day(230), UTC)
    got = sorted(int(x["begin"]) for x in query(f"{CAL}/instances/when/{a}/{b}", ["begin", "title"], "title LIKE 'Weekly call%'"))
    want = sorted(ms(t + dt.timedelta(hours=4 if i == 2 else 0), LONDON) for i, t in enumerate(WEEKLY) if i != 1)
    assert got == want, f"{len(got)} dates, not {len(want)}; differing: {sorted(set(got) ^ set(want))}"
    assert len({t.replace(tzinfo=LONDON).utcoffset() for t in WEEKLY}) == 2


def the_contacts():
    """In Android's contacts: both numbers with their kinds, email, company, birthday, address, notes and photo"""
    c = contact("Ann Lee")
    n = sorted((x["data1"], x["data2"]) for x in data(c["_id"], "phone_v2"))
    assert n == [("+971 4 765 4321", "3"), ("+971 50 123 4567", "2")], n  # 2 mobile, 3 work
    assert [x["data1"] for x in data(c["_id"], "email_v2")] == ["ann@example.com"]
    assert [(x["data1"], x["data2"]) for x in data(c["_id"], "contact_event")] == [("1990-03-05", "3")]
    assert data(c["_id"], "organization")[0]["data1"] == "Example Ltd" and data(c["_id"], "note")[0]["data1"] == "Met in 2020, in London"
    assert "1 Palm Street" in data(c["_id"], "postal-address_v2")[0]["data1"]
    assert contact("محمد الهاشمي"), [x["display_name"] for x in contacts()]
    look(f"{PEOPLE}/contacts/{c['contact_id']}", "ann")
    pic = query(PEOPLE + "/data", ["data14", "data15"], f"raw_contact_id={c['_id']} AND mimetype='vnd.android.cursor.item/photo'")  # the full picture's number, and a small one
    assert pic and pic[0]["data14"] and pic[0]["data15"] == "BLOB", pic


def birthdays():
    """Ann's birthday is in the birthdays calendar, every year"""
    e = events("Birthdays: " + BOOK)
    assert len(e) == 1 and "Ann Lee" in e[0]["title"] and e[0]["allDay"] == "1" and "YEARLY" in (e[0]["rrule"] or ""), e


def old_ones():
    """Events from more than 90 days ago stay off the phone, which is DAVx5's own setting"""
    assert not event(PC, "200 days ago") and "SUMMARY:200 days ago" in whole(PC)


def tasks():
    """A task arrives in jtx Board, and is done on the hub after it's ticked off there"""
    acc = "?caller_is_syncadapter=true&account_name=admin&account_type=bitfire.at.davdroid"
    find = lambda: next((x for x in query(JTX + acc, ["_id", "summary", "status", "percent", "due"]) if "Buy milk" in (x["summary"] or "")), None)
    x, _ = until("the task", find, 60)
    assert x["summary"] == "Buy milk حليب" and x["due"], x
    sh("am start -W -n at.techbee.jtx/.MainActivity2", timeout=90)
    time.sleep(4)
    shot("jtx")
    for _ in range(12):  # what it shows once, and then its list of tasks
        nodes = screen()
        n = next((n for n in nodes if "Buy milk" in n.text), None)
        box = [b for b in nodes if b.checkable or b.cls == "CheckBox"]
        if n and box:
            tap(min(box, key=lambda b: abs(b.mid - n.mid)), 3)
            break
        go = next((x for x in nodes if match(x, "(?i)skip|next|ok|got it|close|continue|done|dismiss|later|not now")), None) or next((x for x in nodes if match(x, "(?i)tasks")), None)
        if go:
            tap(go, 2)
        else:
            time.sleep(1)
    else:
        raise RuntimeError("the task isn't in jtx Board's list: " + texts(screen())[:700])
    shot("jtx-done")
    _, t = until("the hub hears that it's done", lambda: re.search(r"STATUS:COMPLETED", whole(PC)), OWN)
    print(f"     the hub had it {t:.0f} s later")
    assert "SUMMARY:Buy milk حليب" in whole(PC) and "PRIORITY:1" in whole(PC)


def made_on_the_phone():
    """An event and a contact made on the phone reach the hub by themselves"""
    c = calendars()[PC]["_id"]
    insert(CAL + "/events", {"calendar_id": int(c), "title": "From the phone من الهاتف", "dtstart": ms(day(8, 12), DUBAI), "dtend": ms(day(8, 13), DUBAI), "eventTimezone": "Asia/Dubai", "eventLocation": "Office"})
    _, t = until("the event on the hub", lambda: "SUMMARY:From the phone من الهاتف" in whole(PC), OWN)
    b = whole(PC)
    e = next(x for x in re.findall(r"BEGIN:VEVENT.*?END:VEVENT", b, re.S) if "From the phone" in x)
    assert f"DTSTART;TZID=Asia/Dubai:{L(day(8, 12))}" in e and "LOCATION:Office" in e, e
    acc = contact("Ann Lee")
    insert(PEOPLE + "/raw_contacts", {"account_name": acc["account_name"], "account_type": acc["account_type"]})
    raw = max(int(x["_id"]) for x in query(PEOPLE + "/raw_contacts", ["_id"], "account_type LIKE 'at.bitfire%'"))
    insert(PEOPLE + "/data", {"raw_contact_id": raw, "mimetype": "vnd.android.cursor.item/name", "data2": "سارة", "data3": "Phone"})
    insert(PEOPLE + "/data", {"raw_contact_id": raw, "mimetype": "vnd.android.cursor.item/phone_v2", "data1": "+971509998877", "data2": 2})
    _, u = until("the contact on the hub", lambda: "+971509998877" in whole(BOOK), OWN)
    assert "سارة" in whole(BOOK)
    print(f"     the event took {t:.0f} s and the contact {u:.0f} s, without a tap in DAVx5")


def changed_on_the_phone():
    """Changed on the phone: the hub has the change, and everything else of the event and contact is still there"""
    e = event(PC, "اجتماع مع أحمد")
    change(f"{CAL}/events/{e['_id']}", {"eventLocation": "أبوظبي"})
    until("the change on the hub", lambda: "LOCATION:أبوظبي" in whole(PC), OWN)
    code, b = dav("GET", ids[PC] + "/meeting.ics")
    b = unfold(b)
    lost = [x for x in ("UID:meeting", "SUMMARY:اجتماع مع أحمد", f"DTSTART;TZID=Asia/Dubai:{L(day(3, 9, 30))}", "Second line\\, with a comma", "TRIGGER", "X-S71-TEST:keep me") if x not in b]
    assert code == 200 and not lost, (lost, b)
    m = query(CAL + "/events", ["_id", "rrule"], "title='Weekly call' AND deleted=0")
    insert(f"{CAL}/exception/{m[0]['_id']}", {"originalInstanceTime": ms(WEEKLY[4], LONDON), "title": "Weekly call on Teams"})
    until("one date of the weekly event", lambda: "SUMMARY:Weekly call on Teams" in whole(PC), OWN)
    b = unfold(dav("GET", ids[PC] + "/weekly.ics")[1])
    assert "Weekly call\\, later" in b and "EXDATE" in b and b.count("RECURRENCE-ID") == 2 and "FREQ=WEEKLY" in b, b
    c = contact("Ann Lee")
    row = query(PEOPLE + "/data", ["_id", "data1"], f"raw_contact_id={c['_id']} AND mimetype='vnd.android.cursor.item/email_v2'")[0]
    change(f"{PEOPLE}/data/{row['_id']}", {"data1": "ann.lee@example.com"})
    until("the contact's change on the hub", lambda: "ann.lee@example.com" in whole(BOOK), OWN)
    b = unfold(dav("GET", ids[BOOK] + "/ann.vcf")[1])
    lost = [x for x in ("UID:ann", "FN:Ann Lee", "+971 50 123 4567", "+971 4 765 4321", "1990", "1 Palm Street", "Example Ltd", "Met in 2020", "X-S71-TEST:keep me", "PHOTO") if x not in b]
    assert not lost, (lost, b[:1500])


def deleted_on_the_phone():
    """Deleted on the phone: gone from the hub"""
    delete(f"{CAL}/events/{event(PC, 'From the phone من الهاتف')['_id']}")
    until("the event is gone", lambda: "From the phone" not in whole(PC), OWN)
    c = next(x for x in contacts() if "سارة" in (x["display_name"] or ""))
    delete(f"{PEOPLE}/raw_contacts/{c['_id']}")
    until("the contact is gone", lambda: "+971509998877" not in whole(BOOK), OWN)
    assert "UID:meeting" in whole(PC) and "UID:ann" in whole(BOOK)


def changed_on_the_hub():
    """Changed, added and deleted on the hub: the phone follows at the next sync"""
    put(PC, "meeting.ics", meeting("اجتماع جديد", "Sharjah"))
    put(PC, "new.ics", simple("new", "New on the hub", day(9, 7)))
    assert dav("DELETE", ids[PC] + "/days.ics")[0] in (200, 204)
    assert dav("DELETE", ids[BOOK] + "/mohammed.vcf")[0] in (200, 204)
    sync()
    _, t = until("the phone follows", lambda: event(PC, "اجتماع جديد") and event(PC, "New on the hub") and not event(PC, "Two days off") and not contact("محمد الهاشمي"), 90)
    assert event(PC, "اجتماع جديد")["eventLocation"] == "Sharjah"
    print(f"     after {t:.0f} s")


def both_sides():
    """Changed on both sides while the phone was offline: the hub's version stays, and what was made offline arrives"""
    e = event(PC, "New on the hub")
    sh("cmd connectivity airplane-mode enable")
    time.sleep(4)
    change(f"{CAL}/events/{e['_id']}", {"title": "The phone's version"})
    insert(CAL + "/events", {"calendar_id": int(calendars()[PC]["_id"]), "title": "Made offline", "dtstart": ms(day(11, 12), UTC), "dtend": ms(day(11, 13), UTC), "eventTimezone": "UTC"})
    put(PC, "new.ics", simple("new", "The PC's version", day(9, 7)))
    time.sleep(3)
    sh("cmd connectivity airplane-mode disable")
    until("the network", lambda: "bytes from" in sh("ping -c1 -W2 10.0.2.2", check=False), 60)
    sync()
    until("both sides agree", lambda: not int(next((x["dirty"] for x in events(PC) if "version" in x["title"]), 1)) and
          [x["title"] for x in events(PC) if "version" in x["title"]] == re.findall(r"SUMMARY:(The .*? version)", whole(PC)), 90)
    kept = re.findall(r"SUMMARY:(The .*? version)", whole(PC))
    notes.append(f"changed on both sides: {kept} stays, on the hub and on the phone")
    assert kept == ["The PC's version"], kept
    until("the event made offline", lambda: "SUMMARY:Made offline" in whole(PC), OWN)


def guest():
    """Someone else's password: one calendar to look at, one to change too, and no others"""
    g = api("POST", "/api/calendars/devices", {"name": "Sam", "guest": True, "shares": {ids[PC]: "r", ids[FAMILY]: "rw"}})
    login(g["link"], "guest")
    tap(wait("CalDAV"), 2)
    tick([PC, FAMILY])
    shot("guest-calendars")
    assert not any("Birthdays" in n.text for n in screen())
    sync("guest")
    until("the guest's first sync", lambda: events(PC, "guest") and events(FAMILY, "guest"), 90)
    level = {k: int(v["calendar_access_level"]) for k, v in calendars("guest").items()}
    assert level == {PC: 200, FAMILY: level[FAMILY]} and level[FAMILY] >= 500, level
    insert(CAL + "/events", {"calendar_id": int(calendars("guest")[FAMILY]["_id"]), "title": "Sam was here", "dtstart": ms(day(10, 12), UTC), "dtend": ms(day(10, 13), UTC), "eventTimezone": "UTC"})
    _, t = until("the guest's event on the hub", lambda: "SUMMARY:Sam was here" in whole(FAMILY), OWN)
    print(f"     the guest's event took {t:.0f} s, without a tap in DAVx5")
    # An app that writes anyway, although Android says that this calendar can only be read.
    before = whole(PC)
    change(f"{CAL}/events/{event(PC, 'اجتماع جديد', 'guest')['_id']}", {"title": "Sam changed this"})
    sync("guest")
    until("DAVx5 takes it back", lambda: event(PC, "اجتماع جديد", "guest"), 90)
    assert whole(PC) == before


def removed_password():
    """The phone's password is removed on the hub: DAVx5 says so, and what's on the phone stays"""
    before = (len(events(PC)), len(events(FAMILY)), len(contacts()))
    api("DELETE", "/api/calendars/devices/" + phone["id"])
    sync()
    note = lambda: re.findall(r"Authentication failed|rejected your login credentials", sh("dumpsys notification --noredact", check=False))
    until("DAVx5's message", note, 90)
    sh("cmd statusbar expand-notifications")
    time.sleep(2)
    shot("says-so")
    sh("cmd statusbar collapse")
    after = (len(events(PC)), len(events(FAMILY)), len(contacts()))
    assert before == after and all(after), (before, after)
    assert "UID:meeting" in whole(PC)


def many_on_the_hub():
    """On the hub: bring in a calendar with 1000 events and 500 contacts"""
    ready([])
    ev = "".join(f"BEGIN:VEVENT\r\nUID:e{i}\r\n{stamp}\r\nDTSTART:{L(day(i % 365, 6 + i % 12))}Z\r\nDTEND:{L(day(i % 365, 7 + i % 12))}Z\r\nSUMMARY:Event {i} حدث\r\nLOCATION:Room {i % 7}\r\nEND:VEVENT\r\n" for i in range(1000))
    vc = "".join(f"BEGIN:VCARD\r\nVERSION:3.0\r\nUID:c{i}\r\nFN:Person {i}\r\nN:{i};Person;;;\r\nTEL;TYPE=CELL:+97150{i:07d}\r\nEMAIL:p{i}@example.com\r\nEND:VCARD\r\n" for i in range(500))
    for name, text, n in (("Big", f"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\n{ev}END:VCALENDAR\r\n", 1000), ("Everyone", vc, 500)):
        r = api("POST", f"/api/calendars/import?name={name}", raw=text.encode())
        assert r["done"] == n and r["name"] == name, r
        ids[name] = r["id"]


def many_on_the_phone():
    """The first sync brings all of them to the phone"""
    p = api("POST", "/api/calendars/devices", {"name": "My phone"})
    login(p["link"], "admin")
    tap(wait("CalDAV"), 2)
    tick(["Big"])
    tap(wait("CardDAV"), 2)
    tick(["Everyone"])
    sync()
    start, done = time.time(), {}
    while time.time() - start < 420 and len(done) < 2:
        for k, n, f in (("1000 events", 1000, lambda: len(events("Big", cols=("title",)))), ("500 contacts", 500, lambda: len([c for c in contacts() if c["display_name"]]))):
            if k not in done and f() >= n:
                done[k] = round(time.time() - start)
        time.sleep(2)
    assert len(done) == 2, (done, len(events("Big", cols=("title",))), len(contacts()))
    notes.append("the first sync took " + " and ".join(f"{t} s for {k}" for k, t in done.items()))


def one_of_many():
    """One change among them arrives without fetching everything again"""
    put("Big", "extra.ics", simple("extra", "One more", day(2, 5)))
    sync()
    _, t = until("one more", lambda: query(CAL + "/events", ["title"], "title='One more'"), 90)
    notes.append(f"one new event among 1000 took {t:.0f} s")
    assert t < 40, "as long as fetching all of them again"


# ---------- running them ----------

def step(f):
    t, why = time.time(), ""
    try:
        f()
    except Exception as e:
        why = str(e) or repr(e)
        traceback.print_exc()
        try:
            print("on the screen:", "; ".join(map(repr, screen()))[:3000])
        except Exception as x:
            print(x)
    crash = adb("logcat", "-d", "-b", "crash", check=False)
    if APP in crash:
        why = (why + " CRASH: " if why else "CRASH: ") + crash[-3000:]
        adb("logcat", "-b", "crash", "-c", check=False)
    try:
        shot(f.__name__.replace("_", "-"))
    except Exception as e:
        print("no picture:", e)
    results.append((f.__doc__, why))
    print(f"{'FAIL' if why else 'ok  '} {f.__doc__} ({time.time() - t:.0f} s){': ' + why if why else ''}", flush=True)


adb("root", check=False)
time.sleep(3)
adb("wait-for-device")
sh("for i in $(ime list -s); do ime disable $i; done")  # adb types without it, and it would cover the page
sh("svc power stayon true; settings put system screen_off_timeout 1800000; input keyevent KEYCODE_WAKEUP; wm dismiss-keyguard")
adb("logcat", "-c", check=False)
adb("logcat", "-b", "crash", "-c", check=False)
print("Android", sh("getprop ro.build.version.release").strip(), "DAVx5", re.search(r"versionName=(\S+)", sh(f"dumpsys package {APP}")).group(1),
      "jtx Board", (re.search(r"versionName=(\S+)", sh("dumpsys package at.techbee.jtx", check=False)) or ["", "-"])[1], flush=True)
steps = {"sync": (on_the_hub, connect, choose, names_and_colours, on_the_phone, weekly_dates, the_contacts, birthdays, old_ones, tasks, made_on_the_phone, changed_on_the_phone, deleted_on_the_phone,
                  changed_on_the_hub, both_sides, guest, removed_password),
         "many": (many_on_the_hub, many_on_the_phone, one_of_many)}[PART]
for f in steps:
    step(f)
    if f in (on_the_hub, connect, choose, many_on_the_hub) and results[-1][1]:
        break  # nothing after it can work
bad = [r for r in results if r[1]]
for n in notes:
    print("NOTE", n)
print(f"\n{len(results) - len(bad)} of {len(steps)} steps passed")
for name, why in bad:
    print("  FAILED", name, "-", why[:400])
log = adb("logcat", "-d", check=False)
with open(f"{SHOTS}/{PART}-log.txt", "w") as f:
    f.write(log)
if bad:
    print("\n".join(l[:300] for l in log.splitlines() if re.search(r"Enqueueing|initiated|finished|SyncAdapterImpl|Upload|discarding|Exception:|SyncManager: Sync", l) and re.search(r"davdroid|SyncManager", l))[-40000:])
sys.exit(1 if bad or len(results) < len(steps) else 0)
