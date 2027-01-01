#!/bin/sh
# CubeX iStoreOS / OpenWrt Clean Uninstaller (Strict POSIX sh / ash)
# Zero bashisms: no [[, no declare, no source, no local, no arrays.
set -e

PURGE_DATA=0
for _u_arg in "$@"; do
    case "$_u_arg" in
        --purge)
            PURGE_DATA=1
            ;;
        -h|--help)
            printf '%s\n' "Usage: sh uninstall.sh [--purge]"
            printf '%s\n' "  --purge   Also remove persistent config and data directories"
            exit 0
            ;;
    esac
done

if [ "$(id -u)" -ne 0 ]; then
    printf '%s\n' "Error: uninstall.sh must be run as root." >&2
    exit 1
fi

_SELF_DIR=$(cd "$(dirname "$0")" && pwd)
INSTALL_DIR="$_SELF_DIR"
MANIFEST_FILE="${INSTALL_DIR}/install.manifest"

if [ ! -f "$MANIFEST_FILE" ] && [ ! -f "${INSTALL_DIR}/install.manifest.json" ] && [ -f /etc/init.d/cubex ]; then
    _INIT_WORKDIR=$(awk -F= '/^WORKDIR=/{print $2; exit}' /etc/init.d/cubex 2>/dev/null | tr -d "\"'\r" || true)
    if [ -n "$_INIT_WORKDIR" ] && { [ -f "${_INIT_WORKDIR}/install.manifest" ] || [ -f "${_INIT_WORKDIR}/install.manifest.json" ]; }; then
        INSTALL_DIR="$_INIT_WORKDIR"
        MANIFEST_FILE="${_INIT_WORKDIR}/install.manifest"
    fi
fi

if [ ! -f "$MANIFEST_FILE" ] && [ ! -f "${INSTALL_DIR}/install.manifest.json" ]; then
    if [ -f "/opt/cubex/install.manifest" ] || [ -f "/opt/cubex/install.manifest.json" ]; then
        INSTALL_DIR="/opt/cubex"
        MANIFEST_FILE="/opt/cubex/install.manifest"
    fi
fi

if [ -f "$MANIFEST_FILE" ]; then
    _M_DIR=$(awk -F= '/^INSTALL_DIR=/{print $2; exit}' "$MANIFEST_FILE" 2>/dev/null || true)
    [ -n "$_M_DIR" ] && INSTALL_DIR="$_M_DIR"
elif [ -f "${INSTALL_DIR}/install.manifest.json" ]; then
    _M_DIR=$(sed -n 's/.*"install_dir"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "${INSTALL_DIR}/install.manifest.json" 2>/dev/null | head -n 1 || true)
    [ -n "$_M_DIR" ] && [ "$_M_DIR" != "/" ] && INSTALL_DIR="$_M_DIR"
fi

if [ -z "$INSTALL_DIR" ] || [ "$INSTALL_DIR" = "/" ]; then
    printf '%s\n' "Error: refusing invalid INSTALL_DIR='$INSTALL_DIR'." >&2
    exit 1
fi

printf '%s\n' "[CubeX] Stopping and disabling procd service..."
if [ -x /etc/init.d/cubex ]; then
    /etc/init.d/cubex stop >/dev/null 2>&1 || true
    /etc/init.d/cubex disable >/dev/null 2>&1 || true
fi
rm -f /etc/init.d/cubex /etc/rc.d/S*cubex /etc/rc.d/K*cubex 2>/dev/null || true

pkill -x cubexd >/dev/null 2>&1 || killall cubexd >/dev/null 2>&1 || true
pkill -x mihomo >/dev/null 2>&1 || killall mihomo >/dev/null 2>&1 || true
pkill -x sing-box >/dev/null 2>&1 || killall sing-box >/dev/null 2>&1 || true

printf '%s\n' "[CubeX] Removing LuCI menus, ACLs, and installed artifacts..."
if [ -f "$MANIFEST_FILE" ]; then
    while IFS= read -r _m_line || [ -n "$_m_line" ]; do
        case "$_m_line" in
            FILE=*)
                _m_path="${_m_line#FILE=}"
                [ -n "$_m_path" ] && rm -f "$_m_path" 2>/dev/null || true
                ;;
        esac
    done < "$MANIFEST_FILE"

    while IFS= read -r _m_line || [ -n "$_m_line" ]; do
        case "$_m_line" in
            DIR=*)
                _m_dir="${_m_line#DIR=}"
                [ -n "$_m_dir" ] && rmdir "$_m_dir" 2>/dev/null || true
                ;;
        esac
    done < "$MANIFEST_FILE"
fi

_NFT_REMOVED=0
if [ -f /etc/nftables.d/10-cubex-offload-exempt.nft ] || [ -f /etc/nftables.d/20-cubex-dns-intercept.nft ] || [ -f /etc/nftables.d/15-cubex-tg-exempt.nft ]; then
    _NFT_REMOVED=1
fi

