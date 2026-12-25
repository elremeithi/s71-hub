"""The outside world for the tests of S71-Fastmail: a name server, and https sites that stand in for
Fastmail's addresses and for others. Nothing here is Fastmail's: the "mail" is mail.html next to this.
world.py <log> <folder with cert.pem and key.pem> [address to listen on]. While that folder has a file "down", every connection is dropped."""
import http.server, os, re, socket, socketserver, ssl, struct, sys, threading, time
HERE = os.path.dirname(os.path.abspath(__file__))
log = open(sys.argv[1], "a", buffering=1)
LISTEN = sys.argv[3] if len(sys.argv) > 3 else "0.0.0.0"
PUB, HOME = "93.184.215.14", "192.168.50.1"  # an address on the internet, and one at home
SITES = ("app.fastmail.com", "api.fastmail.com", "www.fastmail.com", "attach.fastmailusercontent.com", "shop.example.com", "public.example.org")


def address(name):
    if name in SITES:
        return PUB
    return {"home.fastmail.com": HOME}.get(name)  # what a name server that lies would say


def dns():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.bind((LISTEN, 53))
    while True:
        q, who = s.recvfrom(512)
        i, labels = 12, []
        while q[i]:
            labels.append(q[i + 1:i + 1 + q[i]].decode())
            i += q[i] + 1
        name, (qt,) = ".".join(labels).lower(), struct.unpack("!H", q[i + 1:i + 3])
        ip = address(name)
        log.write(f"DNS {name}\n")
        ans = b"\xc0\x0c\x00\x01\x00\x01\x00\x00\x00\x00\x00\x04" + socket.inet_aton(ip) if ip and qt == 1 else b""
        s.sendto(q[:2] + (b"\x81\x80" if ip else b"\x81\x83") + b"\x00\x01" + struct.pack("!H", 1 if ans else 0) + b"\0\0\0\0" + q[12:i + 5] + ans, who)


class Site(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def answer(self, code, body=b"", **headers):
        self.send_response(code)
        for k, v in headers.items():
            for x in v if isinstance(v, list) else [v]:
                self.send_header(k.replace("_", "-"), x)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def note(self, what=""):
        log.write(f"{self.command} {self.headers.get('Host')} {self.path} cookie={self.headers.get('Cookie')} from={self.headers.get('Referer')} {what}\n")

    def do_GET(self):
        host, path = (self.headers.get("Host") or "").split(":")[0], self.path.split("?")[0]
        self.note()
        html = {"Content_Type": "text/html; charset=utf-8"}
        if host == "app.fastmail.com":
            if path.startswith("/redirect"):  # Fastmail's own address that leads elsewhere
                return self.answer(302, Location="https://shop.example.com/redirected")
            if path == "/events":  # stays open, as a mail app's does
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Connection", "close")
                self.end_headers()
                try:
                    while True:
                        self.wfile.write(b"data: hello\n\n")
                        time.sleep(2)
                except OSError:
                    return None
            return self.answer(200, open(HERE + "/mail.html", "rb").read(), **html)
        if host == "attach.fastmailusercontent.com":
            if path == "/report.pdf":
                return self.answer(200, PDF, Content_Type="application/pdf", Content_Disposition='attachment; filename="report.pdf"')
            if path == "/shown.pdf":
                return self.answer(200, PDF, Content_Type="application/pdf")
            return self.answer(200, b"x" * 1000, Content_Type="text/plain", Content_Disposition='attachment; filename="notes.txt"', Access_Control_Allow_Origin="*")
        return self.answer(200, f"<title>{host}</title><h1>{host}{path}</h1><script>document.write('opener: '+window.opener+', from: '+document.referrer)</script>".encode(), **html)

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        name = re.search(rb'filename="([^"]*)"', body)
        self.note(f"{len(body)} bytes {name.group(1).decode() if name else body[:300]!r}")
        if self.path == "/login":
            return self.answer(303, Location="/mail/Inbox", Set_Cookie=["kept=yes; Max-Age=2592000; Path=/; Secure; HttpOnly", "session=yes; Path=/; Secure; HttpOnly"])
        self.answer(200, b"ok")

    def log_message(self, *a):
        pass


PDF = b"""%PDF-1.4
1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj
2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj
3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 200]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>endobj
4 0 obj<</Length 44>>stream
BT /F1 24 Tf 40 100 Td (A stand-in PDF) Tj ET
endstream endobj
5 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj
trailer<</Root 1 0 R>>
"""


class Server(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = allow_reuse_address = True

    def server_bind(self):  # HTTPServer's own first asks the internet for this address's name, which can take a minute
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = self.server_address[:2]

    def verify_request(self, request, client_address):
        return not os.path.exists(sys.argv[2] + "/down")


def web(port, tls):
    s = Server((LISTEN, port), Site)
    if tls:
        c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        c.load_cert_chain(sys.argv[2] + "/cert.pem", sys.argv[2] + "/key.pem")
        s.socket = c.wrap_socket(s.socket, server_side=True, do_handshake_on_connect=False)
    threading.Thread(target=s.serve_forever, daemon=True).start()


web(443, True)
web(80, False)
print("world ready", flush=True)
dns()
