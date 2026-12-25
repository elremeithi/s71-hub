#!/usr/bin/env python3
"""Tests of move.sh, against stand-ins: docker (next to this file) with answers recorded from a real
Nextcloud, and a small web server for the addresses. Run: python3 nextcloud/test/test_move.py

Every run of the kit, whatever it is for, is also checked for its promises: only the reading commands
in ALLOWED reached Nextcloud, nothing in its folders changed, nothing in the target was replaced or
deleted, and no password or link address was left anywhere.
"""
import base64, hashlib, http.server, json, os, pty, re, shlex, shutil, signal, ssl, stat, subprocess, sys, tempfile, threading, time, unittest

HERE = os.path.dirname(os.path.abspath(__file__))
KIT = os.path.join(os.path.dirname(HERE), "move.sh")
REAL = os.path.join(HERE, "real")
ME = "%d:%d" % (os.getuid(), os.getgid())
OWNER = "99:100" if os.getuid() == 0 else ME
PASSWORD = 'pa"ss\\word $(id) SECRET-ZZZZ'
W = r"[^\0]+"  # one word of the kit's own

# What may be run in Nextcloud. Written out again here on purpose: a command added to the kit's own
# list fails this test until someone has looked at it. All of these only read, in 28 to 35.
ALLOWED = [
    "status --output=json",
    "app:list --output=json",
    "user:list --info --limit=100000 --output=json",
    "user:setting -- % notes settings",
    "encryption:status --output=json",
    "config:system:get datadirectory",
    "config:system:get objectstore class",
    "config:system:get objectstore_multibucket class",
    "config:system:get dbtype",
    "config:system:get dbhost",
    "config:system:get overwrite.cli.url",
    "files_external:list --all --output=json",
    "share:list --output=json",
    "dav:list-calendars -- %",
    "dav:list-subscriptions -- %",
    "calendar:export --location=php://stdout -- % %",
]
ALLOWED_RE = [re.compile("\0".join(W if w == "%" else re.escape(w) for w in a.split()) + r"\Z") for a in ALLOWED]
ALLOWED_WEB = re.compile(
    r"GET /status\.php|PROPFIND /remote\.php/dav/(calendars|addressbooks/users)/[^/]+/"
    r"|GET /remote\.php/dav/(calendars|addressbooks/users)/[^/]+/[^/]+/\?export"
    r"|GET /ocs/v2\.php/apps/files_sharing/api/v1/shares\?format=json"
)
# The programs the kit may use. Anything else isn't there when it runs.
TOOLS = """bash php awk sed grep find sort comm cmp flock stat readlink mktemp od cat tr head tail wc
mkdir chown chmod cp mv date dirname basename id""".split()
RSYNC_OPTIONS = {"-rt", "-og", "--ignore-existing", "--chown=" + OWNER, "--chmod=D777,F666", "--info=nonreg0", "--8-bit-output", "--stats", "--no-h", "--dry-run", "--info=progress2"}


def tool(name):
    """Unraid has GNU's programs. Ubuntu has others from 26.04 on, and GNU's with gnu before their name."""
    return shutil.which("gnu" + name) or shutil.which(name)


for t in TOOLS + ["rsync", "curl", "sha256sum", "df", "rm"]:
    if not tool(t):
        sys.exit("These tests need %s." % t)


def read(p):
    with open(p, "rb") as f:
        return f.read()


def tree(root):
    """Everything below a folder. The time of the last change shows any write, even of the same bytes."""
    t = {}
    for d, dirs, files in os.walk(os.fsencode(root)):
        for n in [b"."] + dirs + files:
            p = os.path.join(d, n)
            s = os.lstat(p)
            t[p] = (s.st_mode, s.st_uid, s.st_gid, s.st_size, s.st_mtime_ns, s.st_ctime_ns, s.st_ino)
    return t


def running(group):
    """What still runs of a program that was started in a group of its own."""
    left = []
    for p in filter(str.isdigit, os.listdir("/proc")):
        try:
            name, rest = read("/proc/%s/stat" % p).decode("utf-8", "replace").rsplit(")", 1)
        except (FileNotFoundError, ProcessLookupError):
            continue
        state, _, its = rest.split()[:3]
        if int(its) == group and state not in "ZX":
            left.append(name)
    return left


class Web(http.server.BaseHTTPRequestHandler):
    """The addresses of a Nextcloud 31.0.14, with its recorded answers."""

    def answer(self):
        w = self.server.web
        w["log"].append("%s %s" % (self.command, self.path))
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if w.get("answer"):
            code, head, body = w["answer"]
        elif self.path == "/status.php":
            code, head, body = 200, {}, read(REAL + "/web-status").replace(b"31.0.14", w["version"].encode())
        elif self.headers.get("Authorization") != "Basic " + base64.b64encode(("alice:" + PASSWORD).encode()).decode():
            code, head, body = 401, {"WWW-Authenticate": "Basic"}, b"<d:error/>"
        else:
            name = {
                "PROPFIND /remote.php/dav/calendars/alice/": "web-calendars",
                "PROPFIND /remote.php/dav/addressbooks/users/alice/": "web-addressbooks",
                "GET /remote.php/dav/addressbooks/users/alice/club/?export": "web-export-club",
                "GET /remote.php/dav/addressbooks/users/alice/contacts/?export": "web-export-contacts",
                "GET /remote.php/dav/calendars/alice/tasks/?export": "export-tasks",
                "GET /remote.php/dav/calendars/alice/empty/?export": "export-empty",
                "GET /ocs/v2.php/apps/files_sharing/api/v1/shares?format=json": "web-shares",
            }.get(self.command + " " + self.path, "web-export-personal" if "/calendars/" in self.path else None)
            code, head, body = (200 if self.command == "GET" else 207, {}, read(REAL + "/" + name)) if name else (404, {}, b"")
            if self.path in w.get("cut", ()):
                body = body[:200]
        self.send_response(code)
        for k, v in head.items():
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_GET = do_PROPFIND = do_PUT = do_DELETE = do_POST = answer

    def log_message(self, *a):
        pass


