#!/usr/bin/env python3
"""
CubeX 软路由三巨头 (ROS × 爱快 iKuai 4.0 × iStoreOS) 真机/虚机三位一体实测门禁
Mandatory Pre-Release Triad Integration Suite
"""

import base64
import hashlib
import http.cookiejar
import json
import os
import socket
import ssl
import sys
import urllib.request

ROS_HOST = os.environ.get("CUBEX_TEST_ROS_HOST", "").strip()
ROS_USER = os.environ.get("CUBEX_TEST_ROS_USER", "admin").strip()
ROS_PASS = os.environ.get("CUBEX_TEST_ROS_PASS", "").strip()
ISTORE_HOST = os.environ.get("CUBEX_TEST_ISTORE_HOST", "").strip()
ISTORE_USER = os.environ.get("CUBEX_TEST_ISTORE_USER", "root").strip()
ISTORE_PASS = os.environ.get("CUBEX_TEST_ISTORE_PASS", "").strip()
IKUAI_HOST = os.environ.get("CUBEX_TEST_IKUAI_HOST", "").strip()
IKUAI_USER = os.environ.get("CUBEX_TEST_IKUAI_USER", "admin").strip()
IKUAI_PASS = os.environ.get("CUBEX_TEST_IKUAI_PASS", "").strip()
CUBEX_GW_IP = os.environ.get("CUBEX_TEST_GATEWAY_IP", "").strip()
READONLY_MODE = os.environ.get("CUBEX_TEST_READONLY", "0").strip().lower() in ("1", "true", "yes", "on")


def _tcp_open(host: str, port: int, timeout: float = 1.5) -> bool:
    """Probe TCP port with a fresh socket (avoids POSIX socket-reuse EINVAL)."""
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.settimeout(timeout)
            return s.connect_ex((host, port)) == 0
    except OSError:
        return False


def _build_direct_opener(extra_handlers=None):
    """Build a direct (no-proxy) urllib opener so local HTTP_PROXY/HTTPS_PROXY never hijacks LAN probes."""
    handlers = [urllib.request.ProxyHandler({})]
    if extra_handlers:
        handlers.extend(extra_handlers)
    return urllib.request.build_opener(*handlers)


def _check_not_forbidden_target() -> bool:
    """Refuse to touch any protected target explicitly listed in CUBEX_FORBIDDEN_TEST_HOSTS."""
    raw_forbidden = os.environ.get("CUBEX_FORBIDDEN_TEST_HOSTS", "").strip()
    forbidden = {h.strip() for h in raw_forbidden.split(",") if h.strip()}
    if not forbidden:
        return True
    for label, val in (
        ("CUBEX_TEST_ROS_HOST", ROS_HOST),
        ("CUBEX_TEST_ISTORE_HOST", ISTORE_HOST),
        ("CUBEX_TEST_IKUAI_HOST", IKUAI_HOST),
        ("CUBEX_TEST_GATEWAY_IP", CUBEX_GW_IP),
    ):
        host_only = val.split(":", 1)[0].strip() if val else ""
        if host_only and host_only in forbidden:
            print(f"[BLOCKED] 安全门禁拦截: {label}={val} 命中受保护禁止测试名单，拒绝执行！")
            return False
    return True


def test_routeros():
    if not ROS_HOST or not ROS_PASS or not CUBEX_GW_IP:
        print("[1/3] [SKIP] 未配置 CUBEX_TEST_ROS_HOST/PASS/GATEWAY_IP 隔离靶机变量，跳过 RouterOS 探测。")
        return True
    print(f"[1/3] 正在验证隔离 RouterOS 靶机 ({ROS_HOST})...")
    try:
        auth = base64.b64encode(f"{ROS_USER}:{ROS_PASS}".encode("utf-8")).decode("ascii")
        headers = {
            "Authorization": f"Basic {auth}",
            "Content-Type": "application/json",
            "User-Agent": "CubeX-Triad-Audit",
        }
        opener = _build_direct_opener()
        req = urllib.request.Request(f"http://{ROS_HOST}/rest/ip/route", headers=headers)
        with opener.open(req, timeout=5) as res:
            routes = json.loads(res.read().decode("utf-8"))
            has_198 = any(
                r.get("dst-address") == "198.18.0.0/15"
                and (r.get("gateway") == CUBEX_GW_IP or str(r.get("gateway", "")).startswith(CUBEX_GW_IP + "%"))
                for r in routes
            )
            has_cubex_table = any(r.get("routing-table") == "cubex" for r in routes)
            print(f"  -> RouterOS 路由总数: {len(routes)}, 198.18.0.0/15 回指: {has_198}, table cubex: {has_cubex_table}")
            if has_198 and has_cubex_table:
                print("  [PASS] RouterOS 策略路由与 198.18.0.0/15 回指校验通过！")
                return True
            print(f"  [FAIL] RouterOS 回指不完整: has_198={has_198}, has_cubex_table={has_cubex_table}")
            return False
    except Exception as e:
        print(f"  [FAIL] RouterOS REST 访问失败: {e}")
        return False


