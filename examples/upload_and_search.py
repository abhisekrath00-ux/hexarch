#!/usr/bin/env python3
"""Upload a file, find it again, download a byte range. Usage: upload_and_search.py URL TOKEN FILE"""
import sys
sys.path.insert(0, __file__.rsplit("/", 2)[0] + "/sdk/python")
from hexarch import Client

url, token, path = sys.argv[1:4]
c = Client(url, token=token, verify=False)
rec = c.upload("Examples", path.rsplit("/", 1)[-1], path, tags=["example"])
print("stored", rec["id"], rec["path"])
hit = c.search(rec["name"])["files"][0]
c.download(hit["id"], "/tmp/first-100-bytes", start=0, end=99)
print("range download ok")