rm -f /usr/libexec/cubex-luci-direct \
      /usr/share/luci/menu.d/luci-app-cubex.json \
      /usr/share/rpcd/acl.d/luci-app-cubex.json \
      /www/luci-static/resources/view/cubex/dashboard.js \
      /usr/bin/cubex \
      /usr/local/bin/cubex \
      /etc/sysctl.d/99-cubex.conf \
      /etc/nftables.d/10-cubex-offload-exempt.nft \
      /etc/nftables.d/15-cubex-tg-exempt.nft \
      /etc/nftables.d/20-cubex-dns-intercept.nft 2>/dev/null || true
rmdir /www/luci-static/resources/view/cubex 2>/dev/null || true

printf '%s\n' "[CubeX] Restoring network and firewall rules..."
if command -v uci >/dev/null 2>&1; then
    _UCI_FW_CHANGED=0
    for _fw_key in cubex_bypass cubex_fakeip_hairpin cubex_dnat cubex_hairpin cubex_dns_redir_udp cubex_dns_redir_tcp cubex_dns_hairpin_udp cubex_dns_hairpin_tcp cubex_tproxy; do
        if uci -q get "firewall.${_fw_key}" >/dev/null 2>&1; then
            uci -q delete "firewall.${_fw_key}" || true
            _UCI_FW_CHANGED=1
        fi
    done
    for _fw_tg in $(uci -q show firewall 2>/dev/null | sed -n 's/^firewall\.\(cubex_tg_[^.=]*\)=.*/\1/p' | sort -u); do
        uci -q delete "firewall.${_fw_tg}" || true
        _UCI_FW_CHANGED=1
    done
    if [ -f "${INSTALL_DIR}/firewall_lan_forward.cubex.bak" ]; then
        _IU_ORIG_FWD=$(head -n 1 "${INSTALL_DIR}/firewall_lan_forward.cubex.bak" 2>/dev/null || true)
        _IU_ZIDX=0
        while uci -q get "firewall.@zone[${_IU_ZIDX}]" >/dev/null 2>&1; do
            if [ "$(uci -q get "firewall.@zone[${_IU_ZIDX}].name" 2>/dev/null || true)" = "lan" ]; then
                if [ "$_IU_ORIG_FWD" = "__UNSET__" ] || [ -z "$_IU_ORIG_FWD" ]; then
                    uci -q delete "firewall.@zone[${_IU_ZIDX}].forward" || true
                else
                    uci set "firewall.@zone[${_IU_ZIDX}].forward=${_IU_ORIG_FWD}" || true
                fi
                _UCI_FW_CHANGED=1
                break
            fi
            _IU_ZIDX=$((_IU_ZIDX + 1))
        done
        rm -f "${INSTALL_DIR}/firewall_lan_forward.cubex.bak" 2>/dev/null || true
    fi
    if [ "$_UCI_FW_CHANGED" -eq 1 ]; then
        uci commit firewall >/dev/null 2>&1 || true
    fi
    if [ "$_UCI_FW_CHANGED" -eq 1 ] || [ "$_NFT_REMOVED" -eq 1 ]; then
        /etc/init.d/firewall reload >/dev/null 2>&1 || true
    fi

    _UCI_NET_CHANGED=0
    for _net_key in cubex_fakeip cubex_shim cubex_shim_route; do
        if uci -q get "network.${_net_key}" >/dev/null 2>&1; then
            uci -q delete "network.${_net_key}" || true
            _UCI_NET_CHANGED=1
        fi
    done
    for _net_tg in $(uci -q show network 2>/dev/null | sed -n 's/^network\.\(cubex_tg_[^.=]*\)=.*/\1/p' | sort -u); do
        uci -q delete "network.${_net_tg}" || true
        _UCI_NET_CHANGED=1
    done
    if [ "$_UCI_NET_CHANGED" -eq 1 ]; then
        uci commit network >/dev/null 2>&1 || true
        /etc/init.d/network reload >/dev/null 2>&1 || true
    fi
    _UCI_MW_CHANGED=0
    for _mw_tg in $(uci -q show mwan3 2>/dev/null | sed -n 's/^mwan3\.\(cubex_tg_[^.=]*\)=.*/\1/p' | sort -u); do
        uci -q delete "mwan3.${_mw_tg}" || true
        _UCI_MW_CHANGED=1
    done
    if [ "$_UCI_MW_CHANGED" -eq 1 ]; then
        uci commit mwan3 >/dev/null 2>&1 || true
        [ -x /usr/sbin/mwan3 ] && /usr/sbin/mwan3 restart >/dev/null 2>&1 || true
    fi
fi

