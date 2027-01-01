# CubeX iStoreOS / OpenWrt Self-Extracting .run Installer Module (Strict POSIX sh / ash)
# Zero bashisms: no [[, no declare, no source, no local, no arrays, no &>, no <<<.

CUBEX_RUN_VERSION="@@CUBEX_VERSION@@"
CUBEX_RUN_ARCH="@@CUBEX_ARCH@@"
CUBEX_PAYLOAD_SHA256="@@CUBEX_PAYLOAD_SHA256@@"
CUBEX_PAYLOAD_SIZE="@@CUBEX_PAYLOAD_SIZE@@"

INSTALL_DIR="/opt/cubex"
DIR_SPECIFIED=0
APP_PORT="2026"
ACTION_MODE="install"
EXTRACT_DIR=""
FORCE_ARCH=0
AUTO_CONFIRM=1
PURGE_DATA=0

istore_msg() {
    printf '%s\n' "$*"
}

istore_err() {
    printf '%s\n' "$*" >&2
}

istore_usage() {
    istore_msg "CubeX iStoreOS / OpenWrt Self-Extracting Installer (${CUBEX_RUN_VERSION}, ${CUBEX_RUN_ARCH})"
    istore_msg "Usage: sh $0 [options]"
    istore_msg "  --dir=<path>       Install directory (default: /opt/cubex)"
    istore_msg "  --port=<port>      Web dashboard port (default: 2026)"
    istore_msg "  --check | --info   Verify embedded SHA256 and architecture without installing"
    istore_msg "  --extract=<dir>    Extract payload archive contents to <dir> only"
    istore_msg "  --uninstall        Run uninstall.sh to cleanly remove CubeX"
    istore_msg "  --purge            With --uninstall, also remove persistent config/data"
    istore_msg "  --force-arch       Bypass CPU architecture mismatch check"
    istore_msg "  -y | --yes         Non-interactive installation (default)"
    istore_msg "  -h | --help        Show this help message"
}

for _ir_arg in "$@"; do
    case "$_ir_arg" in
        --dir=*)
            INSTALL_DIR="${_ir_arg#*=}"
            DIR_SPECIFIED=1
            ;;
        --port=*)
            APP_PORT="${_ir_arg#*=}"
            ;;
        --check|--info)
            ACTION_MODE="check"
            ;;
        --extract=*)
            ACTION_MODE="extract"
            EXTRACT_DIR="${_ir_arg#*=}"
            ;;
        --uninstall)
            ACTION_MODE="uninstall"
            ;;
        --purge)
            PURGE_DATA=1
            ;;
        --force-arch)
            FORCE_ARCH=1
            ;;
        -y|--yes|--silent)
            AUTO_CONFIRM=1
            ;;
        -h|--help)
            istore_usage
            exit 0
            ;;
        *)
            istore_err "Unknown option: $_ir_arg"
            istore_usage
            exit 1
            ;;
    esac
done

