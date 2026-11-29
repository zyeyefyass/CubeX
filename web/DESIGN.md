# CubeX Frontend Visual Design Contract (`web/DESIGN.md`)

> **Authority & Scope**: 本文档基于 CubeX 真实前端源码（`web/src/style.css`、`web/src/components/CbxIcon.vue`、`web/src/components/ThemeBackground.vue`、`web/src/components/TwilightTopBar.vue`、`web/src/components/CockpitDualCards.vue`、`web/src/components/modals/ConfirmDialog.vue`、`web/src/composables/useThemeEngine.js`、`web/tailwind.config.js`、`web/src/App.vue`）逆向提炼而成，作为人类开发者、Antigravity、Google Stitch 与 Remotion 共同遵守的单一视觉真源（Single Source of Truth）。所有色值、CSS 变量、圆角、阴影、图标名与交互时序均 100% 源自现行源码，禁止凭空编造。

---

## 1. Design North Star & Brand Tone

CubeX 是一套面向家庭与 Homelab 环境的纯 Go 宿主共生双核旁路网关驾驶舱，视觉定位为 **「Liquid Glass × Titanium（空间通透液态玻璃 × 深空黑钛金属）」**：

- **高密度、低噪音（High-Density, Low-Noise Cockpit）**：信息架构严格收敛为 **4 大一级导航枢纽（`4 HUBS`）** 与 **双栏等高 Bento 网格**；所有状态反馈优先使用克制的语义徽章与单色线框图标，摒弃高饱和霓虹渐变与杂乱装饰。
- **双极高对比美学（Strict Dual-Theme Polarity）**：仅提供 **方案 A（Light · 柔光浅色空间通透玻璃态）** 与 **方案 C（Dark · 深夜暗色深空黑钛金属风）** 两套官方主题，在浅色下通透洁净（`#F4F4F9` / `#007AFF`）、在暗色下沉稳锐利（`#0D0D11` / `#F5F5F7` + `#38bdf8`）。
- **60FPS 零抖动与硬件克制（Zero-CLS & GPU Restraint）**：实时速率、延迟、内存与时间戳强制等宽数字（`tabular-nums`）；卡片局部保留 `blur(20px)` / `blur(16px)` 液态玻璃，同时在全局样式层面将全页高开销 Tailwind `.backdrop-blur-*` 工具类统一归零（`backdrop-filter: none`），兼顾低配软路由与浏览器 60FPS 流畅度。
- **单色线性图标与零污染规范**：全站操作与状态图标统一走单色 `<CbxIcon />` SVG（`stroke="currentColor"`），严禁彩色 Emoji 与国家/地区旗帜图标。

---

## 2. Color System & Dual-Theme Tokens

双主题由根节点属性 `[data-theme="light"]`（同步 `:root` 默认声明）与 `[data-theme="dark"]` 驱动，由 `web/src/composables/useThemeEngine.js`（存储键 `cubex_color_mode`，默认 `'dark'`）同步切换 `data-theme`、`color-scheme`、`backgroundColor` 及 `meta[name="theme-color"]`。

### 2.1 核心双主题 CSS 变量对照表（共 53 个真实 Token，源自 `web/src/style.css:L8-L145`）

#### A. 主品牌与强调基色（4 个）

| CSS Token | 方案 A · Light (`:root` / `[data-theme="light"]`) | 方案 C · Dark (`[data-theme="dark"]`) | 语义用途 |
| :--- | :--- | :--- | :--- |
| `--cubex-primary` | `#007AFF` | `#38bdf8` | 主按钮、聚焦描边、`accent-color` |
| `--cubex-primary-hover` | `#0066D6` | `#0ea5e9` | 主按钮悬停态 |
| `--cubex-primary-glow` | `rgba(0, 122, 255, 0.16)` | `rgba(56, 189, 248, 0.22)` | 输入控件聚焦外环 (`0 0 0 3px`) |
| `--cubex-secondary` | `#6d28d9` | `#a855f7` | 次级辅助品牌紫 |

#### B. 画布与背景层（4 个）

