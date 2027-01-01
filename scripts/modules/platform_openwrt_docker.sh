# CubeX OpenWrt / iStoreOS Docker Macvlan 部署模块 (POSIX sh)
run_platform_openwrt_docker() {
    msg "${CYAN}========================================================================${NC}"
    msg "${CYAN}🌌 正在启动 CubeX 宿主共生零感网络系统 · OpenWrt Docker 自动化编排流水线${NC}"
    msg "${CYAN}========================================================================${NC}"

    detect_target_arch
    cubex_preflight_check_deps
    ARCH="$TARGET_ARCH"
    OW_PORT="${PORT:-${CUBEX_PORT:-2026}}"
    case "$OW_PORT" in
        ''|*[!0-9]*)
            msg "${RED}❌ 无效端口号: ${OW_PORT}${NC}" >&2
            exit 1
            ;;
    esac
    msg "${GREEN}✅ [1/6 硬件识别] 检测到宿主架构: $(uname -m) ➔ 匹配运行镜像架构: ${ARCH}${NC}"

    msg "${CYAN}🔍 [2/6 Docker检测] 正在巡检 OpenWrt Docker 服务与守护进程...${NC}"
    if ! command -v docker >/dev/null 2>&1; then
        msg "${YELLOW}⚠️ 未检测到 Docker 命令行工具，正在尝试自动安装...${NC}"
        if command -v apk >/dev/null 2>&1; then
            msg "${CYAN}   -> 识别到新一代 apk 包管理器 (OpenWrt 24+ / iStoreOS 25+)，正在切换国内镜像源并执行 apk 安装...${NC}"
            if [ -f /etc/apk/repositories ] && grep -q 'downloads.openwrt.org' /etc/apk/repositories 2>/dev/null; then
                [ -f /etc/apk/repositories.cubex.bak ] || cp /etc/apk/repositories /etc/apk/repositories.cubex.bak 2>/dev/null || true
                sed -i 's/downloads.openwrt.org/mirrors.tuna.tsinghua.edu.cn\/openwrt/g' /etc/apk/repositories 2>/dev/null || true
            fi
            if ! pkg_run_timeout 15 apk update; then
                if [ -f /etc/apk/repositories.cubex.bak ]; then
                    msg "${YELLOW}⚠️ 国内镜像 apk update 失败，正在自动从 .cubex.bak 回滚恢复原 /etc/apk/repositories...${NC}"
                    cp -f /etc/apk/repositories.cubex.bak /etc/apk/repositories 2>/dev/null || true
                    pkg_run_timeout 15 apk update >/dev/null 2>&1 || true
                fi
            fi
            apk add dockerd docker docker-compose luci-app-dockerman curl ca-certificates 2>/dev/null || apk add dockerd docker 2>/dev/null || true
        elif command -v opkg >/dev/null 2>&1; then
            msg "${CYAN}   -> 识别到 opkg 包管理器，正在执行 opkg 安装...${NC}"
            if [ -f /etc/opkg/distfeeds.conf ]; then
                [ -f /etc/opkg/distfeeds.conf.cubex.bak ] || cp /etc/opkg/distfeeds.conf /etc/opkg/distfeeds.conf.cubex.bak 2>/dev/null || true
                sed -i 's/downloads.openwrt.org/mirrors.tuna.tsinghua.edu.cn\/openwrt/g' /etc/opkg/distfeeds.conf 2>/dev/null || true
            fi
            opkg update
            opkg install dockerd docker luci-app-dockerman curl ca-certificates ca-bundle 2>/dev/null || opkg install dockerd docker 2>/dev/null || true
        fi
    fi

    if ! docker info >/dev/null 2>&1; then
        msg "${YELLOW}⚠️ Docker 守护进程尚未处于活跃状态，正在自动启用并拉起服务...${NC}"
        if [ -f /etc/init.d/dockerd ]; then
            /etc/init.d/dockerd enable >/dev/null 2>&1 || true
            /etc/init.d/dockerd start >/dev/null 2>&1 || true
        fi
        if command -v uci >/dev/null 2>&1; then
            uci -q set dockerd.globals.log_level='warn' 2>/dev/null || true
            uci -q commit dockerd 2>/dev/null || true
        fi
        for _ow_i in 1 2 3 4 5 6 7 8 9 10; do
            docker info >/dev/null 2>&1 && break
            sleep 1
        done
    fi

    if ! docker info >/dev/null 2>&1; then
        msg "${RED}❌ Docker 守护进程无法自动启动！${NC}"
        msg "${RED}   请在 OpenWrt/iStoreOS 后台【Docker】或【系统服务】中手动开启 Docker 服务后重新运行本脚本。${NC}"
        exit 1
    fi
    msg "${GREEN}✅ [2/6 Docker就绪] OpenWrt Docker 守护进程运行正常${NC}"

    LAN_IF="br-lan"
    if ! ip link show "$LAN_IF" >/dev/null 2>&1; then
        LAN_IF=$(uci -q get network.lan.device 2>/dev/null || true)
    fi
    if [ -z "$LAN_IF" ] || ! ip link show "$LAN_IF" >/dev/null 2>&1; then
        LAN_IF=$(ip route show default 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="dev") print $(i+1)}' | head -n 1)
    fi
    if [ -z "$LAN_IF" ] || ! ip link show "$LAN_IF" >/dev/null 2>&1; then
        LAN_IF=$(ip -4 addr show 2>/dev/null | grep -E 'inet [0-9.]+' | grep -v '127.0.0.1' | awk '{print $NF}' | head -n 1)
    fi
    [ -z "$LAN_IF" ] && LAN_IF="eth0"

    ROUTER_IP=$(uci -q get network.lan.ipaddr 2>/dev/null || ip -4 addr show "$LAN_IF" 2>/dev/null | grep -oE 'inet [0-9.]+' | awk '{print $2}' | head -n 1)
    if [ -z "$ROUTER_IP" ]; then
        ROUTER_IP=$(ip route show default 2>/dev/null | awk '{print $3}' | head -n 1)
    fi
    if [ -z "$ROUTER_IP" ]; then
        msg "${RED}❌ 无法自动嗅探局域网主网关与子网，请检查网络配置或网卡连接！${NC}"
        exit 1
    fi

    IP_PREFIX=$(printf '%s\n' "$ROUTER_IP" | cut -d. -f1-3)
    SUBNET="${IP_PREFIX}.0/24"
    DEF_ROUTE_DEV=$(ip route show default 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="dev") print $(i+1)}' | head -n 1)
    UPSTREAM_GW=$(ip route show default 2>/dev/null | awk '{print $3}' | head -n 1)
    UPSTREAM_PREFIX=$(printf '%s\n' "$UPSTREAM_GW" | cut -d. -f1-3)

    if [ -n "$UPSTREAM_GW" ] && [ "$UPSTREAM_PREFIX" = "$IP_PREFIX" ] && [ "$UPSTREAM_GW" != "$ROUTER_IP" ] && ! printf '%s\n' "$DEF_ROUTE_DEV" | grep -qE '^(ppp|wan)'; then
        MACVLAN_GW="$UPSTREAM_GW"
        msg "${GREEN}✅ [3/6 模式识别] 当前 OpenWrt 处于旁路由底座，上级物理主网关为: ${UPSTREAM_GW}${NC}"
    else
        # The host's parent address is isolated from its macvlan children.
        # Select the sibling shim once its address is known.
        MACVLAN_GW=""
        msg "${GREEN}✅ [3/6 模式识别] 当前 OpenWrt 处于主路由底座 (WAN 出口: ${DEF_ROUTE_DEV:-pppoe-wan})，主网关为: ${ROUTER_IP}${NC}"
    fi

    NET_NAME="cubex-macvlan"
    CONTAINER_NAME="cubex"
    OW_DATA_DIR="${CUSTOM_DIR:-/etc/cubex}"
    EXISTING_CUBEX_IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$CONTAINER_NAME" 2>/dev/null || true)

    msg "${CYAN}📦 [4/6 镜像准备] 正在准备 CubeX 运行镜像 (离线包 -> 国内 Registry -> GitHub 镜像)...${NC}"
    IMAGE="cubex:latest"
    if ! cubex_pull_or_load_docker_image "$ARCH" "${CUSTOM_PKG:-}" "${CUSTOM_VER:-}" "${OFFLINE_MODE:-0}" "$IMAGE"; then
        msg "${RED}❌ 无法获取 CubeX 运行镜像！(已保留现有运行容器不变)${NC}"
        msg "${YELLOW}💡 建议解决方式：${NC}"
        msg "   1. 检查路由器是否能正常连接网络；"
        msg "   2. 或下载 CubeX-*-docker-${ARCH}.tar.gz 传至 /tmp 后执行: sh install.sh --platform=openwrt-docker --pkg=/tmp/CubeX-*-docker-${ARCH}.tar.gz"
        exit 1
    fi

    if docker ps -a --format '{{.Names}}' | grep -Eq "^${CONTAINER_NAME}$"; then
        _ow_old_etc=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/app/etc"}}{{.Source}}{{end}}{{end}}' "$CONTAINER_NAME" 2>/dev/null || true)
        _ow_old_data=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/app/data"}}{{.Source}}{{end}}{{end}}' "$CONTAINER_NAME" 2>/dev/null || true)
        if [ -n "$_ow_old_etc" ] && [ -d "$_ow_old_etc" ] && [ "$_ow_old_etc" != "${OW_DATA_DIR}/etc" ]; then
            cubex_copy_missing_tree "$_ow_old_etc" "${OW_DATA_DIR}/etc"
        fi
        if [ -n "$_ow_old_data" ] && [ -d "$_ow_old_data" ] && [ "$_ow_old_data" != "${OW_DATA_DIR}/data" ]; then
            cubex_copy_missing_tree "$_ow_old_data" "${OW_DATA_DIR}/data"
        fi
    fi

    if ! command -v nslookup >/dev/null 2>&1; then
        msg "${RED}❌ DNS 哨兵检查需要 nslookup，请先安装。${NC}" >&2
        exit 1
    fi
    # Do not stop a running instance if a shared network prevents migration.
    if docker network inspect "$NET_NAME" >/dev/null 2>&1; then
        _ow_peers=$(docker network inspect -f '{{range .Containers}}{{println .Name}}{{end}}' "$NET_NAME")
        if printf '%s\n' "$_ow_peers" | grep -vxF "$CONTAINER_NAME" | grep -q .; then
            msg "${RED}❌ ${NET_NAME} 仍被其他容器使用，请先确认网络配置。${NC}" >&2
            exit 1
        fi
    fi
    docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
    if docker network inspect "$NET_NAME" >/dev/null 2>&1; then
        docker network rm "$NET_NAME" || exit 1
    fi

    CUBEX_IP=""
    if [ -n "$EXISTING_CUBEX_IP" ] && [ "$(printf '%s\n' "$EXISTING_CUBEX_IP" | cut -d. -f1-3)" = "$IP_PREFIX" ] && [ "$EXISTING_CUBEX_IP" != "$ROUTER_IP" ] && [ "$EXISTING_CUBEX_IP" != "$UPSTREAM_GW" ]; then
        CUBEX_IP="$EXISTING_CUBEX_IP"
    else
        for _ow_cand in 11 12 13 14 15 211 212 213; do
            TEST_IP="${IP_PREFIX}.${_ow_cand}"
            if [ "$TEST_IP" != "$ROUTER_IP" ] && [ "$TEST_IP" != "$UPSTREAM_GW" ]; then
                if ! ping -c 1 -W 1 "$TEST_IP" >/dev/null 2>&1; then
                    CUBEX_IP="$TEST_IP"
                    break
                fi
            fi
        done
    fi
    [ -z "$CUBEX_IP" ] && CUBEX_IP="${IP_PREFIX}.11"
    SHIM_IP=""
    if [ -n "${CUBEX_SHIM_IP:-}" ]; then
        if [ "$(printf '%s\n' "$CUBEX_SHIM_IP" | cut -d. -f1-3)" != "$IP_PREFIX" ] ||
           [ "$CUBEX_SHIM_IP" = "$CUBEX_IP" ] ||
           [ "$CUBEX_SHIM_IP" = "$ROUTER_IP" ] ||
           [ "$CUBEX_SHIM_IP" = "$UPSTREAM_GW" ]; then
            msg "${RED}❌ 指定的 CUBEX_SHIM_IP=${CUBEX_SHIM_IP} 无效或与网关/容器 IP 冲突（需位于 ${IP_PREFIX}.0/24 且不等于 ${CUBEX_IP}/${ROUTER_IP}/${UPSTREAM_GW}）。${NC}" >&2
            exit 1
        fi
        SHIM_IP="$CUBEX_SHIM_IP"
    else
        for _ow_shim in 228 229 230 231; do
            _ow_shim_cand="${IP_PREFIX}.${_ow_shim}"
            if [ "$_ow_shim_cand" != "$CUBEX_IP" ] && [ "$_ow_shim_cand" != "$ROUTER_IP" ] && [ "$_ow_shim_cand" != "$UPSTREAM_GW" ]; then
                SHIM_IP="$_ow_shim_cand"
                break
            fi
        done
    fi
    if [ -z "$SHIM_IP" ]; then
        msg "${RED}❌ 候选 SHIM_IP (${IP_PREFIX}.228..231) 全部与当前网络地址冲突！请通过 CUBEX_SHIM_IP=${IP_PREFIX}.<空闲地址> 手动指定后重试。${NC}" >&2
        exit 1
    fi
    MACVLAN_GW="${MACVLAN_GW:-$SHIM_IP}"

    msg "${GREEN}✅ [4/6 自动配赋] 分配 CubeX 独立物理 IP: ${CUBEX_IP} (Macvlan 网关: ${MACVLAN_GW})${NC}"

    msg "${CYAN}🔧 [5/6 网络编排] 准备 Macvlan 隔离网络 (${NET_NAME} 绑定 ${LAN_IF})...${NC}"
    docker network create -d macvlan \
        --subnet="$SUBNET" \
        --gateway="$MACVLAN_GW" \
        -o parent="$LAN_IF" \
        "$NET_NAME" || exit 1

    if ! ip link show macvlan-shim >/dev/null 2>&1; then
        ip link add macvlan-shim link "$LAN_IF" type macvlan mode bridge
    fi
    bridge link set dev "$LAN_IF" hairpin on 2>/dev/null || true
    ip addr flush dev macvlan-shim 2>/dev/null || true
    ip addr add "${SHIM_IP}/24" dev macvlan-shim
    ip link set macvlan-shim up
    ip route replace "${CUBEX_IP}/32" dev macvlan-shim src "$SHIM_IP" 2>/dev/null || ip route add "${CUBEX_IP}/32" dev macvlan-shim 2>/dev/null || true

    sysctl -w net.ipv4.conf.all.rp_filter=0 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.conf.default.rp_filter=0 >/dev/null 2>&1 || true
    sysctl -w "net.ipv4.conf.macvlan-shim.rp_filter=0" >/dev/null 2>&1 || true
    sysctl -w "net.ipv4.conf.${LAN_IF}.rp_filter=0" >/dev/null 2>&1 || true

    if command -v uci >/dev/null 2>&1; then
        uci -q delete network.cubex_shim || true
        uci set network.cubex_shim=interface
        uci set network.cubex_shim.device='macvlan-shim'
        uci set network.cubex_shim.proto='static'
        uci set network.cubex_shim.ipaddr="$SHIM_IP"
        uci set network.cubex_shim.netmask='255.255.255.0'
        uci -q delete network.cubex_shim_route || true
        uci set network.cubex_shim_route=route
        uci set network.cubex_shim_route.interface='cubex_shim'
        uci set network.cubex_shim_route.target="$CUBEX_IP"
        uci set network.cubex_shim_route.netmask='255.255.255.255'
        uci commit network 2>/dev/null || true

        _OW_ZIDX=0
        _OW_LAN_IDX=""
        while uci -q get "firewall.@zone[${_OW_ZIDX}]" >/dev/null 2>&1; do
            if [ "$(uci -q get "firewall.@zone[${_OW_ZIDX}].name" 2>/dev/null || true)" = "lan" ]; then
                _OW_LAN_IDX="$_OW_ZIDX"
                break
            fi
            _OW_ZIDX=$((_OW_ZIDX + 1))
        done
        if [ -n "$_OW_LAN_IDX" ]; then
            uci -q del_list "firewall.@zone[${_OW_LAN_IDX}].device=macvlan-shim" || true
            uci add_list "firewall.@zone[${_OW_LAN_IDX}].device=macvlan-shim" 2>/dev/null || true
            uci -q del_list "firewall.@zone[${_OW_LAN_IDX}].network=cubex_shim" || true
            uci add_list "firewall.@zone[${_OW_LAN_IDX}].network=cubex_shim" 2>/dev/null || true
        fi

        uci -q delete firewall.cubex_dnat || true
        uci set firewall.cubex_dnat=redirect
        uci set firewall.cubex_dnat.name="CubeX-Panel-${OW_PORT}"
        uci set firewall.cubex_dnat.src='lan'
        uci set firewall.cubex_dnat.src_dport="$OW_PORT"
        uci set firewall.cubex_dnat.dest='lan'
        uci set firewall.cubex_dnat.dest_ip="$CUBEX_IP"
        uci set firewall.cubex_dnat.dest_port="$OW_PORT"
        uci set firewall.cubex_dnat.proto='tcp'
        uci set firewall.cubex_dnat.target='DNAT'

        uci -q delete firewall.cubex_hairpin || true
        uci set firewall.cubex_hairpin=nat
        uci set firewall.cubex_hairpin.name='CubeX-Hairpin-NAT'
        uci set firewall.cubex_hairpin.src='lan'
        uci set firewall.cubex_hairpin.dest_ip="$CUBEX_IP"
        uci set firewall.cubex_hairpin.dest_port="$OW_PORT"
        uci set firewall.cubex_hairpin.proto='tcp'
        uci set firewall.cubex_hairpin.target='MASQUERADE'
        uci commit firewall 2>/dev/null || true

        if [ "$(uci -q get firewall.@defaults[0].flow_offloading)" = "1" ] || [ "$(uci -q get firewall.@defaults[0].flow_offloading_hw)" = "1" ]; then
            msg "${YELLOW}   -> 检测到 OpenWrt 开启了 Flow Offloading (加速流表)，注入豁免规则以确保 100% 规则分流...${NC}"
            mkdir -p /etc/nftables.d 2>/dev/null || true
            cat << 'NFT_EOF' > /etc/nftables.d/10-cubex-offload-exempt.nft