if [ "$ACTION_MODE" = "uninstall" ]; then
    if [ "$(id -u)" -ne 0 ]; then
        istore_err "Error: uninstall requires root privileges."
        exit 1
    fi
    if [ "$DIR_SPECIFIED" -eq 0 ]; then
        if [ -f /opt/cubex/install.manifest.json ]; then
            _MF_DIR=$(sed -n 's/.*"install_dir"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' /opt/cubex/install.manifest.json 2>/dev/null | head -n 1 || true)
            [ -n "$_MF_DIR" ] && [ "$_MF_DIR" != "/" ] && [ -d "$_MF_DIR" ] && INSTALL_DIR="$_MF_DIR"
        elif [ -f /etc/init.d/cubex ]; then
            _INIT_WORKDIR=$(awk -F= '/^WORKDIR=/{print $2; exit}' /etc/init.d/cubex 2>/dev/null | tr -d "\"'\r" || true)
            [ -n "$_INIT_WORKDIR" ] && INSTALL_DIR="$_INIT_WORKDIR"
        fi
    fi
    _UNINST_SH=""
    if [ -f "${INSTALL_DIR}/uninstall.sh" ]; then
        _UNINST_SH="${INSTALL_DIR}/uninstall.sh"
    elif [ -f "/opt/cubex/uninstall.sh" ]; then
        _UNINST_SH="/opt/cubex/uninstall.sh"
    elif [ -f "/opt/CubeX/uninstall.sh" ]; then
        _UNINST_SH="/opt/CubeX/uninstall.sh"
    fi
    if [ -n "$_UNINST_SH" ]; then
        if [ "$PURGE_DATA" -eq 1 ]; then
            exec sh "$_UNINST_SH" --purge
        else
            exec sh "$_UNINST_SH"
        fi
    fi
    # Idempotent fallback cleanup if uninstall.sh was already removed
    if [ -x /etc/init.d/cubex ]; then
        /etc/init.d/cubex stop >/dev/null 2>&1 || true
        /etc/init.d/cubex disable >/dev/null 2>&1 || true
    fi
    pkill -x cubexd >/dev/null 2>&1 || killall cubexd >/dev/null 2>&1 || true
    pkill -x mihomo >/dev/null 2>&1 || killall mihomo >/dev/null 2>&1 || true
    pkill -x sing-box >/dev/null 2>&1 || killall sing-box >/dev/null 2>&1 || true
    rm -f /etc/init.d/cubex /etc/rc.d/S*cubex /etc/rc.d/K*cubex \
          /usr/bin/cubex /usr/local/bin/cubex \
          /etc/sysctl.d/99-cubex.conf /etc/nftables.d/10-cubex-offload-exempt.nft \
          /usr/share/luci/menu.d/luci-app-cubex.json /usr/share/rpcd/acl.d/luci-app-cubex.json \
          /www/luci-static/resources/view/cubex/dashboard.js 2>/dev/null || true
    rmdir /www/luci-static/resources/view/cubex 2>/dev/null || true
    if command -v uci >/dev/null 2>&1; then
        _FB_FW_CHG=0
        for _fb_fk in cubex_bypass cubex_fakeip_hairpin cubex_dnat cubex_hairpin cubex_dns_redir_udp cubex_dns_redir_tcp cubex_tproxy; do
            if uci -q get "firewall.${_fb_fk}" >/dev/null 2>&1; then
                uci -q delete "firewall.${_fb_fk}" || true
                _FB_FW_CHG=1
            fi
        done
        if [ -f "${INSTALL_DIR}/firewall_lan_forward.cubex.bak" ]; then
            _FB_ORIG_FWD=$(head -n 1 "${INSTALL_DIR}/firewall_lan_forward.cubex.bak" 2>/dev/null || true)
            _FB_ZIDX=0
            while uci -q get "firewall.@zone[${_FB_ZIDX}]" >/dev/null 2>&1; do
                if [ "$(uci -q get "firewall.@zone[${_FB_ZIDX}].name" 2>/dev/null || true)" = "lan" ]; then
                    if [ "$_FB_ORIG_FWD" = "__UNSET__" ] || [ -z "$_FB_ORIG_FWD" ]; then
                        uci -q delete "firewall.@zone[${_FB_ZIDX}].forward" || true
                    else
                        uci set "firewall.@zone[${_FB_ZIDX}].forward=${_FB_ORIG_FWD}" || true
                    fi
                    _FB_FW_CHG=1
                    break
                fi
                _FB_ZIDX=$((_FB_ZIDX + 1))
            done
            rm -f "${INSTALL_DIR}/firewall_lan_forward.cubex.bak" 2>/dev/null || true
        fi
        [ "$_FB_FW_CHG" -eq 1 ] && uci commit firewall >/dev/null 2>&1 || true
        [ "$_FB_FW_CHG" -eq 1 ] && /etc/init.d/firewall reload >/dev/null 2>&1 || true
    fi
    if command -v nft >/dev/null 2>&1; then
        nft delete table inet cubex >/dev/null 2>&1 || true
        nft delete table inet cubex_symbiotic >/dev/null 2>&1 || true
        nft delete chain inet fw4 cubex_flow_exempt 2>/dev/null || true
    fi
    if command -v ip >/dev/null 2>&1; then
        while ip rule del table 2022 >/dev/null 2>&1; do :; done
        for _fb_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
            while ip rule del iif "$_fb_tdev" >/dev/null 2>&1; do :; done
        done
        while ip -6 rule del table 2022 >/dev/null 2>&1; do :; done
        ip route flush table 2022 >/dev/null 2>&1 || true
        ip -6 route flush table 2022 >/dev/null 2>&1 || true
        for _fb_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
            for _fb_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
                ip route del "$_fb_cidr" dev "$_fb_tdev" >/dev/null 2>&1 || true
            done
            ip -6 route del fc00::/18 dev "$_fb_tdev" >/dev/null 2>&1 || true
            ip link del "$_fb_tdev" >/dev/null 2>&1 || true
        done
        for _fb_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
            ip route del "$_fb_cidr" >/dev/null 2>&1 || true
        done
        ip -6 route del fc00::/18 >/dev/null 2>&1 || true
    fi
    if command -v conntrack >/dev/null 2>&1; then
        for _fb_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
            conntrack -D -d "$_fb_ct" >/dev/null 2>&1 || true
            conntrack -D -s "$_fb_ct" >/dev/null 2>&1 || true
        done
    fi
    rm -rf "${INSTALL_DIR}/bin" 2>/dev/null || true
    rm -f "${INSTALL_DIR}/meta.json" "${INSTALL_DIR}/install.manifest" "${INSTALL_DIR}/install.manifest.json" "${INSTALL_DIR}/store/install.manifest.json" 2>/dev/null || true
    if [ "$PURGE_DATA" -eq 1 ]; then
        rm -rf "${INSTALL_DIR}/data" "${INSTALL_DIR}/etc" "${INSTALL_DIR}/store" "${INSTALL_DIR}/logs" 2>/dev/null || true
        [ -L /opt/CubeX ] && rm -f /opt/CubeX 2>/dev/null || true
        rmdir "${INSTALL_DIR}" 2>/dev/null || true
        istore_msg "[CubeX] Uninstall complete (idempotent purge finished)."
    else
        rmdir "${INSTALL_DIR}" 2>/dev/null || true
        istore_msg "[CubeX] Uninstall complete (idempotent cleanup finished)."
    fi
    exit 0
fi

_SELF_PATH="$0"
if [ ! -f "$_SELF_PATH" ]; then
    _RESOLVED=$(command -v "$0" 2>/dev/null || true)
    [ -n "$_RESOLVED" ] && _SELF_PATH="$_RESOLVED"
fi
if [ ! -f "$_SELF_PATH" ]; then
    istore_err "Error: cannot locate installer file '$0'."
    exit 1
fi

istore_detect_arch() {
    _ida_raw=$(uname -m 2>/dev/null || echo "unknown")
    case "$_ida_raw" in
        x86_64|amd64)
            HOST_ARCH="amd64"
            ;;
        aarch64|arm64)
            HOST_ARCH="arm64"
            ;;
        *)
            HOST_ARCH="$_ida_raw"
            ;;
    esac
}

istore_verify_sha256() {
    _ivs_file="$1"
    _ivs_expected="$2"
    case "$_ivs_expected" in
        ""|"@@"*"@@")
            istore_err "Error: embedded payload SHA256 metadata is missing."
            return 1
            ;;
    esac

    _ivs_actual=""
    if command -v sha256sum >/dev/null 2>&1; then
        _ivs_actual=$(sha256sum "$_ivs_file" 2>/dev/null | awk '{print $1}')
    elif command -v openssl >/dev/null 2>&1; then
        _ivs_actual=$(openssl dgst -sha256 "$_ivs_file" 2>/dev/null | awk '{print $NF}')
    else
        istore_err "Error: neither sha256sum nor openssl is available to verify payload integrity."
        return 1
    fi

    if [ "$_ivs_actual" != "$_ivs_expected" ]; then
        istore_err "Error: payload SHA256 mismatch! expected=${_ivs_expected} actual=${_ivs_actual}"
        return 1
    fi
    return 0
}