| CSS Token | 方案 A · Light | 方案 C · Dark | 语义用途 |
| :--- | :--- | :--- | :--- |
| `--cbx-bg-canvas` | `#F4F4F9` | `#0D0D11` | `body` 与 `ThemeBackground` 静态底色 |
| `--cbx-bg-ambient` | `radial-gradient(at top left, rgba(242,242,249,0.7), rgba(233,236,239,0.8))` | `radial-gradient(at top left, #121216, #0D0D11)` | 环境径向氛围层 |
| `--cbx-bg-canvas-radial` | `var(--cbx-bg-ambient)` | `var(--cbx-bg-ambient)` | `body::before` 固定背景层（`z-index: -20`） |
| `--cbx-bg-scrim` | `rgba(244, 244, 249, 0.56)` | `rgba(13, 13, 17, 0.54)` | `ThemeBackground` 柔和压暗/柔光垫层 |

#### C. 表面容器层（11 个）

| CSS Token | 方案 A · Light | 方案 C · Dark | 语义用途 |
| :--- | :--- | :--- | :--- |
| `--cbx-surface-card` | `rgba(255, 255, 255, 0.65)` | `rgba(20, 20, 25, 0.85)` | 主卡片 `.cbx-card` / `.macos-glass-card` / `.macos-card` |
| `--cbx-surface-card-hover` | `rgba(255, 255, 255, 0.86)` | `rgba(28, 28, 35, 0.94)` | 主卡片与胶囊悬停背景 |
| `--cbx-surface-sub` | `rgba(240, 243, 246, 0.7)` | `rgba(28, 28, 35, 0.7)` | 次级子卡 `.cbx-sub-card`、弹窗头部、幽灵按钮、进度轨 |
| `--cbx-surface-sub-hover` | `rgba(230, 235, 242, 0.92)` | `rgba(38, 38, 48, 0.88)` | 次级子卡与幽灵按钮悬停态 |
| `--cbx-surface-elevated` | `#ffffff` | `#141419` | 弹窗壳 `.cbx-modal-shell`、指令舱、`<select><option>` |
| `--cbx-surface-sidebar` | `rgba(255, 255, 255, 0.72)` | `rgba(16, 16, 21, 0.88)` | 左侧固定导航栏 `.macos-sidebar` |
| `--cbx-surface-topbar` | `rgba(255, 255, 255, 0.74)` | `rgba(16, 16, 21, 0.86)` | 顶部导航条 `.macos-topbar` |
| `--cbx-surface-capsule` | `rgba(255, 255, 255, 0.78)` | `rgba(28, 28, 35, 0.88)` | 顶部双核切换/主路由/主题按钮胶囊 `.macos-capsule` |
| `--cbx-surface-input` | `rgba(255, 255, 255, 0.90)` | `#141419` | `input` / `select` / `textarea` 底色 |
| `--cbx-surface-terminal` | `#0f172a` | `#08080c` | 日志/诊断独立暗色终端盒 `.cbx-terminal-box` |
| `--cbx-surface-hover` | `rgba(59, 130, 246, 0.1)` | `rgba(255, 255, 255, 0.05)` | 导航项与未激活按钮轻悬停底色 |

#### D. 边框体系（5 个）

| CSS Token | 方案 A · Light | 方案 C · Dark | 语义用途 |
| :--- | :--- | :--- | :--- |
| `--cbx-border` | `rgba(255, 255, 255, 0.7)` | `rgba(34, 34, 42, 0.8)` | 卡片、侧栏、顶栏、胶囊与输入框主边框 |
| `--cbx-border-outer` | `rgba(210, 215, 223, 0.3)` | `rgba(0, 0, 0, 0.5)` | `.cbx-card` 底部外轮廓高光/暗边 (`border-bottom-color`) |
| `--cbx-border-sub` | `rgba(148, 163, 184, 0.28)` | `rgba(255, 255, 255, 0.08)` | 弹窗头尾分割线、进度轨边框 |
| `--cbx-border-soft` | `rgba(148, 163, 184, 0.24)` | `rgba(255, 255, 255, 0.08)` | 卡片内部分隔线、侧栏区块分割线 |
| `--cbx-border-strong` | `rgba(59, 130, 246, 0.42)` | `rgba(255, 255, 255, 0.18)` | 悬停态强化边框、指令舱边框 |