chain cubex_flow_exempt {
    type filter hook forward priority -5; policy accept;
    ip daddr 198.18.0.0/15 counter return
    ip saddr 198.18.0.0/15 counter return
}
NFT_EOF
            nft insert rule inet fw4 forward ip daddr 198.18.0.0/15 counter return 2>/dev/null || true
            nft insert rule inet fw4 forward ip saddr 198.18.0.0/15 counter return 2>/dev/null || true
        fi
        /etc/init.d/firewall reload >/dev/null 2>&1 || true
    fi

    if [ -f /etc/rc.local ]; then
        sed -i '/^# BEGIN CUBEX$/,/^# END CUBEX$/d' /etc/rc.local 2>/dev/null || true
        sed -i '/macvlan-shim/d' /etc/rc.local 2>/dev/null || true
        sed -i '/cubex.*ip route/d' /etc/rc.local 2>/dev/null || true
        RC_TMP="/tmp/rc.local.cubex.$$"
        grep -v '^exit 0$' /etc/rc.local > "$RC_TMP" 2>/dev/null || true
        cat << RCEOF >> "$RC_TMP"
# BEGIN CUBEX
ip link add macvlan-shim link ${LAN_IF} type macvlan mode bridge 2>/dev/null || true
ip addr add ${SHIM_IP}/24 dev macvlan-shim 2>/dev/null || true
ip link set macvlan-shim up 2>/dev/null || true
ip route replace ${CUBEX_IP}/32 dev macvlan-shim 2>/dev/null || true
docker exec cubex ip route replace ${ROUTER_IP}/32 via ${SHIM_IP} dev eth0 2>/dev/null || true
# END CUBEX
exit 0
RCEOF
        mv "$RC_TMP" /etc/rc.local
        chmod +x /etc/rc.local 2>/dev/null || true
    fi

    mkdir -p "${OW_DATA_DIR}/data" "${OW_DATA_DIR}/etc/rules"

    cubex_write_install_manifest \
        "${OW_DATA_DIR}/install.manifest.json" \
        "${REL_TAG:-${CUBEX_DEFAULT_TAG}}" \
        "openwrt" \
        "macvlan" \
        "${OW_DATA_DIR}" \
        "single_store" \
        "/app/store" \
        "/app/store/data" \
        "/app/store/etc" \
        "${OW_PORT}" \
        "macvlan"

    modprobe tun 2>/dev/null || true
    if [ ! -c /dev/net/tun ]; then
        mkdir -p /dev/net 2>/dev/null || true
        mknod /dev/net/tun c 10 200 2>/dev/null || true
        chmod 666 /dev/net/tun 2>/dev/null || true
    fi
    DEV_TUN_OPT=""
    [ -c /dev/net/tun ] && DEV_TUN_OPT="--device=/dev/net/tun"

    cubex_detect_memory_tier

    msg "${CYAN}📦 [5/6 容器拉起] 正在拉起 CubeX 容器 (${CONTAINER_NAME} @ ${CUBEX_IP} 使用镜像: ${IMAGE}, 内存配额: ${HOST_GOMEMLIMIT})...${NC}"
    docker run -d \
        --name "$CONTAINER_NAME" \
        --restart=always \
        --net="$NET_NAME" \
        --ip="$CUBEX_IP" \
        --cap-add=NET_ADMIN \
        --cap-add=NET_RAW \
        $DEV_TUN_OPT \
        -e TZ=Asia/Shanghai \
        -e CUBEX_PORT="${OW_PORT}" \
        -e CUBEX_LISTEN=":${OW_PORT}" \
        -e CUBEX_STORAGE_MODE=single_store \
        -e CUBEX_HOST_PLATFORM=openwrt \
        -e CUBEX_DEPLOY_METHOD=macvlan \
        -e CUBEX_OPENWRT_ROUTER_IP="$ROUTER_IP" \
        -e CUBEX_OPENWRT_SHIM_IP="$SHIM_IP" \
        -e CUBEX_NETWORK_MODE=macvlan \
        -e GOMEMLIMIT="${HOST_GOMEMLIMIT}" \
        -e GOGC="${HOST_GOGC}" \
        -v "${OW_DATA_DIR}:/app/store" \
        "$IMAGE"

    # Also install the host route for older/offline images. Check DNS from
    # the host before switching dnsmasq. A container loopback check cannot do this.
    _ow_probe_dns_sentinel() {
        nslookup -type=A health.cubex.local "$CUBEX_IP" 2>/dev/null | grep -Fq '127.0.20.26' || \
        nslookup health.cubex.local "$CUBEX_IP" 2>/dev/null | grep -Fq '127.0.20.26'
    }
    if ! docker exec "$CONTAINER_NAME" grep -Fq 'CUBEX_OPENWRT_SHIM_IP' /app/entrypoint.sh 2>/dev/null &&
       ! docker exec "$CONTAINER_NAME" grep -Fq 'CUBEX_OPENWRT_SHIM_IP' /entrypoint.sh 2>/dev/null; then
        msg "${YELLOW}💡 提示: 检测到当前离线/旧版镜像入口脚本不包含同机 Macvlan 宿主 /32 自动恢复逻辑，本次已由安装器与 rc.local 代为注入；建议后续升级至最新镜像。${NC}"
    fi
    _ow_try=0
    until docker exec "$CONTAINER_NAME" ip route replace "${ROUTER_IP}/32" via "$SHIM_IP" dev eth0 &&
          _ow_probe_dns_sentinel; do
        _ow_try=$((_ow_try + 1))
        if [ "$_ow_try" -ge 15 ]; then
            _ow_net_state="未创建"
            docker network inspect "$NET_NAME" >/dev/null 2>&1 && _ow_net_state="已创建"
            _ow_shim_state="未创建"
            ip link show macvlan-shim >/dev/null 2>&1 && _ow_shim_state="已创建 (${SHIM_IP})"
            msg "${RED}❌ 宿主到容器的回指路由或 DNS 哨兵检查失败，已中止切换 dnsmasq（未修改 DHCP）。${NC}" >&2
            msg "${YELLOW}当前现场状态: 容器 ${CONTAINER_NAME} (${CUBEX_IP}) 已拉起 | Docker 网络 ${NET_NAME}: ${_ow_net_state} | macvlan-shim: ${_ow_shim_state}${NC}" >&2
            msg "${YELLOW}清理指引: docker rm -f ${CONTAINER_NAME}; docker network rm ${NET_NAME}; ip link del macvlan-shim${NC}" >&2
            exit 1
        fi
        sleep 1
    done

    msg "${CYAN}⚡ [6/6 一键自愈] 正在下发 OpenWrt UCI 策略路由与防火墙加固...${NC}"
    ip route replace 198.18.0.0/15 via "$CUBEX_IP" dev macvlan-shim || exit 1
    uci -q delete network.cubex_fakeip || true
    uci set network.cubex_fakeip=route
    uci set network.cubex_fakeip.interface='cubex_shim'
    uci set network.cubex_fakeip.target='198.18.0.0'
    uci set network.cubex_fakeip.netmask='255.254.0.0'
    uci set network.cubex_fakeip.gateway="$CUBEX_IP"
    uci commit network

    _DNSMASQ_BAK="${OW_DATA_DIR}/dnsmasq_orig.cubex.bak"
    if [ ! -f "$_DNSMASQ_BAK" ]; then
        {
            for _dk in rebind_protection noresolv; do
                _dv=$(uci -q get "dhcp.@dnsmasq[0].${_dk}" 2>/dev/null || true)
                if [ -n "$_dv" ]; then
                    printf 'SCALAR=%s=%s\n' "$_dk" "$_dv"
                else
                    printf 'UNSET=%s\n' "$_dk"
                fi
            done
            for _dl in rebind_domain server; do
                _dvals=$(uci -q get "dhcp.@dnsmasq[0].${_dl}" 2>/dev/null || true)
                if [ -n "$_dvals" ]; then
                    printf '%s\n' "$_dvals" | tr ' ' '\n' | while IFS= read -r _di; do
                        [ -n "$_di" ] && printf 'LIST=dhcp.@dnsmasq[0].%s=%s\n' "$_dl" "$_di"
                    done
                else
                    printf 'UNSET_LIST=dhcp.@dnsmasq[0].%s\n' "$_dl"
                fi
            done
            _dopts=$(uci -q get "dhcp.lan.dhcp_option" 2>/dev/null || true)
            if [ -n "$_dopts" ]; then
                printf '%s\n' "$_dopts" | tr ' ' '\n' | while IFS= read -r _do; do
                    [ -n "$_do" ] && printf 'LIST=dhcp.lan.dhcp_option=%s\n' "$_do"
                done
            else
                printf 'UNSET_LIST=dhcp.lan.dhcp_option\n'
            fi
        } > "$_DNSMASQ_BAK"
        chmod 644 "$_DNSMASQ_BAK" 2>/dev/null || true
    fi

    uci -q delete dhcp.@dnsmasq[0].rebind_domain 2>/dev/null || true
    uci add_list dhcp.@dnsmasq[0].rebind_domain='198.18.0.0/15'
    uci set dhcp.@dnsmasq[0].rebind_protection='0'
    uci -q delete dhcp.@dnsmasq[0].server 2>/dev/null || true
    uci add_list dhcp.@dnsmasq[0].server="${CUBEX_IP}"
    uci set dhcp.@dnsmasq[0].noresolv='1'
    # Smoothly migrate legacy CubeX Option 6 residue without touching user's custom DHCP options
    for _ow_opt in $(uci -q get dhcp.lan.dhcp_option 2>/dev/null); do
        if [ "$_ow_opt" = "6,${CUBEX_IP}" ]; then
            uci -q del_list dhcp.lan.dhcp_option="$_ow_opt" 2>/dev/null || true
        fi
    done
    uci commit dhcp
    /etc/init.d/dnsmasq restart >/dev/null 2>&1 || /etc/init.d/dnsmasq reload >/dev/null 2>&1 || true

    uci set dhcp.lan.dns_service='0' 2>/dev/null || true
    uci -q delete dhcp.lan.dns 2>/dev/null || true
    uci set dhcp.lan.ra_dns='0' 2>/dev/null || true
    uci commit dhcp 2>/dev/null || true
    /etc/init.d/odhcpd enable >/dev/null 2>&1 || true
    /etc/init.d/odhcpd reload >/dev/null 2>&1 || /etc/init.d/odhcpd restart >/dev/null 2>&1 || true

    sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true
    sysctl -w net.ipv4.conf.all.rp_filter=0 >/dev/null 2>&1 || true
    _OW_ZIDX=0
    _OW_LAN_IDX=""
    while uci -q get "firewall.@zone[${_OW_ZIDX}]" >/dev/null 2>&1; do
        if [ "$(uci -q get "firewall.@zone[${_OW_ZIDX}].name" 2>/dev/null || true)" = "lan" ]; then
            _OW_LAN_IDX="$_OW_ZIDX"
            break
        fi
        _OW_ZIDX=$((_OW_ZIDX + 1))
    done
    if [ -n "$_OW_LAN_IDX" ]; then
        _OW_ORIG_FWD=$(uci -q get "firewall.@zone[${_OW_LAN_IDX}].forward" 2>/dev/null || true)
        if [ ! -f "${OW_DATA_DIR}/firewall_lan_forward.cubex.bak" ]; then
            [ -n "$_OW_ORIG_FWD" ] || _OW_ORIG_FWD="__UNSET__"
            printf '%s\n' "$_OW_ORIG_FWD" > "${OW_DATA_DIR}/firewall_lan_forward.cubex.bak" 2>/dev/null || true
        fi
        uci set "firewall.@zone[${_OW_LAN_IDX}].forward=ACCEPT" 2>/dev/null || true
    fi
    uci -q delete firewall.cubex_bypass || true
    uci set firewall.cubex_bypass=rule
    uci set firewall.cubex_bypass.name='CubeX-Bypass-Forward'
    uci set firewall.cubex_bypass.src='*'
    uci set firewall.cubex_bypass.dest='*'
    uci set firewall.cubex_bypass.proto='all'
    uci set firewall.cubex_bypass.target='ACCEPT'

    uci -q delete firewall.cubex_dns_redir_udp || true
    uci set firewall.cubex_dns_redir_udp=redirect
    uci set firewall.cubex_dns_redir_udp.name='CubeX-DNS-Redirect-UDP'
    uci set firewall.cubex_dns_redir_udp.src='lan'
    uci set firewall.cubex_dns_redir_udp.src_dport='53'
    uci set firewall.cubex_dns_redir_udp.dest='lan'
    uci set firewall.cubex_dns_redir_udp.dest_ip="$CUBEX_IP"
    uci set firewall.cubex_dns_redir_udp.dest_port='53'
    uci set firewall.cubex_dns_redir_udp.proto='udp'
    uci set firewall.cubex_dns_redir_udp.target='DNAT'
    uci set firewall.cubex_dns_redir_udp.enabled='1'

    uci -q delete firewall.cubex_dns_redir_tcp || true
    uci set firewall.cubex_dns_redir_tcp=redirect
    uci set firewall.cubex_dns_redir_tcp.name='CubeX-DNS-Redirect-TCP'
    uci set firewall.cubex_dns_redir_tcp.src='lan'
    uci set firewall.cubex_dns_redir_tcp.src_dport='53'
    uci set firewall.cubex_dns_redir_tcp.dest='lan'
    uci set firewall.cubex_dns_redir_tcp.dest_ip="$CUBEX_IP"
    uci set firewall.cubex_dns_redir_tcp.dest_port='53'
    uci set firewall.cubex_dns_redir_tcp.proto='tcp'
    uci set firewall.cubex_dns_redir_tcp.target='DNAT'
    uci set firewall.cubex_dns_redir_tcp.enabled='1'

    # The shim is in the LAN zone. Exempt the resolver itself and keep replies
    # to redirected clients on the router's conntrack path.
    for _ow_proto in udp tcp; do
        uci set "firewall.cubex_dns_redir_${_ow_proto}.src_ip=!${CUBEX_IP}"
        _ow_nat="firewall.cubex_dns_hairpin_${_ow_proto}"
        uci -q delete "$_ow_nat" || true
        uci set "$_ow_nat=nat"
        uci set "$_ow_nat.name=CubeX-DNS-Hairpin-${_ow_proto}"
        uci set "$_ow_nat.src=lan"
        uci set "$_ow_nat.src_ip=$SUBNET"
        uci set "$_ow_nat.dest_ip=$CUBEX_IP"
        uci set "$_ow_nat.dest_port=53"
        uci set "$_ow_nat.proto=$_ow_proto"
        uci set "$_ow_nat.target=MASQUERADE"
    done
    uci commit firewall || exit 1

    if [ "$(uci -q get firewall.@defaults[0].flow_offloading)" = "1" ] || [ "$(uci -q get firewall.@defaults[0].flow_offloading_hw)" = "1" ]; then
        mkdir -p /etc/nftables.d 2>/dev/null || true
        cat << 'NFT_EOF' > /etc/nftables.d/10-cubex-offload-exempt.nft
