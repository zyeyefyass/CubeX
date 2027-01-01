<template>
  <div class="space-y-6 animate-in fade-in">
    <!-- 页面页头 -->
    <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-4 pb-2">
      <div class="space-y-1">
        <h2 class="text-base sm:text-lg font-bold cbx-text-main tracking-wide flex items-center gap-2">
          <CbxIcon name="system" :size="20" class="shrink-0" style="color: var(--cbx-accent-fg);" />
          <span>宿主共生与系统运维</span>
        </h2>
        <p class="text-xs cbx-text-sub tracking-normal font-medium">
          自动识别 RouterOS / 爱快 / OpenWrt / 飞牛 / PVE · 策略回指自愈与在线热更
        </p>
      </div>
    </div>

    <!-- 第一层：核心运行与底座共生 -->
    <div class="space-y-6">
      <!-- 1. 全宽物理全景驾驶舱 -->
      <div class="p-5 sm:p-6 cbx-card transition-all duration-300 space-y-6 relative overflow-hidden">
        <!-- 头部：平台徽章与快捷操作 -->
        <div class="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-4 border-b pb-4 relative z-10" style="border-color: var(--cbx-border-soft);">
          <div class="flex items-center gap-3.5 min-w-0">
            <div class="w-11 h-11 cbx-sub-card flex items-center justify-center shrink-0" style="color: var(--cbx-accent-fg);">
              <CbxIcon name="system" :size="22" />
            </div>
            <div class="min-w-0">
              <div class="flex items-center gap-2.5 flex-wrap">
                <h3 class="text-base sm:text-lg font-black cbx-text-main tracking-wide">宿主共生底座 · 物理全景驾驶舱</h3>
                <span class="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full text-[11px] font-bold font-mono cbx-badge-info">
                  <span v-if="app.routerHW.connected" class="w-1.5 h-1.5 rounded-full bg-emerald-500 animate-pulse"></span>
                  <span v-else class="w-1.5 h-1.5 rounded-full bg-amber-500"></span>
                  {{ app.hostBadge.name || '自适应网关底座' }}
                </span>
              </div>
              <p class="text-xs cbx-text-sub mt-0.5 font-medium">
                {{ app.routerHW.model ? `${app.routerHW.model} · 固件 ${app.routerHW.version || 'v7.x'}` : '三大主路由与飞牛容器原生共生 · 0 秒逃生' }}
              </p>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-2 shrink-0">
            <button @click="refreshHW"
              class="px-3 py-1.5 rounded-xl cbx-btn-ghost text-xs font-bold font-mono transition-all flex items-center gap-1.5 cursor-pointer">
              <CbxIcon name="refresh" :size="14" :class="{'animate-spin': refreshingHW}" />
              <span>刷新设备状态</span>
            </button>
            <a v-if="app.routerHW.lan_ip || app.hostConfig.host" :href="`http://${app.routerHW.lan_ip || app.hostConfig.host}/`" target="_blank" rel="noopener noreferrer"
              class="px-3 py-1.5 rounded-xl cbx-badge-info text-xs font-bold font-mono transition-all flex items-center gap-1.5">
              <CbxIcon name="external" :size="14" />
              <span>主路由 Web</span>
            </a>
          </div>
        </div>

        <!-- 4 列实时遥测 -->
        <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3 relative z-10 text-xs font-mono">
          <div class="cbx-sub-card p-3.5 space-y-1.5">
            <div class="flex items-center justify-between cbx-text-sub text-[11px] font-bold">
              <span class="flex items-center gap-1.5"><CbxIcon name="globe" :size="14" /><span>外网 WAN 拨号</span></span>
              <span class="font-bold" style="color: var(--cbx-ok-fg);">● 在线</span>
            </div>
            <div class="text-sm sm:text-base font-black cbx-text-main truncate tabular-nums">
              {{ app.routerHW.wan_ip || app.hostInfo.wan_ip || '待探测' }}
            </div>
            <div class="text-[11px] cbx-text-muted flex items-center justify-between font-medium">
              <span>{{ app.routerHW.wan_interface || 'WAN 上行接口' }}</span>
              <span class="font-bold" style="color: var(--cbx-accent-fg);">动态物理出口</span>
            </div>
          </div>

          <div class="cbx-sub-card p-3.5 space-y-1.5">
            <div class="flex items-center justify-between cbx-text-sub text-[11px] font-bold">
              <span class="flex items-center gap-1.5"><CbxIcon name="lan" :size="14" /><span>内网 LAN 网关</span></span>
              <span class="font-bold" style="color: var(--cbx-accent-fg);">内核转发就绪</span>
            </div>
            <div class="text-sm sm:text-base font-black cbx-text-main truncate tabular-nums">
              {{ app.routerHW.lan_ip || app.hostConfig.host || '自动探测中' }}
            </div>
            <div class="text-[11px] cbx-text-muted flex items-center justify-between font-medium">
              <span>{{ app.routerHW.lan_interface || 'bridge1' }}</span>
              <span class="font-bold" style="color: var(--cbx-ok-fg);">旁路规则已接管</span>
            </div>
          </div>

          <div class="cbx-sub-card p-3.5 space-y-1.5">
            <div class="flex items-center justify-between cbx-text-sub text-[11px] font-bold">
              <span class="flex items-center gap-1.5"><CbxIcon name="clock" :size="14" /><span>固件与运行时间</span></span>
              <span class="font-bold" style="color: var(--cbx-ok-fg);">● 稳定</span>
            </div>
            <div class="text-sm sm:text-base font-black cbx-text-main truncate tabular-nums">
              {{ app.routerHWMemoryDisplay.uptime }}
            </div>
            <div class="text-[11px] cbx-text-muted flex items-center justify-between font-medium tabular-nums">
              <span>固件 {{ app.routerHWMemoryDisplay.version }}</span>
              <span class="font-bold" style="color: var(--cbx-accent-fg);">{{ app.routerHWMemoryDisplay.arch }}</span>
            </div>
          </div>

          <div class="cbx-sub-card p-3.5 space-y-1.5">
            <div class="flex items-center justify-between cbx-text-sub text-[11px] font-bold">
              <span class="flex items-center gap-1.5"><CbxIcon name="bolt" :size="14" /><span>宿主物理负载</span></span>
              <span :style="{ color: app.routerHWMemoryDisplay.cpu > 80 ? 'var(--cbx-warn-fg)' : 'var(--cbx-ok-fg)' }" class="font-bold tabular-nums">
                CPU {{ app.routerHWMemoryDisplay.cpu }}%
              </span>
            </div>
            <div class="text-sm sm:text-base font-black cbx-text-main truncate tabular-nums">
              {{ app.routerHWMemoryDisplay.freeStr }}
            </div>
            <div class="text-[11px] cbx-text-muted flex items-center justify-between font-medium">
              <span class="tabular-nums">总内存 {{ app.routerHWMemoryDisplay.totalStr }}</span>
              <span class="font-bold" style="color: var(--cbx-ok-fg);">物理线速直出</span>
            </div>
          </div>
        </div>

        <!-- 宿主连通凭据表单（已保存态默认折叠为脱敏摘要） -->
        <div class="cbx-sub-card p-4 sm:p-5 space-y-3.5 relative z-10 transition-all">
          <div class="flex flex-wrap items-center justify-between gap-2 border-b pb-2.5" style="border-color: var(--cbx-border-soft);">
            <div class="flex items-center gap-2 flex-wrap">
              <CbxIcon name="key" :size="16" style="color: var(--cbx-accent-fg);" />
              <span class="font-bold cbx-text-main tracking-wide">主路由共生凭据与鉴权</span>
              <span class="text-[11px] font-mono px-2.5 py-0.5 rounded-full cbx-badge-ok font-bold">
                {{ app.isRouterOS ? 'RouterOS REST API' : (app.isOpenWrt ? 'OpenWrt UCI / SSH' : (app.isIKuai ? '爱快 Web-RPC' : '可选主路由联动')) }}
              </span>
            </div>
            <div class="flex items-center gap-2 flex-wrap">
              <span class="text-[11px] cbx-text-muted font-mono font-medium">不填凭据即为纯旁路由独立运行 · 仅存本地</span>
              <button
                v-if="hasSavedHostCredentials"
                type="button"
                @click="hostCredsExpanded = !hostCredsExpanded"
                :aria-expanded="hostCredsExpanded ? 'true' : 'false'"
                class="px-2.5 py-1 rounded-lg cbx-btn-ghost text-[11px] font-bold font-mono cursor-pointer whitespace-nowrap"
              >
                {{ hostCredsExpanded ? '收起凭据 ▲' : '编辑凭据 ✎' }}
              </button>
            </div>
          </div>

          <!-- 已保存凭据默认脱敏摘要卡 -->
          <div v-if="hasSavedHostCredentials && !hostCredsExpanded"
            class="p-3 rounded-xl border flex flex-wrap items-center justify-between gap-3 text-xs font-mono"
            style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
            <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5 min-w-0">
              <span class="cbx-text-main font-bold tabular-nums">{{ app.hostConfig.host }}:{{ app.hostConfig.port || 80 }}</span>
              <span class="cbx-text-sub">账号: {{ app.hostConfig.user || 'admin' }}</span>
              <span class="text-[11px] px-2 py-0.5 rounded-md cbx-badge-ok font-bold">✓ 密码已加密脱敏保存</span>
              <span v-if="app.hostConfig.preserve_host_dhcp" class="text-[11px] px-2 py-0.5 rounded-md cbx-badge-warn border font-bold">跳过修改主路由 DHCP</span>
              <span v-if="app.hostConfig.route_telegram_cidrs !== false" class="text-[11px] px-2 py-0.5 rounded-md cbx-badge-info border font-bold">协同 Telegram 裸 IP 回指</span>
            </div>
            <button type="button" @click="hostCredsExpanded = true"
              class="px-3 py-1 rounded-lg cbx-btn-ghost text-[11px] font-bold cursor-pointer whitespace-nowrap shrink-0">
              修改主路由凭据
            </button>
          </div>

          <div v-else class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-3 text-xs">
            <div>
              <label class="block text-[11px] cbx-text-main font-bold mb-1">主路由系统类型</label>
              <select v-model="app.hostConfig.platform_type" @change="app.onHostPlatformChange"
                class="w-full px-3 py-2 rounded-xl text-xs font-mono focus:outline-none transition-all font-medium">
                <option value="">自动探测 (三大主路由)</option>
                <option value="routeros">RouterOS v7 (REST)</option>
                <option value="ikuai">爱快 iKuai (Web-RPC)</option>
                <option value="openwrt">OpenWrt / iStoreOS (SSH)</option>
                <option value="generic_router">普通硬路由 / 小米 (SSH 静态回指)</option>
              </select>
            </div>
            <div>
              <label class="block text-[11px] cbx-text-main font-bold mb-1">主路由 IP / 域名</label>
              <input v-model="app.hostConfig.host" type="text" placeholder="自动探测或输入主路由 IP"
                class="w-full px-3 py-2 rounded-xl text-xs font-mono focus:outline-none transition-all font-medium" />
            </div>
            <div>
              <label class="block text-[11px] cbx-text-main font-bold mb-1">
                管理端口
                <span class="text-[11px] font-normal cbx-text-muted">({{ (app.hostConfig.platform_type === 'openwrt' || app.hostConfig.platform_type === 'generic_router') ? 'SSH:22' : 'REST:80/443/自定义' }})</span>
              </label>
              <input v-model.number="app.hostConfig.port" type="number" min="1" max="65535" placeholder="80 / 443 / 自定义 / 22"
                class="w-full px-3 py-2 rounded-xl text-xs font-mono focus:outline-none transition-all font-medium tabular-nums" />
            </div>
            <div>
              <label class="block text-[11px] cbx-text-main font-bold mb-1">API 管理员账号</label>
              <input v-model="app.hostConfig.user" type="text" placeholder="admin"
                class="w-full px-3 py-2 rounded-xl text-xs font-mono focus:outline-none transition-all font-medium" />
            </div>
            <div>
              <label class="block text-[11px] cbx-text-main font-bold mb-1">API 管理密码</label>
              <input v-model="app.hostConfig.password" type="password" placeholder="••••••••"
                class="w-full px-3 py-2 rounded-xl text-xs font-mono focus:outline-none transition-all font-medium" />
            </div>
          </div>

          <!-- PreserveHostDHCP：跳过修改主路由 DHCP -->
          <div class="grid grid-cols-1 lg:grid-cols-2 gap-3">
            <label for="preserve-host-dhcp-toggle"
              class="p-3 rounded-xl border flex items-start gap-2.5 cursor-pointer select-none transition"
              style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
              <input id="preserve-host-dhcp-toggle" type="checkbox" v-model="app.hostConfig.preserve_host_dhcp"
                class="mt-0.5 rounded accent-cyan-500 cursor-pointer shrink-0" />
              <div class="min-w-0 space-y-0.5">
                <div class="text-xs font-bold cbx-text-main">
                  跳过修改主路由 DHCP（仅注入 198.18.0.0/15 回指与防泄露）
                </div>
                <div class="text-[11px] cbx-text-muted leading-relaxed">
                  不改主路由 DHCP Option 6 与 DNS，分流终端请手动将 DNS 指向本机。
                </div>
              </div>
            </label>

            <!-- RouteTelegramCIDRs：同步下发 Telegram 裸 IP 段回指 -->
            <label for="route-telegram-cidrs-toggle"
              class="p-3 rounded-xl border flex items-start gap-2.5 cursor-pointer select-none transition"
              style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
              <input id="route-telegram-cidrs-toggle" type="checkbox" v-model="app.hostConfig.route_telegram_cidrs"
                class="mt-0.5 rounded accent-cyan-500 cursor-pointer shrink-0" />
              <div class="min-w-0 space-y-1">
                <div class="text-xs font-bold cbx-text-main">
                  同步下发 Telegram 官方裸 IP 段回指路由（默认开启）
                </div>
                <div class="text-[11px] cbx-text-muted leading-relaxed">
                  解决 TG 原生客户端直连官方裸 IP 转圈问题；OpenWrt 同步放行 fw4。
                </div>
                <details class="text-[11px] cbx-text-sub" @click.stop>
                  <summary class="cursor-pointer font-semibold select-none">转圈排查提示</summary>
                  <div class="mt-1 leading-relaxed">① 检查 9 段 IPv4 回指是否生效；② 关闭终端 IPv6 DNS 绕行；③ 临时直指 Mixed :7890 自测。</div>
                </details>
              </div>
            </label>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-3 pt-1">
            <p v-if="app.hostConfig.password === '******'" class="text-[11px] font-bold font-mono" style="color: var(--cbx-ok-fg);">
              ✓ 凭据已脱敏保存（留空备用 DNS · 纯旁路由默认开放 Mixed :7890）
            </p>
            <p v-else-if="app.hostConfig.platform_type === 'generic_router'" class="text-[11px] cbx-text-muted leading-relaxed">
              SSH 模式仅注入/撤回 198.18.0.0/15 回指；备用 DNS 留空，DHCP 首选 DNS 手动指本机。
              <a href="/deploy?platform=generic" class="underline font-semibold ml-1 whitespace-nowrap" style="color: var(--cbx-accent-fg);">硬路由引导 ↗</a>
            </p>
            <p v-else class="text-[11px] cbx-text-muted leading-relaxed">
              <strong class="cbx-text-main">未填凭据即纯旁路由独立运行（Mixed :7890）</strong>，推荐备用 DNS 留空。
              <button type="button" @click="app.showGuideModal = true" class="underline font-semibold ml-1.5 cursor-pointer whitespace-nowrap" style="color: var(--cbx-accent-fg);">
                纯旁路手动抄作业卡 →
              </button>
            </p>
            <div class="flex items-center gap-2 flex-wrap shrink-0">
              <button type="button" @click="app.openHostPreviewModal" :disabled="app.hostPreviewModal.loading"
                class="px-3.5 py-2 rounded-xl cbx-btn-ghost font-bold text-xs font-mono flex items-center gap-1.5 cursor-pointer active:scale-95 disabled:opacity-50 whitespace-nowrap">
                <CbxIcon :name="app.hostPreviewModal.loading ? 'refresh' : 'eye'" :size="14" :class="app.hostPreviewModal.loading ? 'animate-spin' : ''" />
                <span>更改预览</span>
              </button>
              <button @click="app.saveCredentialsAndLinkHost" :disabled="app.savingAndLinkingHost"
                class="px-4 py-2 rounded-xl cbx-btn-primary font-extrabold text-xs font-mono flex items-center gap-1.5 cursor-pointer active:scale-95 disabled:opacity-50 whitespace-nowrap">
                <CbxIcon v-if="app.savingAndLinkingHost" name="refresh" :size="14" class="animate-spin" />
                <span>{{ app.savingAndLinkingHost ? (app.savingAndLinkingStage || '正在验证连接...') : '保存凭据并立即联动' }}</span>
              </button>
            </div>
          </div>
        </div>

        <!-- 主路由规则自愈与撤回动作条 -->
        <div class="pt-2.5 border-t relative z-10 space-y-3" style="border-color: var(--cbx-border-soft);">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2 flex-wrap">
              <CbxIcon name="shield" :size="16" style="color: var(--cbx-ok-fg);" />
              <span class="text-xs sm:text-sm font-bold cbx-text-main tracking-wide">主路由规则自愈与加固</span>
              <span class="text-[11px] font-mono px-2 py-0.5 rounded-full cbx-badge-ok font-bold">
                Netwatch 断网保护就绪（毫秒级恢复宽带直连）
              </span>
            </div>
            <span class="text-[11px] cbx-text-muted font-mono font-medium hidden sm:inline-block">实时监测连接状态 · 异常自动切回直连</span>
          </div>

          <div class="grid grid-cols-1 lg:grid-cols-12 gap-3">
            <button @click="app.inspectAndCleanReapplyRos" :disabled="app.cleaningRosFirewall"
              class="lg:col-span-9 w-full p-4 cbx-sub-card cbx-text-main transition-all flex flex-col sm:flex-row sm:items-center justify-between gap-3 group cursor-pointer">
              <div class="flex items-center gap-3.5 min-w-0">
                <div class="w-11 h-11 rounded-xl cbx-badge-info flex items-center justify-center shrink-0">
                  <CbxIcon v-if="app.cleaningRosFirewall" name="refresh" :size="20" class="animate-spin" />
                  <CbxIcon v-else name="bolt" :size="20" />
                </div>
                <div class="text-left min-w-0">
                  <div class="font-black text-sm sm:text-base cbx-text-main flex items-center gap-2 flex-wrap">
                    <span>主路由规则校准与防泄露加固</span>
                    <span class="text-[11px] font-mono px-2.5 py-0.5 rounded-full cbx-badge-ok font-bold">
                      当前适配底座: {{ app.hostBadge.name || '自适应底座' }}
                    </span>
                  </div>
                  <div class="text-xs cbx-text-sub mt-1 font-mono font-medium">
                    一键对齐策略回指 · 防火墙放行 · IPv6 防 DNS 泄露（不改原地址池）· 断网逃生守护
                  </div>
                </div>
              </div>
              <div class="flex items-center gap-2 font-bold font-mono text-xs sm:text-sm shrink-0 self-end sm:self-center" style="color: var(--cbx-accent-fg);">
                <span>{{ app.cleaningRosFirewall ? '正在加固...' : '立即自愈' }}</span>
                <span class="group-hover:translate-x-1 transition-transform text-sm sm:text-base">➔</span>
              </div>
            </button>

            <button @click="app.withdrawHostBypass()" :disabled="app.withdrawingHostBypass"
              class="lg:col-span-3 w-full p-4 rounded-xl cbx-badge-danger hover:opacity-90 transition-all flex flex-col justify-center items-start gap-1 cursor-pointer disabled:opacity-50"
              title="对称清理 RouterOS / 爱快 iKuai / OpenWrt 主路由上的 198.18.0.0/15 回指与 DNS 联动（临时停用请用网络中枢的「暂停代理」）">
              <div class="font-extrabold text-xs sm:text-sm flex items-center gap-1.5">
                <CbxIcon v-if="app.withdrawingHostBypass" name="refresh" :size="15" class="animate-spin" />
                <CbxIcon v-else name="withdraw" :size="15" />
                <span>{{ app.withdrawingHostBypass ? '正在撤回...' : '撤回主路由规则' }}</span>
              </div>
              <span class="text-[11px] cbx-text-sub font-medium text-left leading-snug">
                支持 ROS / 爱快 / OpenWrt · 零残留清理回指与 DNS
              </span>
            </button>
          </div>

          <!-- 主题自适应执行反馈卡片 -->
          <div
            v-if="app.hostLastExecution.title"
            :class="[
              'p-3 rounded-xl border text-xs flex items-center justify-between gap-2 transition-colors',
              app.hostLastExecution.success ? 'cbx-badge-ok' : (app.hostLastExecution.level === 'warn' ? 'cbx-badge-warn' : 'cbx-badge-danger')
            ]"
          >
            <div class="flex items-center gap-2 min-w-0">
              <span class="font-bold shrink-0">{{ app.hostLastExecution.success ? '✓' : '!' }}</span>
              <span class="font-bold shrink-0">{{ app.hostLastExecution.title }}</span>
              <span class="opacity-90 truncate">{{ app.hostLastExecution.detail || app.hostLastExecution.message }}</span>
            </div>
            <span class="text-[11px] font-mono opacity-80 shrink-0 ml-2 tabular-nums">{{ app.hostLastExecution.time }}</span>
          </div>
        </div>
      </div>

      <!-- 2. 2×2 等高版本与升级矩阵（本页内就地折叠高级选项） -->
      <div class="cbx-card px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 text-xs">
        <div class="flex items-center gap-2 flex-wrap min-w-0">
          <CbxIcon name="rocket" :size="15" class="cbx-text-sub shrink-0" />
          <span class="font-semibold cbx-text-main">双核版本与规则库进阶热更矩阵</span>
          <span v-if="app.hasAnyUpdate" class="cbx-dot-badge font-mono">
            <span class="cbx-dot" style="background: var(--cbx-warn-fg);"></span>
            <span>发现新版本可用</span>
          </span>
          <span v-else-if="app.probeChecked" class="cbx-dot-badge font-mono">
            <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
            <span>全维度最新稳定版</span>
          </span>
        </div>
        <div class="flex items-center gap-2 shrink-0 flex-wrap">
          <button @click="app.openProbeModal" :disabled="app.isProbingAll"
            :class="app.hasAnyUpdate ? 'cbx-btn-primary font-bold' : 'cbx-btn-ghost font-semibold'"
            class="px-3 py-1.5 rounded-lg text-xs transition flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap">
            <CbxIcon name="radar" :size="13" :class="{'animate-spin': app.isProbingAll}" />
            <span>{{ app.isProbingAll ? '检查更新中...' : '检查系统与规则更新' }}</span>
          </button>
          <button
            type="button"
            @click="toggleSystemAdvanced"
            class="px-3 py-1.5 rounded-lg cbx-btn-ghost font-semibold cursor-pointer whitespace-nowrap inline-flex items-center gap-1.5"
          >
            <span>{{ systemAdvancedOpen ? '收起进阶矩阵' : '展开高级选项' }}</span>
            <span class="text-[11px] transition-transform duration-150" :class="systemAdvancedOpen ? 'rotate-180' : ''">▼</span>
          </button>
        </div>
      </div>

      <div v-if="systemAdvancedOpen" class="space-y-4">
        <div class="border-b pb-3 flex flex-col sm:flex-row sm:items-center justify-between gap-3" style="border-color: var(--cbx-border-soft);">
          <div>
            <h3 class="text-base sm:text-lg font-bold cbx-text-main tracking-wide flex items-center gap-2 flex-wrap">
              <CbxIcon name="rocket" :size="18" class="cbx-text-sub" />
              <span>系统与规则在线检查与升级</span>
              <span v-if="app.hasAnyUpdate" class="cbx-dot-badge font-mono">
                <span class="cbx-dot" style="background: var(--cbx-warn-fg);"></span>
                <span>发现新版本可用</span>
              </span>
              <span v-else-if="app.probeChecked" class="cbx-dot-badge font-mono">
                <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
                <span>全维度最新稳定版</span>
              </span>
            </h3>
            <p class="text-xs cbx-text-sub mt-1 font-medium">
              双核、规则库与宿主联动版本巡检热更
            </p>
          </div>

          <button @click="app.openProbeModal" :disabled="app.isProbingAll"
            :class="app.hasAnyUpdate ? 'cbx-btn-primary font-extrabold' : 'cbx-btn-ghost font-semibold'"
            class="px-4 py-2 rounded-xl text-xs transition flex items-center gap-2 shrink-0 cursor-pointer active:scale-95 self-start sm:self-auto">
            <CbxIcon name="radar" :size="15" :class="{'animate-spin': app.isProbingAll}" />
            <span>{{ app.isProbingAll ? '正在检查系统与规则更新...' : '系统与规则更新体检' }}</span>
          </button>
        </div>

        <!-- 系统与规则版本探测横幅提示 -->
        <transition name="fade">
          <div v-if="app.hasAnyUpdate" class="p-4 cbx-sub-card border-2 flex flex-col sm:flex-row items-start sm:items-center justify-between gap-3 animate-in fade-in" style="border-color: var(--cbx-warn-border);">
            <div class="flex items-center gap-3">
              <CbxIcon name="bell" :size="22" class="shrink-0" style="color: var(--cbx-warn-fg);" />
              <div>
                <div class="text-xs font-bold cbx-text-main flex items-center gap-2 flex-wrap">
                  <span style="color: var(--cbx-warn-fg);">【系统更新提醒】检测到可用系统升级项目</span>
                  <span class="cbx-dot-badge font-mono tabular-nums">
                    <span class="cbx-dot" style="background: var(--cbx-warn-fg);"></span>
                    <span>{{ app.updateSummaryText }}</span>
                  </span>
                </div>
                <p class="text-[11px] cbx-text-sub mt-0.5 leading-relaxed">{{ app.updateDetailText }}</p>
              </div>
            </div>

            <div class="flex items-center gap-2 shrink-0 flex-wrap">
              <button v-if="app.systemOverview.panel_update_avail" @click="app.openUpgradeModal" :disabled="app.upgradingPanel" class="px-3.5 py-1.5 rounded-xl cbx-btn-primary text-xs font-bold transition cursor-pointer">
                一键热更 CubeX
              </button>
              <button v-if="!app.coreUpgradeFrozen && app.systemOverview.mihomo_update_avail" @click="app.upgradeCore('mihomo')" :disabled="app.upgradingCoreMihomo" class="px-3.5 py-1.5 rounded-xl cbx-btn-primary text-xs font-bold transition cursor-pointer active:scale-95 flex items-center gap-1.5">
                <CbxIcon v-if="app.upgradingCoreMihomo" name="refresh" :size="13" class="animate-spin" />
                <span class="tabular-nums">{{ app.upgradingCoreMihomo ? '正在升级 Mihomo...' : `升级 Mihomo (${app.systemOverview.mihomo_latest_version || '最新'})` }}</span>
              </button>
              <button v-if="!app.coreUpgradeFrozen && app.systemOverview.singbox_update_avail" @click="app.upgradeCore('singbox')" :disabled="app.upgradingCoreSingbox" class="px-3.5 py-1.5 rounded-xl cbx-btn-primary text-xs font-bold transition cursor-pointer active:scale-95 flex items-center gap-1.5">
                <CbxIcon v-if="app.upgradingCoreSingbox" name="refresh" :size="13" class="animate-spin" />
                <span class="tabular-nums">{{ app.upgradingCoreSingbox ? '正在升级 sing-box...' : `升级 sing-box (${app.systemOverview.singbox_latest_version || '最新'})` }}</span>
              </button>
              <button v-if="app.geodataStatus.has_update" @click="app.updateGeoData" :disabled="app.updatingGeo" class="px-3.5 py-1.5 rounded-xl cbx-btn-primary text-xs font-bold transition cursor-pointer active:scale-95 flex items-center gap-1.5">
                <CbxIcon v-if="app.updatingGeo" name="refresh" :size="13" class="animate-spin" />
                <span>{{ app.updatingGeo ? '正在全量同步...' : '一键更新规则库' }}</span>
              </button>
              <button v-if="app.hostUpgradeDetails.hasUpdate" @click="app.executeHostUpgrade" :disabled="app.executingHostUpgrade" class="px-3.5 py-1.5 rounded-xl cbx-btn-primary text-xs font-bold transition cursor-pointer active:scale-95">
                一键升级宿主固件
              </button>
            </div>
          </div>
        </transition>

        <div class="grid grid-cols-1 lg:grid-cols-2 gap-5 items-stretch">
          <!-- 左上：CubeX 系统守护进程 -->
          <div class="p-5 sm:p-6 cbx-card transition-all duration-300 space-y-4 h-full flex flex-col justify-between group">
            <div class="min-h-[36px] flex flex-wrap justify-between items-center gap-2">
              <div class="flex items-center gap-3 min-w-0">
                <img src="/logo-cubex.svg" class="w-8 h-8 object-contain shrink-0 transition-transform duration-300 group-hover:scale-105" alt="CubeX" />
                <span class="text-sm sm:text-base font-extrabold cbx-text-main truncate tracking-wide">CubeX 系统守护进程</span>
              </div>
              <span v-if="app.systemOverview.panel_update_avail" class="cbx-dot-badge font-mono whitespace-nowrap shrink-0 tabular-nums">
                <span class="cbx-dot" style="background: var(--cbx-warn-fg);"></span>
                <span>发现新版 {{ app.systemOverview.panel_latest_version }}</span>
              </span>
              <span v-else class="cbx-dot-badge font-mono whitespace-nowrap shrink-0">
                <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
                <span>已是最新稳定版</span>
              </span>
            </div>

            <div class="min-h-[86px] text-xs sm:text-[13px] font-mono cbx-sub-card p-3.5 flex flex-col justify-center gap-2.5">
              <div class="flex items-center justify-between gap-2 flex-wrap tabular-nums">
                <span class="cbx-text-sub">当前运行: <strong class="cbx-text-main font-black text-sm tabular-nums">{{ app.systemOverview.cubex_version || '--' }}</strong></span>
                <span class="cbx-text-muted">云端最新: <span class="cbx-text-main font-bold tabular-nums">{{ app.systemOverview.panel_latest_version || app.systemOverview.cubex_version || '--' }}</span></span>
              </div>
              <div class="flex items-center justify-between gap-2 flex-wrap text-xs">
                <span class="cbx-text-muted">运行底座: <span class="cbx-text-main font-bold tabular-nums">{{ app.localRuntimeDisplay }}</span></span>
                <span class="cbx-text-sub font-medium flex items-center gap-1.5"><span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span><span>主控活跃守护</span></span>
              </div>
            </div>

            <div class="min-h-[44px] space-y-2">
              <button @click="app.upgradePanel(false)" :disabled="app.upgradingPanel"
                :class="app.systemOverview.panel_update_avail ? 'cbx-btn-primary font-extrabold' : 'cbx-btn-ghost font-semibold'"
                class="w-full h-11 rounded-xl text-xs sm:text-sm transition cursor-pointer active:scale-95 flex items-center justify-center gap-2 disabled:opacity-50">
                <CbxIcon name="refresh" :size="15" :class="{'animate-spin': app.upgradingPanel}" />
                <span class="tabular-nums">{{ app.upgradingPanel ? '正在核对与平滑热更中...' : (app.systemOverview.panel_update_avail ? `一键在线热更至 ${app.systemOverview.panel_latest_version}` : '校验并在线热更 CubeX') }}</span>
              </button>
              <p v-if="app.systemStatus?.in_docker" class="text-[11px] font-medium leading-relaxed" style="color: var(--cbx-warn-fg);">
                容器环境提示：在线热更仅替换控制面程序，含双核与规则集的完整升级建议拉取最新镜像重建容器。
              </p>
            </div>

            <div class="h-[72px] p-3 cbx-status-bar text-xs font-mono leading-relaxed overflow-y-auto custom-scrollbar flex items-center">
              <div v-if="app.panelUpgradeLog" class="w-full break-words cbx-status-bar-tag">{{ app.panelUpgradeLog }}</div>
              <div v-else class="cbx-status-bar-muted text-xs flex items-center gap-2.5">
                <span class="cbx-status-bar-tag shrink-0">[CUBEX]</span>
                <span>主控守护进程运行中 · 双引擎热备调度活跃 · 内存与端口健康</span>
              </div>
            </div>
          </div>

          <!-- 右上：双代理内核 -->
          <div class="p-5 sm:p-6 cbx-card transition-all duration-300 space-y-4 h-full flex flex-col justify-between group">
            <div class="min-h-[36px] flex flex-wrap justify-between items-center gap-2">
              <div class="flex items-center gap-3 min-w-0">
                <div class="flex items-center gap-2 shrink-0">
                  <img src="/logo-singbox.svg" class="w-7 h-7 object-contain shrink-0 transition-transform duration-300 group-hover:scale-105" alt="sing-box" />
                  <img src="/logo-mihomo.svg" class="w-7 h-7 object-contain shrink-0 transition-transform duration-300 group-hover:scale-105" alt="Mihomo" />
                </div>
                <span class="text-sm sm:text-base font-extrabold cbx-text-main truncate tracking-wide">双代理内核</span>
              </div>

              <div class="flex items-center gap-2 shrink-0 flex-wrap">
                <button @click="app.toggleCoreUpgradeFreeze" :title="app.coreUpgradeFrozen ? '当前已锁定内核版本，点击解除冻结' : '点击冻结内核升级，锁定当前稳定版本'"
                  :class="[
                    'text-xs font-mono px-2.5 py-1 rounded-lg transition cursor-pointer flex items-center gap-1.5 active:scale-95 font-semibold',
                    app.coreUpgradeFrozen ? 'cbx-badge-warn' : 'cbx-btn-ghost'
                  ]">
                  <CbxIcon :name="app.coreUpgradeFrozen ? 'lock' : 'unlock'" :size="13" />
                  <span>{{ app.coreUpgradeFrozen ? '已冻结升级' : '冻结升级' }}</span>
                </button>

                <template v-if="!app.coreUpgradeFrozen">
                  <span v-if="app.upgradingCoreMihomo || app.upgradingCoreSingbox" class="cbx-dot-badge font-mono">
                    <CbxIcon name="refresh" :size="12" class="animate-spin" />
                    <span>内核热更中...</span>
                  </span>
                  <span v-else-if="app.systemOverview.mihomo_update_avail || app.systemOverview.singbox_update_avail" class="cbx-dot-badge font-mono">
                    <span class="cbx-dot" style="background: var(--cbx-warn-fg);"></span>
                    <span>待催更</span>
                  </span>
                  <span v-else class="cbx-dot-badge font-mono">
                    <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
                    <span>已最新</span>
                  </span>
                </template>
              </div>
            </div>

            <div class="min-h-[86px] text-xs sm:text-[13px] font-mono cbx-sub-card p-3.5 flex flex-col justify-center gap-2.5 tabular-nums">
              <div class="flex items-center justify-between gap-2 flex-wrap">
                <span class="cbx-text-sub">sing-box 内核: <strong class="cbx-text-main font-black text-sm tabular-nums">{{ app.systemOverview.singbox_curr_version || '--' }}</strong></span>
                <span class="cbx-text-muted">官方最新: <span class="cbx-text-main font-bold tabular-nums">{{ app.systemOverview.singbox_latest_version || '--' }}</span></span>
              </div>
              <div class="flex items-center justify-between gap-2 flex-wrap">
                <span class="cbx-text-sub">Mihomo 内核: <strong class="cbx-text-main font-black text-sm tabular-nums">{{ app.systemOverview.mihomo_curr_version || '--' }}</strong></span>
                <span class="cbx-text-muted">官方最新: <span class="cbx-text-main font-bold tabular-nums">{{ app.systemOverview.mihomo_latest_version || '--' }}</span></span>
              </div>
            </div>

            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <button v-if="app.coreUpgradeFrozen" disabled class="h-11 rounded-xl cbx-btn-disabled-neutral font-semibold text-xs sm:text-sm flex items-center justify-center gap-1.5" title="内核升级已冻结锁定">
                <CbxIcon name="lock" :size="14" />
                <span>sing-box (已冻结)</span>
              </button>
              <button v-else @click="app.upgradeCore('singbox')" :disabled="app.upgradingCoreSingbox" class="h-11 rounded-xl text-xs sm:text-sm transition cursor-pointer active:scale-95 flex items-center justify-center gap-1.5"
                :class="app.systemOverview.singbox_update_avail ? 'cbx-btn-primary font-extrabold' : 'cbx-btn-ghost font-semibold'">
                <CbxIcon v-if="app.upgradingCoreSingbox" name="refresh" :size="14" class="animate-spin" />
                <CbxIcon v-else name="rocket" :size="14" />
                <span>{{ app.upgradingCoreSingbox ? '更新中...' : (app.systemOverview.singbox_update_avail ? '一键热更 sing-box' : '检测并更新 sing-box') }}</span>
              </button>

              <button v-if="app.coreUpgradeFrozen" disabled class="h-11 rounded-xl cbx-btn-disabled-neutral font-semibold text-xs sm:text-sm flex items-center justify-center gap-1.5" title="内核升级已冻结锁定">
                <CbxIcon name="lock" :size="14" />
                <span>Mihomo (已冻结)</span>
              </button>
              <button v-else @click="app.upgradeCore('mihomo')" :disabled="app.upgradingCoreMihomo" class="h-11 rounded-xl text-xs sm:text-sm transition cursor-pointer active:scale-95 flex items-center justify-center gap-1.5"
                :class="app.systemOverview.mihomo_update_avail ? 'cbx-btn-primary font-extrabold' : 'cbx-btn-ghost font-semibold'">
                <CbxIcon v-if="app.upgradingCoreMihomo" name="refresh" :size="14" class="animate-spin" />
                <CbxIcon v-else name="rocket" :size="14" />
                <span>{{ app.upgradingCoreMihomo ? '更新中...' : (app.systemOverview.mihomo_update_avail ? '一键热更 Mihomo' : '检测并更新 Mihomo') }}</span>
              </button>
            </div>

            <div class="h-[72px] p-3 cbx-status-bar text-xs font-mono leading-relaxed overflow-y-auto custom-scrollbar flex items-center"
              :style="(app.systemOverview.mihomo_update_avail || app.systemOverview.singbox_update_avail) ? 'border-color: var(--cbx-warn-border);' : ''">
              <div v-if="app.coreUpgradeLog" class="w-full break-words cbx-status-bar-tag">{{ app.coreUpgradeLog }}</div>
              <div v-else-if="app.systemStatus.core_binaries && (app.systemStatus.core_binaries.mihomo?.ready === false || app.systemStatus.core_binaries.sing_box?.ready === false)" class="text-xs flex items-center gap-2 min-w-0" style="color: var(--cbx-warn-fg);">
                <span class="cbx-status-bar-tag shrink-0">[CORE]</span>
                <span class="truncate">{{ app.systemStatus.core_binaries.mihomo?.ready === false ? (app.systemStatus.core_binaries.mihomo?.error || 'Mihomo 内核二进制未就绪（切换前将被保护性拦截）') : (app.systemStatus.core_binaries.sing_box?.error || 'sing-box 内核二进制未就绪（切换前将被保护性拦截）') }}</span>
              </div>
              <div v-else-if="app.coreUpgradeFrozen" class="w-full flex items-center justify-between gap-2">
                <div class="flex items-center gap-2 truncate">
                  <span class="cbx-status-bar-tag shrink-0">[LOCKED]</span>
                  <span class="truncate cbx-status-bar-muted">内核升级已冻结锁定，避免语法特性未对齐影响运行。</span>
                </div>
                <button @click="app.toggleCoreUpgradeFreeze" class="shrink-0 px-2.5 py-1 rounded-lg cbx-status-bar-action text-xs font-bold transition active:scale-95 cursor-pointer flex items-center gap-1">
                  <CbxIcon name="unlock" :size="12" />
                  <span>解除冻结</span>
                </button>
              </div>
              <div v-else-if="app.systemOverview.mihomo_update_avail || app.systemOverview.singbox_update_avail" class="w-full flex items-center justify-between gap-2">
                <div class="space-y-0.5 pr-1 flex-1 overflow-hidden leading-tight">
                  <div class="font-bold text-xs" style="color: var(--cbx-warn-fg);">发现新版官方内核</div>
                  <div class="text-[11px] cbx-status-bar-muted leading-tight truncate">
                    请自行决定是否更新到最新版，可提交 issue 催更作者。
                  </div>
                </div>
                <div class="flex flex-col gap-1 shrink-0">
                  <button @click="app.openGitHubIssuePrompt" class="px-2.5 py-0.5 rounded-lg cbx-status-bar-action text-[11px] font-bold transition cursor-pointer active:scale-95">
                    催更 Issue
                  </button>
                  <button @click="app.toggleCoreUpgradeFreeze" class="px-2.5 py-0.5 rounded-lg cbx-status-bar-action text-[11px] font-bold transition cursor-pointer active:scale-95">
                    冻结升级
                  </button>
                </div>
              </div>
              <div v-else class="cbx-status-bar-muted text-xs flex items-center gap-2">
                <span class="cbx-status-bar-tag shrink-0">[CORE]</span>
                <span>双引擎无感热重载就绪 · {{ (app.activeEngine === 'singbox' || app.activeEngine === 'sing-box') ? 'sing-box' : 'Mihomo' }} 主控调度 · {{ (app.activeEngine === 'singbox' || app.activeEngine === 'sing-box') ? 'Mihomo' : 'sing-box' }} 待命热备</span>
              </div>
            </div>
          </div>

          <!-- 左下：Geo 规则体系 (MRS/SRS) -->
          <div class="p-5 sm:p-6 cbx-card transition-all duration-300 space-y-4 h-full flex flex-col justify-between group">
            <div class="min-h-[36px] flex flex-wrap justify-between items-center gap-2">
              <div class="flex items-center gap-3 min-w-0">
                <div class="w-8 h-8 cbx-sub-card flex items-center justify-center shrink-0 cbx-text-sub">
                  <CbxIcon name="shield" :size="18" />
                </div>
                <span class="text-sm sm:text-base font-extrabold cbx-text-main truncate tracking-wide">Geo 规则体系 (MRS / SRS)</span>
              </div>

              <span v-if="app.updatingGeo" class="cbx-dot-badge font-mono shrink-0">
                <CbxIcon name="refresh" :size="12" class="animate-spin" />
                <span>规则库同步中...</span>
              </span>
              <span v-else-if="app.checkingGeoUpgrade" class="cbx-dot-badge font-mono shrink-0">
                <CbxIcon name="refresh" :size="12" class="animate-spin" />
                <span>规则通道核对中...</span>
              </span>
              <span v-else-if="app.geodataStatus.has_update" class="cbx-dot-badge font-mono shrink-0 cursor-pointer" @click="app.updateGeoData">
                <span class="cbx-dot" style="background: var(--cbx-warn-fg);"></span>
                <span>发现规则更新 (待同步)</span>
              </span>
              <span v-else class="cbx-dot-badge font-mono shrink-0 truncate tabular-nums">
                <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
                <span class="truncate">基础离线库 · {{ app.geodataStatus.rules_count || 105 }} 套规则集生效</span>
              </span>
            </div>

            <div class="min-h-[86px] text-xs sm:text-[13px] font-mono cbx-sub-card p-3.5 flex flex-col justify-center gap-2.5">
              <div class="flex justify-between items-center gap-2 flex-wrap">
                <span class="cbx-text-sub">离线基础库: <span class="cbx-text-main font-bold">geoip.metadb + geosite.dat</span></span>
                <span class="cbx-text-main font-bold tabular-nums">离线就绪 ({{ app.geodataStatus.geoip_size_str && app.geodataStatus.geosite_size_str ? (app.geodataStatus.geoip_size_str + ' + ' + app.geodataStatus.geosite_size_str) : '--' }})</span>
              </div>
              <div class="flex justify-between items-center gap-2 flex-wrap">
                <span class="cbx-text-sub">权威分流包: <span class="cbx-text-main"><strong class="cbx-text-main font-black text-sm tabular-nums">{{ app.geodataStatus.rules_count || 105 }} 套</strong> MRS / SRS 规则集</span></span>
                <span class="cbx-text-muted font-mono font-medium tabular-nums">{{ app.geodataStatus.last_updated ? ('更新于 ' + (app.geodataStatus.last_updated.length > 10 ? app.geodataStatus.last_updated.substring(5, 16) : app.geodataStatus.last_updated)) : (app.geodataLastUpdateText || '已全量装载') }}</span>
              </div>
            </div>

            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <button @click="app.updateGeoData" :disabled="app.updatingGeo"
                :class="app.geodataStatus.has_update ? 'cbx-btn-primary font-extrabold' : 'cbx-btn-ghost font-semibold'"
                class="h-11 rounded-xl text-xs sm:text-sm transition cursor-pointer active:scale-95 flex items-center justify-center gap-2 disabled:opacity-50">
                <CbxIcon name="refresh" :size="15" :class="{'animate-spin': app.updatingGeo}" />
                <span class="truncate">{{ app.updatingGeo ? '正在全量同步...' : (app.geodataStatus.has_update ? '一键全量更新 (新规则)' : '一键全量更新') }}</span>
              </button>

              <button @click="app.showGeodataDetailModal = true" class="h-11 px-2.5 rounded-xl cbx-btn-ghost text-xs sm:text-sm font-semibold transition flex items-center justify-center gap-2 cursor-pointer active:scale-95">
                <CbxIcon name="logs" :size="15" />
                <span class="truncate tabular-nums">{{ app.geodataStatus.rules_count || 105 }} 套规则清单</span>
              </button>
            </div>

            <div class="h-[72px] p-3 cbx-status-bar text-xs font-mono leading-relaxed overflow-y-auto custom-scrollbar flex items-center"
              :style="app.geodataStatus.has_update ? 'border-color: var(--cbx-warn-border);' : ''">
              <div v-if="app.geoUpdateLog" class="w-full break-words cbx-status-bar-tag">{{ app.geoUpdateLog }}</div>
              <div v-else-if="app.geodataStatus.has_update" class="text-xs flex items-center justify-between gap-2 w-full">
                <div class="space-y-0.5 pr-1 flex-1 overflow-hidden leading-tight">
                  <div class="flex items-center gap-1.5 font-bold text-xs" style="color: var(--cbx-warn-fg);">
                    <span class="shrink-0">[UPDATE]</span>
                    <span class="tabular-nums">发现官方规则库新版 ({{ app.geodataStatus.latest_version || '最新' }})</span>
                  </div>
                  <div class="text-[11px] cbx-status-bar-muted leading-tight">全量 MRS/SRS 规则源有新提交，点击上方【一键全量更新】即可秒级平滑同步。</div>
                </div>
              </div>
              <div v-else class="cbx-status-bar-muted text-xs flex items-center gap-2.5 w-full">
                <span class="cbx-status-bar-tag shrink-0">[GEODATA]</span>
                <div class="text-xs leading-tight space-y-1 w-full overflow-hidden">
                  <div class="truncate">
                    <span>已装载 </span><strong class="cbx-status-bar-tag tabular-nums">{{ app.geodataStatus.rules_count || 105 }} 套</strong><span> 分流加速规则集（国内直连 / 境外加速）</span>
                  </div>
                  <div class="text-[11px] cbx-status-bar-muted flex items-center justify-between gap-2">
                    <div class="flex items-center gap-1.5 truncate">
                      <span class="cbx-status-bar-tag flex items-center gap-1.5 shrink-0">
                        <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
                        <span>自动更新守护</span>
                      </span>
                      <span class="tabular-nums">· 每日 04:00 同步 · 无感热重载</span>
                    </div>
                    <button @click="app.toggleGeoAutoUpdate" class="shrink-0 text-xs px-2 py-0.5 rounded-md cbx-status-bar-action transition cursor-pointer flex items-center gap-1 font-semibold">
                      <span>{{ app.geoAutoUpdateEnabled ? '已开启' : '已暂停' }}</span>
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <!-- 右下：宿主底座系统版本 -->
          <div class="p-5 sm:p-6 cbx-card transition-all duration-300 space-y-4 h-full flex flex-col justify-between group">
            <div class="min-h-[36px] flex flex-wrap justify-between items-center gap-2">
              <div class="flex items-center gap-3 min-w-0">
                <img :src="app.hostBadge.svg" class="w-7 h-7 object-contain shrink-0 transition-transform duration-300 group-hover:scale-105" :alt="app.hostBadge.shortName" />
                <span class="text-sm sm:text-base font-extrabold cbx-text-main truncate tracking-wide">
                  {{ app.isRouterOS ? 'RouterOS 固件系统版本' : ((app.hostBadge.name || '宿主底座') + ' 系统版本') }}
                </span>
              </div>

              <span v-if="app.checkingHostUpgrade" class="cbx-dot-badge font-mono shrink-0 whitespace-nowrap">
                <CbxIcon name="refresh" :size="12" class="animate-spin" />
                <span>通道核对中...</span>
              </span>
              <span v-else-if="app.hostUpgradeDetails.checkFailed" class="cbx-dot-badge font-mono shrink-0 whitespace-nowrap">
                <span class="cbx-dot" style="background: var(--cbx-danger-fg);"></span>
                <span>检查失败</span>
              </span>
              <span v-else-if="app.hostUpgradeDetails.hasUpdate" class="cbx-dot-badge font-mono shrink-0 tabular-nums whitespace-nowrap">
                <span class="cbx-dot" style="background: var(--cbx-warn-fg);"></span>
                <span>发现新固件 {{ app.hostUpgradeDetails.latestVersion }}</span>
              </span>
              <span v-else-if="app.hostUpgradeDetails.checked && app.hostUpgradeDetails.upToDate" class="cbx-dot-badge font-mono shrink-0 whitespace-nowrap">
                <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
                <span>已是最新稳定版</span>
              </span>
              <span v-else class="cbx-dot-badge font-mono shrink-0 whitespace-nowrap">
                <span class="cbx-dot" style="background: var(--cbx-text-muted);"></span>
                <span>待核对</span>
              </span>
            </div>

            <div class="min-h-[86px] text-xs sm:text-[13px] font-mono cbx-sub-card p-3.5 flex flex-col justify-center gap-2.5 tabular-nums">
              <template v-if="app.isRouterOS">
                <div class="flex justify-between items-center gap-2 flex-wrap">
                  <span class="cbx-text-sub">当前固件: <strong class="cbx-text-main font-black text-sm tabular-nums">{{ (app.hostUpgradeDetails.installedVersion && !app.hostUpgradeDetails.installedVersion.includes('beta')) ? app.hostUpgradeDetails.installedVersion : ((app.hostInfo.os_name && (app.hostInfo.os_name.toLowerCase().includes('routeros') || app.hostInfo.os_name.toLowerCase().includes('mikrotik'))) ? app.hostInfo.os_name : 'MikroTik RouterOS') }}</strong></span>
                  <span class="cbx-text-muted">升级通道: <span class="cbx-text-main font-bold">{{ app.hostUpgradeDetails.channel || 'stable' }}</span></span>
                </div>
                <div class="flex justify-between items-center gap-2 flex-wrap">
                  <span class="cbx-text-sub">云端最新: <strong class="font-bold text-sm tabular-nums" :style="{ color: app.hostUpgradeDetails.checkFailed ? 'var(--cbx-danger-fg)' : 'var(--cbx-text-main)' }">{{ app.hostUpgradeDetails.checkFailed ? '获取失败' : (app.hostUpgradeDetails.latestVersion || (app.hostUpgradeDetails.upToDate && app.hostUpgradeDetails.installedVersion ? app.hostUpgradeDetails.installedVersion : (app.hostUpgradeDetails.checked && app.hostUpgradeDetails.upToDate ? '已是最新稳定版' : '待连通检测'))) }}</strong></span>
                  <span class="cbx-text-sub font-medium inline-flex items-center gap-1.5 whitespace-nowrap">
                    <span class="cbx-dot" :style="{ background: app.hostUpgradeDetails.checkFailed ? 'var(--cbx-danger-fg)' : (app.hostUpgradeDetails.hasUpdate ? 'var(--cbx-warn-fg)' : (app.hostUpgradeDetails.checked && app.hostUpgradeDetails.upToDate ? 'var(--cbx-ok-fg)' : 'var(--cbx-text-muted)')) }"></span>
                    <span>{{ app.hostUpgradeDetails.checkFailed ? '检查失败' : (app.hostUpgradeDetails.hasUpdate ? '存在新版本' : (app.hostUpgradeDetails.checked && app.hostUpgradeDetails.upToDate ? '最新稳定版' : '待核对')) }}</span>
                  </span>
                </div>
              </template>
              <template v-else>
                <div class="flex justify-between items-center gap-2 flex-wrap">
                  <span class="cbx-text-sub">当前宿主: <strong class="cbx-text-main font-black text-sm">{{ app.hostInfo.os_name || app.hostBadge.name || 'Linux 容器底座' }}</strong></span>
                  <span class="cbx-text-muted">内核: <span class="cbx-text-main font-bold tabular-nums">{{ app.hostInfo.kernel_version || 'Linux' }}</span></span>
                </div>
                <div class="flex justify-between items-center gap-2 flex-wrap">
                  <span class="cbx-text-sub">运行模式: <strong class="cbx-text-main font-bold">容器沙盒化</strong></span>
                  <span class="cbx-text-sub font-medium inline-flex items-center gap-1.5">
                    <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
                    <span>宿主正常</span>
                  </span>
                </div>
              </template>
            </div>

            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <button @click="app.checkHostUpgrade(false)" :disabled="app.checkingHostUpgrade" class="h-11 rounded-xl cbx-btn-ghost font-semibold text-xs sm:text-sm transition active:scale-95 flex items-center justify-center gap-1.5 cursor-pointer">
                <CbxIcon v-if="app.checkingHostUpgrade" name="refresh" :size="15" class="animate-spin" />
                <CbxIcon v-else name="search" :size="15" />
                <span>检查 {{ app.isRouterOS ? 'ROS 固件' : (app.hostBadge.shortName || '宿主') }} 更新</span>
              </button>

              <button @click="app.executeHostUpgrade" :disabled="app.executingHostUpgrade || (app.isRouterOS && (app.hostUpgradeDetails.checkFailed || (app.hostUpgradeDetails.checked && !app.hostUpgradeDetails.hasUpdate)))"
                :class="(app.isRouterOS && (app.hostUpgradeDetails.checkFailed || (app.hostUpgradeDetails.checked && !app.hostUpgradeDetails.hasUpdate))) ? 'cbx-btn-disabled-neutral font-semibold' : (app.hostUpgradeDetails.hasUpdate ? 'cbx-btn-primary font-extrabold cursor-pointer active:scale-95' : 'cbx-btn-ghost font-semibold cursor-pointer active:scale-95')"
                class="h-11 rounded-xl text-xs sm:text-sm transition flex items-center justify-center gap-1.5 disabled:opacity-75">
                <CbxIcon v-if="app.executingHostUpgrade" name="refresh" :size="15" class="animate-spin" />
                <CbxIcon v-else name="rocket" :size="15" />
                <span v-if="app.isRouterOS" class="tabular-nums">
                  {{ app.hostUpgradeDetails.checked && !app.hostUpgradeDetails.hasUpdate ? '固件已是最新版' : (app.hostUpgradeDetails.hasUpdate ? `升级至 ${app.hostUpgradeDetails.latestVersion}` : '升级 RouterOS 并重启') }}
                </span>
                <span v-else>升级宿主系统包</span>
              </button>
            </div>

            <div class="h-[72px] p-3 cbx-status-bar text-xs font-mono leading-relaxed overflow-y-auto custom-scrollbar flex items-center">
              <div v-if="app.hostUpgradeResult" class="w-full break-words whitespace-pre-wrap cbx-status-bar-tag">{{ app.hostUpgradeResult }}</div>
              <div v-else class="cbx-status-bar-muted text-xs flex items-center gap-2.5">
                <span class="cbx-status-bar-tag shrink-0">[HOST]</span>
                <span v-if="app.isIKuai">爱快 iKuai Web-RPC 联通 · 198.18.0.0/15 静态回指与 DHCP DNS 联动就绪</span>
                <span v-else-if="app.isOpenWrt">OpenWrt UBUS/SSH 联通 · 198.18.0.0/15 回指与策略转发就绪</span>
                <span v-else-if="app.isRouterOS">MikroTik RouterOS 原生 API 联通 · 隔离策略路由 (table cubex) 正常放行</span>
                <span v-else>{{ app.hostBadge.name || 'Linux / 容器底座' }} 原生通道联通 · 底层网络与防火墙自愈就绪</span>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- TUN 透明接管协议栈编排 (v10.2.6 新增：双核统一校验切换) -->
      <form @submit.prevent="submitTunStack" class="p-5 sm:p-6 cbx-card transition-all duration-300 space-y-4">
        <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
          <div class="flex items-center gap-3 min-w-0">
            <div class="w-10 h-10 cbx-sub-card flex items-center justify-center shrink-0" style="color: var(--cbx-accent-fg);">
              <CbxIcon name="bolt" :size="20" />
            </div>
            <div class="min-w-0">
              <h4 class="text-sm sm:text-base font-extrabold cbx-text-main tracking-wide flex items-center gap-2 flex-wrap">
                <span>TUN 透明接管协议栈</span>
                <span class="cbx-dot-badge font-mono">
                  <span class="cbx-dot" style="background: var(--cbx-ok-fg);"></span>
                  <span>当前: {{ selectedTunStack }}</span>
                </span>
              </h4>
              <p id="tun-stack-desc" class="text-xs cbx-text-sub mt-0.5 font-medium">
                双核（Mihomo × sing-box）统一生效 · 空值默认 mixed，保存配置后点击「平滑热重载」即时生效
              </p>
            </div>
          </div>
          <button
            type="submit"
            :disabled="app.savingTunStack"
            class="px-4 py-2 rounded-xl cbx-btn-primary text-xs font-bold transition flex items-center justify-center gap-2 shrink-0 cursor-pointer disabled:opacity-50"
          >
            <CbxIcon v-if="app.savingTunStack" name="refresh" :size="14" class="animate-spin" />
            <CbxIcon v-else name="check" :size="14" />
            <span>{{ app.savingTunStack ? '保存配置中...' : '保存协议栈' }}</span>
          </button>
        </div>

        <fieldset aria-describedby="tun-stack-desc" class="grid grid-cols-1 md:grid-cols-3 gap-3">
          <legend class="sr-only">选择 TUN 透明接管协议栈</legend>
          <label
            v-for="opt in tunStackOptions"
            :key="opt.value"
            :for="`tun-stack-${opt.value}`"
            class="p-3.5 rounded-xl border transition-all cursor-pointer flex items-start gap-3 select-none"
            :class="selectedTunStack === opt.value ? 'cbx-badge-info ring-1 ring-sky-400/50' : 'cbx-sub-card hover:border-sky-400/50'"
          >
            <input
              :id="`tun-stack-${opt.value}`"
              v-model="selectedTunStack"
              type="radio"
              name="tun_stack"
              :value="opt.value"
              :aria-describedby="`tun-stack-hint-${opt.value}`"
              class="mt-0.5 accent-sky-500 cursor-pointer"
            />
            <div class="min-w-0 space-y-1">
              <div class="text-xs font-extrabold cbx-text-main flex items-center gap-1.5 flex-wrap">
                <span class="font-mono uppercase">{{ opt.value }}</span>
                <span v-if="opt.badge" class="text-[11px] px-1.5 py-0.2 rounded cbx-badge-ok border font-sans">{{ opt.badge }}</span>
              </div>
              <p :id="`tun-stack-hint-${opt.value}`" class="text-[11px] cbx-text-sub leading-relaxed">
                {{ opt.desc }}
              </p>
            </div>
          </label>
        </fieldset>
      </form>

      <!-- 五段式极简体检摘要（原生 details 默认折叠，按需触发，零主动测速流量） -->
      <details class="cbx-card overflow-hidden group" @toggle="(e) => { if (e.target.open && !app.doctorReport) app.fetchDoctorSummary() }">
        <summary class="px-4 sm:px-5 py-3.5 cursor-pointer select-none flex flex-wrap items-center justify-between gap-2 list-none">
          <div class="flex items-center gap-2.5 min-w-0">
            <CbxIcon name="activity" :size="16" class="shrink-0 cbx-text-sub" />
            <span class="text-sm font-extrabold cbx-text-main tracking-wide">五段式环境体检摘要</span>
            <span v-if="app.doctorReport?.summary_stages?.length"
              class="text-[11px] px-2 py-0.5 rounded-full border font-bold tabular-nums"
              :class="app.doctorReport.summary_stages.every(s => s.passed) ? 'cbx-badge-ok' : 'cbx-badge-warn'">
              {{ app.doctorReport.summary_stages.filter(s => s.passed).length }}/{{ app.doctorReport.summary_stages.length }} 通过
            </span>
            <span v-else class="text-[11px] cbx-text-muted">展开按需检查（不触发测速流量）</span>
          </div>
          <span class="text-[11px] font-semibold cbx-text-muted group-open:hidden whitespace-nowrap">点击展开 ▾</span>
          <span class="text-[11px] font-semibold cbx-text-muted hidden group-open:inline whitespace-nowrap">收起 ▴</span>
        </summary>
        <div class="px-4 sm:px-5 pb-4 pt-2 border-t space-y-3" style="border-color: var(--cbx-border-soft);">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-[11px] cbx-text-muted">顺序核查：主路由网关可达 → 本地 53 端口 → 双核存活 → DNS 零污染 → 出口延迟与缓存吞吐</span>
            <div class="flex items-center gap-2 shrink-0 flex-wrap">
              <button type="button" @click="app.fetchDoctorSummary()" :disabled="app.loadingDoctorSummary"
                class="px-3 py-1.5 rounded-lg cbx-btn-ghost text-xs font-semibold flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap">
                <CbxIcon name="refresh" :size="12" :class="{ 'animate-spin': app.loadingDoctorSummary }" />
                <span>{{ app.loadingDoctorSummary ? '体检中...' : '刷新五段体检' }}</span>
              </button>
              <button type="button" @click="app.copyDoctorCard()" :disabled="app.copyingDoctorCard"
                class="px-3 py-1.5 rounded-lg cbx-btn-ghost text-xs font-semibold flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap">
                <CbxIcon name="clipboard" :size="12" />
                <span>{{ app.copyingDoctorCard ? '生成中...' : '复制脱敏报告' }}</span>
              </button>
              <button type="button" data-testid="download-privacy-bundle-btn" @click="app.downloadPrivacyBundle()" :disabled="app.downloadingPrivacyBundle"
                class="px-3 py-1.5 rounded-lg cbx-btn-primary text-xs font-semibold flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap">
                <CbxIcon name="download" :size="12" />
                <span>{{ app.downloadingPrivacyBundle ? '导出中...' : '导出零隐私诊断包' }}</span>
              </button>
            </div>
          </div>
          <p class="text-[11px] cbx-text-muted leading-relaxed">
            隐私声明：诊断包仅包含版本、运行计数、内存与经二次洗刷的摘要日志，彻底剔除订阅地址、密码、UUID、私钥、Webhook、MAC、设备名与所有 IP（不可用于恢复配置，上限 512 KiB）。
          </p>
          <ol v-if="app.doctorReport?.summary_stages?.length" class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-2">
            <li v-for="st in app.doctorReport.summary_stages" :key="st.id"
              class="p-2.5 rounded-xl border min-w-0 space-y-1"
              style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
              <div class="flex items-center justify-between gap-1.5">
                <span class="text-[11px] font-bold cbx-text-main truncate">{{ st.stage }}. {{ st.title }}</span>
                <span class="text-[11px] px-1.5 py-0.5 rounded-md border font-bold shrink-0 tabular-nums"
                  :class="st.passed ? 'cbx-badge-ok' : 'cbx-badge-warn'">
                  {{ st.passed ? 'OK' : 'WARN' }}
                </span>
              </div>
              <p class="text-[11px] cbx-text-muted leading-relaxed break-words tabular-nums">{{ st.summary }}</p>
            </li>
          </ol>
          <p v-else-if="app.loadingDoctorSummary" class="text-xs cbx-text-muted py-2">正在执行轻量五段式环境体检（短超时，不消耗代理测速流量）...</p>
          <p v-else class="text-xs cbx-text-muted py-2">暂无体检结果，点击「刷新五段体检」即可快速检查。</p>
        </div>
      </details>

      <!-- 引导磁盘占用诊断与白名单安全瘦身卡片 -->
      <section class="p-4 sm:p-5 cbx-card space-y-3" aria-label="引导磁盘占用与安全瘦身">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex items-center gap-3 min-w-0">
            <div class="w-10 h-10 cbx-sub-card flex items-center justify-center shrink-0 cbx-text-sub">
              <CbxIcon name="archive" :size="20" />
            </div>
            <div class="min-w-0">
              <h4 class="text-sm sm:text-base font-extrabold cbx-text-main tracking-wide flex items-center gap-2 flex-wrap">
                <span>引导磁盘空间审计与安全瘦身</span>
                <span v-if="app.storageReport?.low_disk_warning || (app.storageReport?.used_percent >= 85)"
                  class="text-[11px] px-2 py-0.5 rounded-full cbx-badge-danger border font-bold tabular-nums">
                  空间紧张 ({{ Math.round(app.storageReport?.used_percent || 0) }}%)
                </span>
                <span v-else-if="app.storageReport"
                  class="text-[11px] px-2 py-0.5 rounded-full cbx-badge-ok border font-bold tabular-nums">
                  可用 {{ Math.round(app.storageReport?.disk_avail_mb || 0) }} MiB
                </span>
              </h4>
              <p class="text-[11px] cbx-text-sub font-mono tabular-nums mt-0.5">
                仅清理超额旧备份、残余安装包、APK 缓存并原地截断大日志，绝不删除运行数据库与 WAL 事务日志
              </p>
            </div>
          </div>

          <div class="flex items-center gap-2 shrink-0 flex-wrap">
            <button type="button" @click="app.fetchStorageReport()" :disabled="app.storageLoading"
              class="px-3 py-1.5 rounded-lg cbx-btn-ghost text-xs font-semibold flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap">
              <CbxIcon name="refresh" :size="13" :class="{ 'animate-spin': app.storageLoading }" />
              <span>刷新占用</span>
            </button>
            <button type="button" @click="app.cleanSafeStorage()" :disabled="app.cleaningStorage"
              class="px-3.5 py-1.5 rounded-lg text-xs font-bold flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap"
              :class="(app.storageReport?.low_disk_warning || (app.storageReport?.used_percent >= 85)) ? 'cbx-btn-primary' : 'cbx-btn-ghost'">
              <CbxIcon v-if="app.cleaningStorage" name="refresh" :size="13" class="animate-spin" />
              <CbxIcon v-else name="wrench" :size="13" />
              <span>{{ app.cleaningStorage ? '正在安全瘦身...' : '一键安全瘦身' }}</span>
            </button>
          </div>
        </div>

        <div v-if="app.storageReport" class="space-y-2.5">
          <div class="flex items-center justify-between text-xs font-mono tabular-nums">
            <span class="cbx-text-sub">
              磁盘已用 <strong class="cbx-text-main">{{ (app.storageReport.used_percent || 0).toFixed(1) }}%</strong>
              (总量 {{ app.storageReport.disk_total_mb || 0 }} MiB / 剩余 {{ app.storageReport.disk_avail_mb || 0 }} MiB)
            </span>
            <span class="cbx-text-main font-bold">
              安全可回收约 {{ ((app.storageReport.reclaimable_bytes || 0) / (1024 * 1024)).toFixed(2) }} MiB
            </span>
          </div>
          <progress
            class="cbx-disk-progress w-full h-2.5 block"
            max="100"
            :value="Math.min(100, Math.max(0, Number(app.storageReport.used_percent || 0)))"
            :style="{ '--cbx-progress-fill': (app.storageReport.used_percent >= 85 || app.storageReport.low_disk_warning) ? '#ef4444' : 'var(--cubex-primary, #0284c7)' }"
            aria-label="引导磁盘已用空间百分比"
          ></progress>
          <div class="grid grid-cols-2 sm:grid-cols-4 gap-2 text-[11px] font-mono tabular-nums">
            <div class="p-2 rounded-lg cbx-sub-card">
              <div class="cbx-text-muted">日志文件</div>
              <div class="cbx-text-main font-bold mt-0.5">{{ ((app.storageReport.logs_bytes || 0) / (1024 * 1024)).toFixed(2) }} MiB</div>
            </div>
            <div class="p-2 rounded-lg cbx-sub-card">
              <div class="cbx-text-muted">历史配置备份 ({{ app.storageReport.backup_count || 0 }})</div>
              <div class="cbx-text-main font-bold mt-0.5">{{ ((app.storageReport.backup_bytes || 0) / (1024 * 1024)).toFixed(2) }} MiB</div>
            </div>
            <div class="p-2 rounded-lg cbx-sub-card">
              <div class="cbx-text-muted">旧版内核/升级包/APK 缓存</div>
              <div class="cbx-text-main font-bold mt-0.5">{{ (((app.storageReport.stale_core_bytes || 0) + (app.storageReport.upgrade_cache_bytes || 0) + (app.storageReport.apk_cache_bytes || 0)) / (1024 * 1024)).toFixed(2) }} MiB</div>
            </div>
            <div class="p-2 rounded-lg cbx-sub-card">
              <div class="cbx-text-muted">运行数据库 (受保护)</div>
              <div class="cbx-text-main font-bold mt-0.5">{{ ((app.storageReport.protected_db_bytes || 0) / (1024 * 1024)).toFixed(2) }} MiB</div>
            </div>
          </div>
          <div role="status" aria-live="polite" v-if="app.storageLastResult" class="text-xs cbx-badge-ok border rounded-lg px-3 py-2 font-mono tabular-nums">
            {{ app.storageLastResult }}
          </div>
        </div>
      </section>

      <!-- 第二层：日常运维与安全（等高双栏 Bento，零底栏红字重置区） -->
      <div class="grid grid-cols-1 lg:grid-cols-2 gap-5 items-stretch pt-2">
        <!-- 左栏：配置备份与维保 -->
        <div class="p-5 sm:p-6 cbx-card transition-all duration-300 space-y-4 h-full flex flex-col justify-between group">
          <div>
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="flex items-center gap-3 min-w-0">
                <div class="w-10 h-10 cbx-sub-card flex items-center justify-center shrink-0 cbx-text-sub">
                  <CbxIcon name="archive" :size="20" />
                </div>
                <div class="min-w-0">
                  <h4 class="text-sm sm:text-base font-extrabold cbx-text-main tracking-wide">配置备份与跨架构迁移</h4>
                  <span class="text-[11px] font-mono font-medium cbx-text-sub">AES-256-GCM 加密换机 (.cubex-backup.json)</span>
                </div>
              </div>
              <span class="cbx-dot-badge font-mono shrink-0">
                双模恢复
              </span>
            </div>
            <p class="text-xs cbx-text-sub mt-3 leading-relaxed">
              支持全量加密换机（无损保留订阅与节点密钥）与无口令脱敏分享，导入失败自动回滚。
            </p>
          </div>

          <div class="space-y-3 pt-2">
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <button
                type="button"
                data-testid="system-backup-v2-export-btn"
                @click="app.openBackupMigrationModal('export')"
                class="h-11 rounded-xl cbx-btn-primary text-xs sm:text-[13px] font-bold transition flex items-center justify-center gap-2 active:scale-95 cursor-pointer select-none"
              >
                <CbxIcon name="lock" :size="15" />
                <span>加密换机导出 (.json)</span>
              </button>
              <button
                type="button"
                data-testid="system-backup-v2-import-btn"
                @click="app.openBackupMigrationModal('import')"
                class="h-11 rounded-xl cbx-btn-ghost text-xs sm:text-[13px] font-semibold transition flex items-center justify-center gap-2 active:scale-95 cursor-pointer select-none"
              >
                <CbxIcon name="upload" :size="15" />
                <span>导入还原 (.json)</span>
              </button>
              <button @click="app.triggerHotRestart" :disabled="app.isHotRestarting" class="h-11 rounded-xl cbx-btn-ghost text-xs sm:text-[13px] font-semibold transition flex items-center justify-center gap-2 active:scale-95 cursor-pointer disabled:opacity-50 select-none" title="平滑热重载双核代理引擎">
                <CbxIcon v-if="app.isHotRestarting" name="refresh" :size="15" class="animate-spin" />
                <CbxIcon v-else name="bolt" :size="15" />
                <span>{{ app.isHotRestarting ? '热重启中...' : '平滑热重载' }}</span>
              </button>
              <button @click="app.confirmSystemReboot" class="h-11 rounded-xl cbx-badge-danger text-xs sm:text-[13px] font-bold transition flex items-center justify-center gap-2 active:scale-95 cursor-pointer select-none" title="整机系统重启，重启前主动通知主路由逃生">
                <CbxIcon name="power" :size="15" />
                <span>整机重启</span>
              </button>
            </div>
            <details class="text-xs cbx-text-sub pt-1">
              <summary class="cursor-pointer select-none text-[11px] cbx-text-muted hover:cbx-text-main inline-flex items-center gap-1">
                兼容旧版脱敏归档 (.tar.gz)
              </summary>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5 mt-2">
                <button @click="app.exportBackup" :disabled="app.exportingBackup" class="h-9 rounded-lg cbx-btn-ghost text-xs font-semibold transition flex items-center justify-center gap-1.5 cursor-pointer disabled:opacity-50">
                  <CbxIcon v-if="app.exportingBackup" name="refresh" :size="14" class="animate-spin" />
                  <CbxIcon v-else name="download" :size="14" />
                  <span>{{ app.exportingBackup ? '打包中...' : '导出 .tar.gz' }}</span>
                </button>
                <label class="h-9 rounded-lg cbx-btn-ghost text-xs font-semibold transition flex items-center justify-center gap-1.5 cursor-pointer" :class="app.importingBackup ? 'opacity-60 pointer-events-none' : ''">
                  <CbxIcon v-if="app.importingBackup" name="refresh" :size="14" class="animate-spin" />
                  <CbxIcon v-else name="upload" :size="14" />
                  <span>{{ app.importingBackup ? '导入中...' : '恢复 .tar.gz' }}</span>
                  <input type="file" accept=".tar.gz,.tgz,application/gzip,application/x-gzip" @change="app.importBackup" class="hidden" />
                </label>
              </div>
            </details>
          </div>
        </div>

        <!-- 右栏：控制台安全锁与日志审计 -->
        <div class="p-5 sm:p-6 cbx-card transition-all duration-300 space-y-4 h-full flex flex-col justify-between group">
          <div>
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="flex items-center gap-3 min-w-0">
                <div class="w-10 h-10 cbx-sub-card flex items-center justify-center shrink-0 cbx-text-sub">
                  <CbxIcon :name="app.authState.enabled ? 'lock' : 'unlock'" :size="20" />
                </div>
                <div class="min-w-0">
                  <h4 class="text-sm sm:text-base font-extrabold cbx-text-main tracking-wide">控制台安全锁与日志审计</h4>
                  <span class="text-[11px] font-mono font-medium cbx-text-sub">
                    {{ app.authState.enabled ? '已启用访问口令保护' : '当前内网免密直连 · 建议开启口令' }}
                  </span>
                </div>
              </div>
              <span class="cbx-dot-badge font-mono shrink-0">
                <span class="cbx-dot" :style="{ background: app.authState.enabled ? 'var(--cbx-ok-fg)' : 'var(--cbx-warn-fg)' }"></span>
                <span>{{ app.authState.enabled ? '已加密锁定' : '未设口令' }}</span>
              </span>
            </div>

            <div class="mt-3.5 p-3.5 cbx-sub-card text-xs font-mono space-y-2">
              <div class="flex items-center justify-between gap-2">
                <span class="cbx-text-sub">Web 控制台访问口令</span>
                <span class="font-bold inline-flex items-center gap-1.5" :style="{ color: app.authState.enabled ? 'var(--cbx-text-primary)' : 'var(--cbx-warn-fg)' }">
                  {{ app.authState.enabled ? '会话鉴权已激活' : '免密模式' }}
                </span>
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="cbx-text-sub">实时环形日志缓冲区</span>
                <span class="cbx-text-main font-bold tabular-nums">{{ app.displayedLogs?.length || 0 }} 条近期记录</span>
              </div>
            </div>
          </div>

          <div class="space-y-3 pt-2">
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <button @click="app.showAuthManageModal = true"
                :class="!app.authState.enabled ? 'cbx-btn-primary font-bold' : 'cbx-btn-ghost font-semibold'"
                class="h-11 rounded-xl text-xs sm:text-[13px] transition flex items-center justify-center gap-2 active:scale-95 cursor-pointer select-none">
                <CbxIcon name="key" :size="15" />
                <span>{{ app.authState.enabled ? '修改 / 关闭口令' : '设置访问口令' }}</span>
              </button>
              <button v-if="app.authState.enabled" @click="app.lockConsoleNow" class="h-11 rounded-xl cbx-badge-warn text-xs sm:text-[13px] font-bold transition flex items-center justify-center gap-2 active:scale-95 cursor-pointer select-none">
                <CbxIcon name="lock" :size="15" />
                <span>立即锁定控制台</span>
              </button>
              <button v-else @click="app.showLogsModal = true" class="h-11 rounded-xl cbx-btn-ghost text-xs sm:text-[13px] font-semibold transition flex items-center justify-center gap-2 active:scale-95 cursor-pointer select-none">
                <CbxIcon name="terminal" :size="15" />
                <span>实时系统日志终端</span>
              </button>
            </div>
            <button v-if="app.authState.enabled" @click="app.showLogsModal = true"
              class="w-full h-11 rounded-xl cbx-btn-ghost text-xs sm:text-[13px] font-semibold transition flex items-center justify-center gap-2 active:scale-95 cursor-pointer select-none"
              title="调出实时系统日志环形缓冲区终端">
              <CbxIcon name="terminal" :size="15" />
              <span>实时系统日志终端</span>
            </button>
          </div>
        </div>
      </div>

      <!-- 第三层：极简通用 Webhook 告警（纯标准 HTTP POST JSON，零外部 IM 依赖） -->
      <section data-testid="webhook-settings-card" class="p-5 sm:p-6 cbx-card space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex items-center gap-3 min-w-0">
            <div class="w-10 h-10 cbx-sub-card flex items-center justify-center shrink-0 cbx-text-sub">
              <CbxIcon name="bell" :size="20" />
            </div>
            <div class="min-w-0">
              <h4 id="webhook-card-heading" class="text-sm sm:text-base font-extrabold cbx-text-main tracking-wide">通用 Webhook 告警通知</h4>
              <span class="text-[11px] cbx-text-sub">纯标准 HTTP POST JSON · 支持可选 HMAC-SHA256 签名 · 异步非阻塞派发</span>
            </div>
          </div>
          <span class="cbx-dot-badge font-mono shrink-0">
            <span class="cbx-dot" :style="{ background: webhookForm.enabled ? 'var(--cbx-ok-fg)' : 'var(--cbx-text-muted)' }"></span>
            <span>{{ webhookForm.enabled ? '已启用' : '未启用' }}</span>
          </span>
        </div>

        <form aria-labelledby="webhook-card-heading" class="space-y-3.5" @submit.prevent="saveWebhookConfig">
          <div class="flex items-center gap-2.5">
            <input
              id="webhook-enabled"
              v-model="webhookForm.enabled"
              type="checkbox"
              class="w-4 h-4 accent-sky-400 cursor-pointer"
            />
            <label for="webhook-enabled" class="text-xs font-bold cbx-text-main cursor-pointer">
              启用通用 Webhook 事件推送
            </label>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-3 gap-3">
            <div class="md:col-span-2 space-y-1">
              <label for="webhook-url" class="block text-[11px] font-semibold cbx-text-sub">
                目标 URL（仅支持 http:// 或 https://）
              </label>
              <input
                id="webhook-url"
                v-model="webhookForm.url"
                type="url"
                name="webhook_url"
                autocomplete="off"
                autocorrect="off"
                autocapitalize="none"
                spellcheck="false"
                placeholder="https://example.com/hook 或 http://内网接收器:8080/alert"
                aria-describedby="webhook-url-hint"
                :aria-invalid="webhookUrlError ? 'true' : 'false'"
                @blur="validateWebhookUrlField"
                @input="webhookUrlError = ''"
                class="w-full h-10 px-3 rounded-lg border text-xs font-mono cbx-text-main cbx-webhook-input"
              />
              <p id="webhook-url-hint" class="text-[11px]" :style="{ color: webhookUrlError ? 'var(--cbx-danger-fg)' : 'var(--cbx-text-muted)' }">
                {{ webhookUrlError || '允许局域网私有接收地址；自动拦截云元数据 (169.254.0.0/16)、0.0.0.0 与重定向跳转。' }}
              </p>
            </div>

            <div class="space-y-1">
              <label for="webhook-cooldown" class="block text-[11px] font-semibold cbx-text-sub">
                同类事件冷却（分钟）
              </label>
              <input
                id="webhook-cooldown"
                v-model="webhookForm.cooldown_minutes"
                type="text"
                inputmode="numeric"
                pattern="[0-9]*"
                name="webhook_cooldown"
                aria-describedby="webhook-cooldown-hint"
                class="w-full h-10 px-3 rounded-lg border text-xs font-mono tabular-nums cbx-text-main cbx-webhook-input"
              />
              <p id="webhook-cooldown-hint" class="text-[11px] cbx-text-muted">默认 15 分钟防抖（1–1440）</p>
            </div>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-2 gap-3 items-start">
            <div class="space-y-1">
              <label for="webhook-secret" class="block text-[11px] font-semibold cbx-text-sub">
                HMAC-SHA256 签名密钥（可选，留空保持原值）
              </label>
              <input
                id="webhook-secret"
                v-model="webhookForm.secret"
                type="password"
                name="webhook_secret"
                autocomplete="new-password"
                autocorrect="off"
                autocapitalize="none"
                spellcheck="false"
                :placeholder="webhookHasSecret ? '已保存密钥（留空或保持 ****** 不修改）' : '未设置密钥（不附带签名头）'"
                class="w-full h-10 px-3 rounded-lg border text-xs font-mono cbx-text-main cbx-webhook-input"
              />
              <div v-if="webhookHasSecret" class="flex items-center gap-2 pt-0.5">
                <input
                  id="webhook-clear-secret"
                  v-model="webhookForm.clear_secret"
                  type="checkbox"
                  class="w-3.5 h-3.5 accent-sky-400 cursor-pointer"
                />
                <label for="webhook-clear-secret" class="text-[11px] cbx-text-muted cursor-pointer">保存时清空已存签名密钥</label>
              </div>
            </div>

            <fieldset class="space-y-1.5">
              <legend class="text-[11px] font-semibold cbx-text-sub mb-1">订阅告警事件</legend>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-1.5 text-[11px] cbx-text-main">
                <label class="inline-flex items-center gap-2 cursor-pointer">
                  <input v-model="webhookForm.events.sub_update_failed" type="checkbox" class="w-3.5 h-3.5 accent-sky-400" />
                  <span>订阅连续更新失败</span>
                </label>
                <label class="inline-flex items-center gap-2 cursor-pointer">
                  <input v-model="webhookForm.events.region_failover" type="checkbox" class="w-3.5 h-3.5 accent-sky-400" />
                  <span>地区全灭跨区逃生</span>
                </label>
                <label class="inline-flex items-center gap-2 cursor-pointer">
                  <input v-model="webhookForm.events.disk_cleanup" type="checkbox" class="w-3.5 h-3.5 accent-sky-400" />
                  <span>低盘自动瘦身</span>
                </label>
                <label class="inline-flex items-center gap-2 cursor-pointer">
                  <input v-model="webhookForm.events.core_crash_recovered" type="checkbox" class="w-3.5 h-3.5 accent-sky-400" />
                  <span>双核崩溃自愈</span>
                </label>
              </div>
            </fieldset>
          </div>

          <div class="flex flex-wrap items-center gap-2.5 pt-1">
            <button
              type="submit"
              data-testid="webhook-save-btn"
              :disabled="webhookSaving"
              class="h-10 px-4 rounded-xl cbx-btn-primary text-xs font-bold cursor-pointer disabled:opacity-50 inline-flex items-center gap-1.5"
            >
              <span>{{ webhookSaving ? '保存中...' : '保存告警配置' }}</span>
            </button>
            <button
              type="button"
              data-testid="webhook-test-btn"
              :disabled="webhookTesting"
              @click="sendWebhookTest"
              class="h-10 px-4 rounded-xl border cbx-btn-ghost text-xs font-semibold cursor-pointer disabled:opacity-50 inline-flex items-center gap-1.5"
            >
              <span>{{ webhookTesting ? '发送中...' : '发送测试告警' }}</span>
            </button>
            <span
              v-if="webhookNotice"
              role="status"
              aria-live="polite"
              data-testid="webhook-status-msg"
              class="text-xs font-semibold"
              :style="{ color: webhookNoticeOk ? 'var(--cbx-ok-fg)' : 'var(--cbx-danger-fg)' }"
            >{{ webhookNotice }}</span>
          </div>
        </form>

        <details class="pt-1 border-t" style="border-color: var(--cbx-border-soft);">
          <summary class="cursor-pointer select-none text-[11px] font-semibold cbx-text-sub py-1">
            最近本地发送记录（{{ webhookHistory.length }} / 20 条）
          </summary>
          <div v-if="webhookHistory.length === 0" class="text-[11px] cbx-text-muted py-2">
            暂无发送记录。
          </div>
          <div v-else class="overflow-x-auto mt-2 rounded-lg border" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
            <table class="w-full text-left border-collapse text-[11px] font-mono tabular-nums">
              <thead>
                <tr class="border-b cbx-text-muted" style="border-color: var(--cbx-border-soft);">
                  <th class="py-1.5 px-2">时间</th>
                  <th class="py-1.5 px-2">事件</th>
                  <th class="py-1.5 px-2">状态</th>
                  <th class="py-1.5 px-2">耗时</th>
                  <th class="py-1.5 px-2">详情</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(item, idx) in webhookHistory" :key="idx" class="border-b last:border-b-0" style="border-color: var(--cbx-border-soft);">
                  <td class="py-1 px-2 whitespace-nowrap cbx-text-sub">{{ formatWebhookTime(item.timestamp) }}</td>
                  <td class="py-1 px-2 whitespace-nowrap font-sans cbx-text-main">{{ item.title || item.event }}</td>
                  <td class="py-1 px-2 whitespace-nowrap font-bold" :style="{ color: item.success ? 'var(--cbx-ok-fg)' : 'var(--cbx-danger-fg)' }">
                    {{ item.success ? `成功 (${item.http_status})` : (item.http_status ? `失败 (${item.http_status})` : '失败') }}
                  </td>
                  <td class="py-1 px-2 whitespace-nowrap cbx-text-sub">{{ item.duration_ms }}ms</td>
                  <td class="py-1 px-2 font-sans cbx-text-sub truncate max-w-[220px]">{{ item.error || '-' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </details>
      </section>

      <!-- 开源社区与支持（轻量外链，零虚假群号，零打扰） -->
      <section
        data-testid="community-support-card"
        aria-labelledby="community-support-heading"
        class="p-4 sm:p-5 cbx-card flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between"
      >
        <div class="flex items-start sm:items-center gap-3 min-w-0">
          <div class="w-9 h-9 cbx-sub-card flex items-center justify-center shrink-0 cbx-text-sub">
            <CbxIcon name="globe" :size="18" />
          </div>
          <div class="min-w-0 space-y-0.5">
            <h4 id="community-support-heading" class="text-sm font-extrabold cbx-text-main tracking-wide">
              开源社区与支持
            </h4>
            <p class="text-[11px] cbx-text-sub leading-relaxed">
              核心引擎与控制台永久开源免费（Open Core），欢迎反馈问题、查阅变更或参与社区交流。
            </p>
          </div>
        </div>
        <nav aria-label="官方社区入口" class="flex flex-wrap items-center gap-2 shrink-0">
          <a
            href="https://github.com/zyeyefyass/CubeX"
            target="_blank"
            rel="noopener noreferrer"
            class="cbx-community-link inline-flex items-center gap-1.5 min-h-[28px] px-2.5 py-1 rounded-lg border text-xs font-semibold transition-colors"
          >
            <span>GitHub 主页</span>
            <CbxIcon name="external" :size="12" />
          </a>
          <a
            href="https://github.com/zyeyefyass/CubeX/releases/latest"
            target="_blank"
            rel="noopener noreferrer"
            class="cbx-community-link inline-flex items-center gap-1.5 min-h-[28px] px-2.5 py-1 rounded-lg border text-xs font-semibold transition-colors"
          >
            <span>版本更新日志</span>
            <CbxIcon name="external" :size="12" />
          </a>
          <a
            href="https://github.com/zyeyefyass/CubeX/issues"
            target="_blank"
            rel="noopener noreferrer"
            class="cbx-community-link inline-flex items-center gap-1.5 min-h-[28px] px-2.5 py-1 rounded-lg border text-xs font-semibold transition-colors"
          >
            <span>问题反馈 (Issues)</span>
            <CbxIcon name="external" :size="12" />
          </a>
          <a
            href="https://github.com/zyeyefyass/CubeX/discussions"
            target="_blank"
            rel="noopener noreferrer"
            class="cbx-community-link inline-flex items-center gap-1.5 min-h-[28px] px-2.5 py-1 rounded-lg border text-xs font-semibold transition-colors"
          >
            <span>社区讨论 (Discussions)</span>
            <CbxIcon name="external" :size="12" />
          </a>
        </nav>
      </section>
    </div>
  </div>
</template>

<script setup>
import { computed, inject, onMounted, reactive, ref, watch } from 'vue'
import CbxIcon from '../CbxIcon.vue'
import { apiFetch } from '../../utils/apiFetch'

const app = inject('cubexApp')
const webhookForm = reactive({
  enabled: false,
  url: '',
  secret: '',
  clear_secret: false,
  cooldown_minutes: '15',
  events: {
    sub_update_failed: true,
    region_failover: true,
    disk_cleanup: true,
    core_crash_recovered: true,
  },
})
const webhookHasSecret = ref(false)
const webhookHistory = ref([])
const webhookSaving = ref(false)
const webhookTesting = ref(false)
const webhookNotice = ref('')
const webhookNoticeOk = ref(true)
const webhookUrlError = ref('')

function applyWebhookState(data) {
  const cfg = data?.config || {}
  webhookForm.enabled = Boolean(cfg.enabled)
  webhookForm.url = String(cfg.url || '')
  webhookForm.secret = cfg.has_secret ? '******' : ''
  webhookForm.clear_secret = false
  webhookForm.cooldown_minutes = String(cfg.cooldown_minutes || 15)
  webhookHasSecret.value = Boolean(cfg.has_secret)
  webhookForm.events = {
    sub_update_failed: cfg.events?.sub_update_failed !== false,
    region_failover: cfg.events?.region_failover !== false,
    disk_cleanup: cfg.events?.disk_cleanup !== false,
    core_crash_recovered: cfg.events?.core_crash_recovered !== false,
  }
  webhookHistory.value = Array.isArray(data?.history) ? data.history : []
}

async function fetchWebhookConfig() {
  try {
    const res = await apiFetch('/api/v1/system/webhook')
    if (!res.ok) return
    const data = await res.json()
    if (data?.ok) applyWebhookState(data)
  } catch (_) {}
}

function validateWebhookUrlField() {
  const val = webhookForm.url.trim()
  if (!val) {
    webhookUrlError.value = webhookForm.enabled ? '启用推送时必须填写有效的 http:// 或 https:// 地址' : ''
    return !webhookForm.enabled
  }
  if (!/^https?:\/\/\S+$/i.test(val)) {
    webhookUrlError.value = 'URL 必须以 http:// 或 https:// 开头'
    return false
  }
  webhookUrlError.value = ''
  return true
}

async function saveWebhookConfig() {
  if (webhookSaving.value) return
  if (!validateWebhookUrlField()) return
  const cooldown = Number.parseInt(String(webhookForm.cooldown_minutes || '15'), 10)
  if (!Number.isFinite(cooldown) || cooldown < 1 || cooldown > 1440) {
    webhookNoticeOk.value = false
    webhookNotice.value = '冷却时间须为 1–1440 之间的整数'
    return
  }
  webhookSaving.value = true
  webhookNotice.value = ''
  try {
    const res = await apiFetch('/api/v1/system/webhook', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        enabled: webhookForm.enabled,
        url: webhookForm.url.trim(),
        secret: webhookForm.secret,
        clear_secret: webhookForm.clear_secret,
        cooldown_minutes: cooldown,
        events: webhookForm.events,
      }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok || !data?.ok) {
      webhookNoticeOk.value = false
      webhookNotice.value = data?.error || `保存失败 (HTTP ${res.status})`
      return
    }
    applyWebhookState(data)
    webhookNoticeOk.value = true
    webhookNotice.value = '已保存 Webhook 配置'
  } catch (err) {
    webhookNoticeOk.value = false
    webhookNotice.value = `保存异常: ${err?.message || '网络错误'}`
  } finally {
    webhookSaving.value = false
  }
}

async function sendWebhookTest() {
  if (webhookTesting.value) return
  webhookTesting.value = true
  webhookNotice.value = ''
  try {
    const res = await apiFetch('/api/v1/system/webhook/test', { method: 'POST' })
    const data = await res.json().catch(() => ({}))
    if (Array.isArray(data?.history)) webhookHistory.value = data.history
    if (!res.ok || !data?.ok) {
      webhookNoticeOk.value = false
      webhookNotice.value = data?.error || `测试失败 (HTTP ${res.status})`
      return
    }
    const rec = data.record || {}
    webhookNoticeOk.value = true
    webhookNotice.value = `测试成功 (HTTP ${rec.http_status || 200} · ${rec.duration_ms ?? 0}ms)`
  } catch (err) {
    webhookNoticeOk.value = false
    webhookNotice.value = `测试异常: ${err?.message || '网络错误'}`
  } finally {
    webhookTesting.value = false
  }
}

function formatWebhookTime(ts) {
  if (!ts) return '-'
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return ts
  return d.toLocaleTimeString('zh-CN', { hour12: false })
}

onMounted(() => {
  if (app && typeof app.fetchStorageReport === 'function' && !app.storageReport) {
    app.fetchStorageReport()
  }
  fetchWebhookConfig()
})
const refreshingHW = ref(false)
const hostCredsExpanded = ref(false)
const hasSavedHostCredentials = computed(() => Boolean(app?.hostConfig?.host && app?.hostConfig?.password === '******'))
const tunStackOptions = [
  {
    value: 'mixed',
    badge: '默认推荐',
    desc: 'TCP 走系统内核态 + UDP 走 gVisor 用户态，兼顾高吞吐与 NAT/游戏低延迟兼容。'
  },
  {
    value: 'system',
    desc: 'TCP 与 UDP 全走系统内核协议栈，CPU 占用最低、性能最佳，适合大带宽千兆转发。'
  },
  {
    value: 'gvisor',
    desc: '全量用户态网络栈，无惧复杂容器/无特权环境网卡权限限制，兼容性最稳妥。'
  }
]
const selectedTunStack = ref(app?.ir?.network?.tun_stack || 'mixed')
watch(() => app?.ir?.network?.tun_stack, (val) => {
  if (val && ['system', 'gvisor', 'mixed'].includes(val)) {
    selectedTunStack.value = val
  }
}, { immediate: true })

async function submitTunStack() {
  if (app && typeof app.saveTunStackSetting === 'function') {
    await app.saveTunStackSetting(selectedTunStack.value)
  }
}

const systemAdvancedOpen = ref((() => {
  try {
    return localStorage.getItem('cubex_system_advanced_open') === 'true'
  } catch (_) {
    return false
  }
})())
function toggleSystemAdvanced() {
  systemAdvancedOpen.value = !systemAdvancedOpen.value
  try {
    localStorage.setItem('cubex_system_advanced_open', systemAdvancedOpen.value ? 'true' : 'false')
  } catch (_) {}
}

async function refreshHW() {
  if (refreshingHW.value) return
  refreshingHW.value = true
  try {
    if (app && typeof app.fetchRouterHardware === 'function') {
      await app.fetchRouterHardware()
    }
  } catch (err) {
    console.error('Failed to refresh router hardware:', err)
  } finally {
    refreshingHW.value = false
  }
}
</script>

<style scoped>
.cbx-webhook-input {
  background: var(--cbx-surface-sub);
  border-color: var(--cbx-border);
  color: var(--cbx-text-primary);
}
.cbx-webhook-input:focus-visible {
  outline: 2px solid var(--cbx-accent-fg);
  outline-offset: 1px;
}
.cbx-webhook-input:user-invalid,
.cbx-webhook-input[aria-invalid="true"] {
  border-color: var(--cbx-danger-fg);
}
.cbx-community-link {
  background: var(--cbx-surface-card);
  border-color: var(--cbx-border-soft);
  color: var(--cbx-text-sub);
}
.cbx-community-link:hover {
  color: var(--cbx-accent-fg);
  border-color: var(--cbx-accent-fg);
}
.cbx-community-link:focus-visible {
  outline: 2px solid var(--cbx-accent-fg);
  outline-offset: 2px;
}
</style>
