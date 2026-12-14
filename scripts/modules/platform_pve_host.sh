# CubeX PVE LXC (CT) 容器宿主一键编排部署模块 (Strict POSIX sh)
run_platform_pve_host() {
    msg "${CYAN}${BOLD}"
    cat << 'EOF'
   ______      __        _  __
  / ____/_  __/ /_  ___ | |/ /
 / /   / / / / __ \/ _ \|   /
/ /___/ /_/ / /_/ /  __/   |
\____/\__,_/_.___/\___/_/|_|
   PVE LXC 极速原生容器一键部署总线 (POSIX 加固版)
EOF
    msg "${NC}"

    if [ "$(id -u)" -ne 0 ]; then
        msg "${RED}[ERROR] 请使用 root 权限执行 PVE 宿主机部署。${NC}"
        exit 1
    fi
    cubex_preflight_check_deps

    if ! command -v pveversion >/dev/null 2>&1 && [ ! -d /etc/pve ]; then
        msg "${RED}[ERROR] 检测到当前系统非 Proxmox VE 宿主机！${NC}"
        msg "本脚本专为 PVE 物理宿主机设计，用于秒级编排高性能 Alpine LXC 旁路由沙盒。"
        exit 1
    fi

    PVE_VER=$(pveversion 2>/dev/null || echo "Proxmox VE")
    msg "${GREEN}✓ Proxmox VE 环境自检通过: ${PVE_VER}${NC}"

    APP_PORT="${PORT:-${CUBEX_PORT:-2026}}"

    SYS_ARCH=$(uname -m 2>/dev/null || echo "x86_64")
    case "$SYS_ARCH" in
        x86_64|amd64) PVE_ARCH="amd64" ;;
        aarch64|arm64) PVE_ARCH="arm64" ;;
        *) PVE_ARCH="amd64" ;;
    esac

    NEXT_ID=107
    if [ -n "${CUSTOM_VMID:-}" ]; then
        NEXT_ID="$CUSTOM_VMID"
    else
        while pct status "$NEXT_ID" >/dev/null 2>&1 || [ -f "/etc/pve/lxc/${NEXT_ID}.conf" ] || [ -f "/etc/pve/qemu-server/${NEXT_ID}.conf" ]; do
            NEXT_ID=$((NEXT_ID + 1))
        done
    fi

    DEFAULT_STORAGE=$(pvesm status -content rootdir 2>/dev/null | awk 'NR>1 {print $1}' | head -n1 || true)
    if [ -z "$DEFAULT_STORAGE" ]; then
        if pvesm status -storage local-lvm >/dev/null 2>&1; then
            DEFAULT_STORAGE="local-lvm"
        elif pvesm status -storage local-zfs >/dev/null 2>&1; then
            DEFAULT_STORAGE="local-zfs"
        else
            DEFAULT_STORAGE="local"
        fi
    fi

    GW_IP=$(ip route | awk '/^default/ {print $3; exit}' 2>/dev/null || true)
    if [ -z "$GW_IP" ]; then
        GW_IP=$(ip route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="via") {print $(i+1); exit}}' || true)
    fi
    if [ -n "${CUSTOM_GW:-}" ]; then
        GW_IP="$CUSTOM_GW"
    fi

    if [ -n "${CUSTOM_BRIDGE:-}" ]; then
        PVE_BRIDGE="$CUSTOM_BRIDGE"
    else
        PVE_BRIDGE=$(ip route show default 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="dev") {print $(i+1); exit}}' || true)
    fi
    if [ -z "$PVE_BRIDGE" ] || ! ip link show "$PVE_BRIDGE" >/dev/null 2>&1; then
        PVE_BRIDGE="vmbr0"
    fi

    HOST_IP=$(ip -4 addr show "$PVE_BRIDGE" 2>/dev/null | awk '/inet /{print $2}' | cut -d/ -f1 | head -n1 || true)
    if [ -z "$HOST_IP" ]; then
        HOST_IP=$(hostname -I 2>/dev/null | awk '{print $1}' || true)
    fi

    SUBNET_PREFIX=$(printf '%s\n' "$GW_IP" | cut -d'.' -f1-3)
    if [ -z "$SUBNET_PREFIX" ] && [ -n "$HOST_IP" ]; then
        SUBNET_PREFIX=$(printf '%s\n' "$HOST_IP" | cut -d'.' -f1-3)
        GW_IP="${SUBNET_PREFIX}.1"
    fi
    if [ -z "$SUBNET_PREFIX" ]; then
        msg "${RED}❌ 无法自动探查 PVE 局域网段与物理网关！请通过参数手动指定: --gw=<网关IP> --ip=<容器IP/24>${NC}"
        exit 1
    fi

    DEFAULT_CT_IP=""
    if [ -n "${CUSTOM_IP:-}" ]; then
        DEFAULT_CT_IP="$CUSTOM_IP"
    else
        for _cand in 107 207 227 77 88 17 27 37 47 7; do
            CHECK_IP="${SUBNET_PREFIX}.${_cand}"
            if [ "$CHECK_IP" != "$GW_IP" ] && [ "$CHECK_IP" != "$HOST_IP" ]; then
                IP_IN_USE=0
                if ping -c 1 -W 1 "$CHECK_IP" >/dev/null 2>&1; then
                    IP_IN_USE=1
                elif ip neigh show "$CHECK_IP" 2>/dev/null | grep -qiE "REACHABLE|STALE|DELAY|PROBE|PERMANENT"; then
                    IP_IN_USE=1
                elif command -v arping >/dev/null 2>&1 && arping -f -c 1 -w 1 -I "$PVE_BRIDGE" "$CHECK_IP" >/dev/null 2>&1; then
                    IP_IN_USE=1
                fi
                if [ "$IP_IN_USE" -eq 0 ]; then
                    DEFAULT_CT_IP="${CHECK_IP}/24"
                    break
                fi
            fi
        done
        if [ -z "$DEFAULT_CT_IP" ]; then
            DEFAULT_CT_IP="${SUBNET_PREFIX}.107/24"
        fi
    fi

    if [ "${AUTO_CONFIRM:-0}" -eq 0 ]; then
        if [ ! -t 0 ] || [ ! -r /dev/tty ]; then
            AUTO_CONFIRM=1
        fi
    fi

    if [ "${AUTO_CONFIRM:-0}" -eq 0 ]; then
        msg "\n${YELLOW}${BOLD}⚙️ 请配置 CubeX LXC 容器基础参数 (直接回车保持默认):${NC}"
        prompt_read "容器 VMID [默认: $NEXT_ID]: "; CT_ID="$REPLY"
        prompt_read "容器静态 IP (CIDR 格式) [默认: $DEFAULT_CT_IP]: "; CT_IP="$REPLY"
        prompt_read "上级主路由网关 IP [默认: $GW_IP]: "; CT_GW="$REPLY"
        prompt_read "LXC 存储池 [默认: $DEFAULT_STORAGE]: "; CT_STORAGE="$REPLY"
        prompt_read "分配内存 (MB) [推荐 256~512MB, 默认: 256]: "; CT_MEM="$REPLY"
        prompt_read "分配磁盘大小 (GB) [推荐 4GB+, 默认: 4]: "; CT_DISK="$REPLY"
        prompt_read "容器主机名 [默认: cubex-gateway]: "; CT_NAME="$REPLY"

        CT_ID=${CT_ID:-$NEXT_ID}
        CT_IP=${CT_IP:-$DEFAULT_CT_IP}
        CT_GW=${CT_GW:-$GW_IP}
        CT_STORAGE=${CT_STORAGE:-$DEFAULT_STORAGE}
        CT_MEM=${CT_MEM:-256}
        CT_DISK=${CT_DISK:-4}
        CT_NAME=${CT_NAME:-cubex-gateway}
    else
        CT_ID="$NEXT_ID"
        CT_IP="$DEFAULT_CT_IP"
        CT_GW="$GW_IP"
        CT_STORAGE="$DEFAULT_STORAGE"
        CT_MEM=256
        CT_DISK=4
        CT_NAME="cubex-gateway"
        msg "${GREEN}✓ 已启用非交互极速模式，自动匹配参数: VMID=$CT_ID, IP=$CT_IP, GW=$CT_GW, Storage=$CT_STORAGE${NC}"
    fi

    case "$CT_ID" in
        ''|*[!0-9]*) CT_ID="$NEXT_ID" ;;
    esac
    case "$CT_MEM" in
        ''|*[!0-9]*) CT_MEM=256 ;;
    esac
    case "$CT_DISK" in
        ''|*[!0-9]*) CT_DISK=4 ;;
    esac
    if ! printf '%s\n' "$CT_IP" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+/[0-9]+$'; then
        if printf '%s\n' "$CT_IP" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$'; then
            CT_IP="${CT_IP}/24"
        else
            CT_IP="$DEFAULT_CT_IP"
        fi
    fi
    if ! printf '%s\n' "$CT_GW" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$'; then
        CT_GW="$GW_IP"
    fi
    case "$CT_NAME" in
        ''|*[!a-zA-Z0-9_-]*) CT_NAME="cubex-gateway" ;;
    esac

    if ! pvesm status -storage "$CT_STORAGE" -content rootdir >/dev/null 2>&1; then
        msg "${YELLOW}⚠️ 存储池 ${CT_STORAGE} 不支持容器 rootdir，自动修正为可用存储池: ${DEFAULT_STORAGE}${NC}"
        CT_STORAGE="$DEFAULT_STORAGE"
    fi

    if [ -n "$CT_GW" ] && printf '%s\n' "$CT_GW" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$'; then
        DNS_ARG="--nameserver $CT_GW"
    else
        DNS_ARG="--nameserver 223.5.5.5"
    fi

    IS_UPGRADE=0
    if pct status "$CT_ID" >/dev/null 2>&1 || [ -f "/etc/pve/lxc/${CT_ID}.conf" ]; then
        msg "${BLUE}🔍 发现已存在容器 CT ${CT_ID}，正在执行静态磁盘挂载安全探测...${NC}"
        CT_CUR_STATUS=$(pct status "$CT_ID" 2>/dev/null | awk '{print $2}')
        MOUNT_DIR=""
        MOUNT_PATH=""

        CLEANUP_LXC_MOUNT() {
            if [ -n "$MOUNT_DIR" ]; then
                pct unmount "$CT_ID" >/dev/null 2>&1 || true
                MOUNT_DIR=""
            fi
        }
        trap CLEANUP_LXC_MOUNT EXIT INT TERM

        CUBEX_EXISTS=0
        if [ "$CT_CUR_STATUS" = "running" ]; then
            if pct exec "$CT_ID" -- test -f /opt/cubex/bin/cubexd >/dev/null 2>&1 || \
               pct exec "$CT_ID" -- test -f /opt/CubeX/bin/cubexd >/dev/null 2>&1 || \
               pct exec "$CT_ID" -- test -f /opt/cubex/install.manifest.json >/dev/null 2>&1 || \
               pct exec "$CT_ID" -- test -d /opt/cubex/data >/dev/null 2>&1 || \
               pct exec "$CT_ID" -- test -d /opt/CubeX/data >/dev/null 2>&1; then
                CUBEX_EXISTS=1
            fi
        else
            MOUNT_RAW=$(pct mount "$CT_ID" 2>/dev/null || true)
            if [ -n "$MOUNT_RAW" ]; then
                MOUNT_DIR="1"
                MOUNT_PATH=$(printf '%s\n' "$MOUNT_RAW" | grep -oE "/[^[:space:]'\"]+" | head -n1 || true)
                [ -z "$MOUNT_PATH" ] && [ -d "/var/lib/lxc/${CT_ID}/rootfs" ] && MOUNT_PATH="/var/lib/lxc/${CT_ID}/rootfs"
            fi
            if [ -n "$MOUNT_PATH" ] && [ -d "$MOUNT_PATH" ]; then
                if [ -f "$MOUNT_PATH/opt/cubex/bin/cubexd" ] || [ -f "$MOUNT_PATH/opt/CubeX/bin/cubexd" ] || \
                   [ -f "$MOUNT_PATH/opt/cubex/install.manifest.json" ] || \
                   [ -d "$MOUNT_PATH/opt/cubex/data" ] || [ -d "$MOUNT_PATH/opt/CubeX/data" ]; then
                    CUBEX_EXISTS=1
                fi
            fi
            if [ -n "$MOUNT_DIR" ]; then
                pct unmount "$CT_ID" >/dev/null 2>&1 || true
                MOUNT_DIR=""
            fi
        fi
        trap - EXIT INT TERM

        if [ "$CUBEX_EXISTS" -eq 1 ]; then
            msg "${GREEN}💡 检测到容器 CT ${CT_ID} 已运行 CubeX，进入保留用户订阅与规则的平滑升级模式...${NC}"
            IS_UPGRADE=1
            pct start "$CT_ID" >/dev/null 2>&1 || true
        else
            msg "${RED}❌ 检测到容器 CT ${CT_ID} 已存在，但未检测到 CubeX 核心文件或配置目录！${NC}"
            msg "${YELLOW}🛡️ [安全保护] 为防止误删除您的关键业务数据，已阻断自动销毁。${NC}"
            msg "${YELLOW}如确认该容器无用且需完全清空重装，请在 PVE 宿主终端手动执行:${NC}"
            msg "${CYAN}   pct stop ${CT_ID} && pct destroy ${CT_ID} --purge 1${NC}"
            msg "${YELLOW}然后再重新运行本脚本进行全新部署。${NC}"
            exit 1
        fi
    fi

    CT_CLEAN_IP=$(printf '%s\n' "$CT_IP" | cut -d'/' -f1)

    msg "\n${CYAN}🔧 [1/5] 加固 PVE 宿主机网络与内核模块 (加载 tun / xt_TPROXY)...${NC}"
    modprobe tun 2>/dev/null || true
    modprobe xt_TPROXY 2>/dev/null || true
    modprobe xt_socket 2>/dev/null || true
    modprobe xt_mark 2>/dev/null || true
    sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true

    if [ "$IS_UPGRADE" -eq 0 ]; then
        msg "\n${CYAN}📦 [2/5] 探查并匹配 Alpine Linux LXC 模板 (${PVE_ARCH})...${NC}"
        TPL_STORAGE=$(pvesm status -content vztmpl 2>/dev/null | awk 'NR>1 && $3=="active" {print $1}' | head -n1 || true)
        if [ -z "$TPL_STORAGE" ]; then
            TPL_STORAGE=$(pvesm status -content vztmpl 2>/dev/null | awk 'NR>1 {print $1}' | head -n1 || true)
        fi
        TPL_STORAGE="${TPL_STORAGE:-local}"

        TEMPLATE=""
        LOCAL_TEMPLATES=$(pveam list "$TPL_STORAGE" 2>/dev/null | grep -i 'alpine' | grep "${PVE_ARCH}" | awk '{print $1}' | tail -n1 || true)
        if [ -n "$LOCAL_TEMPLATES" ]; then
            TEMPLATE=$(basename "$LOCAL_TEMPLATES")
            msg "${GREEN}✓ 发现本地已缓存的 Alpine 模板 (${TPL_STORAGE}): ${TEMPLATE}${NC}"
        fi

        if [ -z "$TEMPLATE" ]; then
            if [ "${OFFLINE_MODE:-0}" -eq 1 ]; then
                msg "${RED}❌ [离线模式] 本地存储池 ${TPL_STORAGE} 未发现 Alpine ${PVE_ARCH} 模板！${NC}"
                msg "${YELLOW}💡 请先将 alpine-*-default_*_${PVE_ARCH}.tar.xz 放入 /var/lib/vz/template/cache/ 后重试。${NC}"
                exit 1
            fi
            msg "${BLUE}正在更新并检索 Alpine LXC 模板清单 (${PVE_ARCH})...${NC}"
            pkg_run_timeout 15 pveam update >/dev/null 2>&1 || true
            TEMPLATE=$(pveam available -section system 2>/dev/null | grep -i 'alpine' | grep "${PVE_ARCH}" | tail -n1 | awk '{print $2}' || true)
            if [ -z "$TEMPLATE" ]; then
                TEMPLATE="alpine-3.20-default_20240606_${PVE_ARCH}.tar.xz"
            fi
            if ! pveam list "$TPL_STORAGE" 2>/dev/null | grep -q "$TEMPLATE"; then
                msg "${BLUE}正在下载 Alpine 模板到 ${TPL_STORAGE}: ${TEMPLATE}...${NC}"
                if ! pkg_run_timeout 45 pveam download "$TPL_STORAGE" "$TEMPLATE"; then
                    if [ -d /var/lib/vz/template/cache ] && command -v curl >/dev/null 2>&1; then
                        msg "${YELLOW}⚠️ 官方 pveam 源连接缓慢或超时，正在切换国内高校镜像站直下 Alpine 模板...${NC}"
                        _pve_tpl_dest="/var/lib/vz/template/cache/${TEMPLATE}"
                        _pve_tpl_tmp="${_pve_tpl_dest}.dl.$$"
                        for _pve_mirror in \
                            "https://mirrors.tuna.tsinghua.edu.cn/proxmox/images/system/${TEMPLATE}" \
                            "https://mirrors.ustc.edu.cn/proxmox/images/system/${TEMPLATE}"
                        do
                            rm -f "$_pve_tpl_tmp" 2>/dev/null || true
                            if curl -4 --http1.1 -fsSL --connect-timeout 6 -m 60 -o "$_pve_tpl_tmp" "$_pve_mirror" 2>/dev/null && [ -s "$_pve_tpl_tmp" ]; then
                                if tar -tf "$_pve_tpl_tmp" >/dev/null 2>&1; then
                                    mv -f "$_pve_tpl_tmp" "$_pve_tpl_dest"
                                    TPL_STORAGE="local"
                                    msg "${GREEN}✓ 国内镜像下载并校验 Alpine 模板成功: ${_pve_mirror}${NC}"
                                    break
                                fi
                            fi
                        done
                        rm -f "$_pve_tpl_tmp" 2>/dev/null || true
                    fi
                fi
                if ! pveam list "$TPL_STORAGE" 2>/dev/null | grep -q "$TEMPLATE"; then
                    msg "${RED}❌ [模板下载失败] pveam 及国内镜像均未能获取 ${TEMPLATE}！${NC}"
                    msg "${YELLOW}💡 纯国内无代理/离线排查建议:${NC}"
                    msg "   1. 检查宿主机 DNS、时间同步 (chronyc/date) 或执行 'pveam update && pveam available | grep alpine'；"
                    msg "   2. 离线导入: 将 alpine-3.20-default_*_${PVE_ARCH}.tar.xz 上传至 /var/lib/vz/template/cache/ 后重跑本脚本。"
                    exit 1
                fi
            fi
        fi

        msg "\n${CYAN}🚀 [3/5] 正在创建 CubeX LXC 原生容器 (CT $CT_ID)...${NC}"
        pct create "$CT_ID" "${TPL_STORAGE}:vztmpl/$TEMPLATE" \
            --ostype alpine \
            --hostname "$CT_NAME" \
            --cores 2 \
            --memory "$CT_MEM" \
            --swap 256 \
            --rootfs "${CT_STORAGE}:${CT_DISK}" \
            --net0 "name=eth0,bridge=${PVE_BRIDGE},ip=${CT_IP},gw=${CT_GW},type=veth,firewall=0" \
            $DNS_ARG \
            --features nesting=1,keyctl=1 \
            --unprivileged 0 \
            --onboot 1 \
            --start 0

        msg "${CYAN}🔧 [4/5] 注入宿主内核 TUN 设备直通与 cgroup 白名单...${NC}"
        CONF_FILE="/etc/pve/lxc/${CT_ID}.conf"
        sed -i 's/firewall=1/firewall=0/g' "$CONF_FILE" 2>/dev/null || true
        pve-firewall restart 2>/dev/null || true

        if [ -f /sys/fs/cgroup/cgroup.controllers ]; then
            LXC_CGROUP_TUN="lxc.cgroup2.devices.allow: c 10:200 rwm"
        else
            LXC_CGROUP_TUN="lxc.cgroup.devices.allow: c 10:200 rwm"
        fi
        cat << EOF >> "$CONF_FILE"