istore_detect_arch
if [ "$FORCE_ARCH" -ne 1 ]; then
    case "$CUBEX_RUN_ARCH" in
        ""|"@@"*"@@")
            ;;
        *)
            if [ "$HOST_ARCH" != "$CUBEX_RUN_ARCH" ]; then
                istore_err "Error: architecture mismatch (installer=${CUBEX_RUN_ARCH}, host=${HOST_ARCH} / $(uname -m))."
                exit 1
            fi
            ;;
    esac
fi

_ARCHIVE_LINE=$(awk '/^__ARCHIVE_BELOW__$/ {print NR + 1; exit 0}' "$_SELF_PATH" 2>/dev/null || true)
case "$_ARCHIVE_LINE" in
    ""|*[!0-9]*)
        istore_err "Error: invalid .run archive (missing __ARCHIVE_BELOW__ marker)."
        exit 1
        ;;
esac

_TMP_WORK="/tmp/cubex_istore_run_$$"
trap 'rm -rf "$_TMP_WORK" 2>/dev/null || true' EXIT INT TERM
mkdir -p "$_TMP_WORK"

_PAYLOAD_TGZ="${_TMP_WORK}/payload.tar.gz"
tail -n +"$_ARCHIVE_LINE" "$_SELF_PATH" > "$_PAYLOAD_TGZ"
if [ ! -s "$_PAYLOAD_TGZ" ]; then
    istore_err "Error: extracted payload archive is empty."
    exit 1
fi

istore_verify_sha256 "$_PAYLOAD_TGZ" "$CUBEX_PAYLOAD_SHA256"

if [ "$ACTION_MODE" = "check" ]; then
    istore_msg "OK: CubeX iStoreOS .run verified"
    istore_msg "  Version : ${CUBEX_RUN_VERSION}"
    istore_msg "  Arch    : ${CUBEX_RUN_ARCH} (host: ${HOST_ARCH})"
    istore_msg "  SHA256  : ${CUBEX_PAYLOAD_SHA256}"
    if command -v tar >/dev/null 2>&1; then
        tar -tzf "$_PAYLOAD_TGZ" | head -n 20
    fi
    exit 0
fi

if [ "$ACTION_MODE" = "extract" ]; then
    [ -n "$EXTRACT_DIR" ] || { istore_err "Error: --extract requires a directory path."; exit 1; }
    mkdir -p "$EXTRACT_DIR"
    tar -xzf "$_PAYLOAD_TGZ" -C "$EXTRACT_DIR"
    istore_msg "Extracted CubeX payload to ${EXTRACT_DIR}"
    exit 0
fi

if [ "$(id -u)" -ne 0 ]; then
    istore_err "Error: installation requires root privileges."
    exit 1
fi

case "$APP_PORT" in
    ""|*[!0-9]*)
        istore_err "Error: invalid port '$APP_PORT'."
        exit 1
        ;;
esac

_STAGE_DIR="${_TMP_WORK}/stage"
mkdir -p "$_STAGE_DIR"
tar -xzf "$_PAYLOAD_TGZ" -C "$_STAGE_DIR"

if [ ! -s "${_STAGE_DIR}/bin/cubexd" ]; then
    istore_err "Error: payload missing bin/cubexd executable."
    exit 1
fi

istore_msg "========================================================================"
istore_msg "CubeX iStoreOS / OpenWrt Installer (${CUBEX_RUN_VERSION} · ${HOST_ARCH})"
istore_msg "========================================================================"

if [ -x /etc/init.d/cubex ]; then
    /etc/init.d/cubex stop >/dev/null 2>&1 || true
fi
pkill -x cubexd >/dev/null 2>&1 || killall cubexd >/dev/null 2>&1 || true
pkill -x mihomo >/dev/null 2>&1 || killall mihomo >/dev/null 2>&1 || true
pkill -x sing-box >/dev/null 2>&1 || killall sing-box >/dev/null 2>&1 || true

if [ "$INSTALL_DIR" = "/opt/cubex" ]; then
    if [ -L /opt/cubex ]; then
        rm -f /opt/cubex 2>/dev/null || true
    fi
    mkdir -p /opt/cubex/bin /opt/cubex/etc/rules /opt/cubex/data
    if [ -d /opt/CubeX ] && [ ! -L /opt/CubeX ]; then
        for _leg_sub in data etc; do
            if [ -d "/opt/CubeX/$_leg_sub" ]; then
                (cd "/opt/CubeX/$_leg_sub" && find . -type d 2>/dev/null) | while IFS= read -r _ld; do
                    [ "$_ld" = "." ] && continue
                    mkdir -p "/opt/cubex/$_leg_sub/${_ld#./}" 2>/dev/null || true
                done
                (cd "/opt/CubeX/$_leg_sub" && find . \( -type f -o -type l \) 2>/dev/null) | while IFS= read -r _lf; do
                    _lrel="${_lf#./}"
                    [ -n "$_lrel" ] || continue
                    if [ ! -e "/opt/cubex/$_leg_sub/$_lrel" ]; then
                        mkdir -p "$(dirname "/opt/cubex/$_leg_sub/$_lrel")" 2>/dev/null || true
                        cp -p "/opt/CubeX/$_leg_sub/$_lrel" "/opt/cubex/$_leg_sub/$_lrel" 2>/dev/null || cp "/opt/CubeX/$_leg_sub/$_lrel" "/opt/cubex/$_leg_sub/$_lrel" 2>/dev/null || true
                    fi
                done
            fi
        done
        [ -f /opt/CubeX/install.manifest.json ] && [ ! -f /opt/cubex/install.manifest.json ] && cp -f /opt/CubeX/install.manifest.json /opt/cubex/install.manifest.json 2>/dev/null || true
        mv /opt/CubeX "/opt/CubeX.migrated.$(date +%s)" 2>/dev/null || true
    fi
    [ -e /opt/CubeX ] || ln -s /opt/cubex /opt/CubeX 2>/dev/null || true
