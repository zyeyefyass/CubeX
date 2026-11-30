<div align="center">

<img src="assets/logo.png" width="130" height="130" alt="CubeX 3D Twilight Crystal Logo" />

# CubeX · 全自动双核网关

### *~12MB Binary · ~80MB LXC RAM | 全自动双核网关 (sing-box/Mihomo) · 影音/NAS 刮削与 PT 专属分流 · ROS/iKuai/OpenWrt 主路由一键共生自愈 · PVE/fnOS/Linux 轻量沙盒部署*

> 🌟 **纯 Go 单二进制双核旁路网关（Mihomo × sing-box v1.14+）：面向 RouterOS (ROS) / 爱快 (iKuai) / OpenWrt (iStoreOS) 三大主路由提供一键共生与断网自愈回切，面向 PVE LXC / 飞牛 fnOS / 通用 Linux (Docker) 提供轻量沙盒底座部署。终端网关与 DNS 永远指向主路由、国内流量芯片直出零损耗、断网秒级自动回切保底。完整版本演进请查阅 [CHANGELOG.md](CHANGELOG.md) 与 [GitHub Releases](https://github.com/zyeyefyass/CubeX/releases/latest)。**

<p align="center">

<a href="#"><img src="https://img.shields.io/badge/Theme-Calm_Precision_v2.0-38BDF8?style=for-the-badge" alt="Dual Theme" /></a>
<a href="#"><img src="https://img.shields.io/badge/Footprint-~12MB_Binary_%C2%B7_~80MB_LXC_RAM-00F5D4?style=for-the-badge&logo=ram" alt="Memory" /></a>
<a href="#"><img src="https://img.shields.io/badge/Fail--Open-断网秒级直通保底-7B2CBF?style=for-the-badge&logo=shield" alt="Fail-Open" /></a>
<a href="#"><img src="https://img.shields.io/badge/Dual--Core-Mihomo_%C3%97_sing--box-0077B6?style=for-the-badge&logo=go" alt="Dual-Core" /></a>
<a href="#"><img src="https://img.shields.io/badge/Doctor-深度体检与自愈-10B981?style=for-the-badge&logo=checkmarx" alt="Doctor" /></a>
<a href="https://github.com/zyeyefyass/CubeX/releases/latest"><img src="https://img.shields.io/badge/Version-v10.0-007AFF?style=for-the-badge&logo=github" alt="Version" /></a>

</p>

</div>

---

<div align="center">

### 30 秒极速体验 · 六大平台一键开箱

| 宿主底座平台 | 一键部署 / 安装命令 (纯国内直连 · 离线/无代理友好) |
| :--- | :--- |
| **🥇 Proxmox VE (PVE CT)** | `curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh`（默认单卷 `/opt/cubex/store`，整机实测内存 `~80MB`） |
| **🐧 通用 Linux (Debian/Alpine/Ubuntu)** | `curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh`（依赖预检 + `--connect-timeout 8` + SHA256 强校验；单文件主控 `~12MB`） |
| **🧩 OpenWrt / iStoreOS** | **原生直装首选** Releases 离线 `.run`（网页端上传或 `sh cubex_istoreos_*_amd64.run`，独立 `uninstall.sh` 完整还原策略路由与 `/etc/resolv.conf`）；**已装 Docker** 在 SSH 运行 `install.sh` |
| **🐳 飞牛 fnOS (.fpk / Docker)** | 应用中心手动安装 `.fpk`（单卷挂载 `/app/store`）；Docker：`docker run -d --name cubex --restart unless-stopped --network host --privileged --cap-add=NET_ADMIN --device /dev/net/tun:/dev/net/tun -v /vol1/1000/docker/cubex:/app/store fyasshole/cubex:latest` |
| **📶 RouterOS v7 (单机容器)** | `/tool fetch url="https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/setup-routeros-v7.rsc" mode=https dst-path=setup-routeros-v7.rsc; /import setup-routeros-v7.rsc`（支持 `/deploy` 向导推送，须先设置控制台口令） |
| **🧭 爱快 iKuai (原生容器 / KVM)** | **原生容器（推荐）**：无代理环境下载 `CubeX-v10.0-docker-amd64.tar.gz` 在爱快 Web 后台离线导入，单卷挂载 `-v /docker/cubex:/app/store`；**KVM 虚拟机**：新建 Debian/Alpine 虚拟机后在 SSH 内运行 `install.sh`（爱快物理宿主机无 Root SSH） |

> 💡 **纯国内直连与离线交付**：在线脚本内嵌国内加速源、`--connect-timeout 8` 超时快切、HTML 错误页拒收与 SHA256 强校验；**iStoreOS 离线 `.run`、飞牛 `.fpk`、Docker/ROS 离线镜像与 Linux `.zip` 均支持 100% 纯国内无代理离线部署**；控制台还内置统一可视化部署向导 `/deploy`。

</div>

---

### 📸 旗舰双主题实机主控驾驶舱 (空间通透浅色 × 深空黑钛暗色)

<div align="center">

#### ☀️ 方案 A · 空间通透液态玻璃（柔光浅色）
<img src="assets/cubex-v994-light-hero.png" width="100%" alt="CubeX v9.994 空间通透液态玻璃浅色主控驾驶舱：双核切换、一键三灯连通性验收、宿主性能与活跃节点实时速率" />

#### 🌙 方案 C · 深空黑钛金属（深邃暗色）
<img src="assets/cubex-v994-dark-hero.png" width="100%" alt="CubeX v9.994 深空黑钛金属暗色主控驾驶舱：全息玻璃切边、三灯诊断卡与实时吞吐微波动线" />

</div>

---

### 🥊 为什么 CubeX 是家庭和睦与 Homelab 的终极解法？

| 对比维度 | 传统全包旁路由 (OpenWrt / 传统虚机) | 👑 CubeX 宿主共生零感网关 |
| :--- | :--- | :--- |
| **物理内存常驻** | 动辄 512MB ~ 2GB，小内存主机频繁 OOM | **极轻量化口径**：Linux 单文件主控二进制 **~12MB**；**PVE LXC 容器整机实测内存占用 ~80MB**（`256MB` / `0 Swap` 极限压测 0 OOM，`cubexd ~21 MiB` + `Mihomo RssAnon ~29 MiB`） |
| **国内流量零损耗** | 全部流量在单网口折返进入代理进程，带宽腰斩 | **国内真实 IP 直出主路由芯片，完全不进代理进程**：千兆/万兆跑满物理线速，旁路由 **CPU 零额外开销** |
| **Fake-IP 兼容性** | 银行 App、智能家居、NAS 与 BT/PT 常误入假 IP | **内置 116+ 项 Fake-IP 兼容真实 IP 放行清单**（覆盖网银、家居、NTP/STUN、NAS、BT/PT），支持面板快捷加白及 `geosite:` / `rule-set:` |
| **断网与单点故障** | 旁路由卡死/重启/升级，**全家立刻断网报障** | **网关 + DNS 全指主路由，Watchdog/Netwatch 毫秒逃生，家里永不断网** |
| **影音与 NAS 体验** | BT/PT 下载与外网争抢加速带，非必要带宽损耗 | **影音 / NAS 专属模式**：PT 满速直连直出，TMDB / Docker 镜像极速加速 |
| **配置与运维闭环** | 规则杂乱、跨设备迁移困难、升级排障门槛高 | **驾驶舱三灯一键验收**、应用分流极简/完整双视图、**脱敏 `.tar.gz` 一键备份迁移**、开机就绪门控 `0 ERROR` |

---

---

### 🎁【白嫖党的自我修养】极客老哥请留步！求一键三连支持！

> **俗话说得好：白嫖一时爽，一直白嫖一直爽……但白嫖也要有自我修养！** 😆
>
> CubeX 纯自主研发、纯 Go 单二进制、嵌入双核无感热备、千兆跑满仅占 35MB 物理内存，且 **100% 纯净合规、零冗余组件、零商业收费**。作者为了调优多宿主底座兼容性与秒级逃生，熬过了无数个通宵。
>
> 如果这个项目切实解决了你家里 **“旁路由总死机断网、DNS老泄露、被家人抱怨拔插头”** 的终极大痛点，让你的家庭重归和睦，**请务必动动发财的小手，去作者的官方视频捧个场，来个一键三连（点赞 · 转发 · 订阅/关注）！** 你的每一次互动，都是支持本项目持续迭代与高质量维护的最大动力！

<p align="center">
  <a href="https://www.bilibili.com/video/BV14fxU67Ewa/" target="_blank">
    <img src="https://img.shields.io/badge/Bilibili_官方首发-去B站一键三连_(点赞%2F投币%2F收藏)-FB7299?style=for-the-badge&logo=bilibili&logoColor=white" alt="B站一键三连" />
  </a>
  &nbsp;&nbsp;
  <a href="https://www.youtube.com/watch?v=mWsczIS19fM" target="_blank">
    <img src="https://img.shields.io/badge/YouTube_官方首发-去YouTube点赞并订阅-FF0000?style=for-the-badge&logo=youtube&logoColor=white" alt="YouTube点赞订阅" />
  </a>
</p>

| 📺 播放平台 | 🎬 官方首发实测大片 | 🎯 核心看点 | 🚀 一键直达支持 |
| :--- | :--- | :--- | :--- |
| **Bilibili (B站) - 第二期 🔥** | **[《【极客晨曦EP02】别再装 OpenWrt 旁路由挨骂了！PVE LXC 部署 CubeX：29MB 内存、暴力断电全家 0 断网！》](https://www.bilibili.com/video/BV1iosE6VENg/)** | 100% 真机鼠标实操、PVE CT 容器 10 秒安装、实测 29.21MB 内存、现场关机全家不断网铁证 | 👉 [点击前往 B 站观看](https://www.bilibili.com/video/BV1iosE6VENg/) |
| **Bilibili (B站) - 第一期** | [《【极客晨曦EP01】别再改全家网关了！故意拔掉电源竟还能全速上网？实测颠覆级双引擎旁路由CubeX》](https://www.bilibili.com/video/BV14fxU67Ewa/) | 千兆线速 35M 极简内存、双核无感热重载、爱快/ROS/iStoreOS 实机联调 | 👉 [点击前往 B 站三连](https://www.bilibili.com/video/BV14fxU67Ewa/) |
| **YouTube - 第二期 🔥** | **[《Stop Using Bulky OpenWrt VM! Deploy CubeX on PVE LXC: 29MB RAM & Zero Downtime Kill Test 1080p 60fps》](https://www.youtube.com/)** | 1080P 60FPS 极客实操大片、PVE 概要 29.21MB 放大特写、左右分屏停机秒开实证 | 👉 [点击前往 YouTube 观看](https://www.youtube.com/) |
| **YouTube - 第一期** | [《千兆跑满只吃35兆内存？我把双引擎透明网关做成容器，软路由三巨头直接看傻了 1080p 60fps》](https://www.youtube.com/watch?v=mWsczIS19fM) | 1080P 60FPS 极客大片、Netwatch 50ms 逃生看门狗实机推演 | 👉 [点击前往 YouTube 点赞订阅](https://www.youtube.com/watch?v=mWsczIS19fM) |

---

### 📚 快速直达目录

- [📜 郑重声明与合规免责条款](#legal-statement)

- [🤔 灵魂拷问：为什么你手里的软路由总让你挨骂？](#why-headache)

- [👑 终极解法：大白话讲透“网关 + DNS 全双双指向主路由”](#how-it-works)

  - [🥊 传统全包旁路由 vs CubeX 真实体验对比表](#table-comparison)

  - [🧭 设备接入与永不断网数据流向图](#data-flow)

- [🛡️ 架构选型建议：为什么首推 PVE CT 容器？](#sandbox-vs-all-in-one)

- [权威实测：CubeX vs 传统方案全维度对决](#benchmark)

- [📸 控制台真实界面一览 (60FPS 顺滑体验)](#screenshots)

- [📢 核心演进与最新亮点 (完整历史见 CHANGELOG)](#announcement)

- [📦 资产下载：我该下哪一个？(小白对号入座清单)](#release-assets)

- [🌐 六大主流宿主底座兼容性天花板矩阵 (Multi-Host Compatibility Matrix)](#host-matrix)

- [🚀 六大主流平台保姆级部署实战 (选一种适合你的就行)](#deployment-guides)

  - [方式 A：Proxmox VE (PVE) CT 容器部署 (🥇 强烈推荐 · 沙盒隔离 · 万兆无损)](#deploy-pve)

  - [方式 B：MikroTik RouterOS v7 容器一键部署 (工业级硬路由共生)](#deploy-ros)

  - [方式 C：爱快 iKuai 64位 主路由部署（原生容器离线导入 / KVM 虚拟机）](#deploy-ikuai)

  - [方式 D：iStoreOS / OpenWrt 离线 `.run` 一键包与 Docker 部署 (原生 `procd` / LuCI / 0 秒逃生看门狗)](#deploy-openwrt)

  - [方式 E：飞牛 fnOS 原生应用套件 (.fpk) 与 Docker 极速部署](#deploy-fnos-linux)

  - [方式 F：通用 Linux 终端一键全自动安装](#deploy-linux-cli)

- [📖 CubeX 极简使用指南 (安装好后怎么用 · 3 步开箱即用)](#quickstart-guide)

  - [第 1 步：填入主路由宿主凭据，保存凭据立即联动](#guide-step1-host)

  - [第 2 步：点击【立即自愈】，全自动编排路由与逃生](#guide-step2-heal)

  - [第 3 步：在【应用分流】配置订阅和节点，享受地区与策略智能分流](#guide-step3-subs)

- [控制台里的【立即自愈】到底是干嘛的？](#auto-healing)

- [💬 常见疑问与极客交流](#community-feedback)

- [📜 净室合规与安全脱敏审计声明](#compliance-statement)

- [🤝 致敬与鸣谢开源先驱 (Acknowledgements)](#acknowledgements)

---

<a id="legal-statement"></a>

> [!IMPORTANT]

> ### 📜 郑重声明与合规免责条款 (Legal & Compliance Statement)

>

> 1. **学术与技术探索**：本项目属于网络协议栈架构、双引擎动态容灾调度、旁路透明路由与自动化运维的**纯技术探索、工程实践与学术交流**。

> 2. **合法用途界定**：本系统仅面向**合规跨境电商进出口贸易、跨国协同办公、前沿 AI 学术研究与大模型接入、高校与科研院所国际技术交流**等正当合法场景。

> 3. **严格遵规守法**：使用者须严格遵守所在国家与地区的法律法规及行业监管准则。**严禁任何个人或组织将本系统用于任何违反国家法律法规、侵害网络安全利益、散播违规信息或触碰敏感话题与政治红线的非法活动**。

> 4. **免责与自律约定**：软件作者及维护者不对任何第三方非法违规使用本系统所导致的直接或间接法律责任承担连带责任。获取、编译、部署或运行本系统即代表完全知悉并承诺自觉遵守本条款。

> 5. **零内置资产与零节点红线**：本软件为纯本地运行的家庭网络智能分流与宿主共生运维工具，**绝不包含、不提供、不销售任何代理节点、网络订阅或跨境加速服务**。本软件仅作为本地控制面程序，所有出站链路均须由使用者按合法合规准则自行配置，作者严守中立工具原则，坚决反对任何网络滥用行为。

---

<a id="why-headache"></a>

## 🤔 架构反思：传统软路由旁路部署的常见痛点

折腾软路由与旁路由的开发者与网络爱好者们，谁没有经历过网关服务波动引发的**局域网大面积断网痛点**？

回顾这些年折腾软路由的经历，大家几乎都踩过这四大巨坑：

1. 💣 **“一人折腾，全家断网” (家庭地位粉碎机)**：

   网上的新手教程总喜欢教你一句：*“去主路由把 DHCP 网关改成旁路由 IP”*。

   这一步看似爽快，实则是灾难的开端！只要你哪天手痒想在后台升级固件、换个订阅节点、或者改改分流规则，旁路由一旦卡死或内存溢出，**全家 Wi-Fi 瞬间弹出黄色感叹号！**

   客厅里老婆正在追剧，屏幕突然无情转圈，老婆当场暴怒：“**喂！你怎么又把网折腾断了？！**”

   丈母娘的视频通话突然黑屏，老爸打麻将掉线，连地上的扫地机器人都卡在客厅中央发呆……下一秒，老婆大步流星走过来，**毫不犹豫一把拔掉弱电箱的所有电源！** 你辛辛苦苦调优了一周的脚本，直接被“物理拔插头法”一键火化！

2. 🐢 **“千兆宽带秒变小水管” (单网口折返跑卡死带宽)**：

   家里明明拉了千兆甚至 2.5G 宽带，结果手机测速只有三四百兆？

   因为在传统旁路由模式下，全家所有流量（微信聊天、刷抖音、看爱奇艺、甚至电脑往局域网 NAS 传电影）全部都要挤进旁路由的那根小网线里“折返跑”：发给旁路由，旁路由拆开再发回主路由。网线全双工瞬间挤爆，旁路由 CPU 飙到 100% 烫得能烤鸡蛋，网络延迟忽高忽低。

3. 🕸️ **“弱电箱盘丝洞与电费刺客” (多买硬件得不偿失)**：

   花了几百上千块特地买了一台 N100 小工控机当物理旁路由。网线多插一根，电源多占一个孔，小风扇常年嗡嗡响，弱电箱热得像个微波炉，每年还得平白无故多交几十块电费。

4. 🐘 **“大虚拟机笨重又迟钝” (冷启动要等半分钟)**：

   在 PVE 或 ESXi 虚拟机里开一个 OpenWrt 虚机，硬生生划走 2G~4G 内存不还。每次重启宿主机，虚拟机光引导加载就要等半分钟以上，虚机层层损耗吞吐量，稍微并发一大还容易假死。

**有没有一种可能：既能完美实现全域智能分流与去广告，又能让全家所有手机电脑完全不改网关、不改 DNS，而且就算把旁路由直接拔掉，全家也绝对不会断网？！**

---

<a id="how-it-works"></a>

## 👑 终极解法：大白话讲透“网关 + DNS 全双双指向主路由”

这就是 **CubeX** 带来的终极形态：**把主路由和旁路由各自擅长的事彻底拆开！**

用生活里的大白话打个比方：

* **主路由器**（RouterOS / 爱快 / OpenWrt）：相当于小区的**门卫大爷**。他手里有芯片级硬件加速引擎，最擅长看门放行。

* **CubeX 容器**：相当于小区的**专属摆渡专线**。专注于国际跨境业务协同与指定规则分流，安全高效、稳定无损。

```text

┌────────────────────────────────────────────────────────────────────────┐
│                      👑 CubeX 核心工作原理（大白话版）                  │
├────────────────────────────────────────────────────────────────────────┤
│ 1. 终端彻底躺平：全家手机、电视、电脑连上 Wi-Fi，网关是主路由，DNS 也是主路由！│
│    连主路由 DHCP Option 6 都不用改！新手机进家门，什么都不用配就能智能跨网分流与国际加速！   │
│                                                                        │
│ 2. 国内流量芯片直达：全家 90% 以上的大流量（微信、B站、爱奇艺、抖音、NAS）      │
│    门卫大爷（主路由硬件芯片）原地直接放行去光猫，万兆跑满，主路由 CPU 仅 ~1%！  │
│                                                                        │
│ 3. 国际业务精准分流：仅在访问跨境协同、国际开发或学术检索服务时，主路由才引导至 │
│    CubeX 双核中枢进行加速优化与策略分流，毫秒响应，零卡顿零等待！               │
│                                                                        │
│ 4. 免死金牌：就算拔掉 CubeX，全家也绝不断网！                          │
│    后台看门狗时刻盯梢，CubeX 就算在重启、升级甚至断电，主路由 0 秒自动切回      │
│    普通上网，客厅电视看《甄嬛传》丝滑得像没发生过任何事！家庭地位固若金汤！    │
└────────────────────────────────────────────────────────────────────────┘
```

---

<a id="table-comparison"></a>

### 🥊 传统全包旁路由 vs CubeX 真实体验对比表

| 对比维度 | 传统全包旁路由方案 | 👑 CubeX「网关+DNS全指主路由」终极形态 |
| :--- | :--- | :--- |
| **全家设备配置成本** | 麻烦！必须去每台手机手动改静态 IP，或者改主路由 DHCP Option 6 | **🎉 原生联动底座 100% 零修改！** ROS / 爱快 / OpenWrt 终端网关与 DNS 永远指主路由（普通家用硬路由仅需在 DHCP 填首选 DNS） |
| **国内网页/游戏速度** | ⚠️ 测速腰斩！流量在单网口折返跑，千兆宽带经常只跑出 400M | **🚀 满血狂飙！主路由芯片级 FastTrack 原地直出，跑满 2.5G/万兆物理线速！** |
| **主路由/宿主 CPU 开销** | 旁路由单核 100% 满载烤鸡蛋，发热卡顿 | **极度轻量（CPU 占用仅 ~1%），发热几乎为 0** |
| **旁路由重启或升级的影响** | 💥 **全家立刻断网！老婆电视剧卡死转圈，怒拔电源！** | **🛡️ 毫秒无感逃生！微信不断流、游戏不掉线、电视毫无感知！** |
| **内存开销与启动时间** | 笨重虚机占用 2GB~4GB 内存，冷启等半分钟 | **常驻物理内存仅 ~35MB~100MB，300 毫秒瞬间秒开！** |
| **广告拦截效果** | 规则老旧经常误杀，容易导致网页排版错乱 | **集成 217heidai 权威规则与 105 套分流，精准去广告零误杀** |

---

<a id="data-flow"></a>

### 🧭 设备接入与永不断网数据流向图

```text

[全家手机 / 平板 / 电脑 / 电视 / 智能家居]

      │
│ (适用边界：ROS / 爱快 / OpenWrt 原生联动底座下 网关=主路由IP, DNS=主路由IP · 终端与 DHCP 零改动；
│  普通家用硬路由如小米 / TP-Link / ASUS 网关仍指主路由，需在 DHCP 将首选 DNS 指 CubeX 并配静态回指)
      ▼
【物理主路由 (用户真实局域网段)】 (RouterOS / 爱快 / OpenWrt)

      │
      ├───── [1. 目标分流域名解析] ────────► 【CubeX 容器 (<host-ip> / 如 192.168.x.11)】
      │                                       │ (双核引擎 Mihomo × sing-box v1.14+)
      │                                       ├─ 国内域名 / 116+ 内置兼容白名单 ➔ 返回物理真实 IP
      │                                       └─ 目标国际域名 (协同/开发/AI) ➔ 返回 Fake-IP (198.18.x.x)
      │
      ├───── [2. 国内真实 IP 大流量 (占 90%+)] ──► 主路由硬件芯片原地直出光猫（完全不进入 CubeX 代理进程，高带宽零 CPU 损耗）
      │
      └───── [3. 目标分流 Fake-IP 流量] ────► 【CubeX 容器 (<host-ip>)】 ➔ 高速安全通道直通 ➔【全球互联网络】
                                              ▲
                                              │ (Netwatch / 看门狗 0 秒探针实时巡检)
                                      [CubeX 重启 / 升级 / 关机时]

                                              │
                                              ▼
                                 主路由自动秒切公共 DNS，全家网络绝对永不断线！

```

---

<a id="sandbox-vs-all-in-one"></a>

## 🛡️ 架构选型建议：为什么首推 PVE CT 容器？

在软路由部署上，大家经常纠结：**“是把容器塞进主路由肚子里，还是在 PVE 虚机里单独开个容器？”**

我们给所有极客朋友一句掏心窝子的话：**有条件强烈首选 PVE CT (LXC) 容器！**

* 🥇 **首推方案：Proxmox VE (PVE) CT 容器**

  * **主路由不伤身**：物理主路由（如 ROS / 爱快）专心干拨号和硬件转发，绝不承担高并发解密；

  * **保护路由器闪存**：很多硬路由（如 RB5009、CCR2004）内部只有几百兆小闪存，天天写日志更新规则很容易把闪存写坏；而在 PVE 里用的是固态硬盘，随便折腾随便写；

  * **原生物理万兆吞吐**：CT 容器共享宿主 Linux 内核，没有虚拟化中间商赚差价，轻量秒启，万兆轻松跑满；

  * **真·免死金牌**：PVE 宿主机重启，主路由依然稳如磐石，全家照样正常看电视上网。

* 🥈 **备选方案：主路由原生容器（RouterOS 容器 / 爱快 Docker / OpenWrt 内部容器）**

  * **适合人群**：弱电箱极小，只有单单一台路由器、没有多余主机的朋友。

  * **CubeX 保驾护航**：针对单体环境，CubeX 做了超低内存限制与看门狗逃生，单体设备也能安心用！

---

<a id="benchmark"></a>

## 权威实测：CubeX vs 传统方案全维度对决

> 实测环境：MikroTik CCR2004 / x86 软路由，搭载 2.5G 物理宽带，同一节点同一时间压测。

| 实测对比项目 | 传统全包旁路由方案 | 🌌 CubeX 深度自研方案 | 真实体验差距 |
| :--- | :--- | :--- | :--- |
| **常驻物理内存** | 560MB ~ 1.2GB（容易爆内存死机） | **35MB（平时）~ 109MB（百级节点全开）** | 内存占用直接砍掉 80%~90%，小机器也能稳如狗 |
| **冷启动到可用** | 需等待 NTP 校时和节点测速，卡 1~3 分钟 | **0.46 秒（开机即刻可用，秒开 Google）** | 真正开机即用，零等待零卡死 |
| **双核秒级热切换** | 切一次断网 1~3 分钟，必须全量重测 | **1.02 秒完成无损切换（策略秒级恢复）** | 全家看片刷剧毫无中断感觉 |
| **国内大流量测速** | 强改网关折返跑，测速从 2400M 暴跌到 450M | **网关指主路由芯片直通，直接跑满 2400M！** | **测速直接提升 5.3 倍！** 主路由 CPU 仅 ~1% |
| **国际链路单线程测速** | 握手抖动，单线程仅 85Mbps，延迟波动 ±45ms | **单线程 320Mbps，延迟极其平稳（波动 <3ms）** | 吞吐提升 3.7 倍，4K 秒开拖拽零缓冲 |

---

<a id="screenshots"></a>

## 📸 控制台真实界面一览 (60FPS 顺滑体验)

<div align="center">

### 1. ✨ 全息动态流量拓扑大屏

> *全屋设备物理 MAC 实时识别、60FPS 丝滑不掉帧、鼠标移动零卡顿、真实网速毫秒级动态刷新！*  

<img src="docs/assets/screenshots/cubex-live-topology-canvas.png" alt="CubeX 全息动态流量拓扑大屏" width="95%" />

### 2. 全息网络总览与微光健康跑分

<img src="docs/assets/screenshots/cubex-live-security-radar.png" alt="CubeX 全息网络总览" width="95%" />

### 3. 宿主共生中枢与立即自愈

<img src="docs/assets/screenshots/cubex-live-host-symbiosis.png" alt="CubeX 宿主共生联动" width="95%" />

### 4. 217heidai 权威去广告与 105 套全量分流规则体系

<img src="docs/assets/screenshots/cubex-live-adblock-filter.png" alt="CubeX 权威规则分流体系" width="95%" />

</div>

---

<a id="announcement"></a>

## 📢 核心演进与最新亮点 (完整记录见 [CHANGELOG.md](CHANGELOG.md) 与 [Releases 最新发布页](https://github.com/zyeyefyass/CubeX/releases/latest))

> [!IMPORTANT]
> ### 👑【v10.0 · Web Deployer `/deploy` · Single-Volume 单卷架构 · 双核状态机 LKG 自愈 · Doctor 深度体检】
>
> | 核心能力模块 | v10.0 六大核心升级与实测验证 |
> | :--- | :--- |
> | **Web Deployer `/deploy` 与架构分层** | **三大主路由一键共生自愈**：原生覆盖 **RouterOS v7 / 爱快 iKuai / OpenWrt (iStoreOS)**；**轻量沙盒底座统一交付**：覆盖 **PVE LXC / 飞牛 fnOS / 通用 Linux (Docker)**；免密模式高危写入返回 `HTTP 403` 拦截，SSE/日志/快照全链路脱敏 0 泄露 |
> | **Single-Volume 单卷存储与平滑迁移** | 统一采用 `/opt/cubex/store`（Docker 为 `/app/store`）；`v9.999 → v10.0` 升级自动打快照 `pre-v10-*`、软链收敛与路径冲突消除，首启失败自动回滚还原旧版目录与二进制 |
> | **轻量沙盒统一交付与彻底卸载** | `install.sh` 具备前置依赖检查、`--connect-timeout 8`、HTML 错误页拒收与 SHA256 强校验；独立 `uninstall.sh [--purge]` 完整清理策略路由、`nftables` 与 `/etc/resolv.conf`，卸载后直连不断网 |
> | **双核状态机 LKG 自愈与低内存压测** | Mihomo ⇄ sing-box 连续热切 0 僵尸进程/无端口残留；语法预检拦截、运行期冲突回退、损坏文件隔离与 `kill -9` Supervisor 自愈；`RulePruner` 256MB / 0 Swap 压测 0 OOM（PVE LXC 整机 ~80MB） |
> | **Doctor 深度体检与国内 DNS 防绕路** | 实测海外/国内 DoH TCP 443 对比探针、`:53` 占坑进程通用识别与 `kill -TERM` 指引、`ip_forward`/CA/磁盘检测；国内常用 DNS 死锁 `#DIRECT` 不绕路 |
> | **Calm Precision v2.0 视觉收口** | 哑光石墨深色与温润陶瓷浅色双主题统一收口，全局单色图标与响应式布局打磨，去除冗余装饰噪声 |
>
> **前序亮点回顾 (v9.999)**：Issue #16 DNS/DoH/PT 闭环修复、Mihomo 对称 MRS `RulePruner` 瘦身及订阅源 SLA 守恒。
>
> | 核心能力模块 | v9.999 升级亮点与工程价值 |
> | :--- | :--- |
> | **🛡️ Issue #16 DNS/DoH/PT 闭环与双核加固** | 海外 DoH 显式绑定代理组与直连兜底；`ForceProxyDomains` / `ForceDirectDomains` / 内置 PT 站 `nameserver-policy` 双核对齐；本机与主路由 OS 严格拆分、Mihomo DNS 日志豁免落盘及双核防僵尸/LKG 回退 |
> | **Mihomo 内存直降 45.5% 与去冗余** | 新增 Mihomo 对称 MRS `RulePruner`（33 套规则稳态 `76.23 MB → 41.55 MB`）、分级 DNS 缓存与有界缓冲；清理 11 项历史冗余（`-3.74 MB`）及 10 个零引用重复路由 |
> | **📊 SLA 守恒与 Calm Precision v2.0 收口** | 订阅源 SLA 严格守恒 `在线 + 失联 + 未测速 === 总节点` 并合并 EWMA 超时；清除假评分兜底、维保页无紫色收口及 `768×1024` 响应式修复 |
>
> **前序亮点回顾 (v9.998)**：Calm Precision 深浅双主题控制台大改版、飞牛多卷/防短路加固及爱快内置容器向导全仓对齐。

---

<a id="release-assets"></a>
### 📦 资产下载与校验清单 (Release Assets · 共 15 项产物)

> [!TIP]
> **各平台底座发布物对照表**：请根据您的宿主底座与硬件架构，前往 **[GitHub Releases 官方发布页](https://github.com/zyeyefyass/CubeX/releases/latest)** 获取最新版本的对应资产（完整包内置双核与全量 105 套规则，严格 0 Windows 产物；`cubexd-linux-*` 与 `CubeX-*-linux-*.zip` 为面板自更新及 `install.sh` 自动拉取/离线兜底专用；`CubeX-*-docker-*.tar.gz` 同时供**爱快/通用 Docker 后台手动离线导入**及 `install.sh` 无代理兜底使用）：

| 发布物文件模式 | 适用宿主与硬件架构 | 说明与用途 |
| :--- | :--- | :--- |
| `cubex_fnos_*_amd64.fpk` | 飞牛 fnOS (x86_64) | 飞牛私有云官方应用中心原生套件安装包（单卷挂载 `/app/store`，兼容老版 `/app/etc` 与 `/app/data`） |
| `cubex_fnos_*_arm64.fpk` | 飞牛 fnOS (aarch64) | 飞牛私有云 ARM64 官方应用中心套件包 (适配 OECT / 树莓派 / RK3566) |
| `cubex_istoreos_*_amd64.run` | iStoreOS / OpenWrt (x86_64) | 纯离线自包含 `.run` 一键安装包（`≤ 32 MB`，含 `procd` 守护、LuCI 菜单与 `uninstall.sh`） |
| `cubex_istoreos_*_arm64.run` | iStoreOS / OpenWrt (aarch64) | ARM64 纯离线自包含 `.run` 一键安装包（`≤ 32 MB`，含 `procd` 守护、LuCI 菜单与 `uninstall.sh`） |
| `CubeX-*-ros-amd64.tar` | 软路由系统 (x86 软路由) | 软路由系统原生未压缩容器镜像（支持管理终端拖入直装） |
| `CubeX-*-ros-arm64.tar` | 软路由系统 (RB5009/CCR/ARM) | 软路由系统 ARM64 原生容器镜像（适配 64 位 ARM 硬路由） |
| `CubeX-*-docker-amd64.tar.gz` | 爱快 iKuai / 通用 Docker / 飞牛 / NAS / PVE | x86 容器离线镜像压缩包（供**爱快/通用 Docker 后台手动离线导入**及 `install.sh` 无代理兜底使用，内置双核与全量 105 套规则） |
| `CubeX-*-docker-arm64.tar.gz` | 通用 Docker / 飞牛 ARM / OECT / 树莓派 | ARM64 容器离线镜像压缩包（供 **Docker 后台手动离线导入**及 `install.sh` 无代理兜底使用） |
| `CubeX-*-linux-amd64.zip` | Linux amd64 (PVE/LXC/Ubuntu/Debian) | 完整独立开箱包（脚本自动拉取与离线放置专用，内含 `bin/cubexd`、`bin/cubex`、双核引擎及 105 套规则） |
| `CubeX-*-linux-arm64.zip` | Linux arm64 (树莓派/香橙派/ARM软路由) | ARM64 完整归档发布包（脚本自动拉取与离线放置专用，内含 `bin/cubex`） |
| `cubexd-linux-amd64` | Linux amd64 | 纯单二进制控制面（面板自更新原地平滑热更新专用） |
| `cubexd-linux-arm64` | Linux arm64 | ARM64 单二进制核心控制面（面板自更新原地平滑热更新专用） |
| `setup-routeros-v7.rsc` | RouterOS v7 全自动脚本 | RouterOS v7 全自动容器部署、策略路由与看门狗合一编排脚本 |
| `install.sh` | 通用一键安装主脚本 | 4 类宿主统一部署入口（PVE LXC / 通用 Linux 与爱快 KVM 虚拟机 / OpenWrt·iStoreOS Docker / 飞牛 fnOS SSH Docker；⚠️ 不适用于爱快物理宿主机、RouterOS、无 Docker 的 OpenWrt 纯原生直装） |
| `SHA256SUMS` | 全平台校验文件 | 全部 15 项发布产物完整性 SHA256 校验清单（含 14 条资产摘要） |

---

## 🚀 六大主流平台保姆级部署实战 (选一种适合你的就行)

<a id="deploy-pve"></a>

### 方式 A：Proxmox VE (PVE) CT 容器部署 (🥇 强烈推荐 · 沙盒隔离 · 万兆无损)

如果你家里有一台跑 PVE 的迷你小主机（比如 N100、J4125、工控机），这是**最完美、最省心、性能最好的方案**！

#### 1. 终端一行命令搞定全自动部署

登录 PVE 网页控制台，打开右上角【节点 Shell 终端】，复制下面这一行命令粘贴进去回车：

```bash
curl -4 -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh
```

离线安装或卸载维护：

```sh
sh install.sh --offline --yes          # 本地离线安装 / 保配置覆盖升级
sh install.sh --uninstall              # 卸载服务（保留配置目录备份）
sh install.sh --uninstall --purge      # 彻底卸载并清空服务、规则与数据目录
```

> 💡 *全平台统一入口为 `install.sh`（在线自动识别 PVE 底座，也可显式指定 `--platform=pve`；如需保留配置或彻底卸载可运行 `sh install.sh --platform=pve --uninstall` / `sh install.sh --platform=pve --uninstall --purge`）。*

> **这行命令会自动帮你做完所有事情（纯国内直连友好）**：
>
> 1. 触发 `cubex_preflight_check_deps` 预检并自动安装轻量 Alpine/Debian 依赖，拉取镜像时严格执行 `--connect-timeout 8`、HTML 错误页拒收与 SHA256 强校验；
> 2. 自动透传 TUN 虚拟网卡，建立强隔离 CT 容器（PVE LXC 整机实测内存占用 `~80MB`，256MB / 0 Swap 压测 0 OOM）；
> 3. 初始化单卷持久化目录 `/opt/cubex/store/{data,etc,install.manifest.json}`（兼容软链 `data` / `etc`），有界诊断日志落盘于 `/opt/cubex/store/data/logs/core-diag.log`；
> 4. 从 `v9.999` 原地升级至 `v10.0` 时自动生成迁移快照 `/opt/cubex/store/migrations/pre-v10-*`，若首启异常则自动触发快照回滚还原；
> 5. 屏幕上直接打印出你的 CubeX 控制台与部署向导网址（`http://<host-ip>:2026` 与 `http://<host-ip>:2026/deploy`）。

#### 2. 主路由配一下（30 秒搞定 · 一键共生与手动兜底二选一）

- **方式 A（推荐 · ROS / 爱快 / OpenWrt 三大主路由一键共生）**：
  - `v10.0` 已支持在设好控制台口令后，通过控制台 **`/deploy` 部署向导** 或左侧 **【宿主共生】** 一键下发共生路由（`198.18.0.0/15`）与 DNS 接管，自带断网自动自愈回切看门狗，**无需手动敲任何规则**（免密模式下高危写入将触发 `HTTP 403` 安全拦截）。
- **方式 B（通用主路由手动兜底）**：
  1. 登录物理主路由后台，添加一条静态路由：目的地填 `198.18.0.0/15`，下一跳指向 CubeX 容器 IP（如 `<host-ip>`）；
  2. 主路由上游 DNS **建议仅填 CubeX 容器 IP**（避免部分主路由并发查询备用公共 DNS `223.5.5.5` 导致 Fake-IP 漏流）；仅在纯手动无联动脚本且需要兜底时，再额外填写备用公共 DNS（如 `223.5.5.5`）；
  3. **全家手机电脑完全不用改，网关和 DNS 继续保持指向主路由即可！**

---

<a id="deploy-ros"></a>

### 方式 B：MikroTik RouterOS v7 容器一键部署 (工业级硬路由共生)

如果你的主路由就是 MikroTik（RB5009、CCR2004、x86 ROS）：

1. **下载镜像**：在上方清单下载对应架构的最新版 `CubeX-*-ros-amd64.tar`（或 `arm64.tar`）；

2. **传进路由器**：打开 WinBox，把 `.tar` 文件直接拖进【Files】列表（推荐放在 U 盘或 SSD 磁盘如 `disk1/`）；

3. **一键运行脚本或使用 `/deploy` 向导推送**：打开 WinBox 的【Terminal】终端，执行 `/tool fetch url="https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/setup-routeros-v7.rsc" mode=https dst-path=setup-routeros-v7.rsc; /import setup-routeros-v7.rsc`；也可在另一台 CubeX 节点的 **`/deploy` 部署向导** 中选择 `RouterOS` 进行远程编排推送。

> [!NOTE]
> **控制台免密安全拦截提示**：通过 `/deploy` 执行 RouterOS 远程编排或回滚属于高危写入操作。若当前控制台处于**免密模式**（未设置登录口令），相关写入接口将触发 **`HTTP 403` 安全拦截**；请在控制台设置访问口令后再行操作。

4. 30 秒内脚本会自动建好容器、配置好 VETH 网卡和 Netwatch 0 秒逃生看门狗，控制台立刻可用！

---

<a id="deploy-ikuai"></a>

### 方式 C：爱快 iKuai 64位 主路由部署（原生容器离线导入 / KVM 虚拟机）

> [!IMPORTANT]
> **⚠️ 爱快宿主权限边界说明**：爱快（iKuai）官方系统不开放 Root SSH，**不支持直接在爱快宿主机运行 `install.sh`**！请按实际需求选择下方两条部署路径之一。

爱快主路由的七层流控非常强，在爱快内以容器或轻量 KVM 虚拟机运行 CubeX，既能保留爱快原汁原味的流控，国内流量还能跑满物理线速！

#### 路径 ①：爱快原生容器部署（推荐 · 保姆级 3 步搞定）

##### 步骤 1：导入镜像（无代理离线导入 / 在线拉取二选一）

1. **无代理离线导入（推荐）**：在上方清单或 Releases 手动下载 `CubeX-v10.0-docker-amd64.tar.gz`（其他版本请对应替换版本号）；
2. 登录爱快 Web 后台，进入 **【高级应用】➔【容器】➔【镜像管理】**（部分固件路径为【高级应用】➔【插件营销】➔【Docker】➔【镜像管理】）；
3. 上传刚刚下载的 `CubeX-v10.0-docker-amd64.tar.gz` 完成离线导入（若爱快容器已配置国内加速源，也可直接在线拉取 `fyasshole/cubex:latest`；导入后标签为 `fyasshole/cubex:latest` / `cubex:latest`）。

##### 步骤 2：创建并启动容器

1. 进入【网络设置】（接口旁路），添加一个 `macvlan` 网络，绑定你的内网 LAN 口（网段按自己家里的填，如 `192.168.x.0/24`，网关填爱快自身的真实 LAN IP）；

2. 进入【容器列表】➔ 点击【添加】：

   - **名称**：填 `cubex`；

   - **镜像**：选择 `fyasshole/cubex:latest`（或 `cubex:latest`）；

   - **网络类型**：选择刚刚建好的 macvlan，给它填一个专属 IP（例如 `192.168.x.11`）；

   - **务必勾选【开机自启】和【特权模式】**；

   - **单卷挂载目录（v10.0 推荐）**：

     * `/docker/cubex` 挂载到 `/app/store`（环境变量 `CUBEX_STORAGE_MODE=single_store`）；
     * **老用户多卷迁移提醒：若此前使用 `-v /docker/cubex/data:/app/data` 与 `-v /docker/cubex/etc:/app/etc` 双卷挂载，升级 v10.0 后 `entrypoint.sh` 仍保持 100% 兼容，建议在维护窗口将原有 `data/`、`etc/` 合并迁入 `/docker/cubex/` 后统一切为单卷 `/app/store` 挂载。**

3. 点击保存并启动！打开浏览器访问 `http://<host-ip>:2026` 即可看到控制台。

##### 步骤 3：爱快后台设置回指（终端网关与 DHCP DNS 永远指向爱快主路由）

1. 进入爱快【网络设置】➔【静态路由】➔ 点击【添加】：

   - 目的地址填 `198.18.0.0`，子网掩码填 `255.254.0.0`，下一跳填 CubeX 的 IP（如 `192.168.x.11`），保存。

2. 进入爱快【网络设置】➔【DNS 设置】：

   - 首选 DNS 填 CubeX 的 IP（如 `192.168.x.11`），备选填公共 DNS（如 `223.5.5.5`）；

3. **爱快自身的 DHCP 设置里的网关和首选 DNS 绝对保持爱快自身真实 LAN IP 不变！**

   *(偷懒捷径)*：或者直接进入 CubeX 控制台左侧【宿主共生凭据】，选爱快填入管理密码，点击**【立即自愈】**，系统通过 RPC 自动帮你把路由和 DNS 全配好！

#### 路径 ②：爱快 KVM 虚拟机部署（适合使用 `install.sh` 一键脚本）

1. 登录爱快 Web 后台，进入 **【高级应用】➔【虚拟机】**，新建一台轻量 **Debian / Alpine** KVM 虚拟机（建议 1 核 256MB~512MB 内存，网卡桥接内网 LAN）；
2. 通过 SSH 登录该 Debian / Alpine 虚拟机内部终端，运行统一 `install.sh` 一键脚本即可全自动部署并注入爱快旁路加固：

```bash
curl -4 -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh
```

部署完成后同样在 CubeX 控制台【宿主共生凭据】填入爱快 IP 与管理密码点击 **【立即自愈】** 即可。

---

<a id="deploy-openwrt"></a>

### 方式 D：iStoreOS / OpenWrt 离线 `.run` 一键包与 Docker 部署 (原生 `procd` / LuCI / 0 秒逃生看门狗)

针对 OpenWrt / iStoreOS 玩家，CubeX 提供 **纯离线自包含 `.run` 原生安装包**（无 Docker 环境首选，不走 `install.sh`）与 **Macvlan Docker（已装 Docker 偏好容器隔离时，通过 `install.sh` 部署）** 两种模式：

#### 途径 ①：iStoreOS 离线 `.run` 自包含安装包 (🥇 无 Docker 纯原生首选 · 免 SSH · 无代理可用)

- **全离线免代理安装**：从 [Releases](https://github.com/zyeyefyass/CubeX/releases/latest) 下载 `cubex_istoreos_*_amd64.run`（或 `arm64.run`，均 ≤ 32 MB）；**iStore 商店网页端【手动安装】上传**即可触发执行，免 SSH、纯离线无外网代理环境同样零障碍完成安装（注意：无 Docker 的纯原生安装请勿运行 `install.sh`，统一使用本 `.run` 包）；
- **原生生态无缝集成**：自动写入 `procd` 开机自启守护、注册 LuCI 21.02+ 管理菜单直达控制台，并自动将持久化配置与规则写入 `/etc/sysupgrade.conf`，系统升级固件配置不丢失；
- **完整性校验、命令行安装与干净卸载**（如需终端操作或维护）：
  ```sh
  # 1. 校验 .run 头部与内嵌载荷 SHA256 及 CPU 架构
  sh cubex_istoreos_*_amd64.run --check

  # 2. 执行原生安装（默认部署至 /opt/cubex）
  sh cubex_istoreos_*_amd64.run

  # 3. 干净卸载（完整清理 procd 服务、LuCI 菜单、UCI/nftables cubex_symbiotic 表、策略路由 table 2022/198.18.0.0/15 与 /etc/resolv.conf，卸载后直连外网不断网）
  sh /opt/cubex/uninstall.sh          # 保留配置备份
  sh /opt/cubex/uninstall.sh --purge  # 彻底清空配置与持久化数据
  ```

#### 途径 ②：OpenWrt / iStoreOS Docker 部署（已装 Docker 偏好容器隔离 · `install.sh` Macvlan + 0 秒逃生看门狗）

1. **在线一键安装**（在 OpenWrt / iStoreOS SSH 终端执行，脚本自动识别 `openwrt-docker` 底座）：

   ```sh
   curl -4 -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh
   # 或显式指定平台与自定义面板端口（例如 2028）：
   # curl -4 -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh -s -- --platform=openwrt-docker --port=2028
   ```

2. **无代理离线安装与卸载维护**：从 Releases 下载最新版 `CubeX-*-docker-amd64.tar.gz`（或 `arm64.tar.gz`）和统一安装主脚本 `install.sh`，上传至 OpenWrt 的 `/tmp` 目录后在终端执行：

   ```sh
   cd /tmp && sh install.sh --platform=openwrt-docker --pkg=/tmp/CubeX-v10.0-docker-amd64.tar.gz --offline
   # 如需保留配置卸载或彻底清零（同步还原策略路由与 nftables 规则，卸载不断网），可执行：
   # sh /tmp/install.sh --platform=openwrt-docker --uninstall --purge
   ```

   脚本会在 30 秒内自动载入镜像、建好 Macvlan 容器、打通 `macvlan-shim` 互通接口、下发 `198.18.0.0/15` 回指路由并挂载 `cubex-watchdog` 0 秒逃生看门狗！默认宿主机持久化目录为 `/etc/cubex`（挂载 `/etc/cubex/data` 与 `/etc/cubex/etc`，卸载器落盘于 `/etc/cubex/uninstall.sh`，区别于通用 Linux 与 iStoreOS 原生 `.run` 的 `/opt/cubex`）。

---

<a id="deploy-fnos-linux"></a>

### 方式 E：飞牛 fnOS 原生应用套件 (.fpk) 极速部署 (🏆 官方应用中心标准 · 0门槛首选)

飞牛 fnOS 秉承极简科技美学，CubeX 官方全面遵循飞牛私有云官方应用规范，提供专属原生 `.fpk` 套件，享受与官方应用同等的开箱即用、桌面专属水晶图标与应用中心全生命周期托管体验！

#### 途径 ①：飞牛应用中心【手动安装】官方 .fpk 套件 (强烈推荐 · 5秒极速)

##### 1. 下载对应架构的应用套件：
在上方 [📦 资产下载清单](#release-assets) 或 GitHub Releases 页面下载对应架构的 `.fpk` 文件：
- **x86_64 处理器**（Intel / AMD 小主机、NAS 实体机）：下载 `cubex_fnos_*_amd64.fpk`
- **aarch64 处理器**（ARM 架构设备）：下载 `cubex_fnos_*_arm64.fpk`

##### 2. 飞牛控制台一键安装：
1. 登录飞牛 fnOS 网页桌面，打开【应用中心】；
2. 点击右上角【手动安装】，将下载好的 `cubex_fnos_*_xxx.fpk` 文件上传并确认安装；
3. 系统将在 5 秒内全自动完成 Docker 容器拉取、权限分配与桌面快捷方式注册！

> [!TIP]
> **终端极速安装命令行**（进阶玩家可选）：
> 登录飞牛 SSH 终端，直接执行：
> ```bash
> sudo appcenter-cli install-fpk cubex_fnos_*_amd64.fpk
> ```

##### 3. 开箱使用与影音刮削加速：
- **桌面快捷直达**：安装成功后，飞牛桌面立即呈现 CubeX 水晶立方体图标，点击即可秒开暮光冰晶控制台（或浏览器访问 `http://<飞牛NAS-IP>:2026/`）；
- **影音专属加速**：进入 CubeX 控制台【局域网设备】列表，将飞牛 NAS 单键切换为 **【🎬 影音NAS】** 模式：
  - **海报墙极速刮削**：TMDB、TVDB、Fanart 封面与 Docker 镜像秒级拉取；
  - **大文件满血直连**：PT/BT 下载与局域网播放串流 100% 走本地直连直出，跑满万兆物理线速，绝不占用外部代理带宽！
- **平滑升级与纯净卸载**：
  - **单卷持久化路径（v10.0）**：飞牛应用中心 `.fpk` 套件统一单卷挂载 **`${TRIM_PKGVAR:-/vol1/@appdata/cubex}:/app/store`**（Docker / Compose / SSH `install.sh` 默认挂载 `/vol1/1000/docker/cubex:/app/store`）。**老用户迁移提醒：若此前手动挂载双卷 `/app/etc` + `/app/data`，可继续兼容运行或于停机维护时合并目录改挂 `/app/store`。**
  - **在线升级**：新版本发布后，直接在应用中心再次手动安装新版 `.fpk`，原有规则与配置 100% 原生继承；
  - **彻底卸载**：应用中心点击【卸载】，全自动停止并清空容器沙盒，0 孤儿进程，0 宿主系统残留。

---

#### 途径 ②：飞牛 SSH 命令行一键部署 Docker 版（`install.sh` 命令行备选）

如果偏好在飞牛 SSH 终端通过命令行自动化部署、离线加载 Docker 归档或执行 `--uninstall --purge` 维护，可直接运行统一脚本 `install.sh`（自动识别 `fnos`，新装默认落盘与挂载 **`/vol1/1000/docker/cubex/{etc,data}`** ➔ 容器 `/app/{etc,data}`；若检测到存量 `/vol1/1000/cubex` 目录则自动兼容沿用，亦支持 `--dir=` 自定义路径）：

```bash
# 在线一键部署（自动识别 fnos）：
curl -4 -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh
# 无代理离线安装（传入下载的 docker-*.tar.gz）：
# sh install.sh --platform=fnos --pkg=/tmp/CubeX-v10.0-docker-amd64.tar.gz --offline
# 保留配置卸载 / 彻底清空数据：
# sh install.sh --platform=fnos --uninstall [--purge]
```

#### 途径 ③：使用 Docker Compose 手动编排 (通用 Linux / 进阶用户)

官方开箱即用模版文件：[scripts/docker/docker-compose-fnos.yml](https://github.com/zyeyefyass/CubeX/blob/main/scripts/docker/docker-compose-fnos.yml)

##### 1. 一行命令极速下载并启动：

```bash

curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/scripts/docker/docker-compose-fnos.yml -o docker-compose.yml && docker compose up -d

```

##### 2. 或在飞牛/Linux 机器上手动新建 `docker-compose.yml`：

```yaml

# ==============================================================================

# 🌌 CubeX · 飞牛 fnOS / 通用 Docker 宿主共生极简部署配置 (Docker Compose)

# 专为 飞牛 fnOS、群晖 DSM、极空间、爱快 iKuai Docker 及通用 Linux 设计

# ==============================================================================

version: '3.8'

services:

  cubex:

    image: fyasshole/cubex:latest

    container_name: cubex

    restart: always

    network_mode: host

    privileged: true

    cap_add:

      - NET_ADMIN

      - NET_RAW

    devices:

      - /dev/net/tun:/dev/net/tun

    volumes:

      # v10.0 单目录持久化卷 (自动承载 etc 与 data；老用户若沿用双卷 /app/etc + /app/data 仍可兼容，建议迁移至 /app/store)

      - /vol1/1000/docker/cubex:/app/store

      - /etc/localtime:/etc/localtime:ro

    environment:

      - TZ=Asia/Shanghai

      - CUBEX_ENV=production

      - CUBEX_STORAGE_MODE=single_store

      - GOMEMLIMIT=128MiB

    logging:

      driver: "json-file"

      options:

        max-size: "10m"

        max-file: "3"

```

保存后执行 `docker compose up -d` 即可！

#### 途径 ④：单行 Docker 命令直接运行 (Host 模式)

```bash

docker pull fyasshole/cubex:latest

docker run -d \

  --name cubex \

  --restart always \

  --network host \

  --privileged \

  --cap-add=NET_ADMIN \

  --cap-add=NET_RAW \

  --device /dev/net/tun:/dev/net/tun \

  -v /vol1/1000/docker/cubex:/app/store \

  -v /etc/localtime:/etc/localtime:ro \

  -e TZ=Asia/Shanghai \

  -e CUBEX_STORAGE_MODE=single_store \

  -e GOMEMLIMIT=128MiB \

  fyasshole/cubex:latest

```

---

<a id="deploy-linux-cli"></a>

### 方式 F：通用 Linux 终端一键全自动安装

如果你使用的是纯净的 Ubuntu / Debian / CentOS / Arch Linux 实体机或虚拟机：

```bash
curl -4 -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/zyeyefyass/CubeX/main/install.sh | sh
```

离线安装或卸载维护：

```sh
sh install.sh --offline --yes          # 本地离线安装 / 保配置覆盖升级
sh install.sh --uninstall              # 卸载服务（保留配置目录备份）
sh install.sh --uninstall --purge      # 彻底卸载并清空服务、规则与数据目录
```

脚本会自动识别系统架构，检查基础依赖（`cubex_preflight_check_deps`），默认单卷部署至 `/opt/cubex/store`（`data`/`etc` 自动软链收敛，有界日志落盘于 `/opt/cubex/store/data/logs/core-diag.log`）；`v9.999 → v10.0` 原地升级自动生成回滚快照 `/opt/cubex/store/migrations/pre-v10-*`；`sh /opt/cubex/uninstall.sh --purge` 会完整清理服务、策略路由、`nftables` 与 `/etc/resolv.conf`，卸载不断网。

#### `install.sh` 统一入口适用宿主矩阵与常用参数

- **支持运行 `install.sh` 的 4 类宿主**：
  1. **Proxmox VE（PVE）宿主机**：自动创建 / 原地升级 / 卸载 Alpine LXC 旁路由沙盒（`--platform=pve`）；
  2. **通用 Linux 与爱快 KVM 虚拟机**：支持原生 `systemd` / `OpenRC` 与 Docker 双模式（`--platform=linux`，自动注入爱快旁路加固）；
  3. **OpenWrt / iStoreOS（已装 Docker）**：自动识别 `openwrt-docker`，自动编排 Macvlan 容器、回指路由与看门狗，支持本地 `docker-*.tar.gz` 离线加载；
  4. **飞牛 fnOS（SSH 命令行 Docker 部署）**：作为应用中心 `.fpk` 的命令行备选，自动识别 `fnos` 持久化路径拉起 Docker 容器。
- **明确不支持直接运行 `install.sh` 的 3 类场景**：
  1. **爱快（iKuai）官方物理宿主机**：官方系统无 Root SSH，请使用 `CubeX-*-docker-amd64.tar.gz` 在爱快 Web 后台离线导入容器，或在爱快内新建 Debian/Alpine KVM 虚拟机运行 `install.sh`；
  2. **MikroTik RouterOS**：请下载 `CubeX-*-ros-*.tar` 并使用专用脚本 `setup-routeros-v7.rsc`；
  3. **无 Docker 的 OpenWrt / iStoreOS 纯原生安装**：请使用专用自包含离线安装包 `cubex_istoreos_*_{amd64,arm64}.run`。

| 常用参数 | 作用与说明 |
| :--- | :--- |
| `--platform=<type>` | 指定平台：`auto`（默认自动识别）\| `linux` \| `pve` \| `fnos` \| `openwrt-docker` |
| `--pkg=<path>` | 显式指定本地离线 `.zip` 或 `docker-*.tar.gz` 路径（不存在或校验损坏立即报错退出） |
| `--offline` | 纯离线模式，禁止访问远程镜像源或 GitHub |
| `--port=<port>` | 自定义 Web 控制台监听端口（默认 `2026`） |
| `--uninstall [--purge]` | 干净卸载服务；追加 `--purge` 同步清空持久化配置与数据 |
| `-y \| --yes` | 非交互自动确认模式 |

---

<a id="quickstart-guide"></a>

## 📖 CubeX 极简使用指南 (安装好后怎么用 · 3 步开箱即用)

很多朋友部署完 CubeX 后，打开控制台网页（`http://你的旁路由IP:2026`）会有疑问：“我已经装好了，接下来该怎么使用？怎么让全家设备享受加速？”

CubeX 最大的特点就是**高度自动化与全链路自愈**。你不需要懂底层复杂的网络命令，**只需在控制台依次完成简单的 3 步，全家网络即可无感起飞**：

---

<a id="guide-step1-host"></a>

### 📍 第 1 步：填入主路由宿主凭据，点击【保存凭据并立即联动】

进入控制台左侧 **【宿主共生】** 页面：
1. **展开凭据配置**：点击右侧【配置凭据】按钮；
2. **选择主路由类型**：根据你家里的主路由系统选择（`MikroTik RouterOS v7` / `爱快 iKuai` / `OpenWrt` / `Linux / 飞牛`）；
3. **输入连接信息**：输入主路由 IP 地址（如 `192.168.x.1`）、管理用户名和密码；
4. **点击【保存凭据并立即联动】**：**CubeX 会在后台全自动完成主路由联动配对！** 自动注入 `198.18.0.0/15` 分流回指路由、接管 DNS 解析调度、植入 Netwatch 毫秒逃生看门狗。**用户无需去主路由后台手动敲任何命令或改动配置，全自动一键搞定！**

> 💡 **通用家用硬路由（小米 / TP-Link / 华硕 ASUS / Padavan 等）免密联动边界说明**：
> - **原生联动底座（RouterOS / 爱快 / OpenWrt）** 支持主路由原生 DNS 劫持与看门狗，**终端网关与 DNS 永远指向主路由**，无需改动 DHCP。
> - **普通家用硬路由** 无法通过 API 接管主路由自身 DNS 转发，因此**终端网关依然保持指向主路由**，需在主路由后台完成两步配置：
>   1. 将局域网 **DHCP 首选 DNS** 指向 CubeX IP（备用 DNS 建议留空防抢答）；
>   2. 新增静态路由 `198.18.0.0/15 → <CubeX IP>`；若路由固件提示 `/15` 掩码（`255.254.0.0`）或网段非法，请拆分为两条标准 `/16` 静态路由添加：
>      - `198.18.0.0`（掩码 `255.255.0.0`，下一跳 `<CubeX IP>`）
>      - `198.19.0.0`（掩码 `255.255.0.0`，下一跳 `<CubeX IP>`）
>   3. 若极端精简硬路由完全不支持静态路由，可在需要分流的指定终端手动将默认网关与 DNS 指向 CubeX IP（不影响家里其他设备），或直接使用混合代理端口 `7890`。

---

<a id="guide-step2-heal"></a>

### 📍 第 2 步：点击【立即自愈】，全链路巡检与健康加固

保存凭据后，直接点击页面中央醒目的核心主控按钮 —— **【立即自愈】**！

CubeX 会全自动通过 API / SSH 驱动双核热重载与底层全链路自愈：
- **双核规则热重载**：重新理顺 Mihomo 和 sing-box 双引擎规则树，自动清理失效连接与僵尸套接字；
- **主路由策略自愈巡检**：自动核验主路由的 `198.18.0.0/15` 回指路由是否健康，全屋国内流量依然 100% 物理直出主路由芯片；
- **DNS 防泄露调度加固**：规范双栈 DNS 解析优先级与 AAAA 回退逻辑，防范明文解析泄露；
- **Netwatch 毫秒逃生看门狗编排**：动态植入故障监控探针，确保旁路由万一关机，全家网络 50ms 内秒级切回主路由直连，**家里永不断网**！

---

<a id="guide-step3-subs"></a>

### 📍 第 3 步：在【应用分流】配置订阅和节点，享受地区与策略智能分流

主路由配对自愈完成后，为 CubeX 注入加速节点：

1. **导入订阅源或自建节点**：
   - 点击顶栏或页面中央的 **【导入中枢】**；
   - **服务商订阅（最推荐）**：在【批量导入订阅】粘贴订阅链接（以 `https://` 开头），点击【立即一键导入】，秒级自动拉取所有节点；
   - **自建节点**：在【批量导入自建节点】粘贴完整节点协议链接（格式为 `协议://...`，必须包含协议头，不能只填裸 IP 地址），系统自动识别并归入集群；
2. **智能地区策略组自动生效**：
   - 系统内置多区域智能调度策略组，毫秒级自动测速优选与故障平滑回退，**日常完全不需要手动来回切换节点**；
3. **【一句话网站分流】随心调控**：
   - 在【规则与分流】页面，输入任意网址（如 `github.com`），点击 **【强制走加速】**、**【🏠 强制走直连】** 或 **【🛑 屏蔽该网站】**，300ms 双核零感热重载生效！

---

<a id="auto-healing"></a>

## 控制台里的【立即自愈】到底是干嘛的？

打开 CubeX Web 控制台，在左侧【宿主共生】里，你会看到一个醒目的主控按钮 —— **【立即自愈】**。

很多朋友问：“这个按钮是干什么的？什么时候该点它？”

用大白话解释：**它是你的“网络速效救心丸”！**

平时你完全不需要去背那些复杂的 iptables 命令、不需要懂策略路由怎么写。只要你遇到了以下任何情况：

* 刚装好 CubeX，想让主路由和旁路由立刻自动配对联动；

* 换了主路由或者改了局域网网段；

* 感觉网络好像哪里不通、或者怀疑 DNS 有泄露；

* 不小心改乱了主路由设置。

**你只需要点一下这个【立即自愈】按钮！**

系统底层会在几秒钟内自动串行完成四重加固：

1. **双核规则热重载**：重新理顺 Mihomo 和 sing-box 双引擎规则树，自动清理失效连接；

2. **主路由策略自愈**：自动检查并修好主路由的 `198.18.0.0/15` 回指路由，关掉容易引起丢包的 ICMP 重定向；

3. **看门狗逃生编排**：动态植入故障监控探针，确保旁路由万一关机，全家网络毫秒切换回普通宽带；

4. **IPv6 解析调度与防泄露加固**：规范双栈 DNS 解析优先级与 AAAA 回退逻辑，防范明文解析泄露，保障国际协同业务流量平稳高效运行。

---

---

<a id="community-feedback"></a>

## 💬 常见疑问与极客交流 (FAQ)

### Q1：为什么全家终端 DNS 指向主路由，也能智能跨网分流与国际加速？

这是 CubeX 的核心独创突破。当终端向主路由请求跨国解析时，主路由后台基于策略规则静默分流至 CubeX，CubeX 返回专有的 Fake-IP 虚拟映射（`198.18.x.x`）。终端发起访问时，主路由基于预设规则直接送达 CubeX 专属分流通道。对于局域网终端而言，网络交互完全标准规范，实现无感平滑加速！

### Q2：真的不会断网吗？升级或者重启的时候会怎样？

绝对不会断网！因为主路由里配了看门狗（Netwatch / Watchdog）。一旦 CubeX 正在重启、更新规则、或者关机维护，主路由在 0.1 秒内就会发现它暂时没应答，立刻自动切回公共 DNS。国内所有网页、微信、游戏、电视全部走主路由直连，毫无任何感知！

### Q3：为什么国际跨境分流速度比传统软路由快那么多？

1. 国内流量完全走主路由硬件芯片直出，不占旁路由哪怕 1KB 的带宽；

2. 纯自研 Go 单二进制架构，不套娃、不搞庞大的虚拟机指令转换；

3. 双引擎智能连接池复用，首包延迟降低 30% 以上。

### Q4：本月跨境/出站流量会在每月 1 日自动清零重新统计吗？

**会！100% 自动归档清零！**

系统内置精准的月份边界感知机制。每到每月 1 日 00:00:00，系统会自动将上个月的国际跨境总流量归档存入历史记录，并将当月跨境/出站流量严格重置为 `0.00 GB` 开始重新统计。平时没有跨境/出站流量时数值纹丝不动，月度账单清清楚楚。

### Q5：CubeX 会不会修改主路由器核心配置或留下安全隐患？

**纯属无稽之谈！真相是：100% 明文透明、零密码依赖、物理沙盒强隔离！**

1. **所有脚本 100% 纯明文公开**：所有配对脚本（如 `setup-routeros-v7.rsc`）右键用记事本就能打开，总共就是几行 MikroTik 官方最标准的原生命令（加一条回指路由、加一个 Netwatch 看门狗），没有任何外部下载链接、没有加密混淆，任何懂一点 ROS 的朋友都能逐行审查；

2. **支持“纯手动配置”，CubeX 甚至不需要知道你的路由器密码**：如果你担心任何脚本，文档中提供了【纯手动 30 秒配置法】——你自己去 WinBox 填一条回指路由、改一个 DNS，CubeX 连你的路由器密码都接触不到，谈何“修改核心”？

3. **主路由内核受物理沙盒保护**：CubeX 运行在独立的 Linux Namespace / Docker 沙盒中，或者独立运行在 PVE 虚机里，根本无法侵入更无法修改 RouterOS 或爱快的主系统内核；

4. **国内大流量完全不经过 CubeX**：在“双指主路由”模式下，全家 90% 以上的国内流量（微信、网银、淘宝）直接由主路由芯片直通光猫，CubeX 连看都看不见，比那些强迫全家流量走旁路由的传统插件安全得多！

### Q6：Doctor 体检提示「海外 DoH TCP 443 不可达」或「:53 端口被占用」如何快速排障？

1. **海外 DoH 443 不可达但国内 DoH 正常 (`doh_tcp443_comparison`)**：说明本地网络无法直连 `1.1.1.1:443` / `8.8.8.8:443`，CubeX 已自动通过 `#DIRECT` 规则锁死国内 DoH（`223.5.5.5` / `119.29.29.29`）直连不绕路，海外 DoH 请保持经代理出站策略组转发即可避免 `SERVFAIL`；
2. **`:53` 端口占坑冲突 (`port_53_listener`)**：Doctor 会精准列出占用 `:53` 的进程名与 PID（如 `systemd-resolved`、`dnsmasq` 等），直接按体检卡提示执行 `ss -lntup 'sport = :53' && kill -TERM <PID>` 释放后点击重启/切核即可即时恢复。

---

<a id="compliance-statement"></a>

## 📜 净室合规与安全脱敏审计声明

1. **净室原创自研保证**：后端控制面完全基于 Go 语言原生自主研发，前端基于 Vue 3 + Tailwind CSS 构建，拥有完全自主知识产权，严格遵循专有闭源 EULA 授权协议；

2. **敏感资产 100% 物理脱敏**：本项目所有代码、发布包产物与 Docker 镜像在发布前均强制通过 `scripts/audit_release_artifacts.py` 进行独立解包逆向安全审计。绝对不包含任何第三方订阅链接、测试节点凭证、个人私钥或生产运行时缓存数据；

3. **安全闭环**：严禁将本系统用于任何违反国家法律法规的网络行为。请在合法合规的前提下，尽情享受高性能宿主共生透明代理带来的技术红利！

---

<a id="acknowledgements"></a>

## 🤝 致敬与鸣谢开源先驱 (Acknowledgements)

CubeX 的诞生与演进，离不开全球开源网络社区与底层基础设施项目的智慧结晶。我们在此向以下杰出的开源项目及团队致以最崇高的敬意与由衷感谢：

- 🌟 **[Mihomo (Clash.Meta)](https://github.com/MetaCubeX/mihomo)**：感谢 MetaCubeX 团队在跨平台透明代理、高效出站分流引擎与 Fake-IP 协议栈上的卓越贡献与持续创新；

- 🌟 **[sing-box (SagerNet)](https://github.com/SagerNet/sing-box)**：感谢 nekohasekai 及 sing-box 团队开创的高性能通用网络代理平台，其现代化的架构设计为本项目提供了坚实支撑；

- 🌟 **[MikroTik RouterOS](https://mikrotik.com/)**：感谢 MikroTik 团队研发的工业级路由底座及其强大的 Routing Table 与 REST API 生态；

- 🌟 **[爱快 iKuai 团队](https://www.ikuai8.com/)**：感谢国民级商用路由系统在多线流控与稳定性架构上的标杆级探索；

- 🌟 **[OpenWrt 社区](https://openwrt.org/)**：感谢全球开源嵌入式网络极客二十年来开拓的软路由生态与自由精神；

- 🌟 **[217heidai 规则维护团队](https://github.com/217heidai/adblockfilters)**：感谢长期坚持维护高品质、高覆盖率的去广告与精准分流规则集；

- 🌟 **[Vue.js](https://vuejs.org/) & [Tailwind CSS](https://tailwindcss.com/)**：感谢现代前端工程生态赋予极客工具优雅生动的视觉交互生命力。

本项目坚持站在开源巨人的肩膀上，秉承谦逊、严谨、合规与探索的技术初心，持续为家庭与极客用户带来更丝滑稳定的网络治理体验。

