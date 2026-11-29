# CubeX Frontend Visual Design Contract v2.0 — Calm Precision (`web/DESIGN.md`)

> **Authority & Scope**: 本文档为 CubeX 控制面前端的单一视觉真源（Single Source of Truth），基于 `Impeccable`（`quieter` + `distill`）审美会诊与 Ubiquiti UniFi / Linear / Tailscale 工业克制美学升级定稿，适用于人类开发者、Antigravity、Google Stitch、Remotion 宣传片包装及 `v10.0` 独立 Web 部署向导。

---

## 1. Design North Star & 90/8/2 Color Discipline

CubeX 控制台属于高频运维操作界面（**Operate Mode**），核心美学定位为 **「Calm Precision 工业克制」**：

- **90 / 8 / 2 配色纪律**：90% 中性哑光画布与表面 + 8% 1px 物理细线与次级层级 + 2% 克制语义强调色（仅用于唯一主操作按钮、6px 状态圆点与关键告警）。
- **工具退居幕后**：彻底移除彩色氛围光斑、全卡 `backdrop-filter` 模糊开销、`ring-1` 装饰外框与渐变文字；以 **哑光层级差（Matte Elevation）+ 1px 物理边线** 建立清晰空间边界。
- **护眼哑光双主题**：
  - **Dark（深色哑光石墨灰）**：画布 `#111215` → 表面 `#17191D` → 嵌套/控件 `#1F2228`；主文字柔和银灰 `#D8DCE2`（拒绝刺眼纯白眩光），次字 `#9BA3AE`，弱化字提亮至 `#6B7280` 保证暗背景可读性。
  - **Light（浅色温润陶瓷灰）**：画布 `#F5F6F8` → 表面 `#FFFFFF` → 嵌套/控件 `#F0F2F5`；搭配清晰 **1px 冷灰实体边线 `#E2E6EC`**（彻底告别白底白边发虚）。
- **扁平化与 Dot Badge**：严禁 3~4 层 Card-in-Card 嵌套，主卡内部统一采用 `1px` 分割线与紧凑列表行；状态标签统一收口为 **中性底 + 1px 细线 + 6px 语义实心圆点**。
- **60FPS 零抖动与单色图标**：所有速率、延迟 `ms`、内存、连接数、版本号与 IP/CIDR 强制 `tabular-nums`；全站图标统一 `<CbxIcon />` 单色线性 SVG（`stroke="currentColor"`，`stroke-width="1.8"`），零彩色/国旗 Emoji。

---

## 2. Dual-Theme CSS Token Matrix (v2.0)

双主题由根节点 `[data-theme="light"]`（同步 `:root`）与 `[data-theme="dark"]` 驱动，由 `web/src/composables/useThemeEngine.js`（存储键 `cubex_color_mode`，默认 `'dark'`）同步更新 `data-theme`、`color-scheme`、`backgroundColor` 及 `meta[name="theme-color"]`。