else
    mkdir -p "${INSTALL_DIR}/bin" "${INSTALL_DIR}/etc/rules" "${INSTALL_DIR}/data"
fi

rm -f "${INSTALL_DIR}/bin/cubexd" 2>/dev/null || true
cp -f "${_STAGE_DIR}/bin/cubexd" "${INSTALL_DIR}/bin/cubexd"
chmod 755 "${INSTALL_DIR}/bin/cubexd"

if [ -f "${_STAGE_DIR}/bin/cubex" ]; then
    rm -f "${INSTALL_DIR}/bin/cubex" 2>/dev/null || true
    cp -f "${_STAGE_DIR}/bin/cubex" "${INSTALL_DIR}/bin/cubex"
    chmod 755 "${INSTALL_DIR}/bin/cubex"
fi

if [ -f "${_STAGE_DIR}/meta.json" ]; then
    cp -f "${_STAGE_DIR}/meta.json" "${INSTALL_DIR}/meta.json"
    chmod 644 "${INSTALL_DIR}/meta.json"
fi

if [ -d "${_STAGE_DIR}/etc/rules" ]; then
    cp -rf "${_STAGE_DIR}/etc/rules/"* "${INSTALL_DIR}/etc/rules/" 2>/dev/null || true
fi

if [ -f "${_STAGE_DIR}/data/config.ir.json" ] && [ ! -s "${INSTALL_DIR}/data/config.ir.json" ]; then
    cp -f "${_STAGE_DIR}/data/config.ir.json" "${INSTALL_DIR}/data/config.ir.json"
    chmod 644 "${INSTALL_DIR}/data/config.ir.json"
fi

if [ -f "${_STAGE_DIR}/uninstall.sh" ]; then
    cp -f "${_STAGE_DIR}/uninstall.sh" "${INSTALL_DIR}/uninstall.sh"
    chmod 755 "${INSTALL_DIR}/uninstall.sh"
fi

mkdir -p /usr/bin
ln -sf "${INSTALL_DIR}/bin/cubex" /usr/bin/cubex 2>/dev/null || cp -f "${INSTALL_DIR}/bin/cubex" /usr/bin/cubex 2>/dev/null || true
chmod 755 /usr/bin/cubex 2>/dev/null || true
_LOCAL_BIN_CREATED=0
if [ -d /usr/local/bin ]; then
    ln -sf "${INSTALL_DIR}/bin/cubex" /usr/local/bin/cubex 2>/dev/null || true
    _LOCAL_BIN_CREATED=1
fi

istore_msg "[1/5] Tuning host kernel network forwarding and TUN device..."
if command -v ip >/dev/null 2>&1; then
    _IR_DEF_GW=$(ip route show default 2>/dev/null | head -n 1 || true)
    if [ -z "$_IR_DEF_GW" ]; then
        istore_msg "  [WARN] 未检测到默认网关 (default route)，后续规则下载或联网可能受阻（不阻塞离线安装）。"
    fi
fi
_IR_P53_INFO=""
if command -v ss >/dev/null 2>&1; then
    _IR_P53_INFO=$(ss -lntup 2>/dev/null | awk '$5 ~ /:53$/ && $0 !~ /mihomo|sing-box|cubexd/ {print; exit}' || true)
elif command -v netstat >/dev/null 2>&1; then
    _IR_P53_INFO=$(netstat -lntup 2>/dev/null | awk '$4 ~ /:53$/ && $0 !~ /mihomo|sing-box|cubexd/ {print; exit}' || true)
fi
if [ -n "$_IR_P53_INFO" ]; then
    istore_msg "  [WARN] 检测到宿主 :53 端口已被占用 (常见为 dnsmasq)，安装不会终止宿主进程；若启用本机 :53 监听，请在安装后于体检卡查看 UCI 可逆调整建议或使用 :1053 / 独立容器 IP。"
fi
if [ ! -c /dev/net/tun ]; then
    mkdir -p /dev/net 2>/dev/null || true
    mknod /dev/net/tun c 10 200 2>/dev/null || true
    chmod 666 /dev/net/tun 2>/dev/null || true
fi
modprobe tun >/dev/null 2>&1 || true

mkdir -p /etc/sysctl.d 2>/dev/null || true
cat <<'EOF' > /etc/sysctl.d/99-cubex.conf
net.ipv4.ip_forward=1
net.ipv4.conf.all.rp_filter=0
net.ipv4.conf.default.rp_filter=0
EOF
sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true
sysctl -w net.ipv4.conf.all.rp_filter=0 >/dev/null 2>&1 || true
sysctl -w net.ipv4.conf.default.rp_filter=0 >/dev/null 2>&1 || true

