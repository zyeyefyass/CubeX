#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
CubeX v10.1.1 Industrial 10x Hot-Swap Chaos Gate
------------------------------------------------
Runs continuous concurrent HTTP long-lived streams + high-frequency :53 UDP DNS
queries (including synthetic sentinel health.cubex.local -> 127.0.20.26) while
driving 10 consecutive Mihomo <-> sing-box round-trip hot swaps.

HARD SAFETY REDLINE:
- Explicitly refuses protected production hosts (10.0.0.7 / 10.0.0.1 / 10.0.0.3 / etc.).
- Strictly direct domestic networking (ignores HTTP_PROXY / HTTPS_PROXY / ALL_PROXY).
- Only runs against localhost or isolated testbed targets (e.g. CT 110).
"""
import argparse
import http.client
import json
import math
import os
import random
import socket
import struct
import sys
import threading
import time
import urllib.error
import urllib.request

FORBIDDEN_IPS = {
    "10.0.0.1",
    "10.0.0.3",
    "10.0.0.4",
    "10.0.0.7",
    "10.0.0.8",
    "10.0.0.9",
    "10.0.0.12",
    "10.0.0.13",
}


def assert_safe_target(target_ip: str) -> None:
    ip = (target_ip or "").strip()
    if not ip:
        raise SystemExit("REFUSED: --target-ip is required (no default target allowed).")
    if ip in FORBIDDEN_IPS or any(tok in ip.lower() for tok in ("ct107", "10.0.0.7", "vm101", "vm103", "vm104")):
        raise SystemExit(f"REFUSED: target {ip!r} is a protected production node! Aborting immediately.")


def clear_proxy_env() -> None:
    for k in ("HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"):
        os.environ.pop(k, None)


def direct_opener() -> urllib.request.OpenerDirector:
    return urllib.request.build_opener(urllib.request.ProxyHandler({}))


def api_json(opener: urllib.request.OpenerDirector, method: str, url: str, payload=None, timeout=15.0, token: str = ""):
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    headers = {"Accept": "application/json"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    with opener.open(req, timeout=timeout) as resp:
        raw = resp.read().decode("utf-8", errors="replace")
        return resp.status, (json.loads(raw) if raw.strip() else {})


def build_dns_a_query(tx_id: int, domain: str) -> bytes:
    header = struct.pack("!HHHHHH", tx_id, 0x0100, 1, 0, 0, 0)
    qname = b"".join(bytes([len(p)]) + p.encode("ascii") for p in domain.strip(".").split(".") if p) + b"\x00"
    question = qname + struct.pack("!HH", 1, 1)
    return header + question


def parse_dns_reply(pkt: bytes, expected_tx: int):
    if len(pkt) < 12:
        return False, -1, []
    tx, flags, qd, an, _, _ = struct.unpack("!HHHHHH", pkt[:12])
    if tx != expected_tx or (flags & 0x8000) == 0:
        return False, -1, []
    rcode = flags & 0x000F
    offset = 12

    def skip_name(pos: int) -> int:
        while pos < len(pkt):
            l = pkt[pos]
            if l == 0:
                return pos + 1
            if (l & 0xC0) == 0xC0:
                return pos + 2
            pos += 1 + l
        return len(pkt)

    for _ in range(qd):
        offset = skip_name(offset) + 4
    ips = []
    for _ in range(an):
        if offset >= len(pkt):
            break
        offset = skip_name(offset)
        if offset + 10 > len(pkt):
            break
        rtype, _, _, rdlen = struct.unpack("!HHIH", pkt[offset : offset + 10])
        offset += 10
        if offset + rdlen > len(pkt):
            break
        if rtype == 1 and rdlen == 4:
            ips.append(".".join(str(b) for b in pkt[offset : offset + 4]))
        offset += rdlen
    return True, rcode, ips


class DNSLoadWorker:
    def __init__(self, target_ip: str, dns_port: int, qps: float, domains: list[str]):
        self.target_ip = target_ip
        self.dns_port = dns_port
        self.qps = max(1.0, qps)
        self.domains = domains
        self.stop_evt = threading.Event()
        self.lock = threading.Lock()
        self.total = 0
        self.ok = 0
        self.timeouts = 0
        self.servfails = 0
        self.sentinel_total = 0
        self.sentinel_ok = 0
        self.latencies_ms: list[float] = []
        self._threads: list[threading.Thread] = []

    def start(self, workers: int = 4):
        per_worker_interval = workers / self.qps
        for idx in range(workers):
            t = threading.Thread(target=self._run, args=(idx, per_worker_interval), daemon=True)
            t.start()
            self._threads.append(t)

    def stop(self):
        self.stop_evt.set()
        for t in self._threads:
            t.join(timeout=2.0)

    def _run(self, worker_id: int, interval: float):
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        sock.settimeout(0.8)
        seq = worker_id * 10000
        try:
            while not self.stop_evt.is_set():
                t0 = time.perf_counter()
                domain = self.domains[seq % len(self.domains)]
                tx = (random.randint(1, 60000) ^ (seq & 0xFFFF)) & 0xFFFF
                seq += 1
                pkt = build_dns_a_query(tx, domain)
                timed_out = False
                rcode = -1
                ips = []
                valid = False
                try:
                    sock.sendto(pkt, (self.target_ip, self.dns_port))
                    reply, _ = sock.recvfrom(1024)
                    valid, rcode, ips = parse_dns_reply(reply, tx)
                except socket.timeout:
                    timed_out = True
                except OSError:
                    timed_out = True
                dt_ms = (time.perf_counter() - t0) * 1000.0

                with self.lock:
                    self.total += 1
                    is_sentinel = domain == "health.cubex.local"
                    if is_sentinel:
                        self.sentinel_total += 1
                    if timed_out:
                        self.timeouts += 1
                    elif not valid or rcode == 2:
                        self.servfails += 1
                    elif rcode == 0 and len(ips) > 0:
                        if is_sentinel:
                            if "127.0.20.26" in ips:
                                self.sentinel_ok += 1
                                self.ok += 1
                                self.latencies_ms.append(dt_ms)
                            else:
                                self.servfails += 1
                        else:
                            self.ok += 1
                            self.latencies_ms.append(dt_ms)
                    else:
                        self.servfails += 1

                sleep_left = interval - (time.perf_counter() - t0)
                if sleep_left > 0:
                    self.stop_evt.wait(sleep_left)
        finally:
            sock.close()

    def stats(self) -> dict:
        with self.lock:
            lats = sorted(self.latencies_ms)
            p50 = lats[int(len(lats) * 0.50)] if lats else 0.0
            p95 = lats[min(len(lats) - 1, int(math.ceil(len(lats) * 0.95)) - 1)] if lats else 0.0
            p99 = lats[min(len(lats) - 1, int(math.ceil(len(lats) * 0.99)) - 1)] if lats else 0.0
            tot = max(self.total, 1)
            st = max(self.sentinel_total, 1)
            return {
                "total": self.total,
                "ok": self.ok,
                "timeouts": self.timeouts,
                "timeout_rate_pct": round(self.timeouts * 100.0 / tot, 3),
                "servfails": self.servfails,
                "servfail_rate_pct": round(self.servfails * 100.0 / tot, 3),
                "sentinel_total": self.sentinel_total,
                "sentinel_ok": self.sentinel_ok,
                "sentinel_hit_rate_pct": round(self.sentinel_ok * 100.0 / st, 3),
                "p50_ms": round(p50, 2),
                "p95_ms": round(p95, 2),
                "p99_ms": round(p99, 2),
            }


class LongStreamWorker:
    """
    Maintains N concurrent long-lived HTTP streaming connections through the target proxy
    (or direct stream endpoint) across all 10 hot-swaps to measure mid-flight connection drops.
    """

    def __init__(self, target_ip: str, proxy_port: int, stream_host: str, stream_port: int, stream_path: str, concurrency: int):
        self.target_ip = target_ip
        self.proxy_port = proxy_port
        self.stream_host = stream_host
        self.stream_port = stream_port
        self.stream_path = stream_path
        self.concurrency = max(1, concurrency)
        self.stop_evt = threading.Event()
        self.lock = threading.Lock()
        self.started_conns = 0
        self.dropped_conns = 0
        self.total_bytes = 0
        self.errors: list[str] = []
        self._threads: list[threading.Thread] = []

    def start(self):
        for idx in range(self.concurrency):
            t = threading.Thread(target=self._run_one, args=(idx,), daemon=True)
            t.start()
            self._threads.append(t)

    def stop(self):
        self.stop_evt.set()
        for t in self._threads:
            t.join(timeout=3.0)

    def _run_one(self, idx: int):
        while not self.stop_evt.is_set():
            conn = None
            established = False
            try:
                if self.proxy_port > 0:
                    conn = http.client.HTTPConnection(self.target_ip, self.proxy_port, timeout=10)
                    full_url = f"http://{self.stream_host}:{self.stream_port}{self.stream_path}"
                    conn.request("GET", full_url, headers={"Host": f"{self.stream_host}:{self.stream_port}"})
                else:
                    conn = http.client.HTTPConnection(self.stream_host, self.stream_port, timeout=10)
                    conn.request("GET", self.stream_path)

                resp = conn.getresponse()
                if resp.status != 200:
                    raise RuntimeError(f"unexpected HTTP {resp.status}")
                established = True
                with self.lock:
                    self.started_conns += 1
                while not self.stop_evt.is_set():
                    chunk = resp.read(4096)
                    if not chunk:
                        if not self.stop_evt.is_set():
                            raise EOFError("unexpected stream EOF before test end")
                        break
                    with self.lock:
                        self.total_bytes += len(chunk)
            except Exception as exc:
                if not self.stop_evt.is_set():
                    with self.lock:
                        if established:
                            self.dropped_conns += 1
                        else:
                            self.started_conns += 1
                            self.dropped_conns += 1
                        if len(self.errors) < 20:
                            self.errors.append(f"worker#{idx}: {type(exc).__name__}: {exc}")
                    self.stop_evt.wait(0.5)
            finally:
                if conn is not None:
                    try:
                        conn.close()
                    except Exception:
                        pass

    def stats(self) -> dict:
        with self.lock:
            denom = max(self.started_conns, self.concurrency)
            drop_rate = round(self.dropped_conns * 100.0 / max(denom, 1), 3)
            return {
                "concurrency": self.concurrency,
                "started_conns": self.started_conns,
                "dropped_conns": self.dropped_conns,
                "drop_rate_pct": drop_rate,
                "total_bytes": self.total_bytes,
                "sample_errors": list(self.errors[:5]),
            }


def wait_dataplane_healthy(opener, base_url: str, timeout_s: float = 12.0, token: str = "") -> tuple[bool, float, dict]:
    t0 = time.perf_counter()
    last_body = {}
    while time.perf_counter() - t0 < timeout_s:
        try:
            code, body = api_json(opener, "GET", f"{base_url}/api/v1/health/dataplane", timeout=2.0, token=token)
            last_body = body
            if code == 200 and body.get("healthy") is True and body.get("state") in ("healthy", "switching"):
                if body.get("state") == "healthy":
                    return True, (time.perf_counter() - t0) * 1000.0, body
        except Exception:
            pass
        time.sleep(0.2)
    return False, (time.perf_counter() - t0) * 1000.0, last_body


def main() -> int:
    clear_proxy_env()
    ap = argparse.ArgumentParser(description="CubeX v10.1.1 10x Hot-Swap Chaos Acceptance Gate")
    ap.add_argument("--target-ip", required=True, help="Isolated target IP (e.g. CT 110 IP; production IPs blocked)")
    ap.add_argument("--panel-port", type=int, default=2026)
    ap.add_argument("--dns-port", type=int, default=53)
    ap.add_argument("--proxy-port", type=int, default=7890, help="Mixed proxy port on target (0 to connect stream directly)")
    ap.add_argument("--stream-host", default="", help="HTTP long-stream host (default: target-ip)")
    ap.add_argument("--stream-port", type=int, default=2026, help="HTTP long-stream port (default: panel SSE /api/v1/telemetry/stream)")
    ap.add_argument("--stream-path", default="/api/v1/telemetry/stream", help="HTTP long-stream path")
    ap.add_argument("--stream-conns", type=int, default=6)
    ap.add_argument("--dns-qps", type=float, default=25.0)
    ap.add_argument("--dns-domains", default="health.cubex.local,cubex.local,baidu.com,qq.com", help="Comma-separated domains for :53 UDP load")
    ap.add_argument("--rounds", type=int, default=10)
    ap.add_argument("--interval", type=float, default=2.5, help="Steady pause seconds between consecutive swaps")
    ap.add_argument("--auth-token", default="")
    ap.add_argument("--max-dns-timeout-pct", type=float, default=0.5)
    ap.add_argument("--max-drop-pct", type=float, default=0.0)
    ap.add_argument("--json-out", default="", help="Optional path to save JSON chaos report")
    args = ap.parse_args()

    assert_safe_target(args.target_ip)
    base_url = f"http://{args.target_ip}:{args.panel_port}"
    stream_host = args.stream_host or args.target_ip
    opener = direct_opener()

    # Pre-flight dataplane health check
    ok_pre, _, snap_pre = wait_dataplane_healthy(opener, base_url, timeout_s=8.0, token=args.auth_token)
    if not ok_pre:
        print(f"FAIL: Target {base_url} dataplane not healthy before chaos test: {snap_pre}", file=sys.stderr)
        return 1

    start_engine = str(snap_pre.get("active_engine") or "mihomo").lower()
    seq_order = ["singbox", "mihomo"] if "mihomo" in start_engine else ["mihomo", "singbox"]

    dns_domains = [d.strip() for d in args.dns_domains.split(",") if d.strip()]
    dns_worker = DNSLoadWorker(
        args.target_ip,
        args.dns_port,
        args.dns_qps,
        dns_domains or ["health.cubex.local", "cubex.local"],
    )
    stream_worker = LongStreamWorker(
        args.target_ip,
        args.proxy_port,
        stream_host,
        args.stream_port,
        args.stream_path,
        args.stream_conns,
    )

    print(f"=== CubeX 10x Hot-Swap Chaos Gate on {args.target_ip} (start={start_engine}, rounds={args.rounds}) ===")
    dns_worker.start(workers=4)
    stream_worker.start()
    time.sleep(2.0)  # Warm up concurrent streams & DNS QPS

    rounds_report = []
    switch_ok = 0
    for r in range(1, args.rounds + 1):
        target_eng = seq_order[(r - 1) % 2]
        t0 = time.perf_counter()
        err_msg = ""
        api_elapsed_ms = 0
        ok_sw = False
        try:
            code, body = api_json(
                opener,
                "POST",
                f"{base_url}/api/v1/engine/switch",
                payload={"engine": target_eng},
                timeout=20.0,
                token=args.auth_token,
            )
            ok_sw = code == 200 and (body.get("success") is True or body.get("status") == "ok" or body.get("active_engine") == target_eng)
            api_elapsed_ms = int(body.get("elapsed_ms") or body.get("cost_ms") or 0)
            if not ok_sw:
                err_msg = f"HTTP {code}: {body}"
        except Exception as exc:
            err_msg = str(exc)

        wall_ms = round((time.perf_counter() - t0) * 1000.0, 1)
        ready_ok, recover_ms, post_snap = wait_dataplane_healthy(opener, base_url, timeout_s=10.0, token=args.auth_token)
        passed = ok_sw and ready_ok
        if passed:
            switch_ok += 1
        rounds_report.append({
            "round": r,
            "target_engine": target_eng,
            "passed": passed,
            "api_elapsed_ms": api_elapsed_ms,
            "wall_ms": wall_ms,
            "recover_ms": round(recover_ms, 1),
            "dns_sentinel": bool(post_snap.get("dns_sentinel")),
            "error": err_msg,
        })
        print(f"  [Round {r:02d}/{args.rounds}] -> {target_eng:<7s} | pass={passed} | api={api_elapsed_ms}ms | wall={wall_ms}ms | recover={recover_ms:.0f}ms | sentinel={post_snap.get('dns_sentinel')}")
        time.sleep(args.interval)

    time.sleep(1.5)
    stream_worker.stop()
    dns_worker.stop()

    dns_stats = dns_worker.stats()
    stream_stats = stream_worker.stats()
    wall_times = sorted(x["wall_ms"] for x in rounds_report)
    p95_swap_ms = wall_times[min(len(wall_times) - 1, int(math.ceil(len(wall_times) * 0.95)) - 1)] if wall_times else 0.0
    max_swap_ms = max(wall_times) if wall_times else 0.0

    verdict_checks = {
        "all_10_swaps_ok": switch_ok == args.rounds,
        "swap_max_under_1500ms": max_swap_ms < 1500.0,
        "stream_zero_drop": stream_stats["drop_rate_pct"] <= args.max_drop_pct,
        "dns_timeout_within_gate": dns_stats["timeout_rate_pct"] <= args.max_dns_timeout_pct,
        "dns_servfail_zero": dns_stats["servfails"] == 0,
    }
    overall_pass = all(verdict_checks.values())

    report = {
        "target_ip": args.target_ip,
        "rounds_total": args.rounds,
        "rounds_passed": switch_ok,
        "swap_p95_ms": p95_swap_ms,
        "swap_max_ms": max_swap_ms,
        "dns": dns_stats,
        "streams": stream_stats,
        "checks": verdict_checks,
        "overall_pass": overall_pass,
        "rounds": rounds_report,
    }

    print("\n=== CHAOS GATE SUMMARY ===")
    print(json.dumps(report, ensure_ascii=False, indent=2))
    if args.json_out:
        with open(args.json_out, "w", encoding="utf-8") as f:
            json.dump(report, f, ensure_ascii=False, indent=2)

    return 0 if overall_pass else 2


if __name__ == "__main__":
    sys.exit(main())