# === CubeX Native TUN & Acceleration Direct Pass ===
${LXC_CGROUP_TUN}
lxc.mount.entry: /dev/net/tun dev/net/tun none bind,create=file
EOF

        pct start "$CT_ID"

        msg "   -> ${BLUE}等待容器网卡与链路协商就绪...${NC}"
        for _pve_i in 1 2 3 4 5 6 7 8; do
            if pct exec "$CT_ID" -- ping -c 1 -W 1 "$CT_GW" >/dev/null 2>&1; then
                break
            fi
            sleep 1
        done

        msg "\n${CYAN}🔄 [5/5] 容器内部全自动初始化（首次部署约需 30~60 秒，请耐心等待）...${NC}"
        msg "   -> ${BOLD}[5.1/5.4] 正在配置容器 DNS 与国内极速镜像源...${NC}"
        pct exec "$CT_ID" -- sh -s "$CT_GW" << 'EOF'
set -e
CT_GW="$1"
if [ -n "$CT_GW" ]; then
    echo "nameserver $CT_GW" > /etc/resolv.conf
fi
echo "nameserver 223.5.5.5" >> /etc/resolv.conf
echo "nameserver 119.29.29.29" >> /etc/resolv.conf
echo "nameserver 114.114.114.114" >> /etc/resolv.conf