_NFT_CREATED=0
if command -v uci >/dev/null 2>&1; then
    _OW_IS_FW4=0
    if command -v fw4 >/dev/null 2>&1 || { [ -f /etc/init.d/firewall ] && grep -q "fw4" /etc/init.d/firewall 2>/dev/null; }; then
        _OW_IS_FW4=1
    fi
    _OW_FW_RELOAD=0
    _OW_LAN_IDX=""
    _OW_ZIDX=0
    while uci -q get "firewall.@zone[${_OW_ZIDX}]" >/dev/null 2>&1; do
        if [ "$(uci -q get "firewall.@zone[${_OW_ZIDX}].name" 2>/dev/null || true)" = "lan" ]; then
            _OW_LAN_IDX="$_OW_ZIDX"
            break
        fi
        _OW_ZIDX=$((_OW_ZIDX + 1))
    done
    if [ -n "$_OW_LAN_IDX" ]; then
        _OW_CUR_FWD=$(uci -q get "firewall.@zone[${_OW_LAN_IDX}].forward" 2>/dev/null || true)
        if [ ! -f "${INSTALL_DIR}/firewall_lan_forward.cubex.bak" ]; then
            if [ -n "$_OW_CUR_FWD" ]; then
                printf '%s\n' "$_OW_CUR_FWD" > "${INSTALL_DIR}/firewall_lan_forward.cubex.bak"
            else
                printf '%s\n' "__UNSET__" > "${INSTALL_DIR}/firewall_lan_forward.cubex.bak"
            fi
            chmod 644 "${INSTALL_DIR}/firewall_lan_forward.cubex.bak" 2>/dev/null || true
        fi
        if [ "$_OW_CUR_FWD" != "ACCEPT" ]; then
            uci set "firewall.@zone[${_OW_LAN_IDX}].forward=ACCEPT" 2>/dev/null || true
            _OW_FW_RELOAD=1
        fi
    fi

    uci -q delete firewall.cubex_bypass || true
    uci set firewall.cubex_bypass=rule
    uci set firewall.cubex_bypass.name='CubeX-Bypass-Forward'
    uci set firewall.cubex_bypass.src='*'
    uci set firewall.cubex_bypass.dest='*'
    uci set firewall.cubex_bypass.dest_ip='198.18.0.0/15'
    uci set firewall.cubex_bypass.proto='all'
    uci set firewall.cubex_bypass.target='ACCEPT'
    if [ "$_OW_IS_FW4" -eq 1 ]; then
        uci set firewall.cubex_bypass.no_flow_offload='1'
        uci -q delete firewall.cubex_fakeip_hairpin || true
        uci set firewall.cubex_fakeip_hairpin=nat
        uci set firewall.cubex_fakeip_hairpin.name='CubeX-FakeIP-Hairpin'
        uci set firewall.cubex_fakeip_hairpin.src='lan'
        uci set firewall.cubex_fakeip_hairpin.dest_ip='198.18.0.0/15'
        uci set firewall.cubex_fakeip_hairpin.proto='all'
        uci set firewall.cubex_fakeip_hairpin.target='MASQUERADE'
    fi
    uci commit firewall >/dev/null 2>&1 || true
    _OW_FW_RELOAD=1

    if [ "$(uci -q get firewall.@defaults[0].flow_offloading 2>/dev/null || true)" = "1" ] || \
       [ "$(uci -q get firewall.@defaults[0].flow_offloading_hw 2>/dev/null || true)" = "1" ]; then
        mkdir -p /etc/nftables.d 2>/dev/null || true
        cat <<'EOF' > /etc/nftables.d/10-cubex-offload-exempt.nft
chain cubex_flow_exempt {
    type filter hook forward priority -5; policy accept;
    ip daddr 198.18.0.0/15 counter return
    ip saddr 198.18.0.0/15 counter return
}
EOF
        _NFT_CREATED=1
        nft insert rule inet fw4 forward ip daddr 198.18.0.0/15 counter return 2>/dev/null || true
        nft insert rule inet fw4 forward ip saddr 198.18.0.0/15 counter return 2>/dev/null || true
    fi
    if [ "$_OW_FW_RELOAD" -eq 1 ] || [ "$_NFT_CREATED" -eq 1 ]; then
        /etc/init.d/firewall reload >/dev/null 2>&1 || true
    fi
fi

_TOTAL_MEM_KB=0
if [ -r /sys/fs/cgroup/memory.max ]; then
    _cg2=$(cat /sys/fs/cgroup/memory.max 2>/dev/null | tr -d ' \r\n' || true)
    case "$_cg2" in
        ""|max|*[!0-9]*) ;;
        *) _v=$((_cg2 / 1024)); [ "$_v" -gt 0 ] && _TOTAL_MEM_KB="$_v" ;;
    esac
fi
if [ -r /sys/fs/cgroup/memory/memory.limit_in_bytes ]; then
    _cg1=$(cat /sys/fs/cgroup/memory/memory.limit_in_bytes 2>/dev/null | tr -d ' \r\n' || true)
    case "$_cg1" in
        ""|*[!0-9]*) ;;
        *)
            if [ "${#_cg1}" -lt 15 ]; then
                _v=$((_cg1 / 1024))
                [ "$_v" -gt 0 ] && { [ "$_TOTAL_MEM_KB" -eq 0 ] || [ "$_v" -lt "$_TOTAL_MEM_KB" ]; } && _TOTAL_MEM_KB="$_v"
            fi
            ;;
    esac
fi
if [ -r /proc/meminfo ]; then
    _pm=$(awk '/^MemTotal:/{print $2; exit}' /proc/meminfo 2>/dev/null || true)
    case "$_pm" in
        ""|*[!0-9]*) ;;
        *) [ "$_pm" -gt 0 ] && { [ "$_TOTAL_MEM_KB" -eq 0 ] || [ "$_pm" -lt "$_TOTAL_MEM_KB" ]; } && _TOTAL_MEM_KB="$_pm" ;;
    esac
fi
[ "$_TOTAL_MEM_KB" -le 0 ] && _TOTAL_MEM_KB=524288
if [ "$_TOTAL_MEM_KB" -le 300000 ]; then
    _GOMEMLIMIT="64MiB"
    _GOGC="50"
elif [ "$_TOTAL_MEM_KB" -le 600000 ]; then
    _GOMEMLIMIT="120MiB"
    _GOGC="50"
elif [ "$_TOTAL_MEM_KB" -le 1500000 ]; then
    _GOMEMLIMIT="256MiB"
    _GOGC="80"
elif [ "$_TOTAL_MEM_KB" -le 3000000 ]; then
    _GOMEMLIMIT="512MiB"
    _GOGC="100"
else
    _GOMEMLIMIT="1024MiB"
    _GOGC="100"
fi

istore_msg "[2/5] Installing procd daemon service (/etc/init.d/cubex, GOMEMLIMIT=${_GOMEMLIMIT})..."
cat <<EOF > /etc/init.d/cubex
#!/bin/sh /etc/rc.common
START=95
STOP=10
USE_PROCD=1