#### E. 文字层级（6 个）

| CSS Token | 方案 A · Light | 方案 C · Dark | 语义用途 |
| :--- | :--- | :--- | :--- |
| `--cbx-text-primary` | `#1C1C1E` | `#F5F5F7` | 主标题、核心指标与主正文（`.cbx-text-main`） |
| `--cbx-text-secondary` | `#4E4E52` | `#A1A1A6` | 次级说明、副标题与标签（`.cbx-text-sub`） |
| `--cbx-text-sub` | `var(--cbx-text-secondary)` | `var(--cbx-text-secondary)` | 次级文字别名变量 |
| `--cbx-text-muted` | `#8E8E93` | `#515156` | 占位符、辅助时间戳与低优先级注脚（`.cbx-text-muted`） |
| `--cbx-text-subtle` | `#6E6E73` | `#8E8E93` | 介于次级与弱化之间的温和标注文字 |
| `--cbx-on-primary` | `#ffffff` | `#0D0D11` | `.cbx-btn-primary` 主按钮上的高对比前景字色 |

#### F. 交互激活、液态玻璃与阴影（6 个）

| CSS Token | 方案 A · Light | 方案 C · Dark | 语义用途 |
| :--- | :--- | :--- | :--- |
| `--cbx-active-pill` | `rgba(59, 130, 246, 0.15)` | `rgba(255, 255, 255, 0.08)` | 左侧导航选中胶囊 `.cbx-nav-active` 背景 |
| `--cbx-active-indicator` | `#007AFF` | `#F5F5F7` | 选中导航 `3px` 左侧指示条与右侧状态圆点 |
| `--cbx-glass-blur` | `blur(20px)` | `blur(16px)` | `.cbx-card` 局部毛玻璃滤镜 |
| `--cbx-shadow` | `0 4px 30px rgba(0, 0, 0, 0.03), inset 0 1px 1px rgba(255, 255, 255, 0.8)` | `0 4px 30px rgba(0, 0, 0, 0.3), inset 0 1.5px 0px rgba(255, 255, 255, 0.05)` | 卡片默认阴影与顶部内高光切边 |
| `--cbx-shadow-card` | `var(--cbx-shadow)` | `var(--cbx-shadow)` | 卡片与 `.macos-title-shield` 标准阴影别名 |
| `--cbx-shadow-card-hover` | `0 8px 32px rgba(0, 0, 0, 0.06), inset 0 1px 1px rgba(255, 255, 255, 0.9)` | `0 10px 32px rgba(0, 0, 0, 0.42), inset 0 1.5px 0px rgba(255, 255, 255, 0.08)` | 卡片悬停态浮起阴影 |

#### G. 语义状态与功能色（15 个：强调/信息 · 成功/直连 · 警告 · 错误/危险 · 紫色拓展）

| 语义组 | Token | 方案 A · Light | 方案 C · Dark | 配套徽章类 |
| :--- | :--- | :--- | :--- | :--- |
| **Accent / Info** | `--cbx-accent-fg` / `-bg` / `-border` | `#005EC4` / `rgba(0, 122, 255, 0.12)` / `rgba(0, 122, 255, 0.35)` | `#38bdf8` / `rgba(14, 165, 233, 0.18)` / `rgba(56, 189, 248, 0.38)` | `.cbx-badge-info` |
| **OK / Direct** | `--cbx-ok-fg` / `-bg` / `-border` | `#047857` / `#d1fae5` / `#6ee7b7` | `#34d399` / `rgba(16, 185, 129, 0.16)` / `rgba(52, 211, 153, 0.36)` | `.cbx-badge-ok` |
| **Warn** | `--cbx-warn-fg` / `-bg` / `-border` | `#b45309` / `#fef3c7` / `#fcd34d` | `#fbbf24` / `rgba(245, 158, 11, 0.18)` / `rgba(251, 191, 36, 0.38)` | `.cbx-badge-warn` |
| **Danger / Error** | `--cbx-danger-fg` / `-bg` / `-border` | `#be123c` / `#ffe4e6` / `#fda4af` | `#fb7185` / `rgba(244, 63, 94, 0.18)` / `rgba(251, 113, 133, 0.38)` | `.cbx-badge-danger` |
| **Purple / Special** | `--cbx-purple-fg` / `-bg` / `-border` | `#6d28d9` / `#ede9fe` / `#c4b5fd` | `#c4b5fd` / `rgba(139, 92, 246, 0.18)` / `rgba(196, 181, 253, 0.36)` | `.cbx-badge-purple` |

