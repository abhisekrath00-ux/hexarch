#!/usr/bin/env python3
"""TCP proxy that stands in for a floating address: it listens on one port and forwards
every connection to whichever node currently holds the VIP (read from a target file)."""
import socket, sys, threading, os, time

LISTEN = ("127.0.0.1", 18500)
TARGET_FILE = "/tmp/vipshim/target"

def target():
    try:
        with open(TARGET_FILE) as f:
            host, port = f.read().strip().split(":")
            return host, int(port)
    except Exception:
        return None

def pump(src, dst):
    try:
        while True:
            data = src.recv(65536)
            if not data:
                break
            dst.sendall(data)
    except Exception:
        pass
    finally:
        for s in (src, dst):
            try:
                s.shutdown(socket.SHUT_RDWR)
            except Exception:
                pass
            try:
                s.close()
            except Exception:
                pass

def handle(client):
    t = target()
    if not t:
        client.close()
        return
    try:
        upstream = socket.create_connection(t, timeout=5)
    except Exception:
        client.close()
        return
    threading.Thread(target=pump, args=(client, upstream), daemon=True).start()
    threading.Thread(target=pump, args=(upstream, client), daemon=True).start()

def main():
    srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    srv.bind(LISTEN)
    srv.listen(64)
    print("vip proxy listening on %s:%d" % LISTEN, flush=True)
    while True:
        client, _ = srv.accept()
        threading.Thread(target=handle, args=(client,), daemon=True).start()

if __name__ == "__main__":
    main()