PROG="${INSTALL_DIR}/bin/cubexd"
WORKDIR="${INSTALL_DIR}"
LISTEN_PORT="${APP_PORT}"
EOF
cat <<'EOF' >> /etc/init.d/cubex

start_service() {
    _mem_kb=0
    if [ -r /sys/fs/cgroup/memory.max ]; then
        _cg2=$(cat /sys/fs/cgroup/memory.max 2>/dev/null | tr -d ' \r\n' || true)
        case "$_cg2" in
            ""|max|*[!0-9]*) ;;
            *) _v=$((_cg2 / 1024)); [ "$_v" -gt 0 ] && _mem_kb="$_v" ;;
        esac
    fi
    if [ -r /sys/fs/cgroup/memory/memory.limit_in_bytes ]; then
        _cg1=$(cat /sys/fs/cgroup/memory/memory.limit_in_bytes 2>/dev/null | tr -d ' \r\n' || true)
        case "$_cg1" in
            ""|*[!0-9]*) ;;
            *)
                if [ "${#_cg1}" -lt 15 ]; then
                    _v=$((_cg1 / 1024))
                    [ "$_v" -gt 0 ] && { [ "$_mem_kb" -eq 0 ] || [ "$_v" -lt "$_mem_kb" ]; } && _mem_kb="$_v"
                fi
                ;;
        esac
    fi
    if [ -r /proc/meminfo ]; then
        _pm=$(awk '/^MemTotal:/{print $2; exit}' /proc/meminfo 2>/dev/null || true)
        case "$_pm" in
            ""|*[!0-9]*) ;;
            *) [ "$_pm" -gt 0 ] && { [ "$_mem_kb" -eq 0 ] || [ "$_pm" -lt "$_mem_kb" ]; } && _mem_kb="$_pm" ;;
        esac
    fi
    [ "$_mem_kb" -le 0 ] && _mem_kb=524288
    if [ "$_mem_kb" -le 300000 ]; then
        _mem_limit="64MiB"
        _gogc_val="50"
    elif [ "$_mem_kb" -le 600000 ]; then
        _mem_limit="120MiB"
        _gogc_val="50"
    elif [ "$_mem_kb" -le 1500000 ]; then
        _mem_limit="256MiB"
        _gogc_val="80"
    elif [ "$_mem_kb" -le 3000000 ]; then
        _mem_limit="512MiB"
        _gogc_val="100"
    else
        _mem_limit="1024MiB"
        _gogc_val="100"
    fi

    if [ ! -c /dev/net/tun ]; then
        mkdir -p /dev/net 2>/dev/null || true
        mknod /dev/net/tun c 10 200 2>/dev/null || true
        chmod 666 /dev/net/tun 2>/dev/null || true
    fi

    procd_open_instance
    procd_set_param command "$PROG" -dir "$WORKDIR" -listen ":${LISTEN_PORT}"
    procd_set_param env GOMEMLIMIT="$_mem_limit" GOGC="$_gogc_val" GODEBUG="madvdontneed=1" TZ="Asia/Shanghai" CUBEX_SUPERVISED="1"
    procd_set_param respawn 3600 5 0
    procd_set_param limits nofile="65535 65535"
    procd_set_param stdout 1
    procd_set_param stderr 1
    procd_close_instance
}

stop_service() {
    pkill -x mihomo >/dev/null 2>&1 || killall mihomo >/dev/null 2>&1 || true
    pkill -x sing-box >/dev/null 2>&1 || killall sing-box >/dev/null 2>&1 || true
}

service_triggers() {
    procd_add_reload_trigger "network" "firewall"
}
EOF
chmod 755 /etc/init.d/cubex

istore_msg "[3/5] Installing LuCI 21.02+ menu, minimal rpcd ACL, and fallback dashboard..."
mkdir -p /usr/share/luci/menu.d /usr/share/rpcd/acl.d /www/luci-static/resources/view/cubex /usr/libexec

cat <<EOF > /usr/libexec/cubex-luci-direct
#!/bin/sh
# Fixed parameterless safe action: restore direct network without arbitrary command execution
set --
_PORT="${APP_PORT}"
if [ -r "${INSTALL_DIR}/data/console-port" ]; then
    _PF=\$(head -n 1 "${INSTALL_DIR}/data/console-port" 2>/dev/null | tr -d ' \r\n' || true)
    case "\$_PF" in
        ""|*[!0-9]*) ;;
        *) [ "\$_PF" -ge 1 ] && [ "\$_PF" -le 65535 ] && _PORT="\$_PF" ;;
    esac
fi
if command -v wget >/dev/null 2>&1; then
    wget -q -T 3 --post-data="" -O /dev/null "http://127.0.0.1:\${_PORT}/api/v1/netstack/bypass" 2>/dev/null || true
elif command -v curl >/dev/null 2>&1; then
    curl -fsS -m 3 -X POST "http://127.0.0.1:\${_PORT}/api/v1/netstack/bypass" >/dev/null 2>&1 || true
fi
if command -v uci >/dev/null 2>&1; then
    _SRVS=\$(uci -q get dhcp.@dnsmasq[0].server 2>/dev/null || true)
    case "\$_SRVS" in
        *127.0.0.1*)
            uci -q delete dhcp.@dnsmasq[0].server 2>/dev/null || true
            uci set dhcp.@dnsmasq[0].noresolv='0' 2>/dev/null || true
            uci commit dhcp >/dev/null 2>&1 || true
            /etc/init.d/dnsmasq restart >/dev/null 2>&1 || true
            ;;
    esac
fi
printf '%s\n' "direct_restored"
EOF
chmod 755 /usr/libexec/cubex-luci-direct

cat <<'EOF' > /usr/share/luci/menu.d/luci-app-cubex.json
{
  "admin/services/cubex": {
    "title": "CubeX",
    "order": 60,
    "action": {
      "type": "view",
      "path": "cubex/dashboard"
    },
    "depends": {
      "acl": [ "luci-app-cubex" ]
    }
  }
}
EOF
chmod 644 /usr/share/luci/menu.d/luci-app-cubex.json