chain cubex_flow_exempt {
    type filter hook forward priority -5; policy accept;
    ip daddr 198.18.0.0/15 counter return
    ip saddr 198.18.0.0/15 counter return
}
NFT_EOF
        nft insert rule inet fw4 forward ip daddr 198.18.0.0/15 counter return 2>/dev/null || true
        nft insert rule inet fw4 forward ip saddr 198.18.0.0/15 counter return 2>/dev/null || true
    fi
    iptables -C FORWARD -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
    iptables -C FORWARD -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
    /etc/init.d/firewall reload >/dev/null 2>&1 || true

    cat << EOF > /usr/bin/cubex-watchdog.sh
#!/bin/sh
# CubeX OpenWrt Docker (macvlan-shim)
CUBEX_IP="${CUBEX_IP}"
CUBEX_PORT="${OW_PORT}"
BACKUP_DNS="223.5.5.5"
EOF
    cat << 'EOF' >> /usr/bin/cubex-watchdog.sh

_wd_probe_http() {
    _wph_url="$1"
    if command -v curl >/dev/null 2>&1; then
        curl -fsS --connect-timeout 1 -m 1 "$_wph_url" >/dev/null 2>&1
        return $?
    elif command -v wget >/dev/null 2>&1; then
        if wget --version 2>&1 | grep -qi "GNU Wget"; then
            wget -q -t 1 -T 1 -O - "$_wph_url" >/dev/null 2>&1
            return $?
        fi
        if command -v timeout >/dev/null 2>&1; then
            timeout 2 wget -q -T 1 -O - "$_wph_url" >/dev/null 2>&1 || timeout -t 2 wget -q -T 1 -O - "$_wph_url" >/dev/null 2>&1
            return $?
        fi
        wget -q -T 1 -O - "$_wph_url" >/dev/null 2>&1
        return $?
    fi
    return 1
}

