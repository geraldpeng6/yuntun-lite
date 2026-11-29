#!/usr/bin/env python3
"""One echo chat turn against the hub over the events WebSocket.

Usage: e2e_ws.py <api-base> <yuntun_sid-cookie>
Exits 0 once the assistant's "echo: ..." text event arrives.
"""
import base64
import json
import os
import socket
import struct
import sys
import time
import urllib.parse
import urllib.request

api, cookie = sys.argv[1], sys.argv[2]
u = urllib.parse.urlsplit(api)
host, port = u.hostname, u.port or 80


def request(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(
        api + path,
        method=method,
        data=data,
        headers={"Cookie": cookie, "Content-Type": "application/json", "Origin": api},
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        return resp.status, resp.read()


status, payload = request("POST", "/api/chat/threads", {"title": "e2e"})
assert status == 201, (status, payload)
thread = json.loads(payload)["id"]

sock = socket.create_connection((host, port), timeout=15)
key = base64.b64encode(os.urandom(16)).decode()
sock.sendall(
    (
        f"GET /api/chat/threads/{thread}/events HTTP/1.1\r\n"
        f"Host: {host}:{port}\r\n"
        "Upgrade: websocket\r\n"
        "Connection: Upgrade\r\n"
        f"Sec-WebSocket-Key: {key}\r\n"
        "Sec-WebSocket-Version: 13\r\n"
        f"Origin: http://{host}:{port}\r\n"
        f"Cookie: {cookie}\r\n\r\n"
    ).replace("\r\r\n", "\r\n").encode()
)

buf = b""
while b"\r\n\r\n" not in buf:
    chunk = sock.recv(4096)
    if not chunk:
        sys.exit("websocket handshake closed")
    buf += chunk
head, buf = buf.split(b"\r\n\r\n", 1)
if b" 101 " not in head.split(b"\r\n")[0]:
    sys.exit("websocket handshake failed: " + head.decode(errors="replace"))

status, payload = request(
    "POST", f"/api/chat/threads/{thread}/messages", {"text": "ping"}
)
assert status == 202, (status, payload)


def recv_exact(n):
    global buf
    while len(buf) < n:
        chunk = sock.recv(65536)
        if not chunk:
            raise EOFError("websocket closed")
        buf += chunk
    out, buf = buf[:n], buf[n:]
    return out


deadline = time.time() + 30
while time.time() < deadline:
    b1, b2 = recv_exact(2)
    opcode = b1 & 0x0F
    length = b2 & 0x7F
    if length == 126:
        length = struct.unpack(">H", recv_exact(2))[0]
    elif length == 127:
        length = struct.unpack(">Q", recv_exact(8))[0]
    if b2 & 0x80:
        mask = recv_exact(4)
        data = bytes(b ^ mask[i % 4] for i, b in enumerate(recv_exact(length)))
    else:
        data = recv_exact(length)
    if opcode == 0x8:
        sys.exit("websocket closed before the echo")
    if opcode != 0x1:
        continue
    event = json.loads(data)
    body = event.get("data") or {}
    if body.get("role") == "assistant" and str(body.get("text", "")).startswith("echo: "):
        print("chat echo ok:", body["text"])
        sock.close()
        sys.exit(0)

sys.exit("no echo event within 30s")