ALPINE_VER=$(cat /etc/alpine-release 2>/dev/null | cut -d. -f1,2)
if [ -n "$ALPINE_VER" ]; then
    BRANCH="v${ALPINE_VER}"
else
    BRANCH="latest-stable"
fi
cat << REPO > /etc/apk/repositories
http://mirrors.aliyun.com/alpine/${BRANCH}/main
http://mirrors.aliyun.com/alpine/${BRANCH}/community
REPO
EOF

        msg "   -> ${BOLD}[5.2/5.4] 正在安装底层网络与系统依赖 (iptables / iproute2 / curl / ca-certificates)...${NC}"
        pct exec "$CT_ID" -- sh -s "${OFFLINE_MODE:-0}" << 'EOF'
set -e
_PVE_OFFLINE="${1:-0}"
ALPINE_VER=$(cat /etc/alpine-release 2>/dev/null | cut -d. -f1,2)
BRANCH="v${ALPINE_VER:-latest-stable}"
MIRRORS="mirrors.aliyun.com mirrors.ustc.edu.cn mirrors.tuna.tsinghua.edu.cn mirrors.cloud.tencent.com dl-cdn.alpinelinux.org"

INSTALLED=0
if [ "$_PVE_OFFLINE" -ne 1 ]; then
    for M in $MIRRORS; do
        cat << REPO > /etc/apk/repositories
http://${M}/alpine/${BRANCH}/main
http://${M}/alpine/${BRANCH}/community
REPO
        if (command -v timeout >/dev/null 2>&1 && { timeout 10 apk update --quiet 2>/dev/null || timeout -t 10 apk update --quiet 2>/dev/null; }) || (! command -v timeout >/dev/null 2>&1 && apk update --quiet 2>/dev/null); then
            break
        fi
        sleep 1
    done

    for attempt in 1 2; do
        if (command -v timeout >/dev/null 2>&1 && { timeout 25 apk add --no-cache curl ca-certificates iptables ip6tables nftables iproute2 tzdata unzip 2>/dev/null || timeout -t 25 apk add --no-cache curl ca-certificates iptables ip6tables nftables iproute2 tzdata unzip 2>/dev/null; }) || (! command -v timeout >/dev/null 2>&1 && apk add --no-cache curl ca-certificates iptables ip6tables nftables iproute2 tzdata unzip 2>/dev/null); then
            INSTALLED=1
            break
        fi
        echo "正在重试依赖安装 ($attempt/2)..."
        sleep 1
    done
fi

if [ "$INSTALLED" -ne 1 ]; then
    if [ "$_PVE_OFFLINE" -eq 1 ] && { command -v wget >/dev/null 2>&1 || command -v curl >/dev/null 2>&1; }; then
        echo "⚠️ [离线模式] 容器无外网，跳过在线 apk 依赖安装（保留 BusyBox wget），后续连网后请执行: apk add curl iptables nftables iproute2"
    elif ! command -v iptables >/dev/null 2>&1 || { ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; }; then
        echo "❌ [依赖安装失败] 容器内 apk add 失败且关键依赖 (iptables / curl) 缺失！"
        cat /etc/resolv.conf 2>/dev/null || true
        exit 1
    fi
fi

sed -i 's|http://|https://|g' /etc/apk/repositories 2>/dev/null || true
if [ -L /opt/cubex ]; then
    rm -f /opt/cubex 2>/dev/null || true
fi
mkdir -p /opt/cubex/bin /opt/cubex/data /opt/cubex/etc/rules
[ -e /opt/CubeX ] || ln -s /opt/cubex /opt/CubeX 2>/dev/null || true
EOF

        msg "   -> ${BOLD}[5.3/5.4] 正在配置 OpenRC 系统级守护进程 (含自适应 GOMEMLIMIT 防爆保护)...${NC}"
        if [ "$CT_MEM" -le 300 ]; then
            _PVE_GOMEM="64MiB"
            _PVE_GOGC="50"
        elif [ "$CT_MEM" -le 600 ]; then
            _PVE_GOMEM="120MiB"
            _PVE_GOGC="50"
        elif [ "$CT_MEM" -le 1500 ]; then
            _PVE_GOMEM="256MiB"
            _PVE_GOGC="80"
        elif [ "$CT_MEM" -le 3000 ]; then
            _PVE_GOMEM="512MiB"
            _PVE_GOGC="100"
        else
            _PVE_GOMEM="1024MiB"
            _PVE_GOGC="100"
        fi
        pct exec "$CT_ID" -- sh -s "$APP_PORT" "$_PVE_GOMEM" "$_PVE_GOGC" << 'EOF'