while true; do
    _wd_alive=0
    if _wd_probe_http "http://${CUBEX_IP}:${CUBEX_PORT}/api/v1/health/dataplane"; then
        _wd_alive=1
    fi

    _wd_route=$(ip route show 198.18.0.0/15 2>/dev/null || true)
    _wd_srv=$(uci -q get dhcp.@dnsmasq[0].server 2>/dev/null || true)
    _wd_redir=$(uci -q get firewall.cubex_dns_redir_udp.enabled 2>/dev/null || true)
    [ -z "$_wd_redir" ] && _wd_redir="1"

    if [ "$_wd_alive" -eq 1 ]; then
        _need_restore=0
        case "$_wd_route " in
            "198.18.0.0/15 via ${CUBEX_IP} dev macvlan-shim "*) ;;
            *) _need_restore=1 ;;
        esac
        case " $_wd_srv " in
            *" ${CUBEX_IP} "*) ;;
            *) _need_restore=1 ;;
        esac
        [ "$_wd_redir" = "0" ] && _need_restore=1

        if [ "$_need_restore" -eq 1 ]; then
            logger -t cubex-watchdog "🛡️ CubeX Gateway revived! Restoring Fake-IP route and dnsmasq upstream to ${CUBEX_IP}"
            ip route del 198.18.0.0/16 2>/dev/null || true
            ip route del 198.19.0.0/16 2>/dev/null || true
            if ! ip route replace 198.18.0.0/15 via "${CUBEX_IP}" dev macvlan-shim; then
                sleep 2
                continue
            fi
            if command -v conntrack >/dev/null 2>&1; then
                for _w_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
                    conntrack -D -d "$_w_ct" >/dev/null 2>&1 || true
                    conntrack -D -s "$_w_ct" >/dev/null 2>&1 || true
                done
            fi
            uci -q delete dhcp.@dnsmasq[0].server 2>/dev/null || true
            uci add_list dhcp.@dnsmasq[0].server="${CUBEX_IP}"
            uci set dhcp.@dnsmasq[0].noresolv='1'
            uci set firewall.cubex_dns_redir_udp.enabled='1' 2>/dev/null || true
            uci set firewall.cubex_dns_redir_tcp.enabled='1' 2>/dev/null || true
            uci commit dhcp 2>/dev/null || true
            uci commit firewall 2>/dev/null || true
            /etc/init.d/dnsmasq restart >/dev/null 2>&1 || /etc/init.d/dnsmasq reload >/dev/null 2>&1 || true
            /etc/init.d/firewall reload >/dev/null 2>&1 || true
        fi
    else
        _need_failover=0
        case "$_wd_route" in
            *blackhole*) ;;
            *) _need_failover=1 ;;
        esac
        case " $_wd_srv " in
            *" ${CUBEX_IP} "*) _need_failover=1 ;;
        esac
        [ "$_wd_redir" != "0" ] && _need_failover=1

        if [ "$_need_failover" -eq 1 ]; then
            logger -t cubex-watchdog "🚨 CubeX Gateway DOWN! 0-second failover: cutting Fake-IP route and switching dnsmasq to ${BACKUP_DNS}"
            ip route del 198.18.0.0/16 2>/dev/null || true
            ip route del 198.19.0.0/16 2>/dev/null || true
            ip route replace blackhole 198.18.0.0/15 2>/dev/null || true
            if command -v conntrack >/dev/null 2>&1; then
                for _w_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
                    conntrack -D -d "$_w_ct" >/dev/null 2>&1 || true
                    conntrack -D -s "$_w_ct" >/dev/null 2>&1 || true
                done
            fi
            uci -q delete dhcp.@dnsmasq[0].server 2>/dev/null || true
            uci add_list dhcp.@dnsmasq[0].server="${BACKUP_DNS}"
            uci set dhcp.@dnsmasq[0].noresolv='0'
            uci set firewall.cubex_dns_redir_udp.enabled='0' 2>/dev/null || true
            uci set firewall.cubex_dns_redir_tcp.enabled='0' 2>/dev/null || true
            uci commit dhcp 2>/dev/null || true
            uci commit firewall 2>/dev/null || true
            /etc/init.d/dnsmasq restart >/dev/null 2>&1 || /etc/init.d/dnsmasq reload >/dev/null 2>&1 || true
            /etc/init.d/firewall reload >/dev/null 2>&1 || true
        fi
    fi
    sleep 2
