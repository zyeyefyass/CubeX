# CubeX v10.0 快速上手指南 (小白 5 分钟看懂)

> `12MB 单文件 · 实测仅占 80MB 内存 | 自动防断网双核网关 (sing-box/Mihomo) · 影音刮削/PT 不踩坑 · 爱快/ROS/OpenWrt 主路由一键共生自愈 · PVE/飞牛/Linux 轻量沙盒运行`

欢迎使用 **CubeX**！为了让你在 **5 分钟内** 搞定从安装到全屋无感分流（国内网站直接走主路由满速直出 + 海外和影音刮削自动分流 + 万一断网秒切回原网络），跟着下面三步走就行：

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

### 方案 A：PVE 容器 / 普通 Linux 部署（最推荐 · 主程序约 `12MB` · PVE 容器整机约 `80MB` 内存）
1. 在 PVE 新建 Debian 或 Alpine 容器（1 核 CPU / 256MB 内存实测零崩溃），开启 `/dev/net/tun` 网卡权限后运行下面这行命令（纯国内网络直接就能装，自动检查缺少的小工具、超时换源并核对文件完整度）：
   ```bash
   curl -4 -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh
   ```
2. v10.0 把所有数据统一收进 `/opt/cubex/store` 同一个文件夹（老路径自动兼容）；从 `v9.999` 升级会自动完整备份旧配置，万一升级后启动异常会自动退回旧版本；需要彻底卸载时运行 `sh /opt/cubex/uninstall.sh --purge`（会自动把系统网络还原干净，不断网）。

### 方案 B：OpenWrt / iStoreOS / 飞牛 fnOS / 爱快 iKuai (Docker 单文件夹挂载)
在宿主机终端运行下面命令（所有数据统一挂进 `/app/store` 同一个文件夹；没装 Docker 的 OpenWrt/iStoreOS 请用 `.run` 离线安装包，卸载时会自动还原系统路由和 DNS，不断网）：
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
1. 推荐直接运行 `setup-routeros-v7.rsc` 自动建好容器和防断网路由，或者在已有 CubeX 的浏览器地址栏输入 `http://你的设备IP:2026/deploy`（即在平时进 CubeX 后台的网址末尾加上 `/deploy`）一键推送（提醒：进入后如果要一键联动主路由，需先在主后台设置好登录密码，否则系统会出于安全原因自动拦住）。
2. 手动部署时选择 `arm64` 或 `amd64` `.tar` 镜像包，容器内持久化挂载目录为 `/app/store`（向下兼容 `/app/etc` 与 `/app/data`）。

---

## 第三步：30 秒完成面板点火与主路由共生绑定

1. **打开主后台或独立网页部署入口**：
   浏览器访问 `http://<CubeX-IP>:2026`（支持按 `Ctrl + K` 呼出快捷指令面板）；如需进入独立部署向导，直接在浏览器地址栏输入 `http://<CubeX-IP>:2026/deploy`（即在平时进 CubeX 后台的网址末尾加上 `/deploy`）即可进入。
2. **导入订阅并选择引擎**：
   在「规则与订阅」填入你的合规国际业务协同网络节点配置链接，点击更新；顶部可随时一键无感热切 `Mihomo` 或 `sing-box v1.14+`。
3. **主路由配一下（方法一 / 方法二任选）**：
   - **方法一（推荐，爱快 / ROS / OpenWrt 主路由）**：根本不用自己进主路由瞎折腾！直接在浏览器地址栏输入 `http://<CubeX-IP>:2026/deploy`（即在平时进 CubeX 后台的网址末尾加上 `/deploy`）即可进入独立部署页面，填一下信息就能一键自动配好，还自带断网自动切回原网络保底，家人完全无感（提醒：进入后如果要一键联动主路由，需先在主后台设置好登录密码，否则系统会出于安全原因自动拦住）。
   - **方法二（手动配置，适合华硕/小米/TP-Link 等其他主路由，或不想让软件连主路由的朋友）**：
     1. 登录主路由后台，加一条静态路由：目标网段填 `198.18.0.0/15`（子网掩码 `255.254.0.0`），下一跳填 `<CubeX-IP>`；
     2. 把主路由的上游 DNS 改成 `<CubeX-IP>`——**大白话提醒：主路由上游 DNS 建议只填 CubeX 的 IP**（如果顺手填了 `223.5.5.5` 当备用，很多路由器会两个一起问，导致海外网站抢跑直连打不开）；只有纯手动且宁愿偶尔漏流也要兜底时再填备用 DNS。

---

## 常见排障与一键网络体检

- **`Ctrl + K` / `Cmd + K`**：在后台任意页面按快捷键呼出快捷指令面板，一键切换内核、开启维护模式（不断网停机）或导出脱敏诊断包。
- **一键网络体检**：在后台点开体检卡片，或访问 `http://<CubeX-IP>:2026/api/v1/doctor/export-card` 查看体检结果：
  - **国内/海外解析对比**：当海外公共加密 DNS（如 `1.1.1.1`）直连不通时，CubeX 已自动锁死国内常用 DNS（`223.5.5.5` / `119.29.29.29` / `dns.alidns.com`）走直连不绕路；
  - **53 端口被占用**：自动识别占用了 53 端口的程序名和编号，执行 `ss -lntup 'sport = :53' && kill -TERM <程序编号>` 即可快速释放。
