#!/usr/bin/env python3
"""Minimal RFC6455 client: connect to wss://host/ws?syslog=1, count messages.

Usage: wsprobe.py <host> <path> <seconds> [--status-url URL] [--kill-at N]
Prints JSON summary to stdout.
"""
import base64
import json
import os
import socket
import ssl
import struct
import sys
import time
import urllib.request


def status_snapshot(url):
    if not url:
        return None
    try:
        with urllib.request.urlopen(url, timeout=10) as r:
            return json.loads(r.read().decode())
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)}


class WS:
    def __init__(self, host, path, port=443, tls=True, timeout=20):
        self.host = host
        raw = socket.create_connection((host, port), timeout=timeout)
        if tls:
            ctx = ssl.create_default_context()
            self.s = ctx.wrap_socket(raw, server_hostname=host)
        else:
            self.s = raw
        key = base64.b64encode(os.urandom(16)).decode()
        req = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {host}\r\n"
            "Upgrade: websocket\r\n"
            "Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            "Sec-WebSocket-Version: 13\r\n"
            f"Origin: https://{host}\r\n"
            "\r\n"
        )
        self.s.sendall(req.encode())
        self.buf = b""
        while b"\r\n\r\n" not in self.buf:
            chunk = self.s.recv(4096)
            if not chunk:
                raise RuntimeError("closed during handshake: " + repr(self.buf))
            self.buf += chunk
        head, self.buf = self.buf.split(b"\r\n\r\n", 1)
        self.handshake = head.decode(errors="replace")
        if "101" not in self.handshake.split("\r\n")[0]:
            raise RuntimeError("handshake failed: " + self.handshake.split("\r\n")[0])

    def _fill(self, n):
        while len(self.buf) < n:
            chunk = self.s.recv(65536)
            if not chunk:
                raise ConnectionError("peer closed")
            self.buf += chunk

    def recv(self):
        """Return (opcode, payload_bytes)."""
        self._fill(2)
        b0, b1 = self.buf[0], self.buf[1]
        opcode = b0 & 0x0F
        masked = b1 & 0x80
        ln = b1 & 0x7F
        off = 2
        if ln == 126:
            self._fill(4)
            ln = struct.unpack(">H", self.buf[2:4])[0]
            off = 4
        elif ln == 127:
            self._fill(10)
            ln = struct.unpack(">Q", self.buf[2:10])[0]
            off = 10
        if masked:
            off += 4
        self._fill(off + ln)
        payload = self.buf[off : off + ln]
        self.buf = self.buf[off + ln :]
        return opcode, payload

    def send_pong(self, data=b""):
        mask = os.urandom(4)
        masked = bytes(c ^ mask[i % 4] for i, c in enumerate(data))
        self.s.sendall(bytes([0x8A, 0x80 | len(data)]) + mask + masked)

    def close_hard(self):
        try:
            self.s.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
        except OSError:
            pass
        try:
            self.s.close()
        except OSError:
            pass


def run(host, path, seconds, status_url=None, kill_at=None):
    out = {"host": host, "path": path, "window_s": seconds}
    out["status_start"] = status_snapshot(status_url)
    t0 = time.time()
    counts = {"packet": 0, "text_total": 0, "other_json": 0, "ping": 0, "close": 0}
    kinds = {}
    first_ts = None
    last_ts = None
    gaps = []
    reconnects = 0
    killed = False
    ws = None
    deadline = t0 + seconds
    while time.time() < deadline:
        if ws is None:
            try:
                ws = WS(host, path)
                out.setdefault("handshakes", []).append(
                    {"t": round(time.time() - t0, 2), "line": ws.handshake.split("\r\n")[0]}
                )
            except Exception as e:  # noqa: BLE001
                out.setdefault("connect_errors", []).append(
                    {"t": round(time.time() - t0, 2), "err": str(e)}
                )
                time.sleep(1)
                continue
        try:
            ws.s.settimeout(max(0.5, deadline - time.time()))
            opcode, payload = ws.recv()
        except (socket.timeout, ssl.SSLWantReadError):
            continue
        except (ConnectionError, OSError) as e:
            out.setdefault("drops", []).append(
                {"t": round(time.time() - t0, 2), "err": type(e).__name__}
            )
            ws = None
            reconnects += 1
            continue
        if opcode == 0x9:
            counts["ping"] += 1
            ws.send_pong(payload)
            continue
        if opcode == 0x8:
            counts["close"] += 1
            out.setdefault("drops", []).append(
                {"t": round(time.time() - t0, 2), "err": "server_close"}
            )
            ws.close_hard()
            ws = None
            reconnects += 1
            continue
        if opcode not in (0x1, 0x2):
            continue
        counts["text_total"] += 1
        now = time.time()
        if first_ts is None:
            first_ts = now
        if last_ts is not None:
            gaps.append(now - last_ts)
        last_ts = now
        try:
            msg = json.loads(payload.decode("utf-8", "replace"))
        except Exception:  # noqa: BLE001
            kinds["_unparsed"] = kinds.get("_unparsed", 0) + 1
            continue
        if isinstance(msg, dict):
            k = msg.get("type") or ("packet" if ("src" in msg and "dst" in msg) else "?")
            kinds[k] = kinds.get(k, 0) + 1
            if str(k).lower() == "packet":
                counts["packet"] += 1
            else:
                counts["other_json"] += 1
        if kill_at and not killed and counts["packet"] >= kill_at:
            killed = True
            out["killed_at"] = {
                "t": round(now - t0, 2),
                "after_packets": counts["packet"],
            }
            ws.close_hard()
            ws = None
    if ws is not None:
        ws.close_hard()
    out["status_end"] = status_snapshot(status_url)
    out["counts"] = counts
    out["kinds"] = kinds
    out["reconnects"] = reconnects
    out["elapsed_s"] = round(time.time() - t0, 2)
    if gaps:
        gaps_sorted = sorted(gaps)
        out["gap_max_s"] = round(gaps_sorted[-1], 2)
        out["gap_p50_ms"] = round(gaps_sorted[len(gaps_sorted) // 2] * 1000, 1)
    ss, se = out.get("status_start"), out.get("status_end")
    try:
        a = ss["status"]["packets_emitted"]
        b = se["status"]["packets_emitted"]
        out["emitted_delta"] = b - a
        out["ratio_received_over_emitted"] = (
            round(counts["packet"] / (b - a), 4) if b - a else None
        )
        out["dropped_start"] = ss["status"]["packets_dropped"]
        out["dropped_end"] = se["status"]["packets_dropped"]
    except Exception:  # noqa: BLE001
        pass
    return out


if __name__ == "__main__":
    host = sys.argv[1]
    path = sys.argv[2]
    secs = float(sys.argv[3])
    status_url = None
    kill_at = None
    args = sys.argv[4:]
    for i, a in enumerate(args):
        if a == "--status-url":
            status_url = args[i + 1]
        if a == "--kill-at":
            kill_at = int(args[i + 1])
    print(json.dumps(run(host, path, secs, status_url, kill_at), indent=2))
