"""HexArch Python SDK. Standard library only, works offline.

    from hexarch import Client
    c = Client("https://archive.lan:8443", token="hxa_...", verify=False)
    c.upload("Imaging_Wing", "scan1.tif", "/data/scan1.tif", tags=["xray"])
    for f in c.search("scan1")["files"]:
        c.download(f["id"], "/tmp/" + f["name"])
"""
import json
import os
import ssl
import urllib.error
import urllib.parse
import urllib.request

__version__ = "1.2.0"


class HexArchError(Exception):
    def __init__(self, status, message):
        super().__init__(f"HTTP {status}: {message}")
        self.status = status
        self.message = message


class Client:
    def __init__(self, base_url, token=None, verify=True, timeout=60):
        """token: an API key from Profile > API keys (starts with hxa_). verify=False accepts the
        self-signed certificate HexArch creates at install time (or pass a CA file path)."""
        self.base = base_url.rstrip("/") + "/api/v1"
        self.token = token
        self.timeout = timeout
        if verify is True:
            self.ctx = None
        elif verify is False:
            self.ctx = ssl._create_unverified_context()
        else:
            self.ctx = ssl.create_default_context(cafile=verify)

    def _req(self, method, path, body=None, headers=None, raw=False, query=None):
        url = self.base + path
        if query:
            url += "?" + urllib.parse.urlencode({k: v for k, v in query.items() if v is not None})
        data = None
        h = dict(headers or {})
        if self.token:
            h["Authorization"] = "Bearer " + self.token
        if body is not None and not isinstance(body, (bytes, bytearray)) and not hasattr(body, "read"):
            data = json.dumps(body).encode()
            h["Content-Type"] = "application/json"
        else:
            data = body
        req = urllib.request.Request(url, data=data, method=method, headers=h)
        try:
            resp = urllib.request.urlopen(req, timeout=self.timeout, context=self.ctx)
        except urllib.error.HTTPError as e:
            try:
                msg = json.loads(e.read()).get("error", e.reason)
            except Exception:
                msg = e.reason
            raise HexArchError(e.code, msg) from None
        if raw:
            return resp
        payload = resp.read()
        return json.loads(payload) if payload else None

    def login(self, name, password):
        r = self._req("POST", "/auth/login", {"name": name, "password": password})
        self.token = r["token"]
        return r

    def me(self):
        return self._req("GET", "/me")

    def summary(self):
        return self._req("GET", "/summary")

    def ready(self):
        return self._req("GET", "/ready")

    def upload(self, project, name, path_or_fileobj, tags=None, description=None, **meta):
        """Stream a file into the archive. Returns the file record. meta: device, point, event_no, acq_date."""
        q = {"project": project, "name": name, "tags": ",".join(tags) if tags else None, "description": description}
        q.update(meta)
        if isinstance(path_or_fileobj, (str, os.PathLike)):
            with open(path_or_fileobj, "rb") as f:
                return self._req("POST", "/files", f, query=q, headers={"Content-Length": str(os.path.getsize(path_or_fileobj))})
        return self._req("POST", "/files", path_or_fileobj, query=q)

    def search(self, q="", **filters):
        """filters: project, doctype, ext, tag, device, from, to, sort, limit, offset ... See /docs/API.md."""
        return self._req("GET", "/search", query=dict(q=q, **filters))

    def get(self, file_id):
        return self._req("GET", f"/files/{file_id}")

    def download(self, file_id, dest, start=None, end=None):
        """Download to dest. start/end give a byte range (partial retrieval)."""
        h = {}
        if start is not None:
            h["Range"] = f"bytes={start}-{'' if end is None else end}"
        with self._req("GET", f"/files/{file_id}/download", headers=h, raw=True) as r, open(dest, "wb") as out:
            while True:
                chunk = r.read(1 << 20)
                if not chunk:
                    break
                out.write(chunk)
        return dest

    def alerts(self, state="open"):
        return self._req("GET", "/alerts", query={"state": state})

    def audit(self, **q):
        return self._req("GET", "/audit", query=q)

    def create_webhook(self, name, url, events="*"):
        """Returns {'id', 'secret'}; verify deliveries with verify_signature()."""
        return self._req("POST", "/webhooks", {"name": name, "url": url, "events": events})


def verify_signature(secret, body, header):
    """Check the X-HexArch-Signature header of a webhook delivery (body = raw bytes)."""
    import hashlib
    import hmac
    want = "sha256=" + hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, header or "")
