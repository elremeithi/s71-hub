"""The outside world for the smoke test: a name server, and web servers that answer on every address
this machine has, on the internet and at home, and write down who asked. world.py <log> <page>"""
import http.server, socket, struct, sys, threading, time, socketserver
log = open(sys.argv[1], "a", buffering=1)
PUB = "93.184.215.14"
NAMES = {
    "good.example.com": [PUB], "public.example.org": ["151.101.1.6"],
    "lan.example.com": ["192.168.50.1"], "docker.example.com": ["172.17.0.1"], "loop.example.com": ["127.0.0.1"],
    "meta.example.com": ["169.254.169.254"], "cgnat.example.com": ["100.64.0.1"], "home.example.com": ["93.184.215.99"],
    "mixed.example.com": ["192.168.50.1", PUB],
}
seen = {}
try: socket.socket(socket.AF_INET6).close(); V = socket.AF_INET6
except OSError: V = socket.AF_INET
def dns():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("0.0.0.0", 53))
    while True:
        q, who = s.recvfrom(512)
        i, labels = 12, []
        while q[i]:
            labels.append(q[i+1:i+1+q[i]].decode()); i += q[i] + 1
        name, (qt,) = ".".join(labels).lower(), struct.unpack("!H", q[i+1:i+3])
        ips = NAMES.get(name, [])
        if name.startswith("rebind"):  # the internet the first time, then home
            seen[name] = seen.get(name, 0) + (qt == 1)
            ips = [PUB] if seen[name] <= 1 else ["192.168.50.1"]
        log.write(f"DNS {name} type {qt} -> {ips if qt == 1 else []}\n")
        ans = b"".join(b"\xc0\x0c\x00\x01\x00\x01\x00\x00\x00\x00\x00\x04" + socket.inet_aton(a) for a in ips) if qt == 1 else b""
        n = len(ips) if qt == 1 else 0
        s.sendto(q[:2] + (b"\x81\x80" if name in NAMES or name.startswith("rebind") else b"\x81\x83") + b"\x00\x01" + struct.pack("!H", n) + b"\0\0\0\0" + q[12:i+5] + ans, who)
PAGE = open(sys.argv[2], "rb").read()
PHONE = open(sys.argv[2].replace("page.html", "phone.html"), "rb").read()  # says what happens on it at /log?…
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        log.write(f"HTTP {self.connection.getsockname()[0]}:{self.connection.getsockname()[1]} {self.headers.get('Host')} {self.path} cookie={self.headers.get('Cookie')}\n")
        if self.path.startswith("/file"):
            self.send_response(200); self.send_header("Content-Type", "application/octet-stream")
            self.send_header("Content-Disposition", 'attachment; filename="report.pdf.exe"'); self.end_headers()
            self.wfile.write(b"MZ" + b"x" * 300000); return
        if self.path.startswith("/redirect"):
            self.send_response(302); self.send_header("Location", "http://192.168.50.1/secret"); self.end_headers(); return
        b = PAGE if self.path == "/" else PHONE if self.path == "/phone" else b"<title>Other page</title><h1>" + self.path.encode() + b"</h1>"
        self.send_response(200); self.send_header("Content-Type", "text/html; charset=utf-8"); self.send_header("Set-Cookie", "marker=S71MARKERCOOKIE; Max-Age=99999")
        self.send_header("Access-Control-Allow-Origin", "*"); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def log_message(self, *a): pass
class S(socketserver.ThreadingMixIn, http.server.HTTPServer):
    address_family = V; daemon_threads = True; allow_reuse_address = True
    def server_bind(self):
        if V == socket.AF_INET6: self.socket.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
        socketserver.TCPServer.server_bind(self)  # HTTPServer's own first asks the internet for the address's name
        self.server_name, self.server_port = self.server_address[:2]
for p in (80, 8080, 22):
    threading.Thread(target=S(("::" if V == socket.AF_INET6 else "0.0.0.0", p), H).serve_forever, daemon=True).start()
print("world ready", flush=True)
dns()