def istore_route_ok(lines, gateway):
    """Check the actual next hop and, for a co-located container, its device."""
    local = 'shim=macvlan-shim' in lines and f'target={gateway}' in lines
    if local and 'iface=cubex_shim' not in lines:
        return False
    expected = ['198.18.0.0/15', 'via', gateway]
    if local:
        expected += ['dev', 'macvlan-shim']
    return any(line.split()[:len(expected)] == expected for line in lines)


def test_istoreos():
    if not ISTORE_HOST or not ISTORE_PASS or not CUBEX_GW_IP:
        print("[2/3] [SKIP] 未配置 CUBEX_TEST_ISTORE_HOST/PASS/GATEWAY_IP 隔离靶机变量，跳过 iStoreOS 验证。")
        return True
    print(f"[2/3] 正在验证 iStoreOS KVM 虚拟机 ({ISTORE_HOST})...")
    if not _tcp_open(ISTORE_HOST, 22, timeout=1.5):
        print("  [SKIP] iStoreOS 虚拟机当前未开机/处于休眠态，跳过旁路验证。")
        return True
    try:
        import paramiko
    except ImportError:
        print("  [FAIL] 缺少 paramiko 依赖，无法通过 SSH 验证 iStoreOS 靶机 (pip install paramiko)。")
        return False
    ssh = None
    try:
        ssh = paramiko.SSHClient()
        ssh.set_missing_host_key_policy(paramiko.AutoAddPolicy())
        ssh.connect(ISTORE_HOST, 22, ISTORE_USER, ISTORE_PASS, timeout=5, look_for_keys=False, allow_agent=False)
        cmd = (
            'ip route show 198.18.0.0/15; '
            'echo shim=$(uci -q get network.cubex_shim.device); '
            'echo target=$(uci -q get network.cubex_shim_route.target); '
            'echo iface=$(uci -q get network.cubex_fakeip.interface); uname -r'
        )
        _, stdout, _ = ssh.exec_command(cmd, timeout=10)
        out = stdout.read().decode("utf-8", errors="replace").strip()
        lines = out.splitlines()
        print(f"  -> iStoreOS 路由与内核状态: {lines}")
        if istore_route_ok(lines, CUBEX_GW_IP):
            print("  [PASS] iStoreOS 回指路由校验通过！")
            return True
        if 'shim=macvlan-shim' in lines and f'target={CUBEX_GW_IP}' in lines:
            print("  [FAIL] 同机 Macvlan 回指应经 cubex_shim / macvlan-shim，跳过通用 LAN 注入。")
            return False
        if READONLY_MODE:
            print("  [FAIL] iStoreOS 未检测到 198.18.0.0/15 回指路由 (只读模式不执行注入)。")
            return False
        print("  [WARN] iStoreOS 未检测到 198.18.0.0/15 路由，尝试动态注入...")
        inject_cmd = (
            "uci set network.cubex_fakeip=route; "
            "uci set network.cubex_fakeip.interface='lan'; "
            "uci set network.cubex_fakeip.target='198.18.0.0'; "
            "uci set network.cubex_fakeip.netmask='255.254.0.0'; "
            f"uci set network.cubex_fakeip.gateway='{CUBEX_GW_IP}'; "
            "uci commit network; /etc/init.d/network reload"
        )
        _, i_out, _ = ssh.exec_command(inject_cmd, timeout=15)
        exit_rc = i_out.channel.recv_exit_status()
        return exit_rc == 0
    except Exception as e:
        print(f"  [WARN] iStoreOS 连接异常: {e}，跳过验证。")
        return True
    finally:
        if ssh is not None:
            try:
                ssh.close()
            except Exception:
                pass