class Base(unittest.TestCase):
    def setUp(self):
        self.dir = os.path.realpath(tempfile.mkdtemp(prefix="move test "))  # with a space, to be sure
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.data = self.dir + "/nextcloud data"
        self.app = self.dir + "/appdata"
        self.to = self.dir + "/target"
        for d in (self.data + "/alice/files", self.data + "/mo o'brien/files", self.app + "/config", self.to, self.dir + "/bin", self.dir + "/fake", self.dir + "/tmp"):
            os.makedirs(d)
        self.write(self.data + "/.ncdata", "# Nextcloud data directory\n# Do not change this file.")
        self.write(self.app + "/config/config.php", "<?php\n$CONFIG = [];\n")
        self.file("Trip/plan.txt", "plan")
        self.file("Notes/Shopping.md", "# Shopping")
        self.file("Notes/Recipes/Soup.md", "soup")
        self.file("Notes/.attachments.7/soup.png", "png")
        self.write(self.data + "/mo o'brien/files/mo.txt", "mo")
        self.write(self.data + "/alice/files_versions/Trip/plan.txt.v1", "old")
        self.write(self.data + "/alice/files_trashbin/files/gone.txt.d1", "gone")
        self.write(self.data + "/alice/cache/x", "x")
        self.write(self.data + "/appdata_oc1/preview/1.png", "x")
        self.scene = {
            "data_in": "/data",
            "containers": {
                "mariadb": {"image": "mariadb:11"},
                "nextcloud": {"image": "lscr.io/linuxserver/nextcloud:latest", "mounts": [["/config", self.app], ["/run/x", ""], ["/data", self.data]]},
            },
        }
        self.web = {"log": [], "version": "31.0.14"}
        for t in TOOLS:
            os.symlink(tool(t), self.dir + "/bin/" + t)
        os.symlink(HERE + "/docker", self.dir + "/bin/docker")
        os.symlink(sys.executable, self.dir + "/bin/python3")
        # These run the real program, after writing down how they were called.
        note = '#!/bin/bash\nprintf "%%s\\0" "$@" >>"$FAKE/%s"; printf "\\n" >>"$FAKE/%s"\n'
        self.tool("curl", note % ("curl", "curl") + 'exec %s "$@"\n' % shutil.which("curl"))
        self.tool("rm", note % ("rm", "rm") + "PATH=%s exec rm \"$@\"\n" % shlex.quote(os.environ["PATH"]))
        self.tool("rsync", note % ("rsync", "rsync") + '[[ -z ${FULL:-} || " $* " == *" --dry-run "* ]] || { echo "rsync: [receiver] write failed on \\"x\\": No space left on device (28)" >&2; exit 11; }\n'
                  'exec %s ${SLOW:+--bwlimit=$SLOW} "$@"\n' % shutil.which("rsync"))
        self.tool("sha256sum", note % ("sums", "sums") + '%s "${NAP:-0}"\nexec %s "$@"\n' % (tool("sleep"), tool("sha256sum")))
        self.tool("df", '#!/bin/bash\n[[ $1 != --output=fstype ]] || { echo Type; echo "${FSTYPE:-xfs}"; exit; }\n[[ -z ${AVAIL:-} ]] || { echo Avail; echo "$AVAIL"; exit; }\nexec %s "$@"\n' % tool("df"))

    def tool(self, name, text):
        self.write(self.dir + "/bin/" + name, text)
        os.chmod(self.dir + "/bin/" + name, 0o755)

    def write(self, path, text):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as f:
            f.write(text if isinstance(text, bytes) else text.encode())

    def file(self, name, text="x", root=None):
        p = os.path.join(os.fsencode(root or self.data + "/alice/files"), name if isinstance(name, bytes) else name.encode())
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "wb") as f:
            f.write(text if isinstance(text, bytes) else text.encode())
        return p

    def serve(self, tls=False):
        s = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Web)
        s.web = self.web
        if tls:
            subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=nextcloud", "-keyout", self.dir + "/key", "-out", self.dir + "/cert"], check=True, capture_output=True)
            c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            c.load_cert_chain(self.dir + "/cert", self.dir + "/key")
            s.socket = c.wrap_socket(s.socket, server_side=True)
        threading.Thread(target=s.serve_forever, daemon=True).start()
        self.addCleanup(s.server_close)
        self.addCleanup(s.shutdown)
        return "%s://127.0.0.1:%d" % ("https" if tls else "http", s.server_port)

    def start(self, *args, env={}, **kw):
        with open(self.dir + "/fake/scene.json", "w") as f:
            json.dump(self.scene, f)
        e = {"PATH": self.dir + "/bin", "FAKE": self.dir + "/fake", "TMPDIR": self.dir + "/tmp", "HOME": self.dir, "LANG": "C.UTF-8", **env}
        if not any(a == "--to" for a in args):
            args += ("--to", self.to)
        return subprocess.Popen(["bash", KIT, *args, "--owner", OWNER], env=e, start_new_session=True, **kw)

    def run_kit(self, *args, says="", ok=True, env={}, during=None):
        """Runs the kit, and checks its promises. Gives what it printed."""
        before, there = tree(self.data) | tree(self.app), self.kept()
        for f in ("calls", "curl", "rsync", "sums", "rm"):
            open(self.dir + "/fake/" + f, "w").close()
        self.web["log"].clear()
        p = self.start(*args, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        if during:
            during(p)
        out = p.communicate(says.encode(), timeout=120)[0].decode("utf-8", "replace")
        self.code = p.returncode
        self.promises(before, there, out)
        if ok is not None:
            self.assertEqual(p.returncode == 0, ok, out)
        return out

    def kept(self):
        t = {}
        for d, dirs, files in os.walk(os.fsencode(self.to)):
            for n in files:
                p = os.path.join(d, n)
                t[p] = None if os.path.islink(p) else read(p)
        return t

    def promises(self, before, there, out):
        for c in self.docker():
            if c[0] == "exec":
                words = c[6:]
                self.assertTrue(any(r.match("\0".join(words)) for r in ALLOWED_RE), "ran in Nextcloud: %r" % words)
            else:
                self.assertIn(c[0], ("ps", "inspect"))
        for r in self.web["log"]:
            self.assertRegex(r, r"\A(%s)\Z" % ALLOWED_WEB.pattern)
        for line in read(self.dir + "/fake/rsync").split(b"\0\n")[:-1]:
            a = line.decode("utf-8", "replace").split("\0")
            self.assertEqual(a[-3], "--")
            self.assertLessEqual(set(a[:-3]), RSYNC_OPTIONS)
            self.assertIn("--ignore-existing", a)
            self.assertTrue(a[-2].startswith(self.data + "/"))
            self.assertTrue(a[-1].startswith((self.to + "/", self.dir + "/tmp/")))
        for line in read(self.dir + "/fake/rm").split(b"\0\n")[:-1]:
            a = line.decode().split("\0")
            self.assertRegex(a[-1], "^%s/tmp/tmp\\.\\w+$|^%s/.*/\\.move\\.\\w+$" % (re.escape(self.dir), re.escape(self.to)))
        self.assertEqual(before, tree(self.data) | tree(self.app), "something in Nextcloud's folders changed")
        now = self.kept()
        for p, b in there.items():
            self.assertIn(p, now, "deleted from the target")
            grows = p.endswith(b"/log.txt") or b"/reports/sums/" in p
            self.assertTrue(now[p] == b or grows and now[p].startswith(b), "replaced in the target: %r" % p)
        self.assertNotIn(b"SECRET", b"".join(b for p, b in now.items() if b and not p.endswith(b"followed calendars.txt")))
        self.assertNotIn(b"SECRET", read(self.dir + "/fake/curl"))
        self.assertNotIn("SECRET", out)
        if self.code >= 0:
            self.assertEqual(os.listdir(self.dir + "/tmp"), [], "left something in the temporary folder")

    def docker(self):
        return [json.loads(l) for l in read(self.dir + "/fake/calls").splitlines()]

    def calls(self):
        return [" ".join(c[6:]) for c in self.docker() if c[0] == "exec"]

    def bash(self, script):
        """Runs a piece of bash with the kit's functions loaded."""
        with open(self.dir + "/fake/scene.json", "w") as f:
            json.dump(self.scene, f)
        open(self.dir + "/fake/calls", "w").close()
        return subprocess.run(["bash", "-c", 'source "$1"\n' + script, "test", KIT], env={"PATH": self.dir + "/bin", "FAKE": self.dir + "/fake"}, capture_output=True, text=True)


class OnlyReads(Base):
    def test_its_own_list(self):
        r = self.bash('printf "%s\\n" "${READS[@]}"')
        self.assertEqual(r.stdout.splitlines(), ALLOWED)

    def test_refuses_the_rest(self):
        ready = 'W=$(mktemp -d); trap \'rm -r "$W"\' EXIT; CONTAINER=nextcloud KIND=linuxserver; '
        self.assertEqual(self.bash(ready + "nc status --output=json").returncode, 0)
        self.assertEqual(len(self.calls()), 1)
        for c in (
            "maintenance:mode --on", "maintenance:mode", "files:scan --all", "encryption:decrypt-all", "status", "user:delete alice", "user:delete -- alice",
            "user:setting -- alice notes settings x", "user:setting -- alice notes settings --delete", "user:setting --delete alice notes settings", "user:setting -- alice notes other",
            "calendar:export --location=/data/x -- alice personal", "calendar:export -- alice personal", "calendar:export --location=php://stdout alice --location=/x personal",
            "config:system:set datadirectory", "config:system:get dbpassword", "config:system:get secret", "config:list system --private", "files_external:list --all --output=json --show-password",
            "share:list --output=json --x", "dav:list-calendars -- alice b", "dav:delete-calendar -- alice personal", "'status --output=json'", "''",
        ):
            r = self.bash(ready + "nc " + c)
            self.assertEqual((r.returncode, self.calls()), (1, []), c)
            self.assertIn("isn't allowed", r.stderr)
        for c in ("rm nextcloud", "stop nextcloud", "exec nextcloud", "inspect nextcloud", "image", "ps x"):
            r = self.bash(ready + "dk " + c)
            self.assertEqual((r.returncode, read(self.dir + "/fake/calls")), (1, b""), c)
        for c in ("PUT /remote.php/dav/calendars/alice/x/", "DELETE /remote.php/dav/calendars/alice/personal/", "GET /remote.php/dav/files/alice/", "POST /ocs/v2.php/apps/files_sharing/api/v1/shares?format=json", "GET /"):
            r = self.bash(ready + "URL=http://127.0.0.1:1 LOGIN=a PASS=b; web " + c)
            self.assertEqual((r.returncode, os.path.exists(self.dir + "/fake/curl")), (1, False), c)

    def test_nothing_else_reaches_them(self):
        """docker, curl and rsync are named as commands in their own functions only."""
        own = {"docker": ("dk", "nc"), "curl": ("web",), "rsync": ("copy_tree",)}
        where, inside = "", []
        for line in read(KIT).decode().splitlines():
            m = re.match(r"(\w+)\(\) \{", line)
            where = m.group(1) if m else where
            code = re.sub(r"(^|\s)#.*", "", line)
            code = re.sub(r"'[^']*'|\"[^\"$]*\"", "''", code) if where != "web" else code
            for w in re.findall(r"(?:^|[\s;|&(`{])(docker|curl|rsync)(?=\s)", code):
                if not (where == "main" and "for t in" in line):
                    inside.append((w, where))
            if line.startswith("}"):
                where = ""
        self.assertTrue({w for w, _ in inside} == set(own), inside)
        for w, f in inside:
            self.assertIn(f, own[w], "%s is run in %s()" % (w, f or "no function"))
        text = read(KIT).decode()
        self.assertEqual(re.findall(r"\brm -\S+.*", text), ['rm -f -- "$tmp" # the kit\'s own unfinished file', "rm -rf -- \"$W\"' EXIT"])
        for word in ("eval ", "--delete", "--remove-source", "--inplace", "--force", "truncate", "shred", "mkfs", "sqlite", "mysql", "php://filter"):
            self.assertNotIn(word, text)


class Guide(unittest.TestCase):
    def test_fits_the_kit(self):
        guide, kit = (read(p).decode() for p in (os.path.join(os.path.dirname(KIT), "README.md"), KIT))
        self.assertIn("\n## If encryption is on\n", guide)  # the kit sends you there
        for step, more in re.findall(r"bash move\.sh ?([a-z]*)([^`\n]*)", guide):
            self.assertRegex(kit, r"\n  %s  +[A-Z]" % step if step else "--help")
            for o in re.findall(r"--[a-z-]+", more):
                self.assertIn(o, kit)
        self.assertIn("only the %d in" % len(ALLOWED), guide)


class Finding(Base):
    def test_check(self):
        self.scene.update(apps=["calendar", "contacts", "notes", "deck", "spreed", "files_external", "groupfolders"], noise="PHP Warning:  Module \"x\" is already loaded in Unknown on line 0\n")
        os.makedirs(self.data + "/__groupfolders/1/files")
        os.makedirs(self.data + "/former/files")
        out = self.run_kit("check")
        for s in ('"nextcloud", version 35.0.4', "Data folder: " + self.data, "mysql, at mariadb:3306", "Encryption:  off", "alice: 4 files", "mo o'brien (Mo O'Brien عربي): 1 file, 2 B",
                  "copies from: Calendar, Contacts, Notes", "doesn't copy: Deck, Talk, Team folders", 'External storage "/Media صور"', "/mnt/media", "1 team folder won't", "former/files belongs to nobody", "Public links: 3"):
            self.assertIn(s, out)
        self.assertEqual(sorted(os.listdir(self.to)), ["log.txt"])

    def test_check_without_the_share(self):
        out = self.run_kit("check", "--to", self.dir + "/not yet")
        self.assertIn('Add the share "not yet"', out)
        self.assertFalse(os.path.exists(self.dir + "/not yet"))
        self.assertIn("There's no folder", self.run_kit("files", "--copy", "--to", self.dir + "/not yet", ok=False))

    def test_each_image(self):
        for image, name, root in (
            ("nextcloud", "nextcloud", "/var/www/html"), ("nextcloud:35-fpm-alpine", "nextcloud", "/var/www/html"), ("docker.io/library/nextcloud:stable@sha256:00", "cloud", "/var/www/html"),
            ("ghcr.io/nextcloud-releases/aio-nextcloud:latest", "nextcloud-aio-nextcloud", "/var/www/html"), ("linuxserver/nextcloud:30.0.1", "nextcloud", "/config"),
        ):
            inner = "/mnt/ncdata" if "aio" in image else ("/data" if "linuxserver" in image else "/var/www/html/data")
            self.scene["data_in"] = inner
            self.scene["containers"] = {
                "nextcloud-aio-mastercontainer": {"image": "ghcr.io/nextcloud-releases/all-in-one:latest"},
                name: {"image": image, "mounts": [[root, self.app], [inner, self.data]]},
            }
            self.assertIn("alice: 4 files", self.run_kit("check"), image)

    def test_data_inside_the_main_folder(self):
        os.rename(self.data, self.app + "/data")
        self.data = self.app + "/data"
        self.scene["data_in"] = "/var/www/html/data"
        self.scene["containers"]["nextcloud"] = {"image": "nextcloud:35", "mounts": [["/var/www/html", self.app]]}
        self.assertIn("Data folder: " + self.data, self.run_kit("check"))

    def test_refuses_what_it_does_not_know(self):
        box = self.scene["containers"]["nextcloud"]
        for change, args, say in (
            ({"image": "someone/nextcloud-ffmpeg:latest"}, (), "No Nextcloud container was found that this kit knows"),
            ({"image": "someone/nextcloud-ffmpeg:latest"}, ("--container", "nextcloud"), "isn't a Nextcloud this kit knows"),
            ({}, ("--container", "mariadb"), "isn't a Nextcloud this kit knows"),
            ({}, ("--container", "nope"), "isn't a Nextcloud this kit knows"),
            ({"state": "exited"}, (), "isn't running"),
        ):
            self.scene["containers"]["nextcloud"] = {**box, **change}
            self.assertIn(say, self.run_kit("files", "--copy", *args, says="yes\n", ok=False))
            self.assertEqual(self.calls(), [])
        self.scene["containers"] = {}
        self.assertIn("No Nextcloud container", self.run_kit("check", ok=False))
        self.scene["daemon"] = False
        self.assertIn("Docker doesn't answer: Cannot connect", self.run_kit("check", ok=False))

    def test_more_than_one(self):
        self.scene["containers"]["old-cloud"] = {"image": "nextcloud:28", "mounts": [["/var/www/html", self.app], ["/data", self.data]]}
        out = self.run_kit("check", ok=False)
        self.assertIn("more than one Nextcloud: nextcloud, old-cloud", out)
        self.assertIn('"old-cloud"', self.run_kit("check", "--container", "old-cloud"))

    def test_stops_when_files_cannot_be_read(self):
        def stops(say, step="files"):
            out = self.run_kit(step, *(["--copy"] if step == "files" else []), says="yes\nyes\n", ok=False)
            self.assertIn(say, out)
            self.assertEqual(sorted(os.listdir(self.to)), ["log.txt"], out)

        self.scene["encryption"] = True
        for s in ("check", "files", "notes", "compare"):
            stops("Server-side encryption is on", s)
        self.scene["encryption"] = False
        self.write(self.data + "/alice/files_encryption/keys/x", "key")
        self.file("enc.txt", b"HBEGIN:oc_encryption_module:OC_DEFAULT_MODULE:cipher:AES-256-CTR:HEND---")
        stops("alice still has 1 encrypted file")
        os.remove(self.data + "/alice/files/enc.txt")
        self.scene["system"] = {"objectstore class": "OC\\Files\\ObjectStore\\S3"}
        stops("object storage")
        self.scene["system"] = {}
        self.scene["status"] = {"needsDbUpgrade": True}
        stops("waiting for an update")
        self.scene["status"] = {"installed": False}
        stops("never set up")
        self.scene["status"] = {}
        self.scene["fails"] = {"status --output=json": {"out": "An unhandled exception has been thrown:\nException: Can't connect to the database in /x.php:1\nStack trace:\n#0 PDO->__construct('mysql', 'nc', 'SECRET')\n"}}
        stops("Can't connect to the database")
        self.scene["fails"] = {"status --output=json": {"out": "hello", "code": 0}}
        stops("couldn't be read")
        self.scene["fails"] = {}
        os.remove(self.data + "/.ncdata")
        stops("doesn't look like Nextcloud's data folder")
        self.scene["containers"]["nextcloud"]["mounts"] = [["/config", self.app]]
        stops("isn't in any of the folders the container is given")

    def test_the_folder_to_copy_to(self):
        for to, say in ((self.data + "/x", "inside each other"), (self.data, "inside each other"), (self.dir, "inside each other"), (self.app + "/x", "inside one of Nextcloud's own folders"), ("here", "needs a whole path")):
            self.assertIn(say, self.run_kit("files", "--copy", "--to", to, says="yes\n", ok=False))
        os.symlink(self.data, self.dir + "/link")
        self.assertIn("inside each other", self.run_kit("files", "--copy", "--to", self.dir + "/link/x", says="yes\n", ok=False))
        for t in ("tmpfs", "rootfs", "vfat"):
            self.assertRegex(self.run_kit("files", "--copy", says="yes\n", ok=False, env={"FSTYPE": t}), "memory|USB stick")
        self.assertIn("doesn't fit", self.run_kit("files", "--copy", says="yes\n", ok=False, env={"AVAIL": "5"}))
        os.symlink(self.data + "/alice", self.to + "/files")
        self.assertIn("link to another place", self.run_kit("files", "--copy", says="yes\n", ok=False))

    def test_unraid_paths(self):
        r = self.bash('for p in /mnt/user/a/b /mnt/cache/a/b /mnt/disk12/a/b /mnt/user0/a/../a/b /mnt/disks/usb/a /mnt/user /srv/a; do plain "$p"; echo "$PLAIN"; done')
        self.assertEqual(r.stdout.split(), ["/mnt/any/a/b/"] * 4 + ["/mnt/disks/usb/a/", "/mnt/any/", "/srv/a/"])

    def test_only_one_at_a_time(self):
        import fcntl
        with open(self.to + "/log.txt", "a") as f:
            fcntl.flock(f, fcntl.LOCK_EX)
            self.assertIn("already running", self.run_kit("files", ok=False))

    def test_options(self):
        for args, say in ((("nope",), "no step"), (("files", "--delete"), "no option"), (("files", "notes"), "One step"), (("calendars", "--copy"), "goes with"), (("files", "--user", "bob"), 'no user "bob"'), (("files", "--user", ""), "needs a value")):
            self.assertIn(say, self.run_kit(*args, ok=False))
        self.assertIn("Usage", self.run_kit("--help"))


class Calendars(Base):
    def test_by_command(self):
        out = self.run_kit("calendars", says="yes\nno\n")
        for s in ("alice: 6 calendars", "Personal: 5 events, 0 tasks", "Tasks: 0 events, 3 tasks", "Empty one: empty", "Left out: 1 calendar that others share", "1 calendar you follow by address", "Saved: 5 calendars, with 20 events and 3 tasks", "mo o'brien: 2 calendars"):
            self.assertIn(s, out)
        d = self.to + "/calendars/alice/"
        self.assertEqual(sorted(os.listdir(d)), sorted(["Awkward uri.ics", "Personal.ics", "Tasks.ics", "Work; plans - 2026 & more.ics", "followed calendars.txt", "عمل.ics"]))
        self.assertFalse(os.path.exists(self.to + "/calendars/mo o'brien"))
        got, was = read(d + "Personal.ics"), read(REAL + "/export-personal")
        self.assertEqual(got.replace(b"X-WR-CALNAME:Personal\r\n", b""), was)
        self.assertIn(b"Fix <info>this</info> & <b>that</b>", got)
        self.assertIn(b"X-WR-CALNAME:Work\\; plans | 2026 & more\r\n", read(d + "Work; plans - 2026 & more.ics"))
        self.assertIn("calendar:export --location=php://stdout -- alice it's $(id) `x`; q", self.calls())
        self.assertIn("SECRETTOKEN", read(d + "followed calendars.txt").decode())
        s = os.stat(d + "Personal.ics")
        self.assertEqual(("%d:%d" % (s.st_uid, s.st_gid), stat.S_IMODE(s.st_mode)), (OWNER, 0o660))

        self.assertIn("nothing changed", self.run_kit("calendars", says="yes\nno\n"))
        self.assertEqual(len(os.listdir(d)), 6)
        self.scene["exports"] = {"personal": was.decode().replace("Dentist", "Doctor")}
        for _ in range(2):  # a second time it's there already, under its new name
            self.assertIn("use this file, not the older one" if _ == 0 else "nothing changed", self.run_kit("calendars", says="yes\nno\n"))
            self.assertEqual(len(os.listdir(d)), 7)

    def test_a_calendar_that_fails(self):
        self.scene["exports"] = {"work-1": "BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\n"}
        self.scene["fails"] = {"calendar:export --location=php://stdout -- alice tasks": {"out": "BEGIN:VCALENDAR\n", "err": "\nIn Reader.php line 9:\n\n  This event is broken\n\n"}}
        out = self.run_kit("calendars", says="yes\nno\n", ok=False)
        self.assertIn("Tasks: Nextcloud couldn't export it: This event is broken", out)
        self.assertIn("2 calendars couldn't be saved", out)
        self.assertEqual(sorted(os.listdir(self.to + "/calendars/alice")), sorted(["Awkward uri.ics", "Personal.ics", "followed calendars.txt", "عمل.ics"]))

    def test_encrypted_files_do_not_matter_here(self):
        self.scene["encryption"] = True
        self.assertIn("Saved: 5 calendars", self.run_kit("calendars", "--user", "alice", says="yes\n"))

    def test_needs_nextcloud_running(self):
        self.scene["status"] = {"maintenance": True}
        self.assertIn("docker exec nextcloud occ maintenance:mode --off", self.run_kit("calendars", ok=False))

    def test_no_answer_is_a_no(self):
        self.run_kit("calendars", says="")
        self.assertEqual(os.listdir(self.to), ["log.txt"])

    def test_counts(self):
        """The hub counts these files the same way: hub/nextcloud_kit_test.go."""
        for f, n in ((HERE + "/awkward.ics", "4 1 1 0"), (REAL + "/export-personal", "5 0 0 0"), (REAL + "/export-tasks", "0 3 0 0"), (REAL + "/web-export-personal", "4 0 0 0")):
            self.assertEqual(self.bash('count_ics "%s"' % f).stdout.strip(), n)
        self.assertEqual(self.bash('count_vcf "%s"' % (HERE + "/awkward.vcf")).stdout.strip(), "3 1 3 0")


class ThroughTheAddress(Base):
    def setUp(self):
        super().setUp()
        self.scene["status"] = {"versionstring": "31.0.14", "version": "31.0.14.1"}

    def test_calendars(self):
        url = self.serve()
        out = self.run_kit("calendars", "--url", url, says="\n%s\nyes\n\n\n" % PASSWORD)
        for s in ("alice: 6 calendars", "Personal: 4 events, 0 tasks", "Left out: 1", "1 calendar you follow", "mo o'brien is skipped", "Saved: 5 calendars, with 16 events and 3 tasks"):
            self.assertIn(s, out)
        self.assertEqual(read(self.to + "/calendars/alice/Personal.ics"), read(REAL + "/web-export-personal"))
        self.assertIn("GET /remote.php/dav/calendars/alice/it%27s%20%24%28id%29%20%60x%60%3B%20q/?export", self.web["log"])
        self.assertIn("GET /remote.php/dav/calendars/alice/-/?export", self.web["log"])

    def test_contacts(self):
        self.scene["url"] = self.serve()  # what Nextcloud says its address is, taken with Enter
        out = self.run_kit("contacts", says="\n\n%s\nyes\n\n\n" % PASSWORD)
        for s in ("alice: 2 address books", "Contacts: 3 contacts, 0 with a photo, 2 groups", "نادي & Club: 1 contact", "Saved: 2 address books, with 4 contacts"):
            self.assertIn(s, out)
        self.assertEqual(sorted(os.listdir(self.to + "/contacts/alice")), sorted(["Contacts.vcf", "نادي & Club.vcf"]))
        self.assertIn("nothing changed", self.run_kit("contacts", says="\n\n%s\nyes\n\n\n" % PASSWORD))

    def test_half_an_answer(self):
        self.web["cut"] = ["/remote.php/dav/addressbooks/users/alice/contacts/?export"]
        out = self.run_kit("contacts", "--url", self.serve(), "--user", "alice", says="\n%s\nyes\n" % PASSWORD, ok=False)
        self.assertIn("Contacts: Nextcloud couldn't export it", out)
        self.assertEqual(os.listdir(self.to + "/contacts/alice"), ["نادي & Club.vcf"])

    def test_wrong_password(self):
        out = self.run_kit("contacts", "--url", self.serve(), says="\nwrong\n" * 4, ok=False)
        self.assertIn("Three times wrong", out)
        self.assertEqual(sum("PROPFIND" in r for r in self.web["log"]), 3)

    def test_wrong_address(self):
        url = self.serve()
        for answer, say in (
            ((302, {"Location": "https://login.example.com/x?token=abc"}, b""), "sends you on to https://login.example.com/x."),
            ((200, {}, b"<html>Sign in</html>"), "isn't Nextcloud's own address"), ((400, {}, b""), "error (400)"),
            ((200, {}, b'{"installed":true,"versionstring":"20.0.0"}'), "another Nextcloud"),
        ):
            self.web["answer"] = answer
            out = self.run_kit("contacts", "--url", url, says="\n%s\n" % PASSWORD, ok=False)
            self.assertIn(say, out)
            self.assertNotIn("token=abc", out)
            self.assertEqual(self.web["log"], ["GET /status.php"])  # the password was never sent
        for bad, say in (("http://cloud.example.com", "isn't encrypted"), ("ftp://x", "isn't an address"), ("http://a:b@192.168.1.10", "isn't an address"), ("http://127.0.0.1:1", "doesn't answer")):
            self.assertIn(say, self.run_kit("contacts", "--url", bad, ok=False))

    @unittest.skipUnless(shutil.which("openssl"), "no openssl")
    def test_certificate_of_its_own(self):
        url = self.serve(tls=True)
        self.assertIn("Stopped.", self.run_kit("contacts", "--url", url, says="no\n", ok=False))
        self.assertEqual(self.web["log"], [])
        self.assertIn("with 4 contacts", self.run_kit("contacts", "--url", url, "--user", "alice", says="yes\n\n%s\nyes\n" % PASSWORD))

    def test_links(self):
        out = self.run_kit("links", "--url", self.serve(), says="\n%s\n\n\n" % PASSWORD)
        self.assertIn("3 public links", out)
        text = read(self.to + "/reports/public links.txt").decode()
        for s in ("/Trip  (folder)\n  Guests can:  look and add\n  Ends:        2027-06-01\n  Password:    no\n  Label:       For the trip second line", "/report.pdf\n  Guests can:  look\n  Ends:        never\n  Password:    yes\n  Note:        for the accountant", "/Trip/صور  (folder)", ".../s/t4oZ..."):
            self.assertIn(s, text)
        self.assertNotIn("plan.txt", text)  # shared with a person, not by link


class Files(Base):
    def test_looks_first(self):
        out = self.run_kit("files")
        self.assertIn("alice: 4 files", out)
        self.assertIn("nothing was copied", out)
        self.assertFalse(os.path.exists(self.to + "/files"))
        self.assertIn("Nothing was copied", self.run_kit("files", "--copy", says="no\n"))
        self.run_kit("files", "--copy", says="")
        self.assertFalse(os.path.exists(self.to + "/files"))

    def test_copies(self):
        names = [b"new\nline", b"a:b?.txt", b"end. ", b"CON.txt", b"Same.txt", b"same.TXT", b"bad\xff\xfe.txt", b"back\\slash.txt", b"esc\x1b[31mred", b"-n", b"%s $(id) `id`", b"  two  spaces", "صور/صورة 1.jpg".encode(), b"\"quoted\" 'it'", b"*", b"~", b"#x", b".hidden"]
        if subprocess.run([tool("sha256sum"), "-z", b"/dev/null", self.file(b"\xff")], capture_output=True).stdout.count(b"\xff") == 0:
            names.remove(b"bad\xff\xfe.txt")  # not GNU's: it changes such names. The kit then says it couldn't read them
        os.remove(self.data.encode() + b"/alice/files/\xff")
        for n in names:
            os.utime(self.file(b"odd/" + n, n), ns=(1, 1551675967123456789))
        os.makedirs(self.data + "/alice/files/Empty/In it")
        os.symlink("/etc/passwd", self.data + "/alice/files/link")
        self.scene["status"] = {"maintenance": True}
        out = self.run_kit("files", "--copy", says="yes\n")
        self.assertIn("Copied: %d files" % (5 + len(names)), out)
        self.assertIn("1 link to another place", out)
        self.assertNotIn("\x1b", out)
        a, b = os.fsencode(self.data + "/alice/files"), os.fsencode(self.to + "/files/alice")
        for n in names:
            s = os.stat(b + b"/odd/" + n)
            self.assertEqual((read(b + b"/odd/" + n), s.st_mtime_ns, "%d:%d" % (s.st_uid, s.st_gid), stat.S_IMODE(s.st_mode)), (n, 1551675967123456789, OWNER, 0o666), n)
        self.assertEqual(stat.S_IMODE(os.stat(b + b"/odd").st_mode), 0o777)
        self.assertTrue(os.path.isdir(b + b"/Empty/In it"))
        self.assertEqual(sorted(os.listdir(self.to + "/files")), ["alice", "mo o'brien"])
        listed = read(self.to + "/reports/names to look at.txt").decode("utf-8", "replace")
        for n in ("a:b?.txt", "end. ", "CON.txt", "back\\slash.txt", "new?line", "odd/*", '"quoted"'):
            self.assertIn(n + "", listed)
        self.assertRegex(listed, r"(?i)same\.txt  ->  differs only in capitals")
        if b"bad\xff\xfe.txt" in names:
            self.assertRegex(listed, r"odd/bad.*damaged letters")
        for n in ("صورة", "hidden", "%s", "-n ", "two  spaces"):
            self.assertNotIn(n, listed)
        self.assertIn("byte for byte", self.run_kit("compare"))
        self.assertIn("Everything is there already", self.run_kit("files", "--copy"))

    def test_never_replaces(self):
        self.file("plan.txt", "mine", self.to + "/files/alice/Trip")
        self.file("report.pdf", "new")
        self.assertIn("Already there, and left alone: 1 file", self.run_kit("files", "--copy", says="yes\n"))
        self.assertEqual(read(self.to + "/files/alice/Trip/plan.txt"), b"mine")
        self.assertEqual(read(self.to + "/files/alice/report.pdf"), b"new")

    def test_full_disk(self):
        out = self.run_kit("files", "--copy", says="yes\n", ok=False, env={"FULL": "1"})
        self.assertIn("The disk you copy to is full", out)
        self.assertIn("Copied: 5 files", self.run_kit("files", "--copy", says="yes\n"))

    @unittest.skipIf(subprocess.run(["unshare", "-rm", "mount", "-t", "tmpfs", "none", "/mnt"], capture_output=True).returncode, "can't make a small disk here")
    def test_a_disk_that_is_really_full(self):
        for i in range(30):
            self.file("big/%d" % i, os.urandom(100000))
        with open(self.dir + "/fake/scene.json", "w") as f:
            json.dump(self.scene, f)
        script = 'mount -t tmpfs -o size=1m none "$1"; bash "$2" files --copy --to "$1" --owner 0:0 <<<yes; echo "code $?"; cd "$1/files/alice/big"; for f in * .[!.]*; do cmp "$f" "$3/$f"; done && echo whole'
        e = {"PATH": self.dir + "/bin:" + os.environ["PATH"], "FAKE": self.dir + "/fake", "AVAIL": "99999999999"}
        r = subprocess.run(["unshare", "-rm", "bash", "-c", script, "-", self.to, KIT, self.data + "/alice/files/big"], env=e, capture_output=True, text=True)
        self.assertIn("The disk you copy to is full", r.stdout + r.stderr)
        self.assertIn("code 1", r.stdout)

    def test_stopped_and_run_again(self):
        for i in range(8):
            self.file("big/%d" % i, os.urandom(1000000))
        for sig, code in ((signal.SIGINT, 130), (signal.SIGKILL, -9)):
            def stop(p):
                p.stdin.write(b"yes\n")
                p.stdin.flush()
                for _ in range(200):
                    time.sleep(0.05)
                    if os.path.isdir(self.to + "/files/alice/big") and len(os.listdir(self.to + "/files/alice/big")) >= (2 if sig == signal.SIGINT else 4):
                        break
                os.killpg(p.pid, sig)

            out = self.run_kit("files", "--copy", ok=None, env={"SLOW": "2000"}, during=stop)
            self.assertEqual(self.code, code, out)
            d = self.to + "/files/alice/big/"
            whole = [f for f in os.listdir(d) if not f.startswith(".")]
            self.assertLess(len(whole), 8)
            for f in whole:
                self.assertEqual(read(d + f), read(self.data + "/alice/files/big/" + f))
        shutil.rmtree(self.dir + "/tmp")  # the killed one couldn't clean up
        os.mkdir(self.dir + "/tmp")
        self.assertIn("Already there, and left alone", self.run_kit("files", "--copy", says="yes\n"))
        out = self.run_kit("compare")
        self.assertIn("byte for byte", out)
        self.assertIn("Only in the copy: 1", out)  # rsync's half file, under a name of its own

    def test_on_a_screen(self):
        """With a terminal there's a progress line, and the result is the same."""
        self.file("big", os.urandom(3000000))
        main, side = pty.openpty()
        p = self.start("files", "--copy", stdin=side, stdout=side, stderr=side)
        os.close(side)
        os.write(main, b"yes\n")
        out = b""
        try:
            while b := os.read(main, 65536):
                out += b
        except OSError:
            pass
        self.assertEqual(p.wait(), 0, out)
        self.assertIn(b"100%", out)
        self.assertIn(b"Copied: 6 files", out)

    def test_notes(self):
        out = self.run_kit("notes", says="yes\n")
        self.assertIn('alice: 2 notes in "Notes", 3 files with the pictures', out)
        self.assertIn("Copied now: 3 files. In the copy: 3 files.", out)
        self.assertEqual(read(self.to + "/notes/alice/.attachments.7/soup.png"), b"png")
        self.assertIn("mo o'brien: there's no folder", out)
        self.scene["notes"] = {"alice": "Trip"}
        self.assertIn('in "Trip"', self.run_kit("notes", "--user", "alice", says="no\n"))
        self.scene["notes"] = {"alice": "../../mo o'brien"}
        self.assertIn("there's no folder", self.run_kit("notes", "--user", "alice", says="yes\n"))
        self.assertIn('in "Notes/Recipes"', self.run_kit("notes", "--user", "alice", "--notes-folder", "/Notes/Recipes/", says="no\n"))


class Compare(Base):
    def setUp(self):
        super().setUp()
        self.assertIn("Nothing is copied yet", self.run_kit("compare", ok=False))
        self.run_kit("files", "--copy", says="yes\n")
        self.run_kit("notes", says="yes\n")

    def test_what_differs(self):
        c = self.to + "/files/alice/"
        self.file("Trip/plan.txt", "PLAN", c)
        os.remove(c + "Notes/Shopping.md")
        self.file("extra\nfile", "", c)
        self.file("later.txt", "later")
        self.file("Empty later/x")
        os.remove(self.data + "/alice/files/Empty later/x")
        os.utime(c + "Notes/Recipes/Soup.md", (5, 5))
        out = self.run_kit("compare", ok=False)
        for s in ("different                    Trip/plan.txt", "not in the copy              Notes/Shopping.md", "not in the copy              later.txt", "folder not in the copy       Empty later", "only in the copy             extra?file", "the same, with another date  Notes/Recipes/Soup.md", "isn't complete", "never replaced"):
            self.assertIn(s, out)
        self.assertIn("later.txt", read(self.to + "/reports/what differs.txt").decode())
        # the way the kit says to put it right: delete the wrong one yourself, copy again
        os.remove(c + "Trip/plan.txt")
        self.run_kit("files", "--copy", says="yes\n")
        self.assertIn("byte for byte", self.run_kit("compare"))

    def test_goes_on_where_it_was(self):
        for i in range(450):
            self.file("many/it's %d" % i, str(i))
        self.run_kit("files", "--copy", says="yes\n")

        def stop(p):
            state = self.to + "/reports/sums/alice files in Nextcloud"
            for _ in range(400):
                time.sleep(0.05)
                if os.path.exists(state) and read(state).count(b"\0") >= 200:
                    break
            os.killpg(p.pid, signal.SIGINT)
            group.append(p.pid)

        group = []
        self.run_kit("compare", ok=None, env={"NAP": "2"}, during=stop)
        self.assertEqual(self.code, 130)
        self.assertEqual(running(group[0]), [], "goes on after Ctrl+C")
        state = self.to + "/reports/sums/alice files in Nextcloud"
        done = read(state).count(b"\0")
        self.assertTrue(200 <= done < 454, done)
        with open(state, "ab") as f:  # as a power cut can leave it
            f.write(b"0" * 40)
        self.assertIn("byte for byte", self.run_kit("compare"))
        read_now = sum(n.startswith(b"./") for n in read(self.dir + "/fake/sums").split(b"\0"))
        self.assertEqual(read_now, (454 - done) + 454 + 3 + 3 + 1 + 1)
        self.run_kit("compare")
        self.assertEqual(read(self.dir + "/fake/sums"), b"")
        # a copy that went bad since, with the size and date it had
        p = self.to + "/files/alice/many/it's 7"
        s = os.stat(p)
        self.write(p, "8")
        os.utime(p, ns=(s.st_atime_ns, s.st_mtime_ns))
        self.assertIn("different                    many/it's 7", self.run_kit("compare", ok=False))


if __name__ == "__main__":
    unittest.main(verbosity=1)