done
EOF
    chmod +x /usr/bin/cubex-watchdog.sh

    cat << 'EOF' > /etc/init.d/cubex-watchdog
#!/bin/sh /etc/rc.common
START=95
STOP=10
USE_PROCD=1

start_service() {
    procd_open_instance
    procd_set_param command /usr/bin/cubex-watchdog.sh
    procd_set_param respawn 3600 5 0
    procd_set_param stdout 1
    procd_set_param stderr 1
    procd_close_instance
}
EOF
    chmod +x /etc/init.d/cubex-watchdog
    /etc/init.d/cubex-watchdog enable >/dev/null 2>&1 || true
    /etc/init.d/cubex-watchdog restart >/dev/null 2>&1 || true

    # Install lightweight LuCI 21.02+ fallback entry on demand (only when uhttpd/luci present)
    if [ -x /etc/init.d/uhttpd ] || [ -d /www/luci-static/resources/view ]; then
        mkdir -p /usr/share/luci/menu.d /usr/share/rpcd/acl.d /www/luci-static/resources/view/cubex /usr/libexec
        cat <<EOF > /usr/libexec/cubex-luci-direct
#!/bin/sh
# Fixed parameterless safe action: restore direct network without arbitrary command execution
set --
if command -v wget >/dev/null 2>&1; then
    wget -q -T 3 --post-data="" -O /dev/null "http://${CUBEX_IP}:${OW_PORT}/api/v1/netstack/bypass" 2>/dev/null || true