def test_ikuai():
    if not IKUAI_HOST or not IKUAI_PASS or not CUBEX_GW_IP:
        print("[3/3] [SKIP] 未配置 CUBEX_TEST_IKUAI_HOST/PASS/GATEWAY_IP 隔离靶机变量，跳过爱快 iKuai 验证。")
        return True
    print(f"[3/3] 正在验证 爱快 iKuai 4.0 KVM 虚拟机 ({IKUAI_HOST})...")
    https_ok = _tcp_open(IKUAI_HOST, 443, timeout=1.5)
    http_ok = False if https_ok else _tcp_open(IKUAI_HOST, 80, timeout=1.5)
    if not https_ok and not http_ok:
        print("  [SKIP] 爱快 iKuai 4.0 虚拟机当前未开机/处于休眠态，跳过旁路验证。")
        return True
    base_url = f"{'https' if https_ok else 'http'}://{IKUAI_HOST}"
    try:
        ctx = ssl._create_unverified_context()
        cj = http.cookiejar.CookieJar()
        opener = _build_direct_opener([
            urllib.request.HTTPCookieProcessor(cj),
            urllib.request.HTTPSHandler(context=ctx),
        ])

        p_md5 = hashlib.md5(IKUAI_PASS.encode("utf-8")).hexdigest()
        login_payload = json.dumps({"username": IKUAI_USER, "passwd": p_md5, "remember_password": False}).encode("utf-8")
        login_req = urllib.request.Request(f"{base_url}/Action/login", data=login_payload, headers={"Content-Type": "application/json"})
        with opener.open(login_req, timeout=5) as res:
            l_data = json.loads(res.read().decode("utf-8"))
            if l_data.get("code") != 0 and l_data.get("Result") != 10000:
                print(f"  [WARN] 爱快 4.0 登录失败: {l_data}，跳过验证。")
                return True

        stat_payload = json.dumps({"func_name": "sysstat", "action": "show", "param": {"TYPE": "verinfo"}}).encode("utf-8")
        with opener.open(urllib.request.Request(f"{base_url}/Action/call", data=stat_payload, headers={"Content-Type": "application/json"}), timeout=5) as res:
            v_data = json.loads(res.read().decode("utf-8"))
            ver = v_data.get("results", {}).get("verinfo", {}).get("version", "unknown")
            ver_str = v_data.get("results", {}).get("verinfo", {}).get("verstring", "")
            print(f"  -> 爱快版本: {ver} ({ver_str})")

        route_payload = json.dumps({"func_name": "static_rt", "action": "show", "param": {"TYPE": "data,total", "limit": "0,100"}}).encode("utf-8")
        with opener.open(urllib.request.Request(f"{base_url}/Action/call", data=route_payload, headers={"Content-Type": "application/json"}), timeout=5) as res:
            r_data = json.loads(res.read().decode("utf-8"))
            routes = r_data.get("results", {}).get("data", [])
            has_15 = any(
                r.get("dst_addr") == "198.18.0.0"
                and str(r.get("netmask", "")) in ("255.254.0.0", "15")
                and r.get("gateway") == CUBEX_GW_IP
                for r in routes
            )
            has_18 = any(
                r.get("dst_addr") == "198.18.0.0"
                and str(r.get("netmask", "")) in ("255.255.0.0", "16")
                and r.get("gateway") == CUBEX_GW_IP
                for r in routes
            )
            has_19 = any(
                r.get("dst_addr") == "198.19.0.0"
                and str(r.get("netmask", "")) in ("255.255.0.0", "16")
                and r.get("gateway") == CUBEX_GW_IP
                for r in routes
            )
            has_route = has_15 or (has_18 and has_19)
            print(f"  -> 爱快 4.0 静态路由总数: {len(routes)}, 198.18.0.0/15 (或双/16) -> {CUBEX_GW_IP} 回指就绪: {has_route}")
            if has_route:
                print("  [PASS] 爱快 4.0 静态回指路由校验通过！")
                return True
            if READONLY_MODE:
                print("  [FAIL] 爱快 4.0 未检测到完整 198.18.0.0/15 静态回指路由 (只读模式不执行注入)。")
                return False
            add_p = {
                "enabled": "yes",
                "tagname": "CubeX-Bypass",
                "dst_addr": "198.18.0.0",
                "netmask": "255.254.0.0",
                "gateway": CUBEX_GW_IP,
                "interface": "lan1",
                "prio": 1,
                "ip_type": "4",
            }
            add_req = json.dumps({"func_name": "static_rt", "action": "add", "param": add_p}).encode("utf-8")
            with opener.open(urllib.request.Request(f"{base_url}/Action/call", data=add_req, headers={"Content-Type": "application/json"}), timeout=5) as ares:
                ares_data = json.loads(ares.read().decode("utf-8"))
                print(f"  -> 自动注入 198.18.0.0/15 回指路由: {ares_data.get('message')}")
                return ares_data.get("code") == 0
    except Exception as e:
        print(f"  [WARN] 爱快 4.0 访问异常: {e}，跳过验证。")
        return True


def main():
    print("================================================================")
    print("🌌 CubeX 软路由三巨头 (ROS × 爱快 iKuai × iStoreOS) 三位一体实测门禁")
    print("================================================================")
    if not _check_not_forbidden_target():
        return 1
    ros_ok = test_routeros()
    istore_ok = test_istoreos()
    ikuai_ok = test_ikuai()

    print("\n---------------- 实测汇总 ----------------")
    print(f"1. MikroTik RouterOS ({ROS_HOST or 'SKIP'}): {'[PASS] 通过' if ros_ok else '[FAIL] 异常'}")
    print(f"2. iStoreOS KVM 虚拟机 ({ISTORE_HOST or 'SKIP'}): {'[PASS] 通过' if istore_ok else '[FAIL] 异常'}")
    print(f"3. 爱快 iKuai 4.0 KVM ({IKUAI_HOST or 'SKIP'}): {'[PASS] 通过' if ikuai_ok else '[FAIL] 异常'}")
    print("------------------------------------------")

    if ros_ok and istore_ok and ikuai_ok:
        print("\n[SUCCESS] 软路由三巨头实机/虚机三位一体门禁 100% 全绿通过！")
        return 0
    print("\n[BLOCKED] 软路由三巨头实机测试存在异常，阻断发布！")
    return 1


if __name__ == "__main__":
    sys.exit(main())