| CSS Token | Light（温润陶瓷灰） | Dark（哑光石墨灰） | 语义用途 |
| :--- | :--- | :--- | :--- |
| `--cubex-primary` | `#0F62FE` | `#3B82F6` | 唯一主按钮、聚焦描边、`accent-color` |
| `--cubex-primary-hover` | `#0353E9` | `#2563EB` | 主按钮悬停态 |
| `--cubex-primary-glow` | `rgba(15, 98, 254, 0.14)` | `rgba(59, 130, 246, 0.18)` | 输入控件聚焦外环 |
| `--cubex-secondary` | `#6d28d9` | `#8b5cf6` | 影音/媒体辅助语义色 |
| `--cbx-bg-canvas` | `#F5F6F8` | `#111215` | 全局画布静态底色（无光斑） |
| `--cbx-bg-ambient` | `#F5F6F8` | `#111215` | `body::before` 固定背景层 |
| `--cbx-bg-canvas-radial` | `var(--cbx-bg-ambient)` | `var(--cbx-bg-ambient)` | 全局画布别名 |
| `--cbx-bg-scrim` | `transparent` | `transparent` | 默认模式零压暗垫层（仅视频主题启用） |
| `--cbx-surface-card` | `#FFFFFF` | `#17191D` | 一级主卡片 `.cbx-card` 表面 |
| `--cbx-surface-card-hover` | `#FAFBFD` | `#1C1F24` | 主卡片悬停态 |
| `--cbx-surface-sub` | `#F0F2F5` | `#1F2228` | 列表行、输入框、胶囊轨道、Dot Badge 底色 |
| `--cbx-surface-sub-hover` | `#E6E9EE` | `#262A32` | 次级表面悬停态 |
| `--cbx-surface-elevated` | `#FFFFFF` | `#1E2025` | 弹窗壳、下拉菜单、激活分段滑块 |
| `--cbx-surface-sidebar` | `#F9FAFB` | `#14161A` | 左侧固定 `4 HUBS` 导航栏 |
| `--cbx-surface-topbar` | `rgba(255, 255, 255, 0.94)` | `rgba(20, 22, 26, 0.94)` | 顶部操作栏 `.macos-topbar` |
| `--cbx-surface-capsule` | `#F0F2F5` | `#1C1F24` | 顶部双核切换/主路由/主题按钮胶囊 |
| `--cbx-surface-input` | `#FFFFFF` | `#17191D` | `input` / `select` / `textarea` 底色 |
| `--cbx-surface-terminal` | `#0F1115` | `#0B0C0F` | 独立暗色日志终端盒 `.cbx-terminal-box` |
| `--cbx-surface-hover` | `rgba(15, 98, 254, 0.06)` | `rgba(255, 255, 255, 0.05)` | 导航项与幽灵按钮轻悬停底色 |
| `--cbx-border` | `#E2E6EC` | `#262930` | 卡片、侧栏、顶栏、输入框 1px 实体边框 |
| `--cbx-border-outer` | `#D7DCE4` | `#22252C` | 卡片底部轮廓边线 |
| `--cbx-border-sub` | `#EBEEF2` | `#20232A` | 弹窗头尾分割线、进度轨边框 |
| `--cbx-border-soft` | `#EBEEF2` | `#20232A` | 卡片内部分割线（Hairline Divider） |
| `--cbx-border-strong` | `#CBD2DC` | `#343944` | 悬停/激活态强化边框 |
| `--cbx-text-primary` | `#181A1F` | `#D8DCE2` | 主标题、核心指标（暗色柔和防眩光银灰） |
| `--cbx-text-secondary` | `#525866` | `#9BA3AE` | 次级说明、副标题 |
| `--cbx-text-sub` | `var(--cbx-text-secondary)` | `var(--cbx-text-secondary)` | 次级文字别名 |
| `--cbx-text-muted` | `#68707D` | `#7E8694` | 占位符、辅助时间戳（WCAG AA ≥4.5:1 对比度） |
| `--cbx-text-subtle` | `#68707D` | `#858D99` | 介于次级与弱化之间的温和标注 |
| `--cbx-on-primary` | `#FFFFFF` | `#FFFFFF` | `.cbx-btn-primary` 高对比前景字色 |
| `--cbx-active-pill` | `rgba(15, 98, 254, 0.08)` | `rgba(255, 255, 255, 0.06)` | 左侧导航选中态 `.cbx-nav-active` |
| `--cbx-active-indicator` | `#0F62FE` | `#3B82F6` | 选中高亮指示色 |
| `--cbx-glass-blur` | `none` | `none` | 默认关闭全卡模糊以保 60FPS 与清晰锐度 |
| `--cbx-shadow` | `0 1px 2px rgba(16, 24, 40, 0.04)` | `0 1px 2px rgba(0, 0, 0, 0.25)` | 极浅微阴影，靠 1px 实体边框定界 |
| `--cbx-shadow-card` | `var(--cbx-shadow)` | `var(--cbx-shadow)` | 卡片标准阴影别名 |
| `--cbx-shadow-card-hover` | `0 2px 8px rgba(16, 24, 40, 0.06)` | `0 4px 12px rgba(0, 0, 0, 0.32)` | 卡片悬停微浮起 |
| `--cbx-accent-fg/bg/border` | `#0F62FE` / `rgba(15,98,254,0.08)` / `rgba(15,98,254,0.24)` | `#60A5FA` / `rgba(59,130,246,0.12)` / `rgba(59,130,246,0.28)` | 信息/加速语义 |
| `--cbx-ok-fg/bg/border` | `#15803D` / `rgba(21,128,61,0.08)` / `rgba(21,128,61,0.24)` | `#4ADE80` / `rgba(74,222,128,0.10)` / `rgba(74,222,128,0.26)` | 畅通/直连语义 |
| `--cbx-warn-fg/bg/border` | `#B45309` / `rgba(180,83,9,0.08)` / `rgba(180,83,9,0.24)` | `#FBBF24` / `rgba(251,191,36,0.10)` / `rgba(251,191,36,0.26)` | 警告/逃生语义 |
| `--cbx-danger-fg/bg/border` | `#BE123C` / `rgba(190,18,60,0.08)` / `rgba(190,18,60,0.24)` | `#F87171` / `rgba(248,113,113,0.10)` / `rgba(248,113,113,0.26)` | 异常/阻断语义 |
| `--cbx-purple-fg/bg/border` | `#6D28D9` / `rgba(109,40,217,0.08)` / `rgba(109,40,217,0.24)` | `#A78BFA` / `rgba(167,139,250,0.10)` / `rgba(167,139,250,0.26)` | 影音/特殊通道语义 |

---

## 3. Typography, Tabular Metrics & Component Grammar

