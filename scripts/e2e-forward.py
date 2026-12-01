"""An upstream the gem e2e can take down: forwards a GET to the base URL given and answers what it answered, the
headers a mirror keeps included. Run as: python3 e2e-forward.py <port> <base url>."""
import sys
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT, BASE = int(sys.argv[1]), sys.argv[2].rstrip("/")
KEEP = ("Content-Type", "ETag", "Repr-Digest", "Digest", "Last-Modified")


class Forward(BaseHTTPRequestHandler):
    def do_GET(self):
        req = urllib.request.Request(BASE + self.path, headers={"Accept-Encoding": "identity",
                                                               "User-Agent": "pkgyard-e2e-forward"})
        if self.headers.get("If-None-Match"):
            req.add_header("If-None-Match", self.headers["If-None-Match"])
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                status, headers, body = resp.status, resp.headers, resp.read()
        except urllib.error.HTTPError as e:
            status, headers, body = e.code, e.headers, e.read()
        self.send_response(status)
        for k in KEEP:
            if headers.get(k):
                self.send_header(k, headers[k])
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


ThreadingHTTPServer(("127.0.0.1", PORT), Forward).serve_forever()
