# CubeX v10.0 快速上手指引 (Quickstart Guide)

> `~12MB Binary · ~80MB LXC RAM | 全自动双核网关 (sing-box/Mihomo) · 影音/NAS 刮削与 PT 专属分流 · ROS/iKuai/OpenWrt 主路由一键共生自愈 · PVE/fnOS/Linux 轻量沙盒部署`

感谢关注 **CubeX · 宿主共生零感网络系统**！为了让你在 **5 分钟内** 完成从部署到全屋无感分流（国内流量主路由满血直出 + 国际业务协同流量双擎接管 + 断网秒级直通保底），请按以下三步操作：

---

## 第一步：理解 CubeX 的「宿主共生」网络哲学（为什么不改网关？）

传统旁路由要求把局域网所有设备的默认网关改成旁路由 IP，一旦旁路由重启或死机，全屋立刻断网，且国内大流量也要绕道旁路由白白消耗 CPU。

**CubeX 采用「主路由共生 + Fake-IP 回程劫持」架构：**
1. **局域网设备（手机/电脑/电视）的默认网关与 DNS 保持指向你的主路由（如 `192.168.x.1`）完全不变！**
2. 主路由将上游 DNS 指向 CubeX（例如 `<CubeX-IP>`）：
   - 当访问**国内常用网络**时，CubeX 返回真实国内 IP，流量直接由主路由硬件交换芯片转发直出（**0 绕路、0 延迟损耗**）；
   - 当访问**国际跨境业务协同网络**时，CubeX 瞬间返回 `198.18.0.0/15` 网段的 Fake-IP；
3. 主路由只需配置**一条静态路由**：把目标为 `198.18.0.0/15` 的流量下一跳指给 CubeX（`<CubeX-IP>`），即可实现丝滑接管！

---

## 第二步：按你的硬件底座一键部署 CubeX

假设你的主路由网段为 `192.168.x.1/24`，分配给 CubeX 的静态 IP 为 `<CubeX-IP>`（如 `192.168.x.11`）：

### 方案 A：PVE LXC / 通用 Linux 部署（极力推荐 · 单文件 `~12MB` · LXC 整机 `~80MB`）
1. 在 PVE 创建 Debian / Alpine LXC 容器（1 核 CPU / 256MB 内存实测 0 OOM），透传 `/dev/net/tun` 后执行统一脚本（内建 `cubex_preflight_check_deps` 依赖预检、`--connect-timeout 8`、HTML 错页拒收与 SHA256 强校验）：
   ```bash
   curl -4 -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh
   ```
2. v10.0 默认采用单卷持久化目录 `/opt/cubex/store/{data,etc,install.manifest.json}`（`data`/`etc` 自动软链收敛），有界诊断日志落盘于 `/opt/cubex/store/data/logs/core-diag.log`；从 `v9.999` 原地升级自动备份快照 `/opt/cubex/store/migrations/pre-v10-*` 并在首启异常时自动回滚；卸载执行 `sh /opt/cubex/uninstall.sh --purge`。

### 方案 B：OpenWrt / iStoreOS / 飞牛 fnOS / 爱快 iKuai (Docker 单卷部署)
在宿主机终端执行以下命令（使用 `host` 网络模式与单卷 `/app/store`；无 Docker 的 OpenWrt/iStoreOS 原生安装请使用 `.run` 安装包，独立 `uninstall.sh` 卸载可完整还原策略路由、`nftables` 与 `/etc/resolv.conf` 不断网）：
```bash
docker run -d --name cubex \
  --restart always \
  --network host \
  --privileged \
  --cap-add=NET_ADMIN \
  --cap-add=NET_RAW \
  --device /dev/net/tun:/dev/net/tun \
  -e TZ=Asia/Shanghai \
  -e CUBEX_STORAGE_MODE=single_store \
  -e CUBEX_PORT="2026" \
  -e CUBEX_LISTEN=":2026" \
  -v /docker/cubex:/app/store \
  fyasshole/cubex:latest
```
> **老用户多卷迁移提醒**：若此前使用 `-v .../data:/app/data` 与 `-v .../etc:/app/etc` 双卷挂载，`entrypoint.sh` 仍保持向下兼容；建议于维护窗口合并目录迁至单卷 `/app/store`（飞牛 `.fpk` 默认单卷 `${TRIM_PKGVAR:-/vol1/@appdata/cubex}:/app/store`，飞牛 Docker 默认 `/vol1/1000/docker/cubex:/app/store`）。