#### H. 滚动条与独立暗色终端色板（2 个变量 + 7 个固定类）

| Token / Class | Light 值 | Dark 值 | 说明 |
| :--- | :--- | :--- | :--- |
| `--cbx-scrollbar-thumb` | `rgba(100, 116, 139, 0.45)` | `rgba(161, 161, 166, 0.35)` | 细滚动条滑块 (`scrollbar-width: thin` / `8px`) |
| `--cbx-scrollbar-track` | `rgba(15, 23, 42, 0.04)` | `rgba(255, 255, 255, 0.04)` | 细滚动条轨道 |
| `.cbx-terminal-box` | `var(--cbx-surface-terminal)` (`#0f172a`) | `var(--cbx-surface-terminal)` (`#08080c`) | 强制 `color-scheme: dark`，边框 `rgba(148, 163, 184, 0.22)`，圆角 `14px` |
| `.cbx-term-{text,muted,ok,info,warn,danger,purple}` | `#e4e4e7` / `#9ca3af` / `#6ee7b7` / `#7dd3fc` / `#fcd34d` / `#fda4af` / `#c4b5fd` | 同左（双主题恒定暗色终端高对比色） | 实时日志与诊断输出着色 |

---

## 3. Typography, Tabular Metrics & Spacing

### 3.1 字体栈与字形特性
- **主界面字体**：使用 Tailwind 默认系统无衬线栈（`font-sans antialiased`），`body` 开启 OpenType 字形特征 `font-feature-settings: 'cv02', 'cv03', 'cv04', 'cv11'`，标题（`h1`~`h4`, `.macos-title`）启用 `text-wrap: balance`。
- **数据/版本号/代码字体**：统一使用 Tailwind 等宽字体栈（`font-mono`），用于版本号、主机 IP、端口、CIDR、日志终端、速率与延迟。

### 3.2 字号与字重阶梯（源自 `App.vue`、`TwilightTopBar.vue`、`CockpitDualCards.vue`、`SystemTab.vue`）

| 视觉角色 | 字号（Tailwind / px） | 字重 | 典型场景 |
| :--- | :--- | :--- | :--- |
| 品牌大标题 | `text-base sm:text-[18px]` (`16px` / `18px`) | `font-black` (`900`), `tracking-widest` | 侧栏品牌标识 `CubeX` |
| 弹窗主标题 / 顶栏品牌 | `text-base` / `text-sm md:text-base` (`14px`~`16px`) | `font-bold` / `font-black` | `ConfirmDialog` 标题、顶栏 `CubeX` |
| 一级导航标签 | `text-[15px]` | 选中 `font-semibold` (`600`) / 未选 `font-extrabold` (`800`) | 左侧 `4 HUBS` 导航标题 |
| 核心数据值 / 胶囊主按钮 | `text-xs sm:text-sm` (`12px`~`14px`) | `font-bold` / `font-black` | 顶栏双核切换 (`11px`/`13px`)、三灯指标值 |
| 正文 / 按钮 / 表单输入 | `text-xs` (`12px`) | `font-medium` / `font-bold` / `font-extrabold` | 表单项、操作按钮、卡片正文字段 |
| 副标题 / 状态徽章 / 时间戳 | `text-[11px]` | `font-normal` / `font-bold` | 导航副标题、延迟/状态徽章、上次验收时间 |
| 微标 / 角标 | `text-[10px]` | `font-bold` / `font-mono` | `4 HUBS` 计数、环境角标、仓库路径 |

