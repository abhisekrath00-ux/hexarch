#!/usr/bin/env python3
"""Tiny webhook receiver that checks the HexArch signature. Usage: webhook_receiver.py SECRET [PORT]"""
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
sys.path.insert(0, __file__.rsplit("/", 2)[0] + "/sdk/python")
from hexarch import verify_signature

SECRET = sys.argv[1]

class H(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        ok = verify_signature(SECRET, body, self.headers.get("X-HexArch-Signature"))
        print(self.headers.get("X-HexArch-Event"), "signature ok" if ok else "BAD SIGNATURE", body[:200])
        self.send_response(200 if ok else 401)
        self.end_headers()

HTTPServer(("0.0.0.0", int(sys.argv[2]) if len(sys.argv) > 2 else 9000), H).serve_forever()