### 方案 C：RouterOS v7 原生容器 (RB5009 / CCR2004 / x86)
1. 推荐直接使用 `setup-routeros-v7.rsc` 自动创建 `veth-cubex` 与策略路由表 `cubex`，或在已有 CubeX 节点通过 `/deploy` 可视化向导推送（需先设置控制台登录口令，免密模式将触发 `HTTP 403` 安全拦截）。
2. 手动部署时选择 `arm64` 或 `amd64` `.tar` 镜像包，容器内持久化挂载目录为 `/app/store`（向下兼容 `/app/etc` 与 `/app/data`）。

---

## 第三步：30 秒完成面板点火与主路由共生绑定

1. **打开 WebUI 控制台与 `/deploy` 部署向导**：
   浏览器访问 `http://<CubeX-IP>:2026`（支持按 `Ctrl + K` 呼出极客指令舱）或 `http://<CubeX-IP>:2026/deploy`。
2. **导入订阅并选择引擎**：
   在「规则与订阅」填入你的合规国际业务协同网络节点配置链接，点击更新；顶部可随时一键无感热切 `Mihomo` 或 `sing-box v1.14+`。
3. **主路由共生绑定与毫秒级逃生（以 RouterOS v7 为例）**：
   直接在面板点击「生成 ROS 共生脚本」，或在 RouterOS 终端粘贴以下核心配置（将 `<CubeX-IP>` 替换为你的 CubeX IP）：
   ```routeros
   # 1. 将 Fake-IP 流量导向 CubeX 隧道（国内真实 IP 自动走主路由满血直出）
   /ip route add dst-address=198.18.0.0/15 gateway=<CubeX-IP> distance=1 comment="CubeX-FakeIP-Backtrack"

   # 2. 主路由 DNS 指向 CubeX 零泄露 DNS 端口
   /ip dns set servers=<CubeX-IP> allow-remote-requests=yes
   /ip dns cache flush

   # 3. 启用 Netwatch 看门狗（CubeX 面板内支持一键下发带 2.2s 防抖的完整逃生脚本）
   ```
   *(注：若主路由为 **OpenWrt / 爱快 iKuai**，只需在主路由添加静态路由 `198.18.0.0/255.254.0.0` 下一跳填 `<CubeX-IP>`，并将主路由 DHCP/上游 DNS 设为 `<CubeX-IP>` 即可！)*

---

## 常见排障与 Doctor 体检

- **`Ctrl + K` / `Cmd + K`**：在 WebUI 任意界面呼出「极客瞬态指令舱」，一键执行双核热切、开启/退出「旁路维护模式（不断网停机）」、导出脱敏诊断包。
- **Doctor 深度体检接口**：访问 `http://<CubeX-IP>:2026/api/v1/doctor/export-card` 可查看真实探针结果：
  - **海外/国内 DoH TCP 443 对比 (`doh_tcp443_comparison`)**：当 `1.1.1.1:443` 不可达时，CubeX 已自动锁死国内 DNS（`223.5.5.5` / `119.29.29.29` / `dns.alidns.com`）走 `#DIRECT` 直连不绕路；
  - **`:53` 端口占坑冲突 (`port_53_listener`)**：自动识别占用 `:53` 的外部进程及 PID，执行 `ss -lntup 'sport = :53' && kill -TERM <PID>` 即可快速释放。