### 3.3 等宽数字（`tabular-nums`）强制场景
- 通过 `.tabular-nums` / `.font-tabular`（`font-variant-numeric: tabular-nums`）保证数值刷新时 **CLS = 0**；
- **必须启用场景**：实时上/下行速率（`↓ 0.0 MB/s ↑ 0.0 MB/s`）、节点延迟（`ms`）、三灯验收耗时、主机内存与连接数、版本号、端口输入框与时间戳。

### 3.4 圆角、间距、毛玻璃、阴影与动效规范

| 维度 | 真实规范值（源自 `web/src/style.css` & 组件） |
| :--- | :--- |
| **三层圆角体系** | 次级子卡 `.cbx-sub-card`：`10px`；主卡 `.cbx-card` / 终端盒 / 输入框：`14px`；弹窗壳 `.cbx-modal-shell`：`16px`；标题光学衬底 `.macos-title-shield`：`18px`；指令舱 `.cubex-cmd-modal`：`1.25rem` (`20px`)；顶部胶囊与徽章：`rounded-full` (`9999px`) |
| **卡片内边距与间距** | 标准密度主区 `p-3 sm:p-4 lg:p-5 space-y-4`，紧凑密度 `.density-compact` `p-2 sm:p-3 lg:p-3.5 space-y-2.5`；主卡内边距 `p-5 sm:p-6`，子卡内边距 `p-3` ~ `p-3.5` |
| **毛玻璃边界** | 仅主卡 `.cbx-card` 使用 `backdrop-filter: var(--cbx-glass-blur)`（Light `blur(20px)` / Dark `blur(16px)`）+ `transform: translateZ(0)`；`style.css:L491-L498` 明确将 `.backdrop-blur-sm/md/xl/2xl` 覆写为 `none` 以避免全页合成性能损耗 |
| **阴影层级** | 次级子卡 `0 1px 4px rgba(0,0,0,0.04)`；主卡 `var(--cbx-shadow)` / `var(--cbx-shadow-card-hover)`；侧栏 `2px 0 16px rgba(0,0,0,0.06)`；顶栏 `0 2px 12px rgba(0,0,0,0.05)`；弹窗壳 `0 24px 60px rgba(0,0,0,0.35)` |
| **动效时长** | 按钮与子卡交互 `0.15s ease`；主卡边框/阴影/胶囊 `0.2s ease`；主题画布切色 `background-color 0.25s ease, color 0.2s ease`；护眼滤镜 `.anti-blue-active` `0.3s cubic-bezier(0.4, 0, 0.2, 1)`；测速波形 `.cbx-probe-bar-anim` `@keyframes cbxProbePulse 0.8s ease-in-out infinite`（`scaleY(0.55)` ⇄ `1.15`） |
| **触控与渲染优化** | 交互控件启用 `touch-action: manipulation`；粗指针设备 `.cbx-touch-extend::after { inset: -10px }` 与 `<=768px` `.cbx-mobile-target { min-height: 44px }`；长列表采用 `.modern-cv-auto`（`contain-intrinsic-size: 0 44px`）与 `.modern-cv-card`（`0 110px`）配合 `content-visibility: auto; contain: layout style` |

---

## 4. Iconography Contract (`<CbxIcon />`)

### 4.1 单色 SVG 契约（源自 `web/src/components/CbxIcon.vue`）
- **画布与缩放**：统一 `viewBox="0 0 24 24"`，通过 `:size`（默认 `20`，支持数字或 `px`/`rem`/`%`）控制宽高；外层容器为 `inline-flex items-center justify-center select-none shrink-0`，`aria-hidden="true"`。
- **着色与线宽**：统一 `fill="none"`、`stroke="currentColor"`（极少数圆点如 `tag`、`target` 中心点使用 `fill="currentColor"`），`stroke-linecap="round"`、`stroke-linejoin="round"`；标准线宽 **`stroke-width="1.8"`**，强调图标 `check`/`success` 与 `plus`/`add` 使用 **`stroke-width="2"`**。
- **激活态反馈**：`active === true` 时 `opacity-100`，默认 `opacity-90`，颜色完全继承父级语义类（如 `cbx-text-main`、`var(--cbx-accent-fg)`）。
- **零 Emoji 红线**：全站导航、按钮、弹窗、表单标签与节点区域徽章 **严禁使用彩色 Emoji 与国家/地区国旗 Emoji**；地区标识统一由无国旗文字徽章或 `<CbxIcon />` 表达。