set -e
_P="$1"
_GM="${2:-64MiB}"
_GC="${3:-50}"
cat << INIT > /etc/init.d/cubexd
#!/sbin/openrc-run
name="cubexd"
description="CubeX System Control Plane Daemon"
command="/opt/cubex/bin/cubexd"
command_args="-dir /opt/cubex -listen :${_P}"
directory="/opt/cubex"
supervisor="supervise-daemon"
respawn_delay=2
respawn_max=0
output_log="/var/log/cubexd.log"
error_log="/var/log/cubexd.err"

export CUBEX_STORAGE_MODE="single_store"
export CUBEX_STORE_DIR="/opt/cubex/store"
export GOMEMLIMIT="${_GM}"
export GOGC="${_GC}"
export GODEBUG="madvdontneed=1"
export TZ="Asia/Shanghai"

depend() {
    need net
    after firewall
}

start_pre() {
    rm -f /opt/cubex/etc/cubex-tmp-* /opt/CubeX/etc/cubex-tmp-* /opt/cubex/data/cubex-tmp-* /opt/cubex/store/data/cubex-tmp-* 2>/dev/null || true
    local _buf_dir="/dev/shm"
    [ -d "$_buf_dir" ] && [ -w "$_buf_dir" ] || _buf_dir="/tmp"
    local _lf _sz _tmp
    for _lf in /var/log/cubexd.log /var/log/cubexd.err; do
        [ -f "$_lf" ] || continue
        _sz=$(wc -c < "$_lf" 2>/dev/null || echo 0)
        case "$_sz" in ''|*[!0-9]*) _sz=0 ;; esac
        if [ "$_sz" -gt 10485760 ]; then
            _tmp="${_buf_dir}/cubex_log_trim_$$"
            if tail -c 1048576 "$_lf" > "$_tmp" 2>/dev/null && cat "$_tmp" > "$_lf" 2>/dev/null; then
                :
            else
                : > "$_lf" 2>/dev/null || true
            fi
            rm -f "$_tmp" 2>/dev/null || true
        fi
    done
    return 0
}
INIT

if [ -d /etc/logrotate.d ]; then
    cat << 'LR_EOF' > /etc/logrotate.d/cubexd
/var/log/cubexd.log /var/log/cubexd.err {
    maxsize 10M
    rotate 2
    missingok
    notifempty
    compress
    copytruncate
}
LR_EOF
fi

chmod 755 /etc/init.d/cubexd
if ! head -n 1 /etc/init.d/cubexd | grep -q "openrc-run"; then
    sed -i '1s|^|#!/sbin/openrc-run\n|' /etc/init.d/cubexd || true
fi
rc-update add cubexd default >/dev/null 2>&1
EOF
    else
        msg "\n${CYAN}🔄 [3/5] 原地升级容器内二进制与规则集 (统一小写 /opt/cubex 并无损兼容迁移历史 /opt/CubeX)...${NC}"
        pct exec "$CT_ID" -- sh -s << 'MIGRATE_EOF'
if [ -L /opt/cubex ]; then
    rm -f /opt/cubex 2>/dev/null || true
fi
mkdir -p /opt/cubex/bin /opt/cubex/data /opt/cubex/etc/rules
if [ -d /opt/CubeX ] && [ ! -L /opt/CubeX ]; then
    for sub in data etc; do
        if [ -d "/opt/CubeX/$sub" ]; then
            (cd "/opt/CubeX/$sub" && find . -type d 2>/dev/null) | while IFS= read -r _d; do
                [ "$_d" = "." ] && continue
                mkdir -p "/opt/cubex/$sub/${_d#./}" 2>/dev/null || true
            done
            (cd "/opt/CubeX/$sub" && find . \( -type f -o -type l \) 2>/dev/null) | while IFS= read -r _f; do
                _rel="${_f#./}"
                [ -n "$_rel" ] || continue
                if [ ! -e "/opt/cubex/$sub/$_rel" ]; then
                    mkdir -p "$(dirname "/opt/cubex/$sub/$_rel")" 2>/dev/null || true
                    cp -p "/opt/CubeX/$sub/$_rel" "/opt/cubex/$sub/$_rel" 2>/dev/null || cp "/opt/CubeX/$sub/$_rel" "/opt/cubex/$sub/$_rel" 2>/dev/null || true
                fi
            done
        fi
    done
    if [ -d /opt/CubeX/rules ]; then
        cp -rn /opt/CubeX/rules/. /opt/cubex/etc/rules/ 2>/dev/null || cp -r /opt/CubeX/rules/. /opt/cubex/etc/rules/ 2>/dev/null || true
    fi
    [ -f /opt/CubeX/install.manifest.json ] && [ ! -f /opt/cubex/install.manifest.json ] && cp -f /opt/CubeX/install.manifest.json /opt/cubex/install.manifest.json 2>/dev/null || true
    mv /opt/CubeX "/opt/CubeX.migrated.$(date +%s)" 2>/dev/null || true
fi
[ -e /opt/CubeX ] || ln -s /opt/cubex /opt/CubeX 2>/dev/null || true
if [ -f /etc/init.d/cubexd ] && grep -q "/opt/CubeX" /etc/init.d/cubexd 2>/dev/null; then
    sed -i 's|/opt/CubeX/|/opt/cubex/|g; s|directory="/opt/CubeX"|directory="/opt/cubex"|g' /etc/init.d/cubexd 2>/dev/null || true
fi
rm -f /opt/cubex/etc/cubex-tmp-* /opt/CubeX/etc/cubex-tmp-* /opt/cubex/data/cubex-tmp-* /opt/cubex/store/data/cubex-tmp-* 2>/dev/null || true
if [ -f /etc/init.d/cubexd ] && ! grep -q "start_pre()" /etc/init.d/cubexd 2>/dev/null; then
    cat << 'GUARD_EOF' >> /etc/init.d/cubexd

start_pre() {
    rm -f /opt/cubex/etc/cubex-tmp-* /opt/CubeX/etc/cubex-tmp-* /opt/cubex/data/cubex-tmp-* /opt/cubex/store/data/cubex-tmp-* 2>/dev/null || true
    local _buf_dir="/dev/shm"
    [ -d "$_buf_dir" ] && [ -w "$_buf_dir" ] || _buf_dir="/tmp"
    local _lf _sz _tmp
    for _lf in /var/log/cubexd.log /var/log/cubexd.err; do
        [ -f "$_lf" ] || continue
        _sz=$(wc -c < "$_lf" 2>/dev/null || echo 0)
        case "$_sz" in ''|*[!0-9]*) _sz=0 ;; esac
        if [ "$_sz" -gt 10485760 ]; then
            _tmp="${_buf_dir}/cubex_log_trim_$$"
            if tail -c 1048576 "$_lf" > "$_tmp" 2>/dev/null && cat "$_tmp" > "$_lf" 2>/dev/null; then
                :
            else
                : > "$_lf" 2>/dev/null || true
            fi
            rm -f "$_tmp" 2>/dev/null || true
        fi
    done
    return 0
}
GUARD_EOF
fi
if [ -d /etc/logrotate.d ] && [ ! -f /etc/logrotate.d/cubexd ]; then
    cat << 'LR_EOF' > /etc/logrotate.d/cubexd
/var/log/cubexd.log /var/log/cubexd.err {
    maxsize 10M
    rotate 2
    missingok
    notifempty
    compress
    copytruncate
}
LR_EOF
fi
if [ -f /etc/init.d/cubex ]; then
    rc-service cubex stop >/dev/null 2>&1 || true
    rc-update del cubex default >/dev/null 2>&1 || true
    rm -f /etc/init.d/cubex 2>/dev/null || true
fi
if { [ -d /opt/cubex/data ] && [ ! -L /opt/cubex/data ]; } || { [ -d /opt/cubex/etc ] && [ ! -L /opt/cubex/etc ]; }; then
    _snap="/opt/cubex/store/migrations/pre-v10-$(date -u +%Y%m%d-%H%M%S 2>/dev/null || echo backup)"
    mkdir -p "$_snap" /opt/cubex/store/data /opt/cubex/store/etc/rules 2>/dev/null || true
    for _sub in data etc; do
        if [ -d "/opt/cubex/$_sub" ] && [ ! -L "/opt/cubex/$_sub" ]; then
            cp -rn "/opt/cubex/$_sub/." "$_snap/$_sub/" 2>/dev/null || cp -r "/opt/cubex/$_sub/." "$_snap/$_sub/" 2>/dev/null || true
            cp -rn "/opt/cubex/$_sub/." "/opt/cubex/store/$_sub/" 2>/dev/null || cp -r "/opt/cubex/$_sub/." "/opt/cubex/store/$_sub/" 2>/dev/null || true
        fi
    done
    [ -f /opt/cubex/install.manifest.json ] && [ ! -L /opt/cubex/install.manifest.json ] && cp -p /opt/cubex/install.manifest.json "$_snap/install.manifest.json" 2>/dev/null || true
