#!/bin/sh
set -e

export TZ="${TZ:-Asia/Shanghai}"

echo "🚀 [CubeX] Starting CubeX Container Initialization..."

# 0. Storage Contract v10: Unified /app/store Single-Volume + Legacy Dual-Mount Compatibility
is_mountpoint() {
    _imp_target="$1"
    [ -r /proc/mounts ] || return 1
    awk -v mp="$_imp_target" '$2 == mp { found=1; exit 0 } END { exit(found ? 0 : 1) }' /proc/mounts 2>/dev/null
}

STORE_ROOT="${CUBEX_STORE_DIR:-/app/store}"
USE_SINGLE_STORE=0
if [ -n "${CUBEX_STORE_DIR:-}" ] || [ "${CUBEX_STORAGE_MODE:-}" = "single_store" ]; then
    USE_SINGLE_STORE=1
elif [ "${CUBEX_STORAGE_MODE:-}" = "legacy_dual" ]; then
    USE_SINGLE_STORE=0
elif is_mountpoint "$STORE_ROOT" || [ -f "${STORE_ROOT}/install.manifest.json" ] || [ -d "${STORE_ROOT}/data" ] || [ -d "${STORE_ROOT}/etc" ]; then
    # If legacy /app/data or /app/etc is explicitly bind-mounted while /app/store is NOT mounted and empty, keep legacy_dual
    if ! is_mountpoint "$STORE_ROOT" && [ ! -f "${STORE_ROOT}/install.manifest.json" ] && [ ! -d "${STORE_ROOT}/data" ] && ( is_mountpoint "/app/data" || is_mountpoint "/app/etc" || [ -f "/app/data/config.ir.json" ] ); then
        USE_SINGLE_STORE=0
    else
        USE_SINGLE_STORE=1
    fi
fi