### 4.2 现有图标全量索引表（66 个具名单色矢量图形 + 1 个默认兜底）

| 分类 | 具名图标与全部别名键（`name` prop） |
| :--- | :--- |
| **一级导航与控制面 (6)** | `overview`、`routing`、`rules`/`shield`、`system`/`core`、`telemetry`/`chart`、`terminal`/`logs` |
| **鉴权、主题与视角 (7)** | `key`/`auth-key`、`lock`、`unlock`、`sun`、`moon`、`eye`、`eye-off` |
| **网络、拓扑与探测 (8)** | `globe`、`lan`、`clock`、`bolt`/`speed`、`refresh`/`sync`、`external`、`radar`/`probe`、`tree`/`connections` |
| **操作与生命周期 (14)** | `rocket`/`upgrade`、`bell`、`download`、`upload`、`power`、`withdraw`/`broom`、`search`、`archive`/`backup`、`clipboard`/`copy`、`play`、`pause`、`wrench`/`tool`/`heal`、`sliders`/`control`、`plus`/`add` |
| **状态、编辑与规则 (13)** | `alert`/`warning`、`check`/`success`（线宽 `2`）、`block`/`stop`/`reject`、`bulb`/`tip`、`book`/`library`、`plane`/`sub`、`edit`/`pencil`、`trash`/`delete`、`tag`、`link`、`sparkle`、`target`、`pin` |
| **分流、交互与设备 (18)** | `shuffle`/`rewrite`、`message`/`comment`、`ai`/`bot`、`flame`/`hot`、`film`/`media`、`home`/`direct`、`device`/`phone`、`cube`/`server`/`nas`、`desktop`/`pc`、`tv`、`gamepad`/`gaming`、`speaker`/`audio`、`disc`、`plug`、`inbox`/`empty`、`calendar`、`coin`/`finance`、`cloud` |
| **默认兜底 (1)** | `v-else` 同心圆兜底图形（任意未注册 `name` 自动回退） |

---

## 5. Component & Layout Grammar

### 5.1 全局壳层与导航骨架
- **背景层（`ThemeBackground.vue`）**：固定定位 `fixed inset-0 pointer-events-none z-0`，优先渲染极简双主题纯色画布 `var(--cbx-bg-canvas)`（视频主题模式下支持自动降级海报、后台标签页 `visibilitychange` 自动暂停与 `blob:` 防嗅探加载），顶部覆盖 `var(--cbx-bg-scrim)` 柔光/压暗垫层。
- **桌面常驻侧栏（`App.vue:L28-L162`）**：`hidden md:flex md:w-64 z-30 h-full`，顶部居中品牌区（`CubeXLogo :size="76"` + `CubeX` + `.cbx-badge-info` 胶囊副标），中部 `4 HUBS` 一级导航：
  1. `overview` — 网络中枢（双核驾驶舱 · 终端拓扑）
  2. `routing` — 应用分流（策略路由 · 节点订阅）
  3. `rules` — 安全防护（防泄露雷达 · 广告拦截）
  4. `system` — 宿主共生（底座联动 · 灾备升级）
  - 选中态统一使用 `.cbx-nav-active`（`background: var(--cbx-active-pill)`、`border-left: 3px solid var(--cbx-active-indicator)` + 右侧 `w-2 h-2` 指示点）。
