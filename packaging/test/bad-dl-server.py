"""A download server that must not be trusted, for the tests of the install scripts.

Usage: bad-dl-server.py CERT KEY PROGRAM LOG PLATFORM LIST-NAME   (prints its port)
https://127.0.0.1:PORT/CASE/dl/agent/LIST-NAME lists PROGRAM for PLATFORM; the case says what goes wrong:
redirlist, redirprog  a redirect to /good/...            endlesslist, endlessprog  never stops sending
hanglist, hangprog    nothing after the headers          huge, big                 a size beyond reason
slow                  3000 bytes a second, steadily, 30000 bytes in all; the checksum is wrong, so that
                      a script that has waited for all of it says so
Every path asked for is a line of LOG."""
import hashlib
import http.server
import ssl
import sys
import time

cert, key, prog, log, platform, list_name = sys.argv[1:7]
data = open(prog, "rb").read()
SLOW = b"s" * 30000


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def answer(self, code, body=b"", length=True, **headers):
        self.send_response(code)
        for name, value in headers.items():
            self.send_header(name, value)
        if length:
            self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def endless(self):
        self.answer(200, length=False)
        while True:
            self.wfile.write(b"x" * 65536)

    def silent(self):
        self.answer(200, length=False)
        time.sleep(120)

    def slow(self):
        self.send_response(200)
        self.send_header("Content-Length", str(len(SLOW)))
        self.end_headers()
        for i in range(0, len(SLOW), 600):
            self.wfile.write(SLOW[i:i + 600])
            time.sleep(0.2)

    def do_GET(self):
        with open(log, "a") as f:
            f.write(self.path + "\n")
        case, _, rest = self.path[1:].partition("/")
        base = "https://127.0.0.1:%d" % self.server.server_port
        try:
            if rest.endswith(list_name):
                if case == "redirlist":
                    return self.answer(302, Location=base + "/good/dl/agent/" + list_name)
                if case == "endlesslist":
                    return self.endless()
                if case == "hanglist":
                    return self.silent()
                size = {"huge": "99999999999", "big": "104857601", "slow": str(len(SLOW))}.get(case, str(len(data)))
                line = "%s %%s %s %s %s/%s/dl/agent/p\n" % (platform, hashlib.sha256(data).hexdigest(), size, base, case)
                return self.answer(200, ("version v0.1.0\n" + "".join(line % a for a in ("amd64", "arm64"))).encode())
            if case == "redirprog":
                return self.answer(302, Location=base + "/good/dl/agent/p")
            if case == "endlessprog":
                return self.endless()
            if case == "hangprog":
                return self.silent()
            if case == "slow":
                return self.slow()
            self.answer(200, data)
        except OSError:
            pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
server.daemon_threads = True
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain(cert, key)
server.socket = context.wrap_socket(server.socket, server_side=True)
print(server.server_port, flush=True)
server.serve_forever()