elif command -v curl >/dev/null 2>&1; then
    curl -fsS -m 3 -X POST "http://${CUBEX_IP}:${OW_PORT}/api/v1/netstack/bypass" >/dev/null 2>&1 || true
fi
if command -v uci >/dev/null 2>&1; then
    _SRVS=\$(uci -q get dhcp.@dnsmasq[0].server 2>/dev/null || true)
    case "\$_SRVS" in
        *"${CUBEX_IP}"*)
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
    "description": "Least-privilege status and fixed direct-restore access for CubeX Docker LuCI fallback page",
    "read": {
      "ubus": {
        "service": [ "list" ]
      },
      "file": {
        "/etc/init.d/cubex-watchdog": [ "exec" ],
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
		return callServiceList('cubex-watchdog').catch(function () { return {}; });
	},
	render: function (res) {
		var running = false;
		try {
			var inst = res && res['cubex-watchdog'] && res['cubex-watchdog'].instances;
			if (inst) {
				Object.keys(inst).forEach(function (k) {
					if (inst[k] && inst[k].running) running = true;
				});
			}
		} catch (e) {}
		var targetUrl = window.location.protocol + '//' + '${CUBEX_IP}' + ':${OW_PORT}/';
		var runDirect = function () {
			return fs.exec('/usr/libexec/cubex-luci-direct', []).then(function () {
				ui.addNotification(null, E('p', {}, _('Restore Direct succeeded.')), 'info');
			}).catch(function (err) {
				ui.addNotification(null, E('p', {}, String(err && err.message ? err.message : err)), 'danger');
			});
		};
		return E('div', { 'class': 'cbi-map' }, [
			E('h2', {}, _('CubeX Gateway Console')),
			E('div', { 'class': 'cbi-section' }, [
				E('p', {}, [
					_('Watchdog Status') + ': ',
					E('strong', { 'style': running ? 'color:#16a34a' : 'color:#dc2626' }, running ? _('Running') : _('Stopped'))
				]),
				E('p', {}, _('CubeX Web Dashboard runs on dedicated port :${OW_PORT}.')),
				E('div', { 'style': 'display:flex;flex-wrap:wrap;gap:8px;margin-top:12px;' }, [
					E('a', {
						'class': 'cbi-button cbi-button-apply',
						'href': targetUrl,
						'target': '_blank',
						'rel': 'noopener noreferrer'
					}, _('Open CubeX Console (:${OW_PORT})')),
					E('button', {
						'type': 'button',
						'class': 'cbi-button cbi-button-reset',
						'click': runDirect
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
        [ -x /etc/init.d/rpcd ] && /etc/init.d/rpcd reload >/dev/null 2>&1 || true
        [ -x /etc/init.d/uhttpd ] && /etc/init.d/uhttpd reload >/dev/null 2>&1 || true
    fi

    mkdir -p "${OW_DATA_DIR}"
    cat <<EOF > "${OW_DATA_DIR}/uninstall.sh"
#!/bin/sh
set -e
PURGE_DATA=0
for _ua in "\$@"; do
    case "\$_ua" in
        --purge) PURGE_DATA=1 ;;
        -h|--help)
            printf '%s\n' "Usage: sh ${OW_DATA_DIR}/uninstall.sh [--purge]"
            exit 0
            ;;
    esac
done
[ "\$(id -u)" -eq 0 ] || { printf '%s\n' "Error: uninstall.sh must be run as root." >&2; exit 1; }
OW_DATA_DIR="${OW_DATA_DIR}"
CONTAINER_NAME="${CONTAINER_NAME}"
NET_NAME="${NET_NAME}"
EOF
    cat <<'EOF' >> "${OW_DATA_DIR}/uninstall.sh"
if [ -f "${OW_DATA_DIR}/install.manifest.json" ]; then
    _ow_mf_dir=$(sed -n 's/.*"install_dir"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "${OW_DATA_DIR}/install.manifest.json" 2>/dev/null | head -n 1 || true)
    if [ -n "$_ow_mf_dir" ] && [ "$_ow_mf_dir" != "/" ] && [ "$_ow_mf_dir" != "/app" ] && [ -d "$_ow_mf_dir" ]; then
        OW_DATA_DIR="$_ow_mf_dir"
    fi
fi
if [ -x /etc/init.d/cubex-watchdog ]; then
    /etc/init.d/cubex-watchdog stop >/dev/null 2>&1 || true
    /etc/init.d/cubex-watchdog disable >/dev/null 2>&1 || true
fi
rm -f /etc/init.d/cubex-watchdog /usr/bin/cubex-watchdog.sh \
      /usr/libexec/cubex-luci-direct \
      /usr/share/luci/menu.d/luci-app-cubex.json \
      /usr/share/rpcd/acl.d/luci-app-cubex.json \
      /www/luci-static/resources/view/cubex/dashboard.js 2>/dev/null || true
rmdir /www/luci-static/resources/view/cubex 2>/dev/null || true
rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache/* 2>/dev/null || true
[ -x /etc/init.d/rpcd ] && /etc/init.d/rpcd reload >/dev/null 2>&1 || true
[ -x /etc/init.d/uhttpd ] && /etc/init.d/uhttpd reload >/dev/null 2>&1 || true
if command -v docker >/dev/null 2>&1; then
    docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
    docker network rm "$NET_NAME" >/dev/null 2>&1 || true
fi
ip link del macvlan-shim 2>/dev/null || true
if [ -f /etc/rc.local ]; then
    sed -i '/^# BEGIN CUBEX$/,/^# END CUBEX$/d' /etc/rc.local 2>/dev/null || true
fi
_NFT_REMOVED=0
if [ -f /etc/nftables.d/10-cubex-offload-exempt.nft ] || [ -f /etc/nftables.d/15-cubex-tg-exempt.nft ]; then
    _NFT_REMOVED=1
fi
rm -f /etc/nftables.d/10-cubex-offload-exempt.nft /etc/nftables.d/15-cubex-tg-exempt.nft 2>/dev/null || true
if command -v uci >/dev/null 2>&1; then
    _FW_CHG=0
    for _fk in cubex_bypass cubex_fakeip_hairpin cubex_dnat cubex_hairpin cubex_dns_redir_udp cubex_dns_redir_tcp cubex_dns_hairpin_udp cubex_dns_hairpin_tcp cubex_tproxy; do
        if uci -q get "firewall.${_fk}" >/dev/null 2>&1; then
            uci -q delete "firewall.${_fk}" || true
            _FW_CHG=1
        fi
    done
    for _fw_tg in $(uci -q show firewall 2>/dev/null | sed -n 's/^firewall\.\(cubex_tg_[^.=]*\)=.*/\1/p' | sort -u); do
        uci -q delete "firewall.${_fw_tg}" || true
        _FW_CHG=1
    done
    _U_ZIDX=0
    while uci -q get "firewall.@zone[${_U_ZIDX}]" >/dev/null 2>&1; do
        if [ "$(uci -q get "firewall.@zone[${_U_ZIDX}].name" 2>/dev/null || true)" = "lan" ]; then
            uci -q del_list "firewall.@zone[${_U_ZIDX}].device=macvlan-shim" 2>/dev/null && _FW_CHG=1 || true
            uci -q del_list "firewall.@zone[${_U_ZIDX}].network=cubex_shim" 2>/dev/null && _FW_CHG=1 || true
            if [ -f "${OW_DATA_DIR}/firewall_lan_forward.cubex.bak" ]; then
                _U_ORIG_FWD=$(head -n 1 "${OW_DATA_DIR}/firewall_lan_forward.cubex.bak" 2>/dev/null || true)
                if [ "$_U_ORIG_FWD" = "__UNSET__" ] || [ -z "$_U_ORIG_FWD" ]; then
                    uci -q delete "firewall.@zone[${_U_ZIDX}].forward" 2>/dev/null || true
                else
                    uci set "firewall.@zone[${_U_ZIDX}].forward=${_U_ORIG_FWD}" 2>/dev/null || true
                fi
                rm -f "${OW_DATA_DIR}/firewall_lan_forward.cubex.bak" 2>/dev/null || true
                _FW_CHG=1
            fi
            break
        fi
        _U_ZIDX=$((_U_ZIDX + 1))
    done
    [ "$_FW_CHG" -eq 1 ] && uci commit firewall >/dev/null 2>&1 || true
    if [ "$_FW_CHG" -eq 1 ] || [ "$_NFT_REMOVED" -eq 1 ]; then
        /etc/init.d/firewall reload >/dev/null 2>&1 || true
    fi
    for _nk in cubex_fakeip cubex_shim cubex_shim_route; do
        uci -q delete "network.${_nk}" 2>/dev/null || true
    done
    for _net_tg in $(uci -q show network 2>/dev/null | sed -n 's/^network\.\(cubex_tg_[^.=]*\)=.*/\1/p' | sort -u); do
        uci -q delete "network.${_net_tg}" 2>/dev/null || true
    done
    uci commit network >/dev/null 2>&1 || true
    /etc/init.d/network reload >/dev/null 2>&1 || true
    _MW_CHG=0
    for _mw_tg in $(uci -q show mwan3 2>/dev/null | sed -n 's/^mwan3\.\(cubex_tg_[^.=]*\)=.*/\1/p' | sort -u); do
        uci -q delete "mwan3.${_mw_tg}" 2>/dev/null || true
        _MW_CHG=1
    done
    if [ "$_MW_CHG" -eq 1 ]; then
        uci commit mwan3 >/dev/null 2>&1 || true
        [ -x /usr/sbin/mwan3 ] && /usr/sbin/mwan3 restart >/dev/null 2>&1 || true
    fi
    _DNSMASQ_BAK="${OW_DATA_DIR}/dnsmasq_orig.cubex.bak"
    if [ -f "$_DNSMASQ_BAK" ]; then
        for _clr in dhcp.@dnsmasq[0].rebind_domain dhcp.@dnsmasq[0].server dhcp.lan.dhcp_option; do
            uci -q delete "$_clr" 2>/dev/null || true
        done
        while IFS= read -r _bl || [ -n "$_bl" ]; do
            case "$_bl" in
                SCALAR=*=*)
                    _bs="${_bl#SCALAR=}"
                    _bk="${_bs%%=*}"
                    _bv="${_bs#*=}"
                    uci set "dhcp.@dnsmasq[0].${_bk}=${_bv}" 2>/dev/null || true
                    ;;
                UNSET=*)
                    _bk="${_bl#UNSET=}"
                    uci -q delete "dhcp.@dnsmasq[0].${_bk}" 2>/dev/null || true
                    ;;
                LIST=*=*)
                    _bs="${_bl#LIST=}"
                    _bk="${_bs%%=*}"
                    _bv="${_bs#*=}"
                    uci add_list "${_bk}=${_bv}" 2>/dev/null || true
                    ;;
                UNSET_LIST=*)
                    _bk="${_bl#UNSET_LIST=}"
                    uci -q delete "$_bk" 2>/dev/null || true
                    ;;
            esac
        done < "$_DNSMASQ_BAK"
        rm -f "$_DNSMASQ_BAK" 2>/dev/null || true
    else
        _OLD_CBX_IP=$(uci -q get network.cubex_fakeip.gateway 2>/dev/null || uci -q get firewall.cubex_dnat.dest_ip 2>/dev/null || true)
        uci -q del_list dhcp.@dnsmasq[0].rebind_domain='198.18.0.0/15' 2>/dev/null || true
        uci -q delete dhcp.@dnsmasq[0].server 2>/dev/null || true
        uci set dhcp.@dnsmasq[0].noresolv='0' 2>/dev/null || true
        if [ -n "$_OLD_CBX_IP" ]; then
            for _opt in $(uci -q get dhcp.lan.dhcp_option 2>/dev/null); do
                [ "$_opt" = "6,${_OLD_CBX_IP}" ] && uci -q del_list dhcp.lan.dhcp_option="$_opt" || true
            done
        fi
    fi
    uci commit dhcp >/dev/null 2>&1 || true
    /etc/init.d/dnsmasq reload >/dev/null 2>&1 || true
fi
if command -v ip >/dev/null 2>&1; then
    while ip rule del table 2022 >/dev/null 2>&1; do :; done
    for _ow_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        while ip rule del iif "$_ow_tdev" >/dev/null 2>&1; do :; done
    done
    while ip -6 rule del table 2022 >/dev/null 2>&1; do :; done
    ip route flush table 2022 >/dev/null 2>&1 || true
    ip -6 route flush table 2022 >/dev/null 2>&1 || true
    for _ow_tdev in cubex-tun cubex-tun-a cubex-tun-b $(ip -o link show 2>/dev/null | awk -F': ' '{print $2}' | cut -d@ -f1 | grep -E '^cubex-tun' || true); do
        for _ow_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
            ip route del "$_ow_cidr" dev "$_ow_tdev" >/dev/null 2>&1 || true
        done
        ip -6 route del fc00::/18 dev "$_ow_tdev" >/dev/null 2>&1 || true
        ip link del "$_ow_tdev" >/dev/null 2>&1 || true
    done
    for _ow_cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        ip route del "$_ow_cidr" 2>/dev/null || true
    done
    ip -6 route del fc00::/18 2>/dev/null || true
fi
if command -v conntrack >/dev/null 2>&1; then
    for _ow_ct in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        conntrack -D -d "$_ow_ct" >/dev/null 2>&1 || true
        conntrack -D -s "$_ow_ct" >/dev/null 2>&1 || true
    done
fi
if command -v nft >/dev/null 2>&1; then
    nft delete table inet cubex >/dev/null 2>&1 || true
    nft delete table inet cubex_symbiotic >/dev/null 2>&1 || true
    nft delete chain inet fw4 cubex_flow_exempt 2>/dev/null || true
    for _nh in $(nft -a list chain inet fw4 forward 2>/dev/null | awk '/198\.18\.0\.0\/15|198\.18\.0\.0\/16|198\.19\.0\.0\/16/ && /return/ {for(i=1;i<=NF;i++) if($i=="handle") print $(i+1)}'); do
        nft delete rule inet fw4 forward handle "$_nh" 2>/dev/null || true
    done
fi
if command -v iptables >/dev/null 2>&1; then
    for _ow_fw in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        iptables -D FORWARD -d "$_ow_fw" -j ACCEPT 2>/dev/null || true
        iptables -D FORWARD -s "$_ow_fw" -j ACCEPT 2>/dev/null || true
    done
fi
rm -f "${OW_DATA_DIR}/uninstall.sh" "${OW_DATA_DIR}/install.manifest.json" 2>/dev/null || true
if [ "$PURGE_DATA" -eq 1 ]; then
    rm -rf "${OW_DATA_DIR}" 2>/dev/null || true
    printf '%s\n' "[CubeX] OpenWrt Docker uninstall complete (data purged)."
else
    printf '%s\n' "[CubeX] OpenWrt Docker uninstall complete. Config/data preserved in ${OW_DATA_DIR} (pass --purge to delete)."
fi
EOF
    chmod 755 "${OW_DATA_DIR}/uninstall.sh"

    if ! cubex_verify_panel_alive "${CUBEX_IP}" "${OW_PORT}" "15" "docker exec ${CONTAINER_NAME}"; then
        msg "${RED}========================================================================${NC}"
        msg "${RED}❌ [存活校验失败] 容器 ${CONTAINER_NAME} 的 ${OW_PORT} 控制端口未就绪！${NC}"
        msg "${YELLOW}--- 最近 20 行容器日志 ---${NC}"
        docker logs --tail 20 "${CONTAINER_NAME}" 2>&1 || true
        msg "${RED}========================================================================${NC}"
        exit 1
    fi

    msg "${GREEN}========================================================================${NC}"
    msg "${GREEN}🎉 恭喜！CubeX OpenWrt Docker 宿主共生系统已全自动部署并加固完毕！${NC}"
    msg "${GREEN}👉 CubeX Web 控制台驾驶舱: http://${CUBEX_IP}:${OW_PORT}${NC}"
    msg "${GREEN}👉 主路由 OpenWrt 网关管理: http://${ROUTER_IP}${NC}"
    msg "${GREEN}👉 干净卸载器已落盘      : sh ${OW_DATA_DIR}/uninstall.sh [--purge]${NC}"
    msg "${YELLOW}💡 提示: 进入 CubeX 控制台联动主路由时，【宿主/主路由 IP】填写 OpenWrt IP (${ROUTER_IP})，切勿误填 CubeX 自身 IP (${CUBEX_IP})！${NC}"
    msg "${YELLOW}请从另一台 LAN 设备验证面板与 DNS。Hyper-V 需允许 LAN 虚拟网卡使用容器 MAC（MAC 地址欺骗）。${NC}"
    msg "${GREEN}========================================================================${NC}"
}