- **顶部操作栏（`TwilightTopBar.vue`）**：高度 `h-14 md:h-16 z-30`，三段式布局——左侧品牌 Logo、中间 `#cubex-topbar-engine-switch` 双核热切胶囊（`sing-box` ⇄ `Mihomo`，选中按钮 `.active-engine` 采用反色高对比 `background: var(--cbx-text-primary); color: var(--cbx-surface-elevated)`；切换态展示旋转 `<CbxIcon name="refresh" />` + `切换中...`）、右侧主路由状态胶囊与深浅主题一键切换按钮（`w-9 h-9 rounded-full cbx-touch-extend`）。
- **主内容区（`App.vue:L524`）**：水平居中并锁定宽屏上限 **`max-w-[1440px] mx-auto`**，支持常规与 `density-compact` 双密度模式；系统页与驾驶舱均采用响应式等高 Bento 网格（`grid-cols-1 sm:grid-cols-2 lg:grid-cols-4` / 双栏等高卡）。

### 5.2 遥测指标卡与节点延迟/速率标签（`CockpitDualCards.vue`）
- **结构**：外层 `.cbx-card p-5 sm:p-6`，内层头部以 `var(--cbx-border-soft)` 底线分隔，主体嵌套 `.cbx-sub-card p-3 rounded-xl` 承载三灯验收（国内直连 / 境外代理 / Fake-IP DNS）与活跃出站排行（Top 4，含 `64x16` 轻量 SVG 微波动线与空闲静默低功耗回退态）。
- **状态色与延迟标签**：统一走 `.cbx-badge-ok`（正常/低延迟/直连）、`.cbx-badge-warn`（偏高/待配对/双代理提醒）、`.cbx-badge-danger`（超时/不可达/熔断）、`.cbx-badge-info`（探测中/系统信息），所有 `ms`、`KB/s`、`MB/s` 数值必须附带 `font-mono tabular-nums`。

### 5.3 按钮与徽章变体
- **主按钮**：`.cbx-btn-primary`（`background: var(--cubex-primary); color: var(--cbx-on-primary)`）或高危/状态确认按钮（`bg-rose-600` / `bg-amber-600` / `bg-sky-600` + `text-white active:scale-95`）。
- **次级幽灵按钮**：`.cbx-btn-ghost`（`background: var(--cbx-surface-sub); border: 1px solid var(--cbx-border)`，悬停切换 `--cbx-surface-sub-hover` 与 `--cbx-border-strong`）。
- **语义徽章**：固定 5 套——`.cbx-badge-info`、`.cbx-badge-ok`、`.cbx-badge-warn`、`.cbx-badge-danger`、`.cbx-badge-purple`（均含 `1px solid` 对应语义边框）。

### 5.4 弹窗层级与反馈规范
- **层级阶梯（`z-index`）**：背景层 `z-0` → 告警横幅 `z-20` → 侧栏/顶栏 `z-30` → 后端失联条/右下角 Toast 队列 `z-[9999]` → 确认弹窗 `ConfirmDialog.vue` `z-[10500]`（`teleport to="body"` + `bg-black/60` + `.cbx-modal-shell` + `Escape` 关闭） → 快捷指令舱 `.cubex-cmd-backdrop` `z-[12000]`；原生顶层浮层优先使用 `dialog.modern-dialog`（`::backdrop` 为 `rgba(8, 12, 22, 0.62)`）。
- **异步加载与热重启 `/api/health` 轮询反馈（`App.vue:L13845-L13903`）**：
  - 严禁固定 3 秒盲目 `location.reload()`；
  - 面板一键热升级后必须调用 `waitForPanelRestartAndReload`：首次等待 `initialDelayMs`（原生 `1200ms` / Docker `2000ms`），随后每 **`800ms`** 轮询一次 `fetch('/api/health', { cache: 'no-store', signal: AbortSignal.timeout(2500) })`，在观测到服务断开重连或经过 `3500ms` 且 `res.ok` 后才平滑刷新页面；超过 `maxWaitMs = 25000ms` 则通过 Toast 提示用户手动刷新确认。

---

## 6. Hard Negative Constraints (Do Not Do)

以下红线在任何新页面、重构、Stitch 设计稿或 Remotion 视频物料中均 **一票否决**：

