# CubeX Linux / 通用宿主 (Docker 与 Native Systemd/OpenRC) 部署模块 (POSIX sh)
run_platform_linux() {
    clear 2>/dev/null || true
    cat << "EOF"
  ██████╗██╗   ██╗██████╗ ███████╗██╗  ██╗
 ██╔════╝██║   ██║██╔══██╗██╔════╝╚██╗██╔╝
 ██║     ██║   ██║██████╔╝█████╗   ╚███╔╝ 
 ██║     ██║   ██║██╔══██╗██╔══╝   ██╔██╗ 
 ╚██████╗╚██████╔╝██████╔╝███████╗██╔╝ ██╗
  ╚═════╝ ╚═════╝ ╚═════╝ ╚══════╝╚═╝  ╚═╝
 🌌 次世代双擎高可用旁路网关系统 · 软路由的天花板
 [Engine: Mihomo × sing-box v1.14+]
EOF
    echo ""

    if [ "$(id -u)" -ne 0 ]; then
        msg "${RED}❌ 错误: 此安装脚本需要 root 超级用户权限执行。${NC}"
        msg "${YELLOW}👉 请使用: sudo sh $0${NC}"
        exit 1
    fi
    cubex_preflight_check_deps
    _lin_p53=""
    if command -v ss >/dev/null 2>&1; then
        _lin_p53=$(ss -lntup 2>/dev/null | awk '$5 ~ /:53$/ && $0 !~ /mihomo|sing-box|cubexd/ {print; exit}' || true)
    elif command -v netstat >/dev/null 2>&1; then
        _lin_p53=$(netstat -lntup 2>/dev/null | awk '$4 ~ /:53$/ && $0 !~ /mihomo|sing-box|cubexd/ {print; exit}' || true)
    fi
    if [ -n "$_lin_p53" ]; then
        msg "${YELLOW}⚠️ [预检提示] 检测到宿主机 :53 端口已被占用 (常见为 systemd-resolved / dnsmasq)，安装不会粗暴终止进程；部署后可在 Web 控制台【环境体检】一键安全切换或改用 :1053。${NC}"
    fi

    detect_target_arch
    msg "${GREEN}🔍 检测到处理器架构: ${BOLD}${TARGET_ARCH}${NC}"
    ensure_linux_base_tools
    detect_host_topology_and_platform

    msg "${CYAN}🖥️  检测到宿主平台: ${BOLD}${DETECTED_HOST_NAME}${NC}"
    msg "${BLUE}📁 自动匹配推荐部署路径: ${BOLD}${DEFAULT_INSTALL_DIR}${NC}"
    if [ "$IS_IKUAI_GATEWAY" -eq 1 ]; then
        msg "${PURPLE}🚀 嗅探到上级主路由为: ${BOLD}爱快 iKuai 企业级路由 (${DEFAULT_GW})${NC}"
        msg "${CYAN}💡 【爱快宿主共生建议】: 部署完成后，在 CubeX 驾驶舱【宿主共生凭据】中填入爱快 IP (${DEFAULT_GW}) 与管理密码，系统将全自动下发 198.18.0.0/15 静态回指与透明分流（终端网关与 DHCP DNS 保持指向爱快主路由）！${NC}"
    fi

    [ -n "$CUSTOM_DIR" ] && DEFAULT_INSTALL_DIR="$CUSTOM_DIR"
    INSTALL_DIR="${DEFAULT_INSTALL_DIR}"

    if [ "$AUTO_CONFIRM" -eq 0 ]; then
        if [ ! -t 0 ] || [ ! -e /dev/tty ]; then
            AUTO_CONFIRM=1
        fi
    fi

    if [ "$AUTO_CONFIRM" -eq 0 ]; then
        echo ""
        msg "${BOLD}请选择或确认安装目录:${NC} (直接回车保持默认)"
        prompt_read "安装路径 [${DEFAULT_INSTALL_DIR}]: "
        INPUT_DIR="$REPLY"
        if [ -n "$INPUT_DIR" ]; then
            CLEAN_DIR=$(printf '%s\n' "$INPUT_DIR" | tr -d '\r\n' | grep -E '^/[a-zA-Z0-9_\.\/-]+$' || true)
            if [ -n "$CLEAN_DIR" ]; then
                INSTALL_DIR="$CLEAN_DIR"
            else
                INSTALL_DIR="$DEFAULT_INSTALL_DIR"
            fi
        fi

        if [ "$DETECTED_HOST" = "fnos" ]; then
            msg "${GREEN}✨ 已应用飞牛推荐持久化目录: ${INSTALL_DIR}${NC}"
        fi

        if [ -z "$DEPLOY_MODE" ]; then
            echo ""
            msg "${BOLD}请选择运行部署模式:${NC}"
            msg "  ${CYAN}1) Docker 容器化部署 (推荐 · 隔离性好 · 通用 Linux / 飞牛 NAS 适用)${NC}"
            msg "  ${PURPLE}2) 原生单二进制 Systemd/OpenRC 守护部署 (纯粹裸跑 · 极致轻量低开销 · 极客首选)${NC}"
            prompt_read "请输入选项 [1/2, 默认 1]: "
            case "$REPLY" in
                2) DEPLOY_MODE="native" ;;
                *) DEPLOY_MODE="docker" ;;
            esac
        fi
    else
        if [ -z "$DEPLOY_MODE" ]; then
            if command -v docker >/dev/null 2>&1; then
                DEPLOY_MODE="docker"
            else
                DEPLOY_MODE="native"
            fi
        fi
    fi

    msg "\n${YELLOW}⚙️  [1/4] 执行宿主底层网络协议栈加固 (开启内核转发与网络缓冲区优化)...${NC}"
    apply_linux_netstack_tuning

    msg "${YELLOW}📁 [2/4] 初始化目录与数据包释放 (${INSTALL_DIR})...${NC}"
    if [ "$INSTALL_DIR" = "/opt/cubex" ]; then
        if [ -L /opt/cubex ]; then
            rm -f /opt/cubex 2>/dev/null || true
        fi
        mkdir -p /opt/cubex/bin /opt/cubex/etc/rules /opt/cubex/data
        if [ -d /opt/CubeX ] && [ ! -L /opt/CubeX ]; then
            cubex_copy_missing_tree /opt/CubeX/data /opt/cubex/data
            cubex_copy_missing_tree /opt/CubeX/etc /opt/cubex/etc
            [ -d /opt/CubeX/store ] && cubex_copy_missing_tree /opt/CubeX/store /opt/cubex/store
            [ -f /opt/CubeX/install.manifest.json ] && [ ! -f /opt/cubex/install.manifest.json ] && cp -f /opt/CubeX/install.manifest.json /opt/cubex/install.manifest.json 2>/dev/null || true
            mv /opt/CubeX "/opt/CubeX.migrated.$(date +%s)" 2>/dev/null || true
        fi
        [ -e /opt/CubeX ] || ln -s /opt/cubex /opt/CubeX 2>/dev/null || true
    else
        mkdir -p "$INSTALL_DIR/bin" "$INSTALL_DIR/etc/rules" "$INSTALL_DIR/data"
    fi

    _pl_script_dir=$(dirname -- "$0" 2>/dev/null || printf '%s\n' ".")
    CURRENT_SCRIPT_DIR=$(cd "$_pl_script_dir" 2>/dev/null && pwd -P || pwd -P)
    _pl_install_etc_abs=""
    if [ -d "$INSTALL_DIR/etc" ]; then
        _pl_install_etc_abs=$(cd "$INSTALL_DIR/etc" 2>/dev/null && pwd -P || true)
    fi
    SRC_ETC=""
    for _pl_cand in "$CURRENT_SCRIPT_DIR/../etc" "$CURRENT_SCRIPT_DIR/etc" "./etc"; do
        [ -d "$_pl_cand" ] || continue
        _pl_cand_abs=$(cd "$_pl_cand" 2>/dev/null && pwd -P || true)
        [ -n "$_pl_cand_abs" ] || continue
        _pl_cand_parent=$(dirname -- "$_pl_cand_abs" 2>/dev/null || true)
        case "$_pl_cand_abs" in
            "/"|"/etc") continue ;;
        esac
        if [ "$_pl_cand_parent" = "/" ]; then
            continue
        fi
        if [ -n "$_pl_install_etc_abs" ] && [ "$_pl_cand_abs" = "$_pl_install_etc_abs" ]; then
            continue
        fi
        if [ -d "$_pl_cand_abs/rules" ] && { \
            [ -f "$_pl_cand_parent/meta.json" ] || \
            [ -f "$_pl_cand_parent/bin/cubexd" ] || \
            [ -f "$_pl_cand_parent/data/config.ir.json" ] || \
            [ -f "$_pl_cand_abs/GeoIP.dat" ] || \
            [ -f "$_pl_cand_abs/geosite.dat" ]; }; then
            SRC_ETC="$_pl_cand_abs"
            break
        fi
    done
    if [ -n "$SRC_ETC" ]; then
        for _pl_item in "$SRC_ETC"/*; do
            [ -e "$_pl_item" ] || continue
            _pl_base=$(basename "$_pl_item")
            case "$_pl_base" in
                config.yaml|config.json)
                    [ -e "$INSTALL_DIR/etc/$_pl_base" ] || cp -r "$_pl_item" "$INSTALL_DIR/etc/"
                    ;;
                *)
                    cp -r "$_pl_item" "$INSTALL_DIR/etc/"
                    ;;
            esac
        done
    fi

    if [ "$DETECTED_HOST" = "fnos" ]; then
        chown -R 1000:1000 "$INSTALL_DIR" 2>/dev/null || true
    fi

    if [ "$DEPLOY_MODE" = "docker" ]; then
        msg "${YELLOW}🐳 [3/4] 正在配置 Docker 容器化主旁一体网关...${NC}"
        if ! command -v docker >/dev/null 2>&1; then
            msg "${RED}⚠️  检测到当前系统未安装 Docker，正在自动降级为原生单二进制守护部署...${NC}"
            DEPLOY_MODE="native"
        fi
    fi

    APP_PORT="${PORT:-${CUBEX_PORT:-2026}}"
    if command -v ss >/dev/null 2>&1; then
        if ss -tuln | grep -q ":${APP_PORT} "; then
            if docker ps 2>/dev/null | grep -q "cubex" || (command -v systemctl >/dev/null 2>&1 && (systemctl is-active --quiet cubex 2>/dev/null || systemctl is-active --quiet cubexd 2>/dev/null)) || pgrep -x cubexd >/dev/null 2>&1; then
                msg "${CYAN}💡 检测到已有 CubeX 运行于端口 ${APP_PORT}，将执行平滑替换升级...${NC}"
            else
                msg "${YELLOW}⚠️ 宿主端口 ${APP_PORT} 已被其他应用占用，启动智能空闲端口探查...${NC}"
                while ss -tuln | grep -q ":${APP_PORT} "; do
                    APP_PORT=$((APP_PORT + 1))
                done
                msg "${GREEN}✅ 自动切换至空闲可用端口: ${APP_PORT}${NC}"
            fi
        fi
    fi

    MANIFEST_PATH="${INSTALL_DIR}/install.manifest.json"
    if [ "$DEPLOY_MODE" = "docker" ]; then
        DOCKER_STORE_DIR="${INSTALL_DIR}/store"
        MANIFEST_PATH="${DOCKER_STORE_DIR}/install.manifest.json"
        cubex_backup_before_v10_migration "$INSTALL_DIR" "$DOCKER_STORE_DIR" || true
        mkdir -p "${DOCKER_STORE_DIR}/data" "${DOCKER_STORE_DIR}/etc/rules"

        if docker ps -a --format '{{.Names}}' | grep -Eq '^cubex$'; then
            _pl_old_etc=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/app/etc"}}{{.Source}}{{end}}{{end}}' cubex 2>/dev/null || true)
            _pl_old_data=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/app/data"}}{{.Source}}{{end}}{{end}}' cubex 2>/dev/null || true)
            if [ -n "$_pl_old_etc" ] && [ -d "$_pl_old_etc" ] && [ "$_pl_old_etc" != "${DOCKER_STORE_DIR}/etc" ]; then
                cubex_copy_missing_tree "$_pl_old_etc" "${DOCKER_STORE_DIR}/etc"
            fi
            if [ -n "$_pl_old_data" ] && [ -d "$_pl_old_data" ] && [ "$_pl_old_data" != "${DOCKER_STORE_DIR}/data" ]; then
                cubex_copy_missing_tree "$_pl_old_data" "${DOCKER_STORE_DIR}/data"
            fi
        fi
        cubex_converge_single_store_links "$INSTALL_DIR" "$DOCKER_STORE_DIR" || true

        _pl_tag="${CUSTOM_VER:-${REL_TAG:-}}"
        if [ -z "$_pl_tag" ] && [ "${OFFLINE_MODE:-0}" -ne 1 ]; then
            cubex_resolve_latest_tag ""
            _pl_tag="${REL_TAG:-${CUBEX_DEFAULT_TAG}}"
        fi
        [ -z "$_pl_tag" ] && _pl_tag="${CUBEX_DEFAULT_TAG}"
        case "$_pl_tag" in
            [0-9]*) _pl_tag="v${_pl_tag}" ;;
        esac
        _pl_img="fyasshole/cubex:${_pl_tag}"
        msg "${CYAN}💡 正在准备精确版本 Docker 镜像 ${_pl_img} (本地离线包 -> 国内 Registry -> GitHub Release)...${NC}"
        if ! cubex_pull_or_load_docker_image "$TARGET_ARCH" "${CUSTOM_PKG:-}" "$_pl_tag" "${OFFLINE_MODE:-0}" "$_pl_img"; then
            msg "${RED}❌ 无法获取 CubeX Docker 运行镜像！(已保留现有运行容器不变)${NC}"
            msg "${YELLOW}💡 建议: 请检查网络或下载 CubeX-*-docker-${TARGET_ARCH}.tar.gz 后通过 --pkg= 指定离线安装。${NC}"
            exit 1
        fi

        if [ -n "${CUSTOM_VER:-}" ] && [ -z "${REL_TAG:-}" ]; then
            REL_TAG="$CUSTOM_VER"
        fi
        cubex_write_install_manifest \
            "${MANIFEST_PATH}" \
            "${REL_TAG:-${CUBEX_DEFAULT_TAG}}" \
            "linux" \
            "docker" \
            "${INSTALL_DIR}" \
            "single_store" \
            "/app/store" \
            "/app/store/data" \
            "/app/store/etc" \
            "${APP_PORT}" \
            "host"

        cat <<EOF > "$INSTALL_DIR/docker-compose.yml"
services:
  cubex:
    image: ${_pl_img}
    container_name: cubex
    restart: unless-stopped
    network_mode: host
    cap_add:
      - NET_ADMIN
      - NET_BIND_SERVICE
      - SYS_MODULE
    devices:
      - /dev/net/tun:/dev/net/tun
    volumes:
      - ./store:/app/store
      - /etc/timezone:/etc/timezone:ro
      - /etc/localtime:/etc/localtime:ro
    environment:
      - TZ=Asia/Shanghai
      - CUBEX_PORT=${APP_PORT}
      - CUBEX_LISTEN=:${APP_PORT}
      - CUBEX_STORAGE_MODE=single_store
      - CUBEX_HOST_PLATFORM=${DETECTED_HOST}
      - CUBEX_DEPLOY_METHOD=docker
      - GOMEMLIMIT=${HOST_GOMEMLIMIT}
      - GOGC=${HOST_GOGC}
    logging:
      driver: "json-file"
      options:
        max-size: "10m"
        max-file: "3"
EOF
        msg "${GREEN}✅ 已生成 docker-compose.yml 配置文件 (v10 单卷 /app/store · 内存配额: ${HOST_GOMEMLIMIT})${NC}"
        cd "$INSTALL_DIR"
        if command -v docker-compose >/dev/null 2>&1; then
            docker-compose down 2>/dev/null || true
            docker-compose up -d
        elif docker compose version >/dev/null 2>&1; then
            docker compose down 2>/dev/null || true
            docker compose up -d
        else
            docker stop cubex 2>/dev/null || true
            docker rm cubex 2>/dev/null || true
            docker run -d \
              --name cubex \
              --restart unless-stopped \
              --network host \
              --cap-add NET_ADMIN \
              --cap-add NET_BIND_SERVICE \
              --device /dev/net/tun:/dev/net/tun \
              -v "$DOCKER_STORE_DIR:/app/store" \
              -e TZ=Asia/Shanghai \
              -e CUBEX_PORT=${APP_PORT} \
              -e CUBEX_LISTEN=:${APP_PORT} \
              -e CUBEX_STORAGE_MODE=single_store \
              -e CUBEX_HOST_PLATFORM=${DETECTED_HOST} \
              -e CUBEX_DEPLOY_METHOD=docker \
              -e GOMEMLIMIT=${HOST_GOMEMLIMIT} \
              -e GOGC=${HOST_GOGC} \
              "${_pl_img}" || true
        fi
    else
        msg "${PURPLE}⚡ [3/4] 正在配置原生单二进制 Systemd/OpenRC 守护进程 (v10 单卷存储)...${NC}"
        NATIVE_STORE_DIR="${INSTALL_DIR}/store"
        MANIFEST_PATH="${NATIVE_STORE_DIR}/install.manifest.json"
        if [ -f "${INSTALL_DIR}/install.manifest.json" ] && [ ! -f "${MANIFEST_PATH}" ]; then
            mkdir -p "${NATIVE_STORE_DIR}" 2>/dev/null || true
            cp -p "${INSTALL_DIR}/install.manifest.json" "${MANIFEST_PATH}" 2>/dev/null || true
        fi
        cubex_backup_before_v10_migration "$INSTALL_DIR" "$NATIVE_STORE_DIR" || true
        mkdir -p "${NATIVE_STORE_DIR}/data" "${NATIVE_STORE_DIR}/etc/rules" 2>/dev/null || true

        NEED_DOWNLOAD=1
        LOCAL_ZIP=""
        if [ -n "${CUSTOM_PKG:-}" ]; then
            if [ ! -f "$CUSTOM_PKG" ] || [ ! -r "$CUSTOM_PKG" ] || ! zip_is_valid "$CUSTOM_PKG"; then
                msg "${RED}❌ 指定的离线发布包不存在、不可读或 CRC 校验损坏: ${CUSTOM_PKG}${NC}" >&2
                exit 1
            fi
            LOCAL_ZIP="$CUSTOM_PKG"
        else
            LOCAL_ZIP=$(cubex_pick_latest_file \
                "$CURRENT_SCRIPT_DIR/../dist/release/CubeX-"*"-linux-$TARGET_ARCH.zip" \
                "$CURRENT_SCRIPT_DIR/../dist/CubeX-"*"-linux-$TARGET_ARCH.zip" \
                "./dist/release/CubeX-"*"-linux-$TARGET_ARCH.zip" \
                "./dist/CubeX-"*"-linux-$TARGET_ARCH.zip" \
                "/root/CubeX-"*"-linux-$TARGET_ARCH.zip" \
                "/tmp/CubeX-"*"-linux-$TARGET_ARCH.zip")
        fi
        if [ -n "$LOCAL_ZIP" ] && [ -f "$LOCAL_ZIP" ] && zip_is_valid "$LOCAL_ZIP"; then
            msg "${GREEN}📦 发现本地发行归档包 (${LOCAL_ZIP})，直接 0 秒解压部署...${NC}"
            if command -v systemctl >/dev/null 2>&1; then systemctl stop cubex cubexd 2>/dev/null || true; fi
            if command -v rc-service >/dev/null 2>&1; then rc-service cubex stop 2>/dev/null || rc-service cubexd stop 2>/dev/null || true; fi
            pkill -x cubexd 2>/dev/null || killall cubexd 2>/dev/null || true
            pkill -x mihomo 2>/dev/null || killall mihomo 2>/dev/null || true
            pkill -x sing-box 2>/dev/null || killall sing-box 2>/dev/null || true
            cubex_converge_single_store_links "$INSTALL_DIR" "$NATIVE_STORE_DIR" || true
            cubex_extract_native_into_store "$LOCAL_ZIP" "$INSTALL_DIR" "$NATIVE_STORE_DIR"
            NEED_DOWNLOAD=0
        elif [ -f "$CURRENT_SCRIPT_DIR/../dist/cubexd-linux-$TARGET_ARCH" ]; then
            if command -v systemctl >/dev/null 2>&1; then systemctl stop cubex cubexd 2>/dev/null || true; fi
            if command -v rc-service >/dev/null 2>&1; then rc-service cubex stop 2>/dev/null || rc-service cubexd stop 2>/dev/null || true; fi
            pkill -x cubexd 2>/dev/null || killall cubexd 2>/dev/null || true
            pkill -x mihomo 2>/dev/null || killall mihomo 2>/dev/null || true
            pkill -x sing-box 2>/dev/null || killall sing-box 2>/dev/null || true
            cubex_converge_single_store_links "$INSTALL_DIR" "$NATIVE_STORE_DIR" || true
            rm -f "$INSTALL_DIR/bin/cubexd" 2>/dev/null || true
            cp "$CURRENT_SCRIPT_DIR/../dist/cubexd-linux-$TARGET_ARCH" "$INSTALL_DIR/bin/cubexd"
            NEED_DOWNLOAD=0
        fi

        if [ "$NEED_DOWNLOAD" -eq 1 ] && [ "${OFFLINE_MODE:-0}" -ne 1 ]; then
            msg "${CYAN}🌐 正在从 GitHub Releases 加速源拉取最新完整发布包 (无损迁入 store 单卷存储)...${NC}"
            cubex_resolve_latest_tag "${CUSTOM_VER:-}"
            ZIP_NAME="CubeX-${REL_TAG}-linux-${TARGET_ARCH}.zip"
            ZIP_URL="https://github.com/zyeyefyass/CubeX/releases/download/${REL_TAG}/${ZIP_NAME}"
            TMP_ZIP="/tmp/${ZIP_NAME}"

            if [ -s "$TMP_ZIP" ] && zip_is_valid "$TMP_ZIP"; then
                msg "${GREEN}📦 发现本地已缓存的完整归档: ${TMP_ZIP}，秒级解压部署...${NC}"
            else
                msg "${CYAN}   -> 正在通过国内多级高速镜像源智能轮询下载 ${ZIP_NAME} (无代理极速拉取)...${NC}"
                cubex_download_with_mirrors "$ZIP_URL" "$TMP_ZIP" "zip_is_valid" "1200" "0" || true
            fi

            if [ -s "$TMP_ZIP" ] && zip_is_valid "$TMP_ZIP"; then
                if command -v systemctl >/dev/null 2>&1; then systemctl stop cubex cubexd 2>/dev/null || true; fi
                if command -v rc-service >/dev/null 2>&1; then rc-service cubex stop 2>/dev/null || rc-service cubexd stop 2>/dev/null || true; fi
                pkill -x cubexd 2>/dev/null || killall cubexd 2>/dev/null || true
                pkill -x mihomo 2>/dev/null || killall mihomo 2>/dev/null || true
                pkill -x sing-box 2>/dev/null || killall sing-box 2>/dev/null || true
                cubex_converge_single_store_links "$INSTALL_DIR" "$NATIVE_STORE_DIR" || true
                cubex_extract_native_into_store "$TMP_ZIP" "$INSTALL_DIR" "$NATIVE_STORE_DIR"
                msg "${GREEN}✅ 完整归档已成功释放至 ${INSTALL_DIR} (单卷 store: ${NATIVE_STORE_DIR})${NC}"
            else
                msg "${RED}❌ 完整离线包 (${ZIP_NAME}) 全部镜像源拉取失败！（已保留现有服务与配置不变）${NC}"
                msg "${YELLOW}👉 国内无代理环境离线部署指引:${NC}"
                msg "   1. 从 GitHub Releases（或国内镜像）下载完整发布包: ${BOLD}${ZIP_NAME}${NC}"
                msg "   2. 将其上传放置到宿主机 ${BOLD}/tmp/${ZIP_NAME}${NC} 或 ${BOLD}/root/${ZIP_NAME}${NC}"
                msg "   3. 执行离线安装: ${CYAN}sh install.sh --platform=linux --native --pkg=/tmp/${ZIP_NAME} --offline${NC}"
                exit 1
            fi
        fi

        cubex_converge_single_store_links "$INSTALL_DIR" "$NATIVE_STORE_DIR" || true
        if [ -f "${INSTALL_DIR}/install.manifest.json" ] && [ ! -L "${INSTALL_DIR}/install.manifest.json" ]; then
            rm -f "${INSTALL_DIR}/install.manifest.json" 2>/dev/null || true
        fi

        chmod +x "$INSTALL_DIR/bin/"* 2>/dev/null || true
        if [ ! -f "$INSTALL_DIR/bin/cubexd" ] || [ ! -s "$INSTALL_DIR/bin/cubexd" ]; then
            msg "${RED}❌ 致命错误: 未能获取到有效的 cubexd 控制面二进制文件，请检查网络连接或权限后重试。${NC}"
            exit 1
        fi
        if [ ! -f "$INSTALL_DIR/bin/sing-box" ] && [ ! -f "$INSTALL_DIR/bin/mihomo" ]; then
            msg "${RED}❌ 致命错误: 双引擎核心文件 (sing-box / mihomo) 均缺失！${NC}"
            msg "${YELLOW}👉 解决建议: 请检查宿主网络/镜像源连接，或将完整的 CubeX-*-linux-${TARGET_ARCH}.zip 放置于 /tmp/ 目录后重新运行。${NC}"
            exit 1
        elif [ ! -f "$INSTALL_DIR/bin/sing-box" ] || [ ! -f "$INSTALL_DIR/bin/mihomo" ]; then
            msg "${YELLOW}⚠️ 警告: 检测到仅存在单一代理内核 (mihomo=$([ -f "$INSTALL_DIR/bin/mihomo" ] && echo OK || echo MISSING), sing-box=$([ -f "$INSTALL_DIR/bin/sing-box" ] && echo OK || echo MISSING))，双核热切换将受限！${NC}"
        fi

        mkdir -p /usr/local/bin 2>/dev/null || true
        if [ -f "$INSTALL_DIR/bin/cubex" ]; then
            ln -sf "$INSTALL_DIR/bin/cubex" /usr/local/bin/cubex 2>/dev/null || cp "$INSTALL_DIR/bin/cubex" /usr/local/bin/cubex 2>/dev/null || true
            chmod +x /usr/local/bin/cubex 2>/dev/null || true
        fi

        cubex_cleanup_legacy_service_units
        if command -v systemctl >/dev/null 2>&1 && [ -d /etc/systemd/system ]; then
            mkdir -p "$NATIVE_STORE_DIR/data/logs" 2>/dev/null || true
            cat <<EOF > /etc/systemd/system/cubex.service
[Unit]
Description=CubeX Dual-Engine Cyber Gateway Daemon
After=network.target network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
WorkingDirectory=$INSTALL_DIR
ExecStart=$INSTALL_DIR/bin/cubexd -dir $INSTALL_DIR -listen :${APP_PORT}
StandardOutput=journal
StandardError=journal
SyslogIdentifier=cubexd
Restart=always
RestartSec=2s
LimitNOFILE=65535
Environment=CUBEX_STORAGE_MODE=single_store
Environment=CUBEX_STORE_DIR=${NATIVE_STORE_DIR}
Environment=GOMEMLIMIT=${HOST_GOMEMLIMIT}
Environment=GOGC=${HOST_GOGC}

[Install]
WantedBy=multi-user.target
EOF
            systemctl daemon-reload
            systemctl enable cubex >/dev/null 2>&1 || true
            systemctl restart cubex || true
            msg "${GREEN}✅ systemd 服务已注册并启动 (/etc/systemd/system/cubex.service, 单卷: ${NATIVE_STORE_DIR}, 软上限: ${HOST_GOMEMLIMIT})${NC}"
        elif command -v rc-service >/dev/null 2>&1 || [ -d /etc/init.d ]; then
            cat <<EOF > /etc/init.d/cubex
#!/sbin/openrc-run
name="cubex"
description="CubeX System Control Plane Daemon"
command="$INSTALL_DIR/bin/cubexd"
command_args="-dir $INSTALL_DIR -listen :${APP_PORT}"
directory="$INSTALL_DIR"
supervisor="supervise-daemon"
respawn_max=0
output_log="/var/log/cubex.log"
error_log="/var/log/cubex.err"

export CUBEX_STORAGE_MODE="single_store"
export CUBEX_STORE_DIR="${NATIVE_STORE_DIR}"
export GOMEMLIMIT="${HOST_GOMEMLIMIT}"
export GOGC="${HOST_GOGC}"
export GODEBUG="madvdontneed=1"
export TZ="Asia/Shanghai"

depend() {
    need net
    after firewall
}

start_pre() {
    rm -f "$INSTALL_DIR"/etc/cubex-tmp-* "$INSTALL_DIR"/data/cubex-tmp-* "${NATIVE_STORE_DIR}"/data/cubex-tmp-* 2>/dev/null || true
    local _buf_dir="/dev/shm"
    [ -d "\$_buf_dir" ] && [ -w "\$_buf_dir" ] || _buf_dir="/tmp"
    local _lf _sz _tmp
    for _lf in /var/log/cubex.log /var/log/cubex.err; do
        [ -f "\$_lf" ] || continue
        _sz=\$(wc -c < "\$_lf" 2>/dev/null || echo 0)
        case "\$_sz" in ''|*[!0-9]*) _sz=0 ;; esac
        if [ "\$_sz" -gt 10485760 ]; then
            _tmp="\${_buf_dir}/cubex_log_trim_\$\$"
            if tail -c 1048576 "\$_lf" > "\$_tmp" 2>/dev/null && cat "\$_tmp" > "\$_lf" 2>/dev/null; then
                :
            else
                : > "\$_lf" 2>/dev/null || true
            fi
            rm -f "\$_tmp" 2>/dev/null || true
        fi
    done
    return 0
}
EOF
            if [ -d /etc/logrotate.d ]; then
                cat << 'LR_EOF' > /etc/logrotate.d/cubex
/var/log/cubex.log /var/log/cubex.err {
    maxsize 10M
    rotate 2
    missingok
    notifempty
    compress
    copytruncate
}
LR_EOF
            fi
            chmod 755 /etc/init.d/cubex
            command -v rc-update >/dev/null 2>&1 && rc-update add cubex default >/dev/null 2>&1 || true
            command -v rc-service >/dev/null 2>&1 && { rc-service cubex restart >/dev/null 2>&1 || rc-service cubex start >/dev/null 2>&1 || true; }
            msg "${GREEN}✅ OpenRC 服务已注册并启动 (/etc/init.d/cubex, 单卷: ${NATIVE_STORE_DIR}, 软上限: ${HOST_GOMEMLIMIT})${NC}"
        else
            CUBEX_STORAGE_MODE=single_store CUBEX_STORE_DIR="${NATIVE_STORE_DIR}" GOMEMLIMIT="${HOST_GOMEMLIMIT}" GOGC="${HOST_GOGC}" GODEBUG="madvdontneed=1" nohup "$INSTALL_DIR/bin/cubexd" -dir "$INSTALL_DIR" -listen ":${APP_PORT}" </dev/null >/var/log/cubex.log 2>&1 &
            msg "${GREEN}✅ 后台守护进程已拉起 (PID: $!, 软上限: ${HOST_GOMEMLIMIT})${NC}"
        fi

        if [ -n "${CUSTOM_VER:-}" ] && [ -z "${REL_TAG:-}" ]; then
            REL_TAG="$CUSTOM_VER"
        elif [ -z "${REL_TAG:-}" ] && [ -f "${INSTALL_DIR}/meta.json" ]; then
            REL_TAG=$(cubex_manifest_get "${INSTALL_DIR}/meta.json" "version" || true)
        fi
        cubex_write_install_manifest \
            "${MANIFEST_PATH}" \
            "${REL_TAG:-${CUBEX_DEFAULT_TAG}}" \
            "linux" \
            "native" \
            "${INSTALL_DIR}" \
            "single_store" \
            "${NATIVE_STORE_DIR}" \
            "${NATIVE_STORE_DIR}/data" \
            "${NATIVE_STORE_DIR}/etc" \
            "${APP_PORT}" \
            "host"
    fi

    msg "${YELLOW}🔗 [4/4] 注册全局管理快捷指令 (cubex)...${NC}"
    mkdir -p /usr/local/bin 2>/dev/null || true
    CLI_INSTALLED=0
    for _pl_cli in "$INSTALL_DIR/bin/cubex" "$CURRENT_SCRIPT_DIR/../dist/cubex-linux-$TARGET_ARCH" "$CURRENT_SCRIPT_DIR/dist/cubex-linux-$TARGET_ARCH" "./dist/cubex-linux-$TARGET_ARCH"; do
        if [ -f "$_pl_cli" ]; then
            ln -sf "$_pl_cli" /usr/local/bin/cubex 2>/dev/null || cp "$_pl_cli" /usr/local/bin/cubex 2>/dev/null || true
            chmod +x /usr/local/bin/cubex 2>/dev/null || true
            CLI_INSTALLED=1
            break
        fi
    done

    if [ "$CLI_INSTALLED" -eq 0 ]; then
        cat <<EOF > /usr/local/bin/cubex
#!/bin/sh
APP_PORT="${APP_PORT}"
EOF
        cat << 'EOF' >> /usr/local/bin/cubex
ACTION="$1"
case "$ACTION" in
    status)
        if command -v docker >/dev/null 2>&1 && docker ps --format '{{.Names}}' | grep -q '^cubex$'; then
            docker ps --filter "name=cubex"
        elif command -v systemctl >/dev/null 2>&1; then
            systemctl status cubex --no-pager
        fi
        curl -s http://127.0.0.1:${APP_PORT}/api/v1/system/status | grep -o '"version":[^,]*' || true
        ;;
    restart)
        echo "🔄 正在重启 CubeX 守护进程..."
        if command -v docker >/dev/null 2>&1 && docker ps -a --format '{{.Names}}' | grep -q '^cubex$'; then
            docker restart cubex
        elif command -v systemctl >/dev/null 2>&1; then
            systemctl restart cubex
        fi
        echo "✅ 重启指令已下发"
        ;;
    log|logs)
        if command -v docker >/dev/null 2>&1 && docker ps -a --format '{{.Names}}' | grep -q '^cubex$'; then
            docker logs -f --tail 100 cubex
        elif command -v journalctl >/dev/null 2>&1; then
            journalctl -u cubex -f -n 100
        fi
        ;;
    reload)
        echo "🔄 热重载分流策略与规则..."
        curl -s -X POST http://127.0.0.1:${APP_PORT}/api/v1/system/reload-config
        echo ""
        ;;
    ikuai)
        echo "🌐 爱快 iKuai 宿主联动中枢"
        curl -s -X POST http://127.0.0.1:${APP_PORT}/api/v1/host/auto-setup
        echo ""
        ;;
    *)
        echo "🌌 CubeX 命令行控制中心"
        echo "用法: cubex {status|restart|log|reload|ikuai}"
        ;;
esac
EOF
        chmod +x /usr/local/bin/cubex 2>/dev/null || true
    fi

    LOCAL_IP=$(ip route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++)if($i=="src")print $(i+1)}' || hostname -i 2>/dev/null | awk '{print $1}' || echo "127.0.0.1")
    check_resolv_self_loop
    CUBEX_FIX_DNS_EXPLICIT=0
    if [ "${CUBEX_FIX_DNS:-}" = "1" ]; then
        CUBEX_FIX_DNS_EXPLICIT=1
    elif [ -z "${CUBEX_FIX_DNS:-}" ] && [ "${IS_CONTAINER:-0}" -eq 0 ]; then
        CUBEX_FIX_DNS=1
        msg "${CYAN}🛡️ [Linux 旁路由默认加固] 自动识别活跃网络栈并执行防 DNS 自环加固（保留 .cubex.bak 备份，传 CUBEX_FIX_DNS=0 可跳过）${NC}"
    fi
    if [ "${CUBEX_FIX_DNS:-0}" = "1" ]; then
        msg "${CYAN}🔧 正在执行宿主 DNS 防覆盖自动加固...${NC}"
        cubex_apply_dns_self_loop_fix
    fi

    cubex_write_unix_uninstaller "$INSTALL_DIR" "$DEPLOY_MODE" "cubex" "$MANIFEST_PATH"

    if ! cubex_verify_panel_alive "$LOCAL_IP" "${APP_PORT:-2026}" "15"; then
        echo ""
        msg "${RED}═════════════════════════════════════════════════════════════════════════${NC}"
        msg "${BOLD}${RED}❌ [存活校验失败] cubexd 控制面未在 :${APP_PORT:-2026} 端口监听就绪！${NC}"
        msg "${YELLOW}请排查以下最近 20 行运行日志:${NC}"
        if command -v docker >/dev/null 2>&1 && docker ps -a --format '{{.Names}}' | grep -q '^cubex$'; then
            docker logs --tail 20 cubex 2>&1 || true
        elif command -v journalctl >/dev/null 2>&1 && systemctl list-units --type=service 2>/dev/null | grep -q cubex; then
            journalctl -u cubex -n 20 --no-pager 2>&1 || true
        elif [ -f /var/log/cubex.log ] || [ -f /var/log/cubex.err ]; then
            tail -n 20 /var/log/cubex.log /var/log/cubex.err 2>/dev/null || true
        else
            tail -n 20 "${INSTALL_DIR}/data/cubexd.log" 2>/dev/null || true
        fi
        msg "${RED}═════════════════════════════════════════════════════════════════════════${NC}"
        if [ -n "${CUBEX_LAST_MIGRATION_SNAP:-}" ] && [ -d "${CUBEX_LAST_MIGRATION_SNAP}" ]; then
            msg "${YELLOW}⏪ 检测到首次迁移启动异常，正在从快照自动执行原子回滚 (${CUBEX_LAST_MIGRATION_SNAP})...${NC}"
            if cubex_rollback_v10_migration "$CUBEX_LAST_MIGRATION_SNAP" "$INSTALL_DIR"; then
                if command -v systemctl >/dev/null 2>&1 && [ -f /etc/systemd/system/cubex.service ]; then
                    sed -i '/CUBEX_STORAGE_MODE=single_store/d; /CUBEX_STORE_DIR=/d' /etc/systemd/system/cubex.service 2>/dev/null || true
                    systemctl daemon-reload >/dev/null 2>&1 || true
                    systemctl restart cubex >/dev/null 2>&1 || true
                elif command -v rc-service >/dev/null 2>&1 && [ -f /etc/init.d/cubex ]; then
                    sed -i '/CUBEX_STORAGE_MODE=/d; /CUBEX_STORE_DIR=/d' /etc/init.d/cubex 2>/dev/null || true
                    rc-service cubex restart >/dev/null 2>&1 || true
                fi
                msg "${GREEN}✅ 快照回滚成功，已恢复迁移前 data/、etc/ 与守护二进制状态。${NC}"
            fi
        fi
        exit 1
    fi

    echo ""
    msg "${GREEN}═════════════════════════════════════════════════════════════════════════${NC}"
    msg "${BOLD}${GREEN}🎉 恭喜！CubeX · 次世代双擎高可用旁路网关部署成功！${NC}"
    msg "${GREEN}═════════════════════════════════════════════════════════════════════════${NC}"
    msg "  🌐 ${BOLD}Web 控制驾驶舱:${NC}   ${CYAN}http://${LOCAL_IP}:${APP_PORT}${NC}"
    msg "  🖥️  ${BOLD}已识别宿主底座:${NC}   ${PURPLE}${DETECTED_HOST_NAME}${NC}"
    msg "  📁 ${BOLD}持久化工作目录:${NC}   ${BLUE}${INSTALL_DIR}${NC}"
    msg "  ⚡ ${BOLD}双核心代理架构:${NC}   ${GREEN}Mihomo Meta ⇄ sing-box v1.14+ (毫秒级零断网热切)${NC}"
    msg "  🛡️  ${BOLD}权威规则数据库:${NC}   ${CYAN}217heidai MRS 广告拦截 + 隐私反追踪 + 0 明文 DNS 阻断${NC}"
    msg "  💾 ${BOLD}宿主自适应内存:${NC}   ${YELLOW}GOMEMLIMIT=${HOST_GOMEMLIMIT} (物理内存分级防护)${NC}"
    _cubex_ipfwd_now=$(cat /proc/sys/net/ipv4/ip_forward 2>/dev/null | tr -d ' \t\r\n' || echo "${CUBEX_IP_FORWARD_VALUE:-}")
    if [ "$_cubex_ipfwd_now" = "1" ]; then
        if [ "${CUBEX_IP_FORWARD_PERSISTED:-0}" = "1" ] || [ -f /etc/sysctl.d/99-cubex.conf ]; then
            msg "  🔀 ${BOLD}IPv4 透明转发:${NC}    ${GREEN}已开启 (net.ipv4.ip_forward=1) 并持久化至 /etc/sysctl.d/99-cubex.conf${NC}"
        else
            msg "  🔀 ${BOLD}IPv4 透明转发:${NC}    ${GREEN}已临时开启 (net.ipv4.ip_forward=1)${NC} ${YELLOW}（建议执行 echo 'net.ipv4.ip_forward=1' > /etc/sysctl.d/99-cubex.conf 持久化）${NC}"
        fi
    else
        msg "  🔀 ${BOLD}IPv4 透明转发:${NC}    ${RED}未开启 (当前值: ${_cubex_ipfwd_now:-未知})${NC} ${YELLOW}— 旁路由需执行:${NC}"
        msg "     ${YELLOW}sysctl -w net.ipv4.ip_forward=1 && mkdir -p /etc/sysctl.d && printf 'net.ipv4.ip_forward=1\\nnet.ipv4.conf.all.rp_filter=0\\n' > /etc/sysctl.d/99-cubex.conf && sysctl --system${NC}"
    fi
    echo ""
    msg "${BOLD}常用运维指令:${NC}"
    msg "  • 查看运行状态:   ${YELLOW}cubex status${NC}"
    msg "  • 追踪实时日志:   ${YELLOW}cubex log${NC}"
    msg "  • 重启网关服务:   ${YELLOW}cubex restart${NC}"
    msg "  • 热重载分流配置: ${YELLOW}cubex reload${NC}"
    msg "  • 干净卸载命令:   ${YELLOW}sh ${INSTALL_DIR}/uninstall.sh [--purge]${NC}"
    if [ "$IS_IKUAI_GATEWAY" -eq 1 ]; then
        echo ""
        msg "${PURPLE}═════════════════════════════════════════════════════════════════════════${NC}"
        msg "${BOLD}${PURPLE}🚀 【爱快 iKuai 宿主联动中枢就绪】(已嗅探到上级爱快主路由: ${DEFAULT_GW})${NC}"
        msg "${PURPLE}═════════════════════════════════════════════════════════════════════════${NC}"
        msg "  💡 爱快旁路由拓扑核心：需在爱快中将 ${BOLD}198.18.0.0/15${NC} 静态回指路由指向 CubeX (${LOCAL_IP})"
        msg "  🔧 ${BOLD}全自动一键配置步骤:${NC}"
        msg "     1. 浏览器打开: ${CYAN}http://${LOCAL_IP}:${APP_PORT}${NC}"
        msg "     2. 进入左侧导航【宿主共生凭据】，选择【爱快 iKuai】"
        msg "     3. 填入爱快地址 (${DEFAULT_GW}) 与 Web 管理密码"
        msg "     4. 点击【一键自愈与规则加固】，系统自动写入 198.18.0.0/15 静态回指并配置主路由透明分流（终端网关与 DHCP DNS 保持指向爱快）！"
        msg "  💻 也可在当前终端执行: ${CYAN}cubex ikuai${NC} 触发自动同步"
    else
        echo ""
        msg "${CYAN}═════════════════════════════════════════════════════════════════════════${NC}"
        msg "${BOLD}${CYAN}🧭 【从零配置主路由器指引】(请保持主路由作为局域网默认网关不变)${NC}"
        msg "${CYAN}═════════════════════════════════════════════════════════════════════════${NC}"
        msg "  ① ${BOLD}首选可视化向导:${NC} 浏览器打开 ${CYAN}http://${LOCAL_IP}:${APP_PORT}/deploy${NC}，按向导选择主路由型号完成配置"
        msg "  ② ${BOLD}RouterOS / 爱快 / OpenWrt:${NC} 直接在 ${CYAN}/deploy${NC} 页面点选一键共生自愈（全屋默认网关与主路由网络拓扑保持不变）"
        msg "  ③ ${BOLD}小米 / 华硕 / TP-Link 等普通硬路由:${NC}"
        msg "     • ${YELLOW}重要: 请保持主路由作为局域网默认网关不变（切勿将默认网关改为 ${LOCAL_IP}）！${NC}"
        msg "     • 在主路由「静态路由」添加两条回指路由指向 CubeX (${BOLD}${LOCAL_IP}${NC})（支持 CIDR /15 则填 ${BOLD}198.18.0.0/15${NC}）："
        msg "       - 目标网段 ${BOLD}198.18.0.0${NC} ｜ 掩码 ${BOLD}255.255.0.0${NC} ｜ 下一跳 ${BOLD}${LOCAL_IP}${NC}"
        msg "       - 目标网段 ${BOLD}198.19.0.0${NC} ｜ 掩码 ${BOLD}255.255.0.0${NC} ｜ 下一跳 ${BOLD}${LOCAL_IP}${NC}"
        msg "     • 将主路由 LAN 口「DHCP 首选 DNS」指向 ${BOLD}${LOCAL_IP}${NC}（备选 DNS 建议留空）"
    fi
    if [ -n "$RESOLV_LOOP_MATCHES" ]; then
        echo ""
        msg "${RED}═════════════════════════════════════════════════════════════════════════${NC}"
        msg "${BOLD}${RED}⚠️  [DNS 防自环告警] 检测到 /etc/resolv.conf 指向本机或回环地址:${RESOLV_LOOP_MATCHES}${NC}"
        msg "${YELLOW}   • 风险说明: 旁路由模式下若宿主机自身 DNS 指向自己，DHCP 续租覆盖极易引发 DNS 自环死锁！${NC}"
        msg "${YELLOW}   • 引擎兜底: CubeX 将自动弃用 dns-local 并安全回退至 ${RESOLV_SAFE_GW}，防止断网。${NC}"
        msg "${BOLD}${RED}   • 严禁使用 chattr +i 锁死 /etc/resolv.conf（会破坏系统网络服务与系统升级）！${NC}"
        msg "${CYAN}   • 按当前宿主机活跃网络栈匹配的修复命令（或设 CUBEX_FIX_DNS=1 自动幂等写入）:${NC}"
        if [ -f /etc/dhcpcd.conf ] || command -v dhcpcd >/dev/null 2>&1; then
            msg "     • ${BOLD}dhcpcd:${NC} ${YELLOW}grep -q 'nohook resolv.conf' /etc/dhcpcd.conf || printf '\\n# cubex-managed-next\\nnohook resolv.conf\\n' >> /etc/dhcpcd.conf && (systemctl restart dhcpcd || service dhcpcd restart)${NC}"
        fi
        if [ -f /etc/dhcp/dhclient.conf ] || { command -v dhclient >/dev/null 2>&1 && [ -d /etc/dhcp ]; }; then
            msg "     • ${BOLD}dhclient:${NC} ${YELLOW}grep -q 'supersede domain-name-servers' /etc/dhcp/dhclient.conf || printf '\\n# cubex-managed-next\\nsupersede domain-name-servers ${RESOLV_SAFE_GW}, 223.5.5.5;\\n' >> /etc/dhcp/dhclient.conf${NC}"
        fi
        if command -v nmcli >/dev/null 2>&1 && nmcli -t -f RUNNING general 2>/dev/null | grep -qi running; then
            msg "     • ${BOLD}NetworkManager:${NC} ${YELLOW}nmcli con mod <连接名> ipv4.dns \"${RESOLV_SAFE_GW} 223.5.5.5\" ipv4.ignore-auto-dns yes && nmcli con up <连接名>${NC}"
        fi
        if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet systemd-resolved 2>/dev/null; then
            msg "     • ${BOLD}systemd-resolved:${NC} ${YELLOW}mkdir -p /etc/systemd/resolved.conf.d && printf '[Resolve]\\nDNS=${RESOLV_SAFE_GW} 223.5.5.5\\n' > /etc/systemd/resolved.conf.d/99-cubex.conf && systemctl restart systemd-resolved${NC}"
        fi
        msg "     • ${BOLD}直接写入 /etc/resolv.conf（通用最小化 Debian/ifupdown）:${NC} ${YELLOW}printf 'nameserver ${RESOLV_SAFE_GW}\\nnameserver 223.5.5.5\\n' > /etc/resolv.conf${NC}"
        msg "${RED}═════════════════════════════════════════════════════════════════════════${NC}"
        if [ "${CUBEX_FIX_DNS:-0}" != "1" ] && [ "${AUTO_CONFIRM:-0}" -eq 0 ] && [ -r /dev/tty ]; then
            prompt_read "是否立即自动写入防 DHCP 覆盖配置并修复 /etc/resolv.conf? [y/N]: "
            case "$REPLY" in
                y|Y|yes|YES) cubex_apply_dns_self_loop_fix ;;
            esac
        fi
    else
        echo ""
        msg "${CYAN}💡 [防 DNS 自环排查与固化指引] 本机 /etc/resolv.conf 已通过安全校验；如需后续复查可运行 ${YELLOW}cat /etc/resolv.conf${CYAN}（确保不含 127.0.0.1 或 ${LOCAL_IP}，勿用 chattr +i）。${NC}"
        if [ -f /etc/dhcpcd.conf ] || command -v dhcpcd >/dev/null 2>&1; then
            msg "   • ${BOLD}已检测到 dhcpcd:${NC} ${YELLOW}grep -q 'nohook resolv.conf' /etc/dhcpcd.conf || printf '\\n# cubex-managed-next\\nnohook resolv.conf\\n' >> /etc/dhcpcd.conf${NC}"
        elif [ -f /etc/dhcp/dhclient.conf ] || { command -v dhclient >/dev/null 2>&1 && [ -d /etc/dhcp ]; }; then
            msg "   • ${BOLD}已检测到 dhclient:${NC} ${YELLOW}grep -q 'supersede domain-name-servers' /etc/dhcp/dhclient.conf || printf '\\n# cubex-managed-next\\nsupersede domain-name-servers ${RESOLV_SAFE_GW}, 223.5.5.5;\\n' >> /etc/dhcp/dhclient.conf${NC}"
        elif command -v nmcli >/dev/null 2>&1 && nmcli -t -f RUNNING general 2>/dev/null | grep -qi running; then
            msg "   • ${BOLD}已检测到 NetworkManager:${NC} ${YELLOW}nmcli con mod <连接名> ipv4.dns \"${RESOLV_SAFE_GW} 223.5.5.5\" ipv4.ignore-auto-dns yes && nmcli con up <连接名>${NC}"
        elif command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet systemd-resolved 2>/dev/null; then
            msg "   • ${BOLD}已检测到 systemd-resolved:${NC} ${YELLOW}mkdir -p /etc/systemd/resolved.conf.d && printf '[Resolve]\\nDNS=${RESOLV_SAFE_GW} 223.5.5.5\\n' > /etc/systemd/resolved.conf.d/99-cubex.conf && systemctl restart systemd-resolved${NC}"
        else
            msg "   • ${BOLD}通用固定 DNS:${NC} 若为最小化 Debian (/etc/network/interfaces 或 systemd-networkd)，可在网卡配置中固定 ${YELLOW}dns-nameservers ${RESOLV_SAFE_GW} 223.5.5.5${NC}。"
        fi
    fi
    msg "${GREEN}═════════════════════════════════════════════════════════════════════════${NC}"
}