fi
MIGRATE_EOF
    fi

    msg "   -> ${BOLD}[5.4/5.4] 正在拉取并释放 CubeX ${CUSTOM_VER:-latest} 双核完整发布包 (${PVE_ARCH})...${NC}"
    CHOSEN_ZIP=""
    if [ -n "${CUSTOM_PKG:-}" ]; then
        if [ ! -f "$CUSTOM_PKG" ] || [ ! -r "$CUSTOM_PKG" ] || ! zip_is_valid "$CUSTOM_PKG"; then
            msg "${RED}❌ 指定的离线发布包不存在、不可读或 CRC 校验损坏: ${CUSTOM_PKG}${NC}" >&2
            exit 1
        fi
        CHOSEN_ZIP="$CUSTOM_PKG"
    else
        _pve_sd="${CURRENT_SCRIPT_DIR:-.}"
        if [ -n "${CUSTOM_VER:-}" ]; then
            LOCAL_PKG=$(cubex_pick_latest_file \
                "${_pve_sd}/../dist/release/CubeX-${CUSTOM_VER}"*"-linux-${PVE_ARCH}.zip" \
                "dist/release/CubeX-${CUSTOM_VER}"*"-linux-${PVE_ARCH}.zip" \
                "/tmp/CubeX-${CUSTOM_VER}"*"-linux-${PVE_ARCH}.zip" \
                "/root/CubeX-${CUSTOM_VER}"*"-linux-${PVE_ARCH}.zip")
        else
            LOCAL_PKG=$(cubex_pick_latest_file \
                "${_pve_sd}/../dist/release/CubeX-"*"-linux-${PVE_ARCH}.zip" \
                "dist/release/CubeX-"*"-linux-${PVE_ARCH}.zip" \
                "/tmp/CubeX-"*"-linux-${PVE_ARCH}.zip" \
                "/root/CubeX-"*"-linux-${PVE_ARCH}.zip")
        fi
        if [ -n "$LOCAL_PKG" ] && [ -s "$LOCAL_PKG" ]; then
            if zip_is_valid "$LOCAL_PKG"; then
                CHOSEN_ZIP="$LOCAL_PKG"
            else
                msg "${YELLOW}⚠️ 本地缓存包损坏或格式异常，已拦截拒绝使用: ${LOCAL_PKG}${NC}"
            fi
        fi
    fi

    if [ -z "$CHOSEN_ZIP" ] && [ "${OFFLINE_MODE:-0}" -ne 1 ]; then
        msg "${BLUE}🌐 正在由 PVE 宿主机拉取完整发布包 (${PVE_ARCH} 双内核 + 105套规则集 + 控制面)...${NC}"
        cubex_resolve_latest_tag "${CUSTOM_VER:-}"
        ZIP_NAME="CubeX-${REL_TAG}-linux-${PVE_ARCH}.zip"
        TMP_ZIP="/tmp/${ZIP_NAME}"
        rm -f "$TMP_ZIP"
        if cubex_download_with_mirrors "https://github.com/zyeyefyass/CubeX/releases/download/${REL_TAG}/${ZIP_NAME}" "$TMP_ZIP" "zip_is_valid" "1200" "1"; then
            CHOSEN_ZIP="$TMP_ZIP"
        fi
    fi

    UNPACKED_OK=0
    if [ -n "$CHOSEN_ZIP" ] && [ -s "$CHOSEN_ZIP" ]; then
        msg "${GREEN}✓ 宿主机完整发布包就绪 (${CHOSEN_ZIP})，执行宿主规范化解压与推入...${NC}"
        UNPACK_TMP="/tmp/cubex_unpack_$$"
        rm -rf "$UNPACK_TMP" && mkdir -p "$UNPACK_TMP"
        UNPACKED=0
        if command -v python3 >/dev/null 2>&1; then
            if python3 -c '
import sys, zipfile, os
zpath, outdir = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(zpath, "r") as z:
    for m in z.infolist():
        clean_name = m.filename.replace(chr(92), "/").strip("/")
        if not clean_name: continue
        target = os.path.join(outdir, clean_name)
        if m.is_dir() or clean_name.endswith("/"):
            os.makedirs(target, exist_ok=True)
        else:
            os.makedirs(os.path.dirname(target), exist_ok=True)
            with z.open(m) as src, open(target, "wb") as dst:
                dst.write(src.read())
            if m.external_attr > 0:
                os.chmod(target, (m.external_attr >> 16) & 0o777)