cat <<'EOF' > /usr/share/rpcd/acl.d/luci-app-cubex.json
{
  "luci-app-cubex": {
    "description": "Least-privilege status, service control, and fixed direct-restore access for CubeX LuCI fallback page",
    "read": {
      "ubus": {
        "service": [ "list" ]
      },
      "file": {
        "/etc/init.d/cubex": [ "exec" ],
        "/usr/libexec/cubex-luci-direct": [ "exec" ]
      }
    },
    "write": {
      "ubus": {
        "service": [ "signal" ]
      }
    }
  }
}
EOF
chmod 644 /usr/share/rpcd/acl.d/luci-app-cubex.json

cat <<EOF > /www/luci-static/resources/view/cubex/dashboard.js
'use strict';
'require view';
'require rpc';
'require fs';
'require ui';

var callServiceList = rpc.declare({
	object: 'service',
	method: 'list',
	params: ['name'],
	expect: { '': {} }
});

return view.extend({
	load: function () {
		return callServiceList('cubex').catch(function () { return {}; });
	},
	render: function (res) {
		var running = false;
		try {
			var inst = res && res.cubex && res.cubex.instances;
			if (inst) {
				Object.keys(inst).forEach(function (k) {
					if (inst[k] && inst[k].running) running = true;
				});
			}
		} catch (e) {}

		var targetUrl = window.location.protocol + '//' + window.location.hostname + ':${APP_PORT}/';
		var runAction = function (path, args, label) {
			return fs.exec(path, args).then(function () {
				ui.addNotification(null, E('p', {}, label + ' ' + _('succeeded.')), 'info');
				window.setTimeout(function () { window.location.reload(); }, 1000);
			}).catch(function (err) {
				ui.addNotification(null, E('p', {}, label + ': ' + (err && err.message ? err.message : String(err))), 'danger');
			});
		};

		return E('div', { 'class': 'cbi-map' }, [
			E('h2', {}, _('CubeX Gateway Console')),
			E('div', { 'class': 'cbi-section' }, [
				E('p', {}, [
					_('Service Status') + ': ',
					E('strong', { 'style': running ? 'color:#16a34a' : 'color:#dc2626' }, running ? _('Running') : _('Stopped'))
				]),
				E('p', {}, _('CubeX Web Dashboard runs on dedicated port :${APP_PORT}.')),
				E('div', { 'style': 'display:flex;flex-wrap:wrap;gap:8px;margin-top:12px;' }, [
					E('a', {
						'class': 'cbi-button cbi-button-apply',
						'href': targetUrl,
						'target': '_blank',
						'rel': 'noopener noreferrer'
					}, _('Open CubeX Console (:${APP_PORT})')),
					E('button', {
						'type': 'button',
						'class': 'cbi-button cbi-button-action',
						'click': function () { return runAction('/etc/init.d/cubex', ['start'], _('Start')); }
					}, _('Start')),
					E('button', {
						'type': 'button',
						'class': 'cbi-button cbi-button-neutral',
						'click': function () { return runAction('/etc/init.d/cubex', ['stop'], _('Stop')); }
					}, _('Stop')),
					E('button', {
						'type': 'button',
						'class': 'cbi-button cbi-button-action',
						'click': function () { return runAction('/etc/init.d/cubex', ['restart'], _('Restart')); }
					}, _('Restart')),
					E('button', {
						'type': 'button',
						'class': 'cbi-button cbi-button-reset',
						'click': function () { return runAction('/usr/libexec/cubex-luci-direct', [], _('Restore Direct')); }
					}, _('Restore Direct'))
				])
			])
		]);
	},
	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});
EOF
chmod 644 /www/luci-static/resources/view/cubex/dashboard.js

rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache/* 2>/dev/null || true
if [ -x /etc/init.d/rpcd ]; then
    /etc/init.d/rpcd reload >/dev/null 2>&1 || true
fi
if [ -x /etc/init.d/uhttpd ]; then
    /etc/init.d/uhttpd reload >/dev/null 2>&1 || true
fi

istore_msg "[4/5] Updating /etc/sysupgrade.conf and writing install.manifest..."
_SYSUP_TMP="${_TMP_WORK}/sysupgrade.conf"
if [ -f /etc/sysupgrade.conf ]; then
    awk '
        /^# BEGIN CUBEX$/ { skip=1; next }
        /^# END CUBEX$/ { skip=0; next }
        skip { next }
        { print }
    ' /etc/sysupgrade.conf > "$_SYSUP_TMP"
else
    : > "$_SYSUP_TMP"
fi

cat <<EOF >> "$_SYSUP_TMP"
# BEGIN CUBEX
${INSTALL_DIR}/data
${INSTALL_DIR}/etc
${INSTALL_DIR}/install.manifest
${INSTALL_DIR}/install.manifest.json
${INSTALL_DIR}/uninstall.sh
/etc/init.d/cubex
/etc/sysctl.d/99-cubex.conf
/usr/libexec/cubex-luci-direct
/usr/share/luci/menu.d/luci-app-cubex.json
/usr/share/rpcd/acl.d/luci-app-cubex.json
/www/luci-static/resources/view/cubex/dashboard.js
# END CUBEX
EOF
mv -f "$_SYSUP_TMP" /etc/sysupgrade.conf
chmod 644 /etc/sysupgrade.conf 2>/dev/null || true

cat <<EOF > "${INSTALL_DIR}/install.manifest"
VERSION=${CUBEX_RUN_VERSION}
ARCH=${HOST_ARCH}
INSTALL_DIR=${INSTALL_DIR}
APP_PORT=${APP_PORT}
FILE=/etc/init.d/cubex
FILE=/usr/share/luci/menu.d/luci-app-cubex.json
FILE=/usr/share/rpcd/acl.d/luci-app-cubex.json
FILE=/www/luci-static/resources/view/cubex/dashboard.js
DIR=/www/luci-static/resources/view/cubex
FILE=/usr/bin/cubex
FILE=/etc/sysctl.d/99-cubex.conf
EOF
if [ "$_LOCAL_BIN_CREATED" -eq 1 ]; then
    printf 'FILE=/usr/local/bin/cubex\n' >> "${INSTALL_DIR}/install.manifest"
fi
if [ "$_NFT_CREATED" -eq 1 ]; then
    printf 'FILE=/etc/nftables.d/10-cubex-offload-exempt.nft\n' >> "${INSTALL_DIR}/install.manifest"
fi
chmod 644 "${INSTALL_DIR}/install.manifest"

_MF_JSON="${INSTALL_DIR}/install.manifest.json"
_MF_NOW=$(date -u +"%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || echo "unknown")
_MF_INST="$_MF_NOW"
if [ -f "$_MF_JSON" ]; then
    _MF_OLD_INST=$(sed -n 's/.*"installed_at"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_MF_JSON" 2>/dev/null | head -n 1 || true)
    [ -n "$_MF_OLD_INST" ] && _MF_INST="$_MF_OLD_INST"
fi
cat <<EOF > "${_MF_JSON}.tmp"
{
  "schema_version": "10.0",
  "version": "${CUBEX_RUN_VERSION}",
  "platform_id": "openwrt",
  "deploy_method": "run",
  "install_dir": "${INSTALL_DIR}",
  "storage_mode": "legacy_dual",
  "data_dir": "${INSTALL_DIR}/data",
  "etc_dir": "${INSTALL_DIR}/etc",
  "listen_port": ${APP_PORT},
  "network_mode": "host",
  "installed_at": "${_MF_INST}",
  "updated_at": "${_MF_NOW}"
}
EOF
chmod 644 "${_MF_JSON}.tmp" 2>/dev/null || true
mv -f "${_MF_JSON}.tmp" "$_MF_JSON"

istore_msg "[5/5] Enabling and starting procd service..."
/etc/init.d/cubex enable >/dev/null 2>&1 || true
/etc/init.d/cubex restart >/dev/null 2>&1 || /etc/init.d/cubex start >/dev/null 2>&1 || true

_WAIT_ALIVE=0
_TRY=0
while [ "$_TRY" -lt 15 ]; do
    if command -v wget >/dev/null 2>&1 && wget -q -T 2 -O - "http://127.0.0.1:${APP_PORT}/api/health" >/dev/null 2>&1; then
        _WAIT_ALIVE=1
        break
    elif command -v curl >/dev/null 2>&1 && curl -fsS -m 2 "http://127.0.0.1:${APP_PORT}/api/health" >/dev/null 2>&1; then
        _WAIT_ALIVE=1
        break
    fi
    sleep 1
    _TRY=$((_TRY + 1))
done

istore_msg "========================================================================"
if [ "$_WAIT_ALIVE" -eq 1 ]; then
    _PANEL_IP=""
    if command -v uci >/dev/null 2>&1; then
        _UCI_LAN_IP=$(uci -q get network.lan.ipaddr 2>/dev/null | awk '{print $1}' | cut -d/ -f1 || true)
        case "$_UCI_LAN_IP" in
            [0-9]*.[0-9]*.[0-9]*.[0-9]*) _PANEL_IP="$_UCI_LAN_IP" ;;
        esac
    fi
    if [ -z "$_PANEL_IP" ] && command -v ip >/dev/null 2>&1; then
        _BRLAN_IP=$(ip -4 addr show br-lan 2>/dev/null | awk '/inet /{print $2}' | cut -d/ -f1 | head -n 1 || true)
        case "$_BRLAN_IP" in
            [0-9]*.[0-9]*.[0-9]*.[0-9]*) _PANEL_IP="$_BRLAN_IP" ;;
        esac
    fi
    if [ -z "$_PANEL_IP" ] && command -v ip >/dev/null 2>&1; then
        _DEF_IF=$(ip route show default 2>/dev/null | awk '{for(i=1;i<=NF;i++)if($i=="dev"){print $(i+1);exit}}' || true)
        case "$_DEF_IF" in
            ""|usb*|wwan*|rndis*|ecm*|ppp*) ;;
            *) _PANEL_IP=$(ip -4 addr show "$_DEF_IF" 2>/dev/null | awk '/inet /{print $2}' | cut -d/ -f1 | head -n 1 || true) ;;
        esac
    fi
    istore_msg "CubeX ${CUBEX_RUN_VERSION} installed and running on :${APP_PORT}"
    if [ -n "$_PANEL_IP" ]; then
        istore_msg "  Console URL : http://${_PANEL_IP}:${APP_PORT}/"
    else
        istore_msg "  Console URL : http://<路由器LAN管理IP>:${APP_PORT}/"
    fi
    istore_msg "  Install Dir : ${INSTALL_DIR}"
    istore_msg "  procd Init  : /etc/init.d/cubex (enabled, respawn active)"
    istore_msg "  LuCI Menu   : /usr/share/luci/menu.d/luci-app-cubex.json"
    istore_msg "  Sysupgrade  : /etc/sysupgrade.conf updated"
    istore_msg "  Uninstaller : sh ${INSTALL_DIR}/uninstall.sh"
    istore_msg "  Dual Cores  : .run 包为控制体积未内置双核，首次进入面板点击顶部引导条一键在线安装，"
    istore_msg "                或手动上传至 ${INSTALL_DIR}/bin/mihomo 与 ${INSTALL_DIR}/bin/sing-box 并 chmod +x"
    istore_msg "========================================================================"
    exit 0
else
    istore_err "ERROR: CubeX ${CUBEX_RUN_VERSION} failed health probe on :${APP_PORT}/api/health after 15s!"
    istore_err "--- logread (cubex) ---"
    logread -e cubex 2>/dev/null | tail -n 30 >&2 || logread 2>/dev/null | tail -n 30 >&2 || true
    istore_err "--- process list (ps) ---"
    ps w 2>/dev/null >&2 || ps 2>/dev/null >&2 || true
    istore_err "========================================================================"
    exit 1
fi
__ARCHIVE_BELOW__