if [ "$USE_SINGLE_STORE" = "1" ]; then
    export CUBEX_STORAGE_MODE="single_store"
    export CUBEX_STORE_DIR="$STORE_ROOT"
    mkdir -p "${STORE_ROOT}/data" "${STORE_ROOT}/etc/rules"

    # Non-destructive migration if user mounted both legacy /app/data and new /app/store
    if [ ! -f "${STORE_ROOT}/data/config.ir.json" ] && [ -f "/app/data/config.ir.json" ]; then
        echo "📦 [CubeX] Migrating existing /app/data & /app/etc into unified ${STORE_ROOT}..."
        cp -rn /app/data/* "${STORE_ROOT}/data/" 2>/dev/null || cp -r /app/data/* "${STORE_ROOT}/data/" 2>/dev/null || true
        cp -rn /app/etc/* "${STORE_ROOT}/etc/" 2>/dev/null || cp -r /app/etc/* "${STORE_ROOT}/etc/" 2>/dev/null || true
    fi

    if ! is_mountpoint "/app/data" && [ ! -L "/app/data" ]; then
        cp -rn /app/data/* "${STORE_ROOT}/data/" 2>/dev/null || true
        rm -rf /app/data 2>/dev/null && ln -s "${STORE_ROOT}/data" /app/data 2>/dev/null || mkdir -p /app/data
    fi
    if ! is_mountpoint "/app/etc" && [ ! -L "/app/etc" ]; then
        cp -rn /app/etc/* "${STORE_ROOT}/etc/" 2>/dev/null || true
        rm -rf /app/etc 2>/dev/null && ln -s "${STORE_ROOT}/etc" /app/etc 2>/dev/null || mkdir -p /app/etc
    fi

    _mf_ts=$(date -u +"%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || echo "unknown")
    _mf_ver=$(awk -F '"' '/"version":/ { print $4; exit }' /app/meta.json 2>/dev/null || echo "unknown")
    _mf_path="${STORE_ROOT}/install.manifest.json"
    _mf_plat="${CUBEX_HOST_PLATFORM:-docker}"
    _mf_method="${CUBEX_DEPLOY_METHOD:-container}"
    _mf_idir="/app"
    _mf_net="${CUBEX_NETWORK_MODE:-host}"
    _mf_inst_at="$_mf_ts"
    _mf_cur_ver=""
    if [ -f "$_mf_path" ]; then
        _mf_old_inst=$(sed -n 's/.*"installed_at"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_mf_path" 2>/dev/null | head -n 1 || true)
        _mf_old_plat=$(sed -n 's/.*"platform_id"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_mf_path" 2>/dev/null | head -n 1 || true)
        _mf_old_method=$(sed -n 's/.*"deploy_method"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_mf_path" 2>/dev/null | head -n 1 || true)
        _mf_old_idir=$(sed -n 's/.*"install_dir"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_mf_path" 2>/dev/null | head -n 1 || true)
        _mf_old_net=$(sed -n 's/.*"network_mode"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_mf_path" 2>/dev/null | head -n 1 || true)
        _mf_cur_ver=$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_mf_path" 2>/dev/null | head -n 1 || true)
        [ -n "$_mf_old_inst" ] && _mf_inst_at="$_mf_old_inst"
        [ -n "${CUBEX_HOST_PLATFORM:-}" ] || [ -z "$_mf_old_plat" ] || _mf_plat="$_mf_old_plat"
        [ -n "${CUBEX_DEPLOY_METHOD:-}" ] || [ -z "$_mf_old_method" ] || _mf_method="$_mf_old_method"
        [ -n "$_mf_old_idir" ] && _mf_idir="$_mf_old_idir"
        [ -n "${CUBEX_NETWORK_MODE:-}" ] || [ -z "$_mf_old_net" ] || _mf_net="$_mf_old_net"
    fi
    if [ ! -f "$_mf_path" ] || [ "$_mf_cur_ver" != "$_mf_ver" ]; then
        cat > "${_mf_path}.tmp" <<EOF
{
  "schema_version": "10.0",
  "version": "${_mf_ver}",
  "platform_id": "${_mf_plat}",
  "deploy_method": "${_mf_method}",
  "install_dir": "${_mf_idir}",
  "storage_mode": "single_store",
  "store_dir": "${STORE_ROOT}",
  "data_dir": "${STORE_ROOT}/data",
  "etc_dir": "${STORE_ROOT}/etc",
  "listen_port": ${CUBEX_PORT:-2026},
  "network_mode": "${_mf_net}",
  "installed_at": "${_mf_inst_at}",
  "updated_at": "${_mf_ts}"
}
EOF
        mv -f "${_mf_path}.tmp" "$_mf_path" 2>/dev/null || true
    fi
else
    export CUBEX_STORAGE_MODE="legacy_dual"
    _mf_ts=$(date -u +"%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || echo "unknown")
    _mf_ver=$(awk -F '"' '/"version":/ { print $4; exit }' /app/meta.json 2>/dev/null || echo "unknown")
    _mf_path="/app/data/install.manifest.json"
    if [ ! -f "$_mf_path" ] && [ -d /app/data ]; then
        cat > "${_mf_path}.tmp" <<EOF
{
  "schema_version": "10.0",
  "version": "${_mf_ver}",
  "platform_id": "${CUBEX_HOST_PLATFORM:-docker}",
  "deploy_method": "${CUBEX_DEPLOY_METHOD:-container}",
  "install_dir": "/app",
  "storage_mode": "legacy_dual",
  "data_dir": "/app/data",
  "etc_dir": "/app/etc",
  "listen_port": ${CUBEX_PORT:-2026},
  "network_mode": "${CUBEX_NETWORK_MODE:-host}",
  "installed_at": "${_mf_ts}",
  "updated_at": "${_mf_ts}"
}
EOF
        mv -f "${_mf_path}.tmp" "$_mf_path" 2>/dev/null || true
    fi
fi

# 1. Initialize /app/etc if empty or missing critical geodata / rules
if [ ! -f "/app/etc/config.yaml" ] && [ ! -f "/app/etc/config.json" ]; then
    echo "📦 [CubeX] Initializing /app/etc from defaults..."
    cp -rn /app/defaults/etc/* /app/etc/ 2>/dev/null || cp -r /app/defaults/etc/* /app/etc/ 2>/dev/null || true
fi

# Always ensure dual-engine rulesets (Mihomo .mrs + sing-box .srs) and geodata exist in /app/etc
mkdir -p /app/etc/rules
if [ -d "/app/defaults/etc/rules" ]; then
    _missing_rules=0
    for _rf in /app/defaults/etc/rules/*; do
        [ -f "$_rf" ] || continue
        _rb=$(basename "$_rf")
        if [ ! -f "/app/etc/rules/$_rb" ]; then
            cp "$_rf" "/app/etc/rules/$_rb" 2>/dev/null || true
            _missing_rules=$((_missing_rules + 1))
        fi
    done
    if [ "$_missing_rules" -gt 0 ]; then
        echo "📦 [CubeX] Synced ${_missing_rules} missing dual-engine rulesets (MRS / SRS) to /app/etc/rules..."
    fi
fi

if [ ! -f "/app/etc/geosite.dat" ] && [ -f "/app/defaults/etc/geosite.dat" ]; then
    cp /app/defaults/etc/geosite.dat /app/etc/geosite.dat 2>/dev/null || true
fi
if [ ! -f "/app/etc/GeoIP.dat" ] && [ -f "/app/defaults/etc/GeoIP.dat" ]; then
    cp /app/defaults/etc/GeoIP.dat /app/etc/GeoIP.dat 2>/dev/null || true
fi

# 2. Initialize /app/data if empty
if [ ! -f "/app/data/config.ir.json" ]; then
    echo "📦 [CubeX] Initializing /app/data from defaults..."
    cp -rn /app/defaults/data/* /app/data/ 2>/dev/null || cp -r /app/defaults/data/* /app/data/ 2>/dev/null || true
fi

# 2.5 Adaptive Memory Tiering (cgroups v2/v1 + /proc/meminfo -> <512MB / 1GB / 2GB / 4GB+)
_TOTAL_MEM_KB=0
if [ -r /sys/fs/cgroup/memory.max ]; then
    _cg2=$(cat /sys/fs/cgroup/memory.max 2>/dev/null | tr -d ' \r\n' || true)
    case "$_cg2" in
        ''|max|*[!0-9]*) ;;
        *)
            _v=$((_cg2 / 1024))
            [ "$_v" -gt 0 ] && _TOTAL_MEM_KB="$_v"
            ;;
    esac
fi
if [ -r /sys/fs/cgroup/memory/memory.limit_in_bytes ]; then
    _cg1=$(cat /sys/fs/cgroup/memory/memory.limit_in_bytes 2>/dev/null | tr -d ' \r\n' || true)
    case "$_cg1" in
        ''|*[!0-9]*) ;;
        *)
            if [ "${#_cg1}" -lt 15 ]; then
                _v=$((_cg1 / 1024))
                if [ "$_v" -gt 0 ] && { [ "$_TOTAL_MEM_KB" -eq 0 ] || [ "$_v" -lt "$_TOTAL_MEM_KB" ]; }; then
                    _TOTAL_MEM_KB="$_v"
                fi
            fi
            ;;
    esac
fi
if [ -r /proc/meminfo ]; then
    _pm=$(awk '/^MemTotal:/ {print $2; exit}' /proc/meminfo 2>/dev/null || true)
    case "$_pm" in
        ''|*[!0-9]*) ;;
        *)
            if [ "$_pm" -gt 0 ] && { [ "$_TOTAL_MEM_KB" -eq 0 ] || [ "$_pm" -lt "$_TOTAL_MEM_KB" ]; }; then
                _TOTAL_MEM_KB="$_pm"
            fi
            ;;
    esac
fi
[ "$_TOTAL_MEM_KB" -le 0 ] && _TOTAL_MEM_KB=1048576

if [ "$_TOTAL_MEM_KB" -le 300000 ]; then
    _AUTO_GOMEMLIMIT="64MiB"
    _AUTO_GOGC="50"
elif [ "$_TOTAL_MEM_KB" -le 600000 ]; then
    _AUTO_GOMEMLIMIT="120MiB"
    _AUTO_GOGC="50"
elif [ "$_TOTAL_MEM_KB" -le 1500000 ]; then
    _AUTO_GOMEMLIMIT="256MiB"
    _AUTO_GOGC="80"
elif [ "$_TOTAL_MEM_KB" -le 3000000 ]; then
    _AUTO_GOMEMLIMIT="512MiB"
    _AUTO_GOGC="100"
else
    _AUTO_GOMEMLIMIT="1024MiB"
    _AUTO_GOGC="100"
fi
if [ -z "${GOMEMLIMIT:-}" ]; then
    export GOMEMLIMIT="$_AUTO_GOMEMLIMIT"
fi
if [ -z "${GOGC:-}" ]; then
    export GOGC="$_AUTO_GOGC"
fi
if [ -z "${GODEBUG:-}" ]; then
    export GODEBUG="madvdontneed=1"
fi

# Docker restores the network gateway on restart, but not the host /32.
if [ "${CUBEX_HOST_PLATFORM:-}" = openwrt ] && [ "${CUBEX_NETWORK_MODE:-}" = macvlan ] &&
   [ -n "${CUBEX_OPENWRT_ROUTER_IP:-}" ] && [ -n "${CUBEX_OPENWRT_SHIM_IP:-}" ]; then
    ip route replace "${CUBEX_OPENWRT_ROUTER_IP}/32" via "$CUBEX_OPENWRT_SHIM_IP" dev eth0
fi

# 3. Enable IP Forwarding and NAT Masquerade for Gateway / Secondary Router Mode
sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || ( [ -w /proc/sys/net/ipv4/ip_forward ] && echo 1 > /proc/sys/net/ipv4/ip_forward 2>/dev/null ) || true
sysctl -w net.ipv6.conf.all.forwarding=1 >/dev/null 2>&1 || true
iptables -P FORWARD ACCEPT 2>/dev/null || true
# 3.1 Fast-Path PREROUTING Bypass for Local & Private Subnets (Minimizes CPU on fnOS / Docker / PVE)
iptables -t mangle -C PREROUTING -d 10.0.0.0/8 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 1 -d 10.0.0.0/8 -j RETURN 2>/dev/null || true
iptables -t mangle -C PREROUTING -d 172.16.0.0/12 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 2 -d 172.16.0.0/12 -j RETURN 2>/dev/null || true
iptables -t mangle -C PREROUTING -d 192.168.0.0/16 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 3 -d 192.168.0.0/16 -j RETURN 2>/dev/null || true
iptables -t mangle -C PREROUTING -d 127.0.0.0/8 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 4 -d 127.0.0.0/8 -j RETURN 2>/dev/null || true
iptables -t mangle -C PREROUTING -d 224.0.0.0/4 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 5 -d 224.0.0.0/4 -j RETURN 2>/dev/null || true

# 3.2 Host-safe NAT hygiene: never inject unconditional global POSTROUTING MASQUERADE on fnOS/NAS hosts
# (breaks host reverse proxies, Docker bridge source-IP visibility, and local loopback).
# Opt-in only via CUBEX_ENABLE_HOST_MASQUERADE=1 for legacy single-arm NAT deployments.
if [ "${CUBEX_ENABLE_HOST_MASQUERADE:-0}" = "1" ]; then
    _def_wan_if=$(ip route show default 2>/dev/null | awk '/default/ {for(i=1;i<=NF;i++) if($i=="dev") {print $(i+1); exit}}' || true)
    if [ -n "$_def_wan_if" ] && [ "$_def_wan_if" != "lo" ]; then
        iptables -t nat -C POSTROUTING -o "$_def_wan_if" -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING -o "$_def_wan_if" -j MASQUERADE 2>/dev/null || true
    else
        iptables -t nat -C POSTROUTING ! -o lo -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING ! -o lo -j MASQUERADE 2>/dev/null || true
    fi
elif [ "${CUBEX_HOST_PLATFORM:-}" = "fnos" ]; then
    while iptables -t nat -C POSTROUTING -j MASQUERADE 2>/dev/null; do
        iptables -t nat -D POSTROUTING -j MASQUERADE 2>/dev/null || break
    done
fi

# Asymmetric bypass routing, ARP storm defense & ICMP redirect suppression (Essential for iKuai / ROS / PVE / fnOS)
sysctl -w net.ipv4.conf.all.rp_filter=0 2>/dev/null || true
sysctl -w net.ipv4.conf.default.rp_filter=0 2>/dev/null || true
sysctl -w net.ipv4.conf.all.arp_ignore=1 2>/dev/null || true
sysctl -w net.ipv4.conf.all.arp_announce=2 2>/dev/null || true
sysctl -w net.ipv4.conf.default.arp_ignore=1 2>/dev/null || true
sysctl -w net.ipv4.conf.default.arp_announce=2 2>/dev/null || true
sysctl -w net.ipv4.conf.all.send_redirects=0 2>/dev/null || true
sysctl -w net.ipv4.conf.default.send_redirects=0 2>/dev/null || true

# PPPoE WAN MTU 1492 TCP MSS Clamping (Prevents fragmentation packet drops on iKuai & general WANs)
iptables -t mangle -C POSTROUTING -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || \
iptables -t mangle -A POSTROUTING -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || true

# Tiered TCP Socket & Queue Tuning (Adaptive to RAM tier: <512MB / 1GB / 2GB / 4GB+)
if [ -d /sys/class/net/eth0 ]; then
    ip link set eth0 txqueuelen 10000 2>/dev/null || true
fi
if [ "$_TOTAL_MEM_KB" -le 600000 ]; then
    sysctl -w net.core.somaxconn=4096 2>/dev/null || true
    sysctl -w net.core.netdev_max_backlog=8192 2>/dev/null || true
    sysctl -w net.ipv4.tcp_rmem="4096 87380 4194304" 2>/dev/null || true
    sysctl -w net.ipv4.tcp_wmem="4096 65536 4194304" 2>/dev/null || true
    sysctl -w net.ipv4.tcp_max_syn_backlog=4096 2>/dev/null || true
    sysctl -w net.ipv4.tcp_max_tw_buckets=65536 2>/dev/null || true
elif [ "$_TOTAL_MEM_KB" -le 1500000 ]; then
    sysctl -w net.core.somaxconn=8192 2>/dev/null || true
    sysctl -w net.core.netdev_max_backlog=16384 2>/dev/null || true
    sysctl -w net.ipv4.tcp_rmem="8192 262144 8388608" 2>/dev/null || true
    sysctl -w net.ipv4.tcp_wmem="8192 262144 8388608" 2>/dev/null || true
    sysctl -w net.ipv4.tcp_max_syn_backlog=8192 2>/dev/null || true
    sysctl -w net.ipv4.tcp_max_tw_buckets=262144 2>/dev/null || true
elif [ "$_TOTAL_MEM_KB" -le 3000000 ]; then
    sysctl -w net.core.somaxconn=12288 2>/dev/null || true
    sysctl -w net.core.netdev_max_backlog=24576 2>/dev/null || true
    sysctl -w net.ipv4.tcp_rmem="16384 524288 16777216" 2>/dev/null || true
    sysctl -w net.ipv4.tcp_wmem="16384 524288 16777216" 2>/dev/null || true
    sysctl -w net.ipv4.tcp_max_syn_backlog=12288 2>/dev/null || true
    sysctl -w net.ipv4.tcp_max_tw_buckets=524288 2>/dev/null || true
else
    sysctl -w net.core.somaxconn=16384 2>/dev/null || true
    sysctl -w net.core.netdev_max_backlog=32768 2>/dev/null || true
    sysctl -w net.ipv4.tcp_rmem="16384 1048576 33554432" 2>/dev/null || true
    sysctl -w net.ipv4.tcp_wmem="16384 1048576 33554432" 2>/dev/null || true
    sysctl -w net.ipv4.tcp_max_syn_backlog=16384 2>/dev/null || true
    sysctl -w net.ipv4.tcp_max_tw_buckets=1440000 2>/dev/null || true
fi
sysctl -w net.ipv4.ip_local_port_range="10240 65535" 2>/dev/null || true
sysctl -w net.ipv4.tcp_window_scaling=1 2>/dev/null || true
sysctl -w net.ipv4.tcp_timestamps=1 2>/dev/null || true
sysctl -w net.ipv4.tcp_sack=1 2>/dev/null || true
sysctl -w net.ipv4.tcp_fastopen=3 2>/dev/null || true
sysctl -w net.ipv4.tcp_slow_start_after_idle=0 2>/dev/null || true
sysctl -w net.ipv4.tcp_fin_timeout=10 2>/dev/null || true
sysctl -w net.ipv4.tcp_tw_reuse=1 2>/dev/null || true

# Probe BBR if supported
if modprobe tcp_bbr >/dev/null 2>&1; then
    sysctl -w net.core.default_qdisc=fq >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_congestion_control=bbr >/dev/null 2>&1 || true
fi

# 4. Set working directory and listen port
LISTEN_PORT="${CUBEX_PORT:-2026}"
export CUBEX_SUPERVISED=1
echo "🌟 [CubeX] Listening on 0.0.0.0:${LISTEN_PORT} (Dual-Engine: Mihomo + sing-box ready, GOMEMLIMIT=${GOMEMLIMIT}, GOGC=${GOGC}, CUBEX_SUPERVISED=1)"

chmod +x /app/bin/* 2>/dev/null || true
cd /app
while true; do
    # Reap any orphaned proxy core processes and stale Fake-IP routes/conntrack before respawning cubexd
    pkill -x mihomo 2>/dev/null || killall mihomo 2>/dev/null || true
    pkill -x sing-box 2>/dev/null || killall sing-box 2>/dev/null || true
    if command -v ip >/dev/null 2>&1; then
        for _ep_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
            for _ep_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
                ip route del "$_ep_cidr" dev "$_ep_tdev" >/dev/null 2>&1 || true
            done
        done
    fi
    if command -v conntrack >/dev/null 2>&1; then
        for _ep_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
            conntrack -D -d "$_ep_ct" >/dev/null 2>&1 || true
            conntrack -D -s "$_ep_ct" >/dev/null 2>&1 || true
        done
    fi
    /app/bin/cubexd -dir /app -listen ":${LISTEN_PORT}" "$@" || true
    echo "🔄 [CubeX] Daemon exited. Respawning in 1 second..."
    sleep 1
done