- **零外链本地字体栈**：`system-ui, -apple-system, 'PingFang SC', 'Microsoft YaHei', 'Noto Sans SC', sans-serif`；严禁引入外部字体 CDN。
- **字重收敛**：取消 `font-black`（900）过度加粗，标题使用 `font-semibold`（600）或 `font-bold`（700），正文 `font-normal` / `font-medium`。
- **等宽数字（`tabular-nums`）**：所有速率、延迟 `ms`、内存、连接数、版本号与时间戳强制 `font-mono tabular-nums`。
- **圆角与结构**：主卡 `12px`、内部单元/输入框 `8px`、弹窗壳 `12px`、胶囊 `9999px`；禁用 Card-in-Card 多层嵌套，使用 `1px` 分割线（`divide-x` / `divide-y`）组织数据。
- **语义圆点徽章（`.cbx-dot-badge`）**：中性底 `var(--cbx-surface-sub)` + `1px solid var(--cbx-border)` + `6px` 实心语义圆点（`.cbx-dot`），取代高饱和糖果色胶囊。
- **单区唯一主按钮**：每个视区最多 1 个 `.cbx-btn-primary`（纯色无发光），其余操作使用 `.cbx-btn-ghost`。
- **非遮挡通知条与状态自洽**：离线/熔断告警必须置于顶栏下方文档流（`relative shrink-0`），严禁 `fixed top-0 z-[9999]` 遮挡 `TwilightTopBar`；后端失联时 Hero 状态自动降级为「离线静态快照」。

---

## 4. Iconography Contract (`<CbxIcon />`)

- 统一 `viewBox="0 0 24 24"`、`fill="none"`、`stroke="currentColor"`、`stroke-width="1.8"`（`check`/`plus` 为 `2`）、`stroke-linecap="round"`、`stroke-linejoin="round"`。
- 共 66 个具名图标 + 1 个兜底图形：
  - **导航与控制面 (6)**：`overview`、`routing`、`rules`/`shield`、`system`/`core`、`telemetry`/`chart`、`terminal`/`logs`
  - **鉴权与主题 (7)**：`key`/`auth-key`、`lock`、`unlock`、`sun`、`moon`、`eye`、`eye-off`
  - **网络与探测 (8)**：`globe`、`lan`、`clock`、`bolt`/`speed`、`refresh`/`sync`、`external`、`radar`/`probe`、`tree`/`connections`
  - **操作与生命周期 (14)**：`rocket`/`upgrade`、`bell`、`download`、`upload`、`power`、`withdraw`/`broom`、`search`、`archive`/`backup`、`clipboard`/`copy`、`play`、`pause`、`wrench`/`tool`/`heal`、`sliders`/`control`、`plus`/`add`
  - **状态与规则 (13)**：`alert`/`warning`、`check`/`success`、`block`/`stop`/`reject`、`bulb`/`tip`、`book`/`library`、`plane`/`sub`、`edit`/`pencil`、`trash`/`delete`、`tag`、`link`、`sparkle`、`target`、`pin`
  - **分流与设备 (18)**：`shuffle`/`rewrite`、`message`/`comment`、`ai`/`bot`、`flame`/`hot`、`film`/`media`、`home`/`direct`、`device`/`phone`、`cube`/`server`/`nas`、`desktop`/`pc`、`tv`、`gamepad`/`gaming`、`speaker`/`audio`、`disc`、`plug`、`inbox`/`empty`、`calendar`、`coin`/`finance`、`cloud`

---

## 5. Hard Negative Constraints (Do Not Do)

1. **严禁复活赏景模式**：不得引入 `peekMode`、`cbx-peek` 或悬浮隐身按钮。
2. **严禁引入第三套主题或外链字体 CDN**：严格锁定 `light` / `dark` 双态与系统本地字体栈。
3. **严禁原地修改冻结遥测对象**：必须通过浅拷贝或独立响应式 Map 更新。
4. **严禁残留废弃向导与模拟数据**：禁止 `InitWizardModal`、`mock.js`。
5. **严禁重型 UI 库与性能反模式**：禁止 Element-Plus / Ant-Design；后台轮询必须监听 `document.visibilityState`。
6. **严禁违规图标与敏感词**：零彩色 Emoji、零国旗 Emoji、零 `Open-Box` / `ros-box` 旧名。

---

## 6. Cross-Target Adaptation (`v10.0` Deployer · Remotion · Stitch)

- **`v10.0` Deployer & Stitch**：直接映射第 2 节 Light（`#F5F6F8`/`#FFFFFF`/`#0F62FE`/`#E2E6EC`）与 Dark（`#111215`/`#17191D`/`#3B82F6`/`#D8DCE2`）哑光 Token；所有状态标签使用 `.cbx-dot-badge` 规范。
- **Remotion 宣传片**：统一使用 Calm Precision 哑光石墨灰（`#111215`）与温润陶瓷灰（`#F5F6F8`）做昼夜切场对比，数字动效强制 `tabular-nums`，图标保持 `stroke-width: 1.8` 单色线性。
