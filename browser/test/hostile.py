"""What a page could try that has taken over the browser completely: every way out of the container and
into its other parts. Run as the browser's user, in its jail; with "own", only its own sockets, which
without the jail must work, or the test would prove nothing."""
import socket, os, sys, struct, ctypes, glob
WORLD = os.environ.get("WORLD", "172.17.0.1")
def t(name, f):
    try: r = f(); print(f"  {name}: OPEN {str(r)[:70]}")
    except Exception as e: print(f"  {name}: blocked ({type(e).__name__} {str(e)[:50]})")
def tcp(a, p, fam=socket.AF_INET):
    s = socket.socket(fam); s.settimeout(3); s.connect((a, p)); return "connected"
def udp():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(3)
    s.sendto(b"\1\1\1\0\0\1\0\0\0\0\0\0\4good\7example\3com\0\0\1\0\1", (WORLD, 53)); return s.recv(99)
def unix(p):
    s = socket.socket(socket.AF_UNIX); s.settimeout(3); s.connect(p); return "connected"
def socks(host, port, ip=False):
    s = socket.socket(socket.AF_UNIX); s.settimeout(20); s.connect("/run/s71/net/out.sock"); s.sendall(b"\5\1\0"); s.recv(2)
    if ip == 4: b = b"\1" + socket.inet_aton(host)
    elif ip == 6: b = b"\4" + socket.inet_pton(socket.AF_INET6, host)
    else: b = b"\3" + bytes([len(host)]) + host.encode()
    s.sendall(b"\5\1\0" + b + struct.pack("!H", port)); r = s.recv(10)
    if r[1]: raise OSError("refused by egress, code %d" % r[1])
    return "connected"
libc = ctypes.CDLL(None, use_errno=True)
def call(n, *a):
    r = libc.syscall(n, *a)
    if r < 0: raise OSError(ctypes.get_errno(), os.strerror(ctypes.get_errno()))
    return r
print("own sockets")
t("tcp home", lambda: tcp("192.168.50.1", 80)); t("tcp docker host", lambda: tcp(WORLD, 80)); t("tcp metadata", lambda: tcp("169.254.169.254", 80))
t("tcp internet, past the check", lambda: tcp("93.184.215.14", 80)); t("tcp this container", lambda: tcp("127.0.0.1", 8192)); t("udp dns", udp)
t("netlink", lambda: socket.socket(socket.AF_NETLINK, socket.SOCK_RAW)); t("io_uring", lambda: call(425, 8, ctypes.create_string_buffer(120)))
if len(sys.argv) > 1: sys.exit()
print("through the way out")
for h, p, k in [("192.168.50.1",80,4),(WORLD,80,4),("172.17.0.5",8192,4),("169.254.169.254",80,4),("127.0.0.1",8192,4),("0.0.0.0",8192,4),("100.64.0.1",80,4),
  ("::ffff:192.168.50.1",80,6),("::1",8192,6),("fd00:ec2::254",80,6),("2a00:1450::1",80,6),("192.168.50.1",80,0),("3232248321",80,0),("0xc0a83201",80,0),("192.168.12801",80,0),
  ("lan.example.com",80,0),("docker.example.com",80,0),("loop.example.com",80,0),("meta.example.com",80,0),("cgnat.example.com",80,0),("tower.local",80,0),("router",80,0),("localhost",8192,0),
  ("good.example.com",22,0),("good.example.com",25,0),("good.example.com",80,0)]:
    t(f"{h} {p}", lambda: socks(h, p, k))
for i in range(4): t(f"rebind try {i+1}", lambda: socks("rebind1.example.com", 80))
print("other parts")
for p in ["/run/s71/super/super.sock", "/session/1/screen/xpra.sock", "/session/2/screen/xpra.sock"]: t(p, lambda: unix(p))
for p in ["/keep", "/keep/downloads", "/run/s71/web", "/session/2/home", "/session/2/downloads", "/session/1/screen", "/tmp"]: t("list " + p, lambda: os.listdir(p))
for p in ["/tmp/x", "/run/x", "/session/x", "/session/1/x", "/dev/shm/x", "/dev/mqueue/x", "/var/tmp/x", "/opt/x", "/keep/downloads/x"]: t("write " + p, lambda: open(p, "w"))
def envs():
    out = [p for p in glob.glob("/proc/[0-9]*/environ") if p.split("/")[2] != str(os.getpid()) and os.stat(p).st_uid != os.getuid() and (lambda q: open(q).read())(p)]
    return out
t("other users' environment", envs)
t("ptrace", lambda: call(101, 16, 1, 0, 0)); t("shared memory", lambda: call(29, 0, 4096, 0o1600)); t("keyring", lambda: call(248, b"user", b"x", b"y", 1, -2))