if command -v ip >/dev/null 2>&1; then
    while ip rule del table 2022 >/dev/null 2>&1; do :; done
    for _iu_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        while ip rule del iif "$_iu_tdev" >/dev/null 2>&1; do :; done
    done
    while ip -6 rule del table 2022 >/dev/null 2>&1; do :; done
    ip route flush table 2022 >/dev/null 2>&1 || true
    ip -6 route flush table 2022 >/dev/null 2>&1 || true
    for _iu_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        for _iu_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
            ip route del "$_iu_cidr" dev "$_iu_tdev" >/dev/null 2>&1 || true
        done
        ip -6 route del fc00::/18 dev "$_iu_tdev" >/dev/null 2>&1 || true
        ip link del "$_iu_tdev" >/dev/null 2>&1 || true
    done
    for _iu_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        ip route del "$_iu_cidr" 2>/dev/null || true
    done
    ip -6 route del fc00::/18 2>/dev/null || true
fi

if command -v conntrack >/dev/null 2>&1; then
    for _iu_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        conntrack -D -d "$_iu_ct" >/dev/null 2>&1 || true
        conntrack -D -s "$_iu_ct" >/dev/null 2>&1 || true
    done
fi

if command -v nft >/dev/null 2>&1; then
    nft delete table inet cubex >/dev/null 2>&1 || true
    nft delete table inet cubex_symbiotic >/dev/null 2>&1 || true
    nft delete chain inet fw4 cubex_flow_exempt 2>/dev/null || true
    nft delete chain inet fw4 cubex_dns_fix 2>/dev/null || true
    for _nft_h in $(nft -a list chain inet fw4 forward 2>/dev/null | awk '/198\.18\.0\.0\/15|198\.18\.0\.0\/16|198\.19\.0\.0\/16/ && /return/ {for(i=1;i<=NF;i++) if($i=="handle") print $(i+1)}'); do
        nft delete rule inet fw4 forward handle "$_nft_h" 2>/dev/null || true
    done
fi

if command -v iptables >/dev/null 2>&1; then
    for _iu_fw in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        iptables -D FORWARD -d "$_iu_fw" -j ACCEPT 2>/dev/null || true
        iptables -D FORWARD -s "$_iu_fw" -j ACCEPT 2>/dev/null || true
    done
fi

if command -v sysctl >/dev/null 2>&1; then
    sysctl -p >/dev/null 2>&1 || true
fi

printf '%s\n' "[CubeX] Cleaning /etc/sysupgrade.conf..."
if [ -f /etc/sysupgrade.conf ]; then
    _SYSUP_TMP="/tmp/sysupgrade.conf.cubex.$$"
    awk -v idir="$INSTALL_DIR" '
        /^# BEGIN CUBEX$/ { skip=1; next }
        /^# END CUBEX$/ { skip=0; next }
        skip { next }
        index($0, idir) > 0 { next }
        index($0, "luci-app-cubex") > 0 { next }
        index($0, "/usr/libexec/cubex-luci-direct") > 0 { next }
        index($0, "/etc/init.d/cubex") > 0 { next }
        index($0, "/etc/sysctl.d/99-cubex.conf") > 0 { next }
        index($0, "/etc/nftables.d/10-cubex") > 0 { next }
        index($0, "/etc/nftables.d/15-cubex") > 0 { next }
        index($0, "/etc/nftables.d/20-cubex") > 0 { next }
        { print }
    ' /etc/sysupgrade.conf > "$_SYSUP_TMP" 2>/dev/null || true
    mv -f "$_SYSUP_TMP" /etc/sysupgrade.conf
fi

rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache/* 2>/dev/null || true
if [ -x /etc/init.d/rpcd ]; then
    /etc/init.d/rpcd reload >/dev/null 2>&1 || true
fi
if [ -x /etc/init.d/uhttpd ]; then
    /etc/init.d/uhttpd reload >/dev/null 2>&1 || true
fi

rm -rf "${INSTALL_DIR}/bin" 2>/dev/null || true
rm -f "${INSTALL_DIR}/meta.json" "${INSTALL_DIR}/install.manifest" "${INSTALL_DIR}/install.manifest.json" "${INSTALL_DIR}/store/install.manifest.json" "${INSTALL_DIR}/uninstall.sh" 2>/dev/null || true

if [ "$PURGE_DATA" -eq 1 ]; then
    rm -rf "${INSTALL_DIR}/data" "${INSTALL_DIR}/etc" "${INSTALL_DIR}/store" "${INSTALL_DIR}/logs" 2>/dev/null || true
    if [ -L /opt/CubeX ]; then
        _LEG_TARGET=$(readlink /opt/CubeX 2>/dev/null || true)
        [ "$_LEG_TARGET" = "$INSTALL_DIR" ] && rm -f /opt/CubeX 2>/dev/null || true
    fi
    rmdir "${INSTALL_DIR}" 2>/dev/null || true
    printf '%s\n' "[CubeX] Uninstall complete (including persistent data purge)."
else
    rmdir "${INSTALL_DIR}" 2>/dev/null || true
    if [ -d "${INSTALL_DIR}" ]; then
        printf '%s\n' "[CubeX] Uninstall complete. Persistent config/data preserved in ${INSTALL_DIR} (pass --purge to delete)."
    else
        printf '%s\n' "[CubeX] Uninstall complete."
    fi
fi