1. **严禁复活赏景模式**：不得重新引入 `peekMode`、`cbx-peek`、悬浮隐身/赏景视图开关或任何残余样式。
2. **严禁引入第三套主题**：`useThemeEngine.js` 严格锁定 `light`（方案 A）与 `dark`（方案 C）双态，动态 Token 注入必须受 `^--cbx-[a-z0-9_-]+$` 与安全色值白名单校验，禁止新增高饱和赛博荧光/旧暗色底纹主题。
3. **严禁原地修改冻结遥测对象**：任何经 `Object.freeze` 冻结的只读遥测/节点快照严禁直接赋值写入（如测速写回 `node.delay = ...`），必须通过浅拷贝或独立响应式 Map 更新，杜绝严格模式 `TypeError`。
4. **严禁残留废弃向导与模拟数据**：禁止出现 `InitWizardModal`、出厂重置向导链路、`mock.js` 或 `mock-` 模拟数据残留。
5. **严禁引入重型 UI 组件库与性能反模式**：禁止引入 Element-Plus、Ant-Design 等重型库；禁止在 `v-for` 模板插值中调用耗时函数或 `Math.random()`；禁止无 `document.visibilityState` 挂起保护的后台轮询；禁止在非主卡元素上叠加大面积高模糊毛玻璃。
6. **严禁违规图标与敏感词**：零彩色 Emoji 图标、零国旗 Emoji、零旧版遗留品牌名（`Open-Box` / `ros-box`）。

---

## 7. Cross-Target Adaptation (`v10.0` Deployer & Stitch / Remotion)

### 7.1 `v10.0` 独立 Web 部署向导（Vue / React 通用映射）
无论 `v10.0` Deployer 前端选用 Vue 3 还是 React + Vite，必须直接挂载本契约的 `:root` / `[data-theme="dark"]` 53 个 CSS Token（可 1:1 映射为 Tailwind CSS `@theme` 或 `tailwind.config` 语义扩展）：
- **页面骨架**：桌面端沿用 `max-w-[1440px]` 居中画布与 `14px` 主卡 / `10px` 步骤子卡 / `16px` 确认弹窗三层圆角；
- **步骤状态与日志流**：探测/安装进度使用 `.cbx-progress-track` + `.cbx-badge-{info,ok,warn,danger}`，SSH/部署实时输出固定使用 `.cbx-terminal-box` 与 `.cbx-term-*` 暗色终端色板；
- **图标与数值**：向导图标严格对齐 `<CbxIcon />` 的 `24x24` 单色线框标准（`stroke-width="1.8"`），端口/IP/倒计时/耗时全部添加 `font-mono tabular-nums`。

### 7.2 Google Stitch 设计生成与 Remotion 宣传片映射
- **Stitch Prompt / Design System 同步**：使用 Stitch `manage-design-system` / `generate-design` / `enhance-prompt` 时，直接引用本文件第 2~4 节：
  - Light 基准：`Canvas #F4F4F9`、`Card rgba(255,255,255,0.65)`、`Primary #007AFF`、`Text #1C1C1E` / `#4E4E52`、`Radius 14px / 10px`；
  - Dark 基准：`Canvas #0D0D11`、`Card rgba(20,20,25,0.85)`、`Primary #38bdf8`、`Text #F5F5F7` / `#A1A1A6`、`Inset Highlight 1.5px rgba(255,255,255,0.05)`；
- **Remotion 视频分镜与动效规范**：
  - 所有宣传片 UI 场景背景优先采用方案 C 深空黑钛（`#0D0D11`）或方案 A 液态玻璃浅色（`#F4F4F9`）做昼夜切场对比，禁止混用高饱和荧光紫绿光斑；
  - 指标跳动动画（内存 `~15MB~40MB`、逃生耗时 `50ms`、切换延迟 `<65ms`）强制启用 `font-variant-numeric: tabular-nums` 防止数字横移抖动；
  - 视频内出现的所有 UI 图标严格保持 `stroke-width: 1.8` 单色线性风格，严禁出现任何国旗图标或违规词汇。
