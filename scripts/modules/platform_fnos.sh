# CubeX 飞牛 fnOS 专属 Docker 部署模块 (POSIX sh)
run_platform_fnos() {
    msg "${CYAN}=================================================================${NC}"
    msg "${CYAN}  🌌 CubeX ${CUSTOM_VER:-${REL_TAG:-${CUBEX_DEFAULT_TAG}}} · 飞牛 fnOS 专属宿主共生透明网关部署${NC}"
    msg "${CYAN}  🛡️ 网关与DNS统一协同 · 全家终端零改动 · 全链路自愈${NC}"
    msg "${CYAN}=================================================================${NC}"

    if [ "$(id -u)" -ne 0 ]; then
        msg "${RED}❌ 请使用 root 权限或 sudo 运行此脚本！${NC}"
        exit 1
    fi

    if ! command -v docker >/dev/null 2>&1; then
        msg "${RED}❌ 未检测到 Docker 环境，请先在飞牛应用中心安装 Docker！${NC}"
        exit 1
    fi

    detect_target_arch
    cubex_preflight_check_deps
    _fnos_port="${PORT:-${CUBEX_PORT:-2026}}"
    if ! docker ps -a --format '{{.Names}}' | grep -Eq '^cubex$'; then
        _fnos_port_busy=0
        if command -v ss >/dev/null 2>&1 && ss -ltn 2>/dev/null | awk '{print $4}' | grep -Eq ":${_fnos_port}$"; then
            _fnos_port_busy=1
        elif command -v netstat >/dev/null 2>&1 && netstat -ltn 2>/dev/null | awk '{print $4}' | grep -Eq ":${_fnos_port}$"; then
            _fnos_port_busy=1
        fi
        if [ "$_fnos_port_busy" -eq 1 ]; then
            msg "${YELLOW}⚠️ 检测到宿主端口 :${_fnos_port} 已被其他进程占用！可通过 PORT=<端口> 避让（例如 PORT=2028），避免与飞牛服务冲突。${NC}"
        fi
    fi

    _fnos_def_route=$(ip route show default 2>/dev/null | head -n 1 || true)
    _fnos_gw=$(printf '%s\n' "$_fnos_def_route" | awk '{print $3}' || true)
    _fnos_iface=$(printf '%s\n' "$_fnos_def_route" | awk '{print $5}' || true)
    _fnos_host_ip=""
    if [ -n "$_fnos_iface" ]; then
        _fnos_host_ip=$(ip -4 addr show "$_fnos_iface" 2>/dev/null | awk '/inet /{print $2}' | cut -d/ -f1 | head -n 1 || true)
    fi
    if [ -z "$_fnos_host_ip" ]; then
        _fnos_host_ip=$(ip route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++)if($i=="src")print $(i+1)}' | head -n 1 || true)
    fi

    msg "${GREEN}✓ 动态网络探查成功:${NC}"
    msg "  * 飞牛 NAS IP   : ${YELLOW}${_fnos_host_ip:-自动获取}${NC}"
    msg "  * 主路由网关 IP : ${YELLOW}${_fnos_gw:-自动获取}${NC}"
    msg "  * 物理网络接口  : ${YELLOW}${_fnos_iface:-默认}${NC}"

    if [ -n "${CUSTOM_DIR:-}" ]; then
        _fnos_storage="$CUSTOM_DIR"
    else
        _fnos_storage=$(cubex_resolve_fnos_dir)
    fi

    msg "  * 数据持久化路径: ${YELLOW}${_fnos_storage} (v10 单卷 -> /app/store)${NC}"
    mkdir -p "${_fnos_storage}/etc/rules" "${_fnos_storage}/data"

    # Legacy dual-volume upgrade detection: if existing container mapped /app/etc or /app/data elsewhere, preserve non-destructively
    if docker ps -a --format '{{.Names}}' | grep -Eq '^cubex$'; then
        cubex_backup_before_v10_migration "$_fnos_storage" "$_fnos_storage" || true
        _fnos_old_etc=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/app/etc"}}{{.Source}}{{end}}{{end}}' cubex 2>/dev/null || true)
        _fnos_old_data=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/app/data"}}{{.Source}}{{end}}{{end}}' cubex 2>/dev/null || true)
        if [ -n "$_fnos_old_etc" ] && [ -d "$_fnos_old_etc" ] && [ "$_fnos_old_etc" != "${_fnos_storage}/etc" ]; then
            msg "${CYAN}📦 检测到旧版 /app/etc 挂载 (${_fnos_old_etc})，正在无损汇入单卷目录...${NC}"
            cubex_copy_missing_tree "$_fnos_old_etc" "${_fnos_storage}/etc"
        fi
        if [ -n "$_fnos_old_data" ] && [ -d "$_fnos_old_data" ] && [ "$_fnos_old_data" != "${_fnos_storage}/data" ]; then
            msg "${CYAN}📦 检测到旧版 /app/data 挂载 (${_fnos_old_data})，正在无损汇入单卷目录...${NC}"
            cubex_copy_missing_tree "$_fnos_old_data" "${_fnos_storage}/data"
        fi
    fi

    if [ ! -c /dev/net/tun ]; then
        msg "${YELLOW}🔧 正在初始化 /dev/net/tun 虚拟网卡通道...${NC}"
        mkdir -p /dev/net
        mknod /dev/net/tun c 10 200 2>/dev/null || true
        chmod 666 /dev/net/tun 2>/dev/null || true
    fi
    modprobe tun 2>/dev/null || true

    _fnos_tag="${CUSTOM_VER:-${REL_TAG:-}}"
    if [ -z "$_fnos_tag" ] && [ "${OFFLINE_MODE:-0}" -ne 1 ]; then
        cubex_resolve_latest_tag ""
        _fnos_tag="${REL_TAG:-${CUBEX_DEFAULT_TAG}}"
    fi
    [ -z "$_fnos_tag" ] && _fnos_tag="${CUBEX_DEFAULT_TAG}"
    case "$_fnos_tag" in
        [0-9]*) _fnos_tag="v${_fnos_tag}" ;;
    esac
    _fnos_img="fyasshole/cubex:${_fnos_tag}"

    msg "${GREEN}🚀 正在准备运行镜像 ${_fnos_img} (离线包 -> 精确版本 Registry -> GitHub 镜像)...${NC}"
    if ! cubex_pull_or_load_docker_image "$TARGET_ARCH" "${CUSTOM_PKG:-}" "$_fnos_tag" "${OFFLINE_MODE:-0}" "$_fnos_img"; then
        msg "${RED}❌ 无法获取 CubeX 运行镜像！(已保留现有运行容器不变)${NC}"
        msg "${YELLOW}💡 建议: 请上传 CubeX-*-docker-${TARGET_ARCH}.tar.gz 至 /tmp 后通过 --pkg=... 或 --offline 安装。${NC}"
        exit 1
    fi

    if docker ps -a --format '{{.Names}}' | grep -Eq '^cubex$'; then
        msg "${YELLOW}🔄 新镜像已就绪，正在平滑替换现有 CubeX 容器...${NC}"
        docker stop cubex >/dev/null 2>&1 || true
        docker rm cubex >/dev/null 2>&1 || true
    fi

    cubex_write_install_manifest \
        "${_fnos_storage}/install.manifest.json" \
        "${REL_TAG:-${CUBEX_DEFAULT_TAG}}" \
        "fnos" \
        "docker" \
        "${_fnos_storage}" \
        "single_store" \
        "/app/store" \
        "/app/store/data" \
        "/app/store/etc" \
        "${_fnos_port}" \
        "host"

    cubex_detect_memory_tier

    msg "${GREEN}🚀 正在启动 CubeX 宿主共生容器 (自适应内存配额: GOMEMLIMIT=${HOST_GOMEMLIMIT}, GOGC=${HOST_GOGC})...${NC}"
    docker run -d \
      --name cubex \
      --restart always \
      --net=host \
      --privileged \
      --cap-add=NET_ADMIN \
      --cap-add=NET_RAW \
      --device /dev/net/tun:/dev/net/tun \
      -v "${_fnos_storage}:/app/store" \
      -v /etc/localtime:/etc/localtime:ro \
      -e TZ=Asia/Shanghai \
      -e CUBEX_ENV=production \
      -e CUBEX_STORAGE_MODE=single_store \
      -e CUBEX_HOST_PLATFORM=fnos \
      -e CUBEX_DEPLOY_METHOD=docker \
      -e GOMEMLIMIT="${HOST_GOMEMLIMIT}" \
      -e GOGC="${HOST_GOGC}" \
      -e CUBEX_PORT=${_fnos_port} \
      -e CUBEX_LISTEN=:${_fnos_port} \
      "${_fnos_img}"

    cubex_write_unix_uninstaller "$_fnos_storage" "docker" "cubex" "${_fnos_storage}/install.manifest.json"

    if ! cubex_verify_panel_alive "${_fnos_host_ip:-127.0.0.1}" "$_fnos_port" "15" "docker exec cubex"; then
        msg "${RED}=================================================================${NC}"
        msg "${RED}❌ [存活校验失败] 飞牛 fnOS 容器已启动但 ${_fnos_port} 端口未就绪！${NC}"
        msg "${YELLOW}--- 最近 20 行容器日志 ---${NC}"
        docker logs --tail 20 cubex 2>&1 || true
        msg "${RED}=================================================================${NC}"
        exit 1
    fi

    msg "\n${GREEN}=================================================================${NC}"
    msg "${GREEN}  🎉 恭喜！CubeX ${REL_TAG:-${CUBEX_DEFAULT_TAG}} 在飞牛 fnOS 上启动成功！${NC}"
    msg "${GREEN}=================================================================${NC}"
    msg "👉 Web 控制台访问入口: ${CYAN}http://${_fnos_host_ip:-127.0.0.1}:${_fnos_port}${NC}"
    msg "👉 干净卸载器已落盘  : ${YELLOW}sh ${_fnos_storage}/uninstall.sh [--purge]${NC}"
    _fnos_5666_ok=0
    if command -v curl >/dev/null 2>&1 && curl -fsS -m 2 -o /dev/null "http://127.0.0.1:5666/" 2>/dev/null; then
        _fnos_5666_ok=1
    elif command -v ss >/dev/null 2>&1 && ss -ltn 2>/dev/null | grep -Eq ':5666[[:space:]]'; then
        _fnos_5666_ok=1
    fi
    if [ "$_fnos_5666_ok" -eq 1 ]; then
        msg "👉 飞牛管理页存活检查: ${GREEN}http://${_fnos_host_ip:-127.0.0.1}:5666 运行正常（CubeX 严守不占用 :80/:5666）${NC}"
    else
        msg "${YELLOW}⚠️ 检测到飞牛管理页 :5666 当前未监听（若升级前曾误用旧版镜像占用了 :80，请执行：systemctl restart trim_nginx 即可恢复飞牛桌面）${NC}"
    fi
    msg "👉 主路由联动两步法:"
    msg "   1. 登录控制台【宿主共生】输入 RouterOS / 爱快凭据，点击一键自愈；"
    msg "   2. 全屋终端保持默认 DHCP，网关+DNS全指主路由，永不断线！"
}