' "$CHOSEN_ZIP" "$UNPACK_TMP" 2>/dev/null; then
                UNPACKED=1
            fi
        fi
        if [ "$UNPACKED" -eq 0 ] && command -v unzip >/dev/null 2>&1; then
            if unzip -q -o "$CHOSEN_ZIP" -d "$UNPACK_TMP/"; then
                UNPACKED=1
            fi
        fi

        UNPACK_ROOT="$UNPACK_TMP"
        if [ "$UNPACKED" -eq 1 ] && [ ! -d "$UNPACK_ROOT/bin" ]; then
            for _pve_sub in "$UNPACK_TMP"/*; do
                if [ -d "$_pve_sub/bin" ]; then
                    UNPACK_ROOT="$_pve_sub"
                    break
                fi
            done
        fi

        if [ "$UNPACKED" -eq 1 ] && [ -d "$UNPACK_ROOT/bin" ]; then
            msg "   -> ${BLUE}正在推送双核引擎、控制面、105套规则集与 Geodata 至容器内部...${NC}"
            pct exec "$CT_ID" -- rc-service cubexd stop >/dev/null 2>&1 || true
            pct exec "$CT_ID" -- sh -c 'pkill -x cubexd 2>/dev/null || killall cubexd 2>/dev/null || true; pkill -x mihomo 2>/dev/null || killall mihomo 2>/dev/null || true; pkill -x sing-box 2>/dev/null || killall sing-box 2>/dev/null || true' >/dev/null 2>&1 || true
            pct exec "$CT_ID" -- mkdir -p /opt/cubex/bin /opt/cubex/etc/rules /opt/cubex/data /usr/local/bin
            [ -f "$UNPACK_ROOT/bin/cubexd" ] && pct push "$CT_ID" "$UNPACK_ROOT/bin/cubexd" /opt/cubex/bin/cubexd -perms 755
            [ -f "$UNPACK_ROOT/bin/cubex" ] && pct push "$CT_ID" "$UNPACK_ROOT/bin/cubex" /opt/cubex/bin/cubex -perms 755
            [ -f "$UNPACK_ROOT/bin/sing-box" ] && pct push "$CT_ID" "$UNPACK_ROOT/bin/sing-box" /opt/cubex/bin/sing-box -perms 755
            [ -f "$UNPACK_ROOT/bin/mihomo" ] && pct push "$CT_ID" "$UNPACK_ROOT/bin/mihomo" /opt/cubex/bin/mihomo -perms 755
            if [ -d "$UNPACK_ROOT/etc/rules" ]; then
                tar -C "$UNPACK_ROOT/etc/rules" -cf - . | pct exec "$CT_ID" -- tar -xf - -C /opt/cubex/etc/rules/ 2>/dev/null || true
            elif [ -d "$UNPACK_ROOT/rules" ]; then
                tar -C "$UNPACK_ROOT/rules" -cf - . | pct exec "$CT_ID" -- tar -xf - -C /opt/cubex/etc/rules/ 2>/dev/null || true
            fi
            [ -f "$UNPACK_ROOT/etc/GeoIP.dat" ] && pct push "$CT_ID" "$UNPACK_ROOT/etc/GeoIP.dat" /opt/cubex/etc/GeoIP.dat -perms 644
            [ -f "$UNPACK_ROOT/etc/geosite.dat" ] && pct push "$CT_ID" "$UNPACK_ROOT/etc/geosite.dat" /opt/cubex/etc/geosite.dat -perms 644
            [ -f "$UNPACK_ROOT/meta.json" ] && pct push "$CT_ID" "$UNPACK_ROOT/meta.json" /opt/cubex/meta.json -perms 644
            if [ -f "$UNPACK_ROOT/data/config.ir.json" ]; then
                if ! pct exec "$CT_ID" -- test -s /opt/cubex/data/config.ir.json >/dev/null 2>&1; then
                    pct push "$CT_ID" "$UNPACK_ROOT/data/config.ir.json" /opt/cubex/data/config.ir.json -perms 644
                fi
            fi
            pct exec "$CT_ID" -- sh -c 'ln -sf /opt/cubex/bin/cubex /usr/local/bin/cubex 2>/dev/null || true; [ -e /opt/CubeX ] || ln -s /opt/cubex /opt/CubeX 2>/dev/null || true'
            rm -rf "$UNPACK_TMP"
            UNPACKED_OK=1
            msg "${GREEN}✓ 发布包直推完成 (免容器内部网络，零依赖解压)！${NC}"
        fi
    fi

    if [ "$UNPACKED_OK" -eq 0 ] && [ "${OFFLINE_MODE:-0}" -ne 1 ]; then
        msg "${RED}❌ 完整离线包 (CubeX-${REL_TAG:-latest}-linux-${PVE_ARCH}.zip) 全部镜像源拉取失败！（已中止写入，未损坏现有容器）${NC}"
        msg "${YELLOW}👉 国内无代理环境离线部署指引:${NC}"
        msg "   1. 从 GitHub Releases（或国内镜像）下载完整发布包: ${BOLD}CubeX-${REL_TAG:-latest}-linux-${PVE_ARCH}.zip${NC}"
        msg "   2. 将其上传放置到 PVE 宿主机 ${BOLD}/tmp/${NC} 或 ${BOLD}/root/${NC} 目录"
        msg "   3. 重新执行离线安装: ${CYAN}sh install.sh --platform=pve --pkg=/tmp/CubeX-${REL_TAG:-latest}-linux-${PVE_ARCH}.zip --offline${NC}"
        exit 1
    fi

    if [ "$UNPACKED_OK" -eq 0 ]; then
        if [ -f "dist/cubexd-linux-${PVE_ARCH}" ]; then
            msg "${BLUE}注入本地最新构建的控制面: dist/cubexd-linux-${PVE_ARCH}...${NC}"
            pct push "$CT_ID" "dist/cubexd-linux-${PVE_ARCH}" /opt/cubex/bin/cubexd -perms 755
        elif [ -f "/opt/cubex/bin/cubexd" ]; then
            pct push "$CT_ID" /opt/cubex/bin/cubexd /opt/cubex/bin/cubexd -perms 755
        fi
    fi

    pct exec "$CT_ID" -- sh -s << 'EOF'
if [ ! -f /opt/cubex/bin/cubexd ] || [ ! -s /opt/cubex/bin/cubexd ]; then
    echo "❌ 致命错误: 未能获取到有效的 cubexd 控制面二进制文件，请检查网络后重试！"
    exit 1
fi
if [ ! -f /opt/cubex/bin/sing-box ] && [ ! -f /opt/cubex/bin/mihomo ]; then
    echo "❌ 致命错误: 双引擎核心文件 (sing-box / mihomo) 均缺失！"
    echo "👉 严重警告: 控制面在没有代理内核的情况下无法转发任何网络流量！请确保网络正常或放置发布包至宿主机 /tmp/ 后重试！"
    exit 1
elif [ ! -f /opt/cubex/bin/sing-box ] || [ ! -f /opt/cubex/bin/mihomo ]; then
    echo "⚠️ 警告: 容器内仅检测到单一代理内核 (mihomo=$([ -f /opt/cubex/bin/mihomo ] && echo OK || echo MISSING), sing-box=$([ -f /opt/cubex/bin/sing-box ] && echo OK || echo MISSING))，双核热切换将受限！"
fi
[ -e /opt/CubeX ] || ln -s /opt/cubex /opt/CubeX 2>/dev/null || true
EOF

    if [ -n "${CUSTOM_VER:-}" ] && [ -z "${REL_TAG:-}" ]; then
        REL_TAG="$CUSTOM_VER"
    fi
    # 在容器内落盘 /opt/cubex/store/install.manifest.json（并软链 /opt/cubex/install.manifest.json）与 /opt/cubex/uninstall.sh
    pct exec "$CT_ID" -- sh -s "${REL_TAG:-${CUBEX_DEFAULT_TAG}}" "${APP_PORT}" << 'EOF'
_PVE_VER="$1"
_PVE_PORT="$2"
_PVE_NOW=$(date -u +"%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || echo "unknown")
_PVE_INST="$_PVE_NOW"
for _mf_cand in /opt/cubex/store/install.manifest.json /opt/cubex/install.manifest.json; do
    if [ -f "$_mf_cand" ]; then
        _OLD_INST=$(sed -n 's/.*"installed_at"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_mf_cand" 2>/dev/null | head -n 1 || true)
        if [ -n "$_OLD_INST" ]; then
            _PVE_INST="$_OLD_INST"
            break
        fi
    fi
done
mkdir -p /opt/cubex/store/data /opt/cubex/store/etc/rules
for _sub in data etc; do
    if [ -d "/opt/cubex/$_sub" ] && [ ! -L "/opt/cubex/$_sub" ]; then
        cp -rn "/opt/cubex/$_sub/." "/opt/cubex/store/$_sub/" 2>/dev/null || cp -r "/opt/cubex/$_sub/." "/opt/cubex/store/$_sub/" 2>/dev/null || true
        rm -rf "/opt/cubex/$_sub" 2>/dev/null || true
    fi
    [ -e "/opt/cubex/$_sub" ] || ln -s "store/$_sub" "/opt/cubex/$_sub" 2>/dev/null || true
done
cat << MEOF > /opt/cubex/store/install.manifest.json.tmp
{
  "schema_version": "10.0",
  "version": "${_PVE_VER}",
  "platform_id": "pve_lxc",
  "deploy_method": "lxc",
  "install_dir": "/opt/cubex",
  "storage_mode": "single_store",
  "store_dir": "/opt/cubex/store",
  "data_dir": "/opt/cubex/store/data",
  "etc_dir": "/opt/cubex/store/etc",
  "listen_port": ${_PVE_PORT},
  "network_mode": "lxc",
  "installed_at": "${_PVE_INST}",
  "updated_at": "${_PVE_NOW}"
}
MEOF
chmod 644 /opt/cubex/store/install.manifest.json.tmp 2>/dev/null || true
mv -f /opt/cubex/store/install.manifest.json.tmp /opt/cubex/store/install.manifest.json
rm -f /opt/cubex/install.manifest.json 2>/dev/null || true
ln -sf store/install.manifest.json /opt/cubex/install.manifest.json 2>/dev/null || true

cat << 'UEOF' > /opt/cubex/uninstall.sh
#!/bin/sh
set -e
PURGE_DATA=0
for _ua in "$@"; do
    case "$_ua" in
        --purge) PURGE_DATA=1 ;;
        -h|--help)
            printf '%s\n' "Usage: sh /opt/cubex/uninstall.sh [--purge]"
            exit 0
            ;;
    esac
done
[ "$(id -u)" -eq 0 ] || { printf '%s\n' "Error: uninstall.sh must be run as root." >&2; exit 1; }
INSTALL_DIR="/opt/cubex"
for _mc in /opt/cubex/store/install.manifest.json /opt/cubex/install.manifest.json; do
    if [ -f "$_mc" ]; then
        _m_idir=$(sed -n 's/.*"install_dir"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$_mc" 2>/dev/null | head -n 1 || true)
        [ -n "$_m_idir" ] && [ "$_m_idir" != "/" ] && [ -d "$_m_idir" ] && INSTALL_DIR="$_m_idir" && break
    fi
done
rc-service cubexd stop >/dev/null 2>&1 || rc-service cubex stop >/dev/null 2>&1 || true
rc-update del cubexd default >/dev/null 2>&1 || rc-update del cubex default >/dev/null 2>&1 || true
pkill -x cubexd >/dev/null 2>&1 || killall cubexd >/dev/null 2>&1 || true
pkill -x mihomo >/dev/null 2>&1 || killall mihomo >/dev/null 2>&1 || true
pkill -x sing-box >/dev/null 2>&1 || killall sing-box >/dev/null 2>&1 || true
rm -f /etc/init.d/cubexd /etc/init.d/cubex /usr/local/bin/cubex /usr/bin/cubex /etc/sysctl.d/99-cubex.conf 2>/dev/null || true
if command -v nft >/dev/null 2>&1; then
    nft delete table inet cubex >/dev/null 2>&1 || true
    nft delete table inet cubex_symbiotic >/dev/null 2>&1 || true
fi
if command -v ip >/dev/null 2>&1; then
    while ip rule del table 2022 >/dev/null 2>&1; do :; done
    for _u_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        while ip rule del iif "$_u_tdev" >/dev/null 2>&1; do :; done
    done
    for _u_pref in $(ip rule show 2>/dev/null | awk -F: '/suppress_prefixlength 0|from all nop/ {gsub(/^[[:space:]]+/,"",$1); if ($1+0 >= 9000 && $1+0 <= 9020) print $1}'); do
        ip rule del pref "$_u_pref" >/dev/null 2>&1 || true
    done
    while ip -6 rule del table 2022 >/dev/null 2>&1; do :; done
    for _u_pref6 in $(ip -6 rule show 2>/dev/null | awk -F: '/suppress_prefixlength 0|from all nop/ {gsub(/^[[:space:]]+/,"",$1); if ($1+0 >= 9000 && $1+0 <= 9020) print $1}'); do
        ip -6 rule del pref "$_u_pref6" >/dev/null 2>&1 || true
    done
    ip route flush table 2022 >/dev/null 2>&1 || true
    ip -6 route flush table 2022 >/dev/null 2>&1 || true
    for _u_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        for _u_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
            ip route del "$_u_cidr" dev "$_u_tdev" >/dev/null 2>&1 || true
        done
        ip -6 route del fc00::/18 dev "$_u_tdev" >/dev/null 2>&1 || true
        ip link del "$_u_tdev" >/dev/null 2>&1 || true
    done
    for _u_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        ip route del "$_u_cidr" >/dev/null 2>&1 || true
    done
    ip -6 route del fc00::/18 >/dev/null 2>&1 || true
fi
if command -v conntrack >/dev/null 2>&1; then
    for _u_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        conntrack -D -d "$_u_ct" >/dev/null 2>&1 || true
        conntrack -D -s "$_u_ct" >/dev/null 2>&1 || true
    done
fi
if command -v iptables >/dev/null 2>&1; then
    while iptables -t nat -C POSTROUTING -j MASQUERADE >/dev/null 2>&1; do
        iptables -t nat -D POSTROUTING -j MASQUERADE >/dev/null 2>&1 || break
    done
    iptables -t nat -D OUTPUT -p udp --dport 53 -j CUBEX_DNS >/dev/null 2>&1 || true
    iptables -t nat -F CUBEX_DNS >/dev/null 2>&1 || true
    iptables -t nat -X CUBEX_DNS >/dev/null 2>&1 || true
fi
if [ -f /etc/resolv.conf ] && [ ! -L /etc/resolv.conf ]; then
    _u_ns=$(awk '/^[[:space:]]*nameserver[[:space:]]+/ {print $2}' /etc/resolv.conf 2>/dev/null || true)
    _u_ext=$(printf '%s\n' "$_u_ns" | grep -Ev '^(127\.0\.0\.1|::1)?$' || true)
    if [ -n "$_u_ns" ] && [ -z "$_u_ext" ]; then
        _u_gw=$(ip route show default 2>/dev/null | awk '/default/ {print $3; exit}' || true)
        {
            [ -n "$_u_gw" ] && printf 'nameserver %s\n' "$_u_gw"
            printf 'nameserver 223.5.5.5\nnameserver 119.29.29.29\n'
        } > /etc/resolv.conf 2>/dev/null || true
    fi
fi
rm -rf "${INSTALL_DIR}/bin" 2>/dev/null || true
rm -f "${INSTALL_DIR}/meta.json" "${INSTALL_DIR}/install.manifest.json" "${INSTALL_DIR}/store/install.manifest.json" "${INSTALL_DIR}/uninstall.sh" 2>/dev/null || true
if [ "$PURGE_DATA" -eq 1 ]; then
    rm -rf "${INSTALL_DIR}/store" "${INSTALL_DIR}/data" "${INSTALL_DIR}/etc" "${INSTALL_DIR}/rules" "${INSTALL_DIR}/logs" 2>/dev/null || true
    rm -f "${INSTALL_DIR}/README.md" "${INSTALL_DIR}/LICENSE" "${INSTALL_DIR}/install.sh" "${INSTALL_DIR}/docker-compose.yml" /var/log/cubexd.log /var/log/cubexd.err /var/log/cubex.log /var/log/cubex.err 2>/dev/null || true
    if [ -L /opt/CubeX ]; then
        rm -f /opt/CubeX 2>/dev/null || true
    fi
    rmdir "${INSTALL_DIR}" 2>/dev/null || true
    printf '%s\n' "[CubeX] CT uninstall complete (persistent config and data purged)."
else
    rmdir "${INSTALL_DIR}" 2>/dev/null || true
    printf '%s\n' "[CubeX] CT uninstall complete. Config/data preserved in ${INSTALL_DIR} (pass --purge to delete)."
fi
UEOF
chmod 755 /opt/cubex/uninstall.sh
EOF

    pct exec "$CT_ID" -- sh -c '
chmod 755 /opt/cubex/bin/* 2>/dev/null || true
if [ -f /etc/init.d/cubex ]; then
    rc-service cubex stop >/dev/null 2>&1 || true
    rc-update del cubex default >/dev/null 2>&1 || true
    rm -f /etc/init.d/cubex 2>/dev/null || true
fi
if [ -f /etc/init.d/cubexd ] && ! grep -q "CUBEX_STORAGE_MODE=" /etc/init.d/cubexd 2>/dev/null; then
    sed -i "/^export GOMEMLIMIT=/i export CUBEX_STORAGE_MODE=\"single_store\"\nexport CUBEX_STORE_DIR=\"/opt/cubex/store\"" /etc/init.d/cubexd 2>/dev/null || true
fi
if [ ! -f /etc/init.d/cubexd ] || ! head -n 1 /etc/init.d/cubexd | grep -q "openrc-run"; then
    sed -i "1s|^|#!/sbin/openrc-run\n|" /etc/init.d/cubexd 2>/dev/null || true
    chmod 755 /etc/init.d/cubexd 2>/dev/null || true
fi
rc-update add cubexd default >/dev/null 2>&1 || true
'
    msg "${CYAN}🚀 正在启动 CubeX 守护进程并验证 :${APP_PORT} 服务监听就绪...${NC}"
    pct exec "$CT_ID" -- rc-service cubexd restart >/dev/null 2>&1 || pct exec "$CT_ID" -- rc-service cubexd start >/dev/null 2>&1 || true

    if cubex_verify_panel_alive "$CT_CLEAN_IP" "$APP_PORT" "15" "pct exec ${CT_ID} --"; then
        cat << PVECLI > /usr/local/bin/cubex 2>/dev/null || true
#!/bin/sh
pct exec "$CT_ID" -- /opt/cubex/bin/cubex "\$@"
PVECLI
        chmod +x /usr/local/bin/cubex 2>/dev/null || true
        if [ "$IS_UPGRADE" -eq 1 ]; then
            msg "\n${GREEN}${BOLD}═════════════════════════════════════════════════════════════════${NC}"
            msg "${GREEN}${BOLD}🎉 恭喜！CT ${CT_ID} 原地升级完成！现有订阅、节点与规则配置 100% 完整保留！${NC}"
            msg "${GREEN}${BOLD}═════════════════════════════════════════════════════════════════${NC}"
            msg "  📌 容器 ID     : ${BOLD}${CT_ID} (${CT_NAME})${NC}"
            msg "  🌐 旁路由 IP   : ${BOLD}${CT_CLEAN_IP}${NC}"
            msg "  🖥️ Web 控制台  : ${CYAN}${BOLD}http://${CT_CLEAN_IP}:${APP_PORT}${NC}"
            msg "  🧹 卸载指引    : ${YELLOW}sh install.sh --platform=pve --vmid=${CT_ID} --uninstall [--purge]${NC}"
            msg "${GREEN}${BOLD}═════════════════════════════════════════════════════════════════${NC}\n"
        else
            msg "\n${GREEN}${BOLD}═════════════════════════════════════════════════════════════════${NC}"
            msg "${GREEN}${BOLD}🎉 恭喜！CubeX 宿主共生透明代理网关已在 PVE LXC 容器成功部署运行！${NC}"
            msg "${GREEN}${BOLD}═════════════════════════════════════════════════════════════════${NC}"
            msg "  📌 容器 ID     : ${BOLD}${CT_ID} (${CT_NAME})${NC}"
            msg "  🌐 旁路由 IP   : ${BOLD}${CT_CLEAN_IP}${NC}"
            msg "  🖥️ Web 控制台  : ${CYAN}${BOLD}http://${CT_CLEAN_IP}:${APP_PORT}${NC}"
            msg "  ⚡ 底座优势    : 原生共享宿主物理内核，内存仅需 70MB，启动 < 1 秒"
            msg "  🛡️ 访问安全    : 开箱即用 · 局域网直连免密 (亦可在控制台设置访问密钥)"
            msg "  🧹 卸载指引    : ${YELLOW}sh install.sh --platform=pve --vmid=${CT_ID} --uninstall [--purge]${NC}"
            msg "\n${YELLOW}💡 下一步联动指引:${NC}"
            msg "  1. 打开浏览器直接访问 Web 控制台: ${CYAN}http://${CT_CLEAN_IP}:${APP_PORT}${NC}"
            msg "  2. 进入【⚙️ 宿主共生与系统运维】，输入主路由（如 RouterOS / 爱快）的 IP 与凭据"
            msg "  3. 点击【⚡ 一键全栈自愈】，CubeX 将自动完成策略路由表创建、Fake-IP 回指与 0 秒逃生编排！"
            msg "${GREEN}${BOLD}═════════════════════════════════════════════════════════════════${NC}\n"
        fi
    else
        msg "\n${RED}${BOLD}═════════════════════════════════════════════════════════════════${NC}"
        msg "${RED}${BOLD}❌ [存活校验失败] CT ${CT_ID} 内的 CubeX 控制台 (:${APP_PORT}) 未就绪，拒绝连接！${NC}"
        msg "${RED}${BOLD}═════════════════════════════════════════════════════════════════${NC}"
        msg "${YELLOW}--- 服务状态 (rc-service cubexd status) ---${NC}"
        pct exec "$CT_ID" -- rc-service cubexd status 2>&1 || true
        msg "${YELLOW}--- 端口监听 (ss / netstat) ---${NC}"
        pct exec "$CT_ID" -- sh -c 'ss -tulnp 2>/dev/null || netstat -tulnp 2>/dev/null || true'
        msg "${YELLOW}--- 最近 20 行运行日志 (/var/log/cubexd.log & .err) ---${NC}"
        pct exec "$CT_ID" -- sh -c 'tail -n 20 /var/log/cubexd.log /var/log/cubexd.err 2>/dev/null || true'
        msg "${YELLOW}👉 可手动排查: pct enter ${CT_ID} && /opt/cubex/bin/cubexd -dir /opt/cubex -listen :${APP_PORT}${NC}"
        exit 1
    fi
}

run_platform_pve_uninstall() {
    if [ "$(id -u)" -ne 0 ]; then
        msg "${RED}[ERROR] 请使用 root 权限执行 PVE 卸载。${NC}"
        exit 1
    fi
    _pve_uid="${CUSTOM_VMID:-}"
    if [ -z "$_pve_uid" ] && command -v pct >/dev/null 2>&1; then
        _pve_matches=""
        _pve_match_cnt=0
        for _cid in $(pct list 2>/dev/null | awk 'NR>1 {print $1}'); do
            _pve_hit=0
            if [ -f "/etc/pve/lxc/${_cid}.conf" ] && grep -qi 'cubex' "/etc/pve/lxc/${_cid}.conf" 2>/dev/null; then
                _pve_hit=1
            elif [ "$(pct status "$_cid" 2>/dev/null | awk '{print $2}')" = "running" ]; then
                if pct exec "$_cid" -- test -f /opt/cubex/bin/cubexd >/dev/null 2>&1 || \
                   pct exec "$_cid" -- test -f /opt/CubeX/bin/cubexd >/dev/null 2>&1 || \
                   pct exec "$_cid" -- test -f /opt/cubex/install.manifest.json >/dev/null 2>&1 || \
                   pct exec "$_cid" -- test -f /opt/cubex/uninstall.sh >/dev/null 2>&1 || \
                   pct exec "$_cid" -- test -f /opt/CubeX/uninstall.sh >/dev/null 2>&1; then
                    _pve_hit=1
                fi
            fi
            if [ "$_pve_hit" -eq 1 ]; then
                _pve_matches="${_pve_matches} ${_cid}"
                _pve_match_cnt=$((_pve_match_cnt + 1))
            fi
        done
        if [ "$_pve_match_cnt" -eq 0 ]; then
            msg "${RED}❌ 未找到运行或已安装的 CubeX PVE LXC 容器，可通过 --vmid=<ID> 显式指定。${NC}" >&2
            exit 1
        elif [ "$_pve_match_cnt" -gt 1 ]; then
            msg "${RED}❌ 检测到多台 CubeX 容器 (VMID:${_pve_matches})，已阻断自动卸载！请显式传入 --vmid=<ID> 指定目标容器。${NC}" >&2
            exit 1
        else
            _pve_uid=$(printf '%s\n' "$_pve_matches" | awk '{print $1}')
            if [ ! -t 0 ] || [ ! -r /dev/tty ]; then
                msg "${RED}❌ 非交互模式下未指定 --vmid，已拒绝盲删单一容器 CT ${_pve_uid}，请显式传入 --vmid=${_pve_uid}！${NC}" >&2
                exit 1
            fi
            if [ "${AUTO_CONFIRM:-0}" -ne 1 ]; then
                prompt_read "检测到唯一 CubeX 容器 CT ${_pve_uid}，确认卸载? [y/N]: "
                case "$REPLY" in
                    y|Y|yes|YES) ;;
                    *)
                        msg "${YELLOW}已取消卸载 CT ${_pve_uid}。${NC}"
                        exit 1
                        ;;
                esac
            fi
        fi
    fi
    if [ -z "$_pve_uid" ]; then
        msg "${RED}❌ 未找到运行 CubeX 的 PVE LXC 容器，可通过 --vmid=<ID> 显式指定。${NC}" >&2
        exit 1
    fi
    msg "${YELLOW}🧹 正在清理 PVE LXC 容器 CT ${_pve_uid} 中的 CubeX...${NC}"
    if pct exec "$_pve_uid" -- test -f /opt/cubex/uninstall.sh >/dev/null 2>&1; then
        if [ "${PURGE_MODE:-0}" -eq 1 ]; then
            pct exec "$_pve_uid" -- sh /opt/cubex/uninstall.sh --purge
        else
            pct exec "$_pve_uid" -- sh /opt/cubex/uninstall.sh
        fi
    elif pct exec "$_pve_uid" -- test -f /opt/CubeX/uninstall.sh >/dev/null 2>&1; then
        if [ "${PURGE_MODE:-0}" -eq 1 ]; then
            pct exec "$_pve_uid" -- sh /opt/CubeX/uninstall.sh --purge
        else
            pct exec "$_pve_uid" -- sh /opt/CubeX/uninstall.sh
        fi
    else
        pct exec "$_pve_uid" -- sh -s "${PURGE_MODE:-0}" << 'EOF'
_p="$1"
rc-service cubexd stop >/dev/null 2>&1 || rc-service cubex stop >/dev/null 2>&1 || true
rc-update del cubexd default >/dev/null 2>&1 || rc-update del cubex default >/dev/null 2>&1 || true
pkill -x cubexd >/dev/null 2>&1 || killall cubexd >/dev/null 2>&1 || true
pkill -x mihomo >/dev/null 2>&1 || killall mihomo >/dev/null 2>&1 || true
pkill -x sing-box >/dev/null 2>&1 || killall sing-box >/dev/null 2>&1 || true
rm -f /etc/init.d/cubexd /etc/init.d/cubex /usr/local/bin/cubex /usr/bin/cubex /etc/sysctl.d/99-cubex.conf 2>/dev/null || true
if command -v nft >/dev/null 2>&1; then
    nft delete table inet cubex >/dev/null 2>&1 || true
    nft delete table inet cubex_symbiotic >/dev/null 2>&1 || true
fi
if command -v ip >/dev/null 2>&1; then
    while ip rule del table 2022 >/dev/null 2>&1; do :; done
    for _f_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        while ip rule del iif "$_f_tdev" >/dev/null 2>&1; do :; done
    done
    while ip -6 rule del table 2022 >/dev/null 2>&1; do :; done
    ip route flush table 2022 >/dev/null 2>&1 || true
    ip -6 route flush table 2022 >/dev/null 2>&1 || true
    for _f_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        for _f_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
            ip route del "$_f_cidr" dev "$_f_tdev" >/dev/null 2>&1 || true
        done
        ip -6 route del fc00::/18 dev "$_f_tdev" >/dev/null 2>&1 || true
        ip link del "$_f_tdev" >/dev/null 2>&1 || true
    done
    for _f_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        ip route del "$_f_cidr" >/dev/null 2>&1 || true
    done
    ip -6 route del fc00::/18 >/dev/null 2>&1 || true
fi
if command -v conntrack >/dev/null 2>&1; then
    for _f_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        conntrack -D -d "$_f_ct" >/dev/null 2>&1 || true
        conntrack -D -s "$_f_ct" >/dev/null 2>&1 || true
    done
fi
if command -v iptables >/dev/null 2>&1; then
    while iptables -t nat -C POSTROUTING -j MASQUERADE >/dev/null 2>&1; do
        iptables -t nat -D POSTROUTING -j MASQUERADE >/dev/null 2>&1 || break
    done
    iptables -t nat -D OUTPUT -p udp --dport 53 -j CUBEX_DNS >/dev/null 2>&1 || true
    iptables -t nat -F CUBEX_DNS >/dev/null 2>&1 || true
    iptables -t nat -X CUBEX_DNS >/dev/null 2>&1 || true
fi
rm -rf /opt/cubex/bin /opt/CubeX/bin 2>/dev/null || true
rm -f /opt/cubex/install.manifest.json /opt/cubex/store/install.manifest.json /opt/CubeX/install.manifest.json /opt/cubex/meta.json /opt/CubeX/meta.json 2>/dev/null || true
if [ "$_p" = "1" ]; then
    rm -rf /opt/cubex /opt/CubeX 2>/dev/null || true
    rm -f /var/log/cubexd.log /var/log/cubexd.err /var/log/cubex.log /var/log/cubex.err 2>/dev/null || true
fi
EOF
    fi
    rm -f /usr/local/bin/cubex 2>/dev/null || true
    msg "${GREEN}✅ PVE CT ${_pve_uid} 卸载清理完成。${NC}"
}
