<template>
  <dialog
    ref="dialogRef"
    closedby="any"
    aria-label="CubeX 离线使用说明与 30 秒外网不通自查"
    class="modern-dialog"
    @click="handleBackdropClick"
    @cancel.prevent="closeModal"
  >
    <div
      class="fixed inset-0 bg-black/70 flex items-center justify-center p-3 sm:p-5 overflow-y-auto animate-in fade-in"
      @click.self="closeModal"
    >
      <div
        class="w-full max-w-3xl cbx-modal-shell shadow-2xl flex flex-col max-h-[90vh] overflow-hidden"
        @click.stop
      >
        <!-- Header -->
        <div
          class="px-4 sm:px-6 py-3.5 border-b flex items-center justify-between gap-3 shrink-0"
          style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-sub);"
        >
          <div class="flex items-center gap-2.5 min-w-0">
            <CbxIcon name="book" :size="18" style="color: var(--cbx-accent-fg);" class="shrink-0" />
            <div class="min-w-0">
              <h2 class="text-sm sm:text-base font-bold cbx-text-main truncate">CubeX 使用说明与 30 秒外网不通自查</h2>
              <p class="text-[11px] cbx-text-muted truncate">内置离线速查手册 · 不依赖外网即可打开查看</p>
            </div>
          </div>
          <button
            type="button"
            aria-label="关闭使用说明"
            @click="closeModal"
            class="px-2.5 py-1 rounded-lg border cbx-btn-ghost text-xs font-bold cursor-pointer inline-flex items-center gap-1 shrink-0"
          >
            <span aria-hidden="true">✕</span>
            <span>关闭</span>
          </button>
        </div>

        <!-- Body -->
        <div class="p-4 sm:p-6 overflow-y-auto space-y-4 text-xs leading-relaxed">
          <!-- Positioning Note -->
          <div class="px-3.5 py-2.5 rounded-xl border text-[11px] cbx-text-sub leading-relaxed" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
            <strong class="cbx-text-main">产品定位：</strong>CubeX 是轻量级双核透明旁路网关，<strong>不是 DHCP 服务器，也不是双宽带负载均衡器</strong>；全家默认网关保持主路由不变，国内流量直连不经代理。
          </div>

          <!-- Section 1: Quick Start -->
          <section class="p-4 rounded-xl border space-y-2.5" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
            <div class="text-xs sm:text-sm font-bold cbx-text-main flex items-center gap-2">
              <CbxIcon name="rocket" :size="15" style="color: var(--cbx-accent-fg);" />
              <span>一、新手 3 步快速开箱</span>
            </div>
            <ol class="list-decimal list-inside space-y-1.5 cbx-text-sub">
              <li>
                <strong class="cbx-text-main">导入节点：</strong>
                点击「导入订阅」或前往【应用分流 → 订阅】，粘贴订阅链接或自建单节点后点击「全员测速」，确认在线节点数大于 0。
              </li>
              <li>
                <strong class="cbx-text-main">配置主路由共生回指：</strong>
                点击顶栏 <strong class="cbx-text-main">「部署向导」</strong>：RouterOS / 爱快 iKuai / OpenWrt 可直接填写管理员凭据一键联动（全家默认网关保持主路由不变）；小米等普通硬路由在路由器后台加一条静态路由
                <code class="px-1.5 py-0.5 rounded font-mono text-[11px]" style="background: var(--cbx-surface-card);">198.18.0.0 / 255.254.0.0 → CubeX IP</code>
                并将 LAN 口 DHCP 首选 DNS 改为 CubeX IP（备用 DNS 必须留空）。
              </li>
              <li>
                <strong class="cbx-text-main">按设备切换档位：</strong>
                在「网络中枢」或设备卡片按需切换 <strong class="cbx-text-main">旁路 / 影音 / 直连</strong>，也可在设备下方拉菜单单独锁区。
              </li>
            </ol>
          </section>

          <!-- Section 1.5: Pure Bypass Manual Copy-Paste Routing Card -->
          <section data-testid="manual-bypass-cheatsheet" class="p-4 rounded-xl border space-y-3" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
            <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
              <div class="space-y-0.5 min-w-0">
                <div class="text-xs sm:text-sm font-bold cbx-text-main flex items-center gap-2 flex-wrap">
                  <CbxIcon name="lan" :size="15" style="color: var(--cbx-accent-fg);" />
                  <span>手工旁路抄作业卡（梅林 / 爱快多 IP / LEDE・小米）</span>
                </div>
                <p class="text-[11px] cbx-text-sub">
                  下一跳网关填当前 CubeX 本机 IP：<strong class="font-mono cbx-text-main tabular-nums">{{ manualGatewayIP }}</strong> · TG 9 段内置单一可信列表、随版本维护（不后台联网静默改写主路由表，自动联动点保存/自愈即可同步）
                </p>
              </div>
              <div class="flex items-center gap-2 shrink-0">
                <button
                  type="button"
                  data-testid="copy-manual-routes-btn"
                  aria-label="复制纯旁路静态路由与 Telegram 9 段对照清单"
                  @click="copyManualBypassRoutes"
                  class="min-h-[30px] px-3 py-1 rounded-lg cbx-btn-primary text-xs font-bold cursor-pointer whitespace-nowrap inline-flex items-center gap-1.5"
                >
                  <span>{{ copyState === 'copied' ? '✓ 已复制清单' : (copyState === 'failed' ? '复制失败' : '一键复制路由清单') }}</span>
                </button>
                <span role="status" class="text-[11px] font-semibold cbx-text-sub transition-opacity duration-150" :class="copyState ? 'opacity-100' : 'opacity-0'">
                  {{ copyStatusMsg }}
                </span>
              </div>
            </div>

            <div class="overflow-x-auto rounded-lg border" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);" tabindex="0" role="region" aria-label="纯旁路静态路由与 Telegram IPv4 掩码对照表">
              <table class="w-full text-left border-collapse text-[11px] font-mono tabular-nums">
                <thead>
                  <tr class="border-b cbx-text-muted" style="border-color: var(--cbx-border-soft);">
                    <th class="py-1.5 px-2.5 font-semibold">用途</th>
                    <th class="py-1.5 px-2.5 font-semibold">目标网络 / CIDR</th>
                    <th class="py-1.5 px-2.5 font-semibold">子网掩码</th>
                    <th class="py-1.5 px-2.5 font-semibold">下一跳网关</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="row in manualRouteRows" :key="row.cidr" class="border-b last:border-b-0" style="border-color: var(--cbx-border-soft);">
                    <td class="py-1 px-2.5 font-sans cbx-text-sub whitespace-nowrap">{{ row.label }}</td>
                    <td class="py-1 px-2.5 font-bold cbx-text-main whitespace-nowrap">{{ row.network }} ({{ row.cidr.split('/')[1] }})</td>
                    <td class="py-1 px-2.5 cbx-text-sub whitespace-nowrap">{{ row.mask }}</td>
                    <td class="py-1 px-2.5 cbx-text-main whitespace-nowrap">{{ manualGatewayIP }}</td>
                  </tr>
                </tbody>
              </table>
            </div>

            <div class="grid grid-cols-1 md:grid-cols-2 gap-2 text-[11px] cbx-text-sub leading-relaxed">
              <div class="p-2.5 rounded-lg border" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
                <strong class="cbx-text-main block">飞牛 + AdGuardHome 共存 / 防停机断网</strong>
                错开 <code class="font-mono text-[11px]">:53</code> 监听端口避免冲突；若担心飞牛停机/重启影响家人上网，建议先「单设备试水」（仅将一台测试设备 DNS/网关指到 <code class="font-mono text-[11px] tabular-nums">{{ manualGatewayIP }}</code>，随时可撤）。
              </div>
              <div class="p-2.5 rounded-lg border" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
                <strong class="cbx-text-main block">爱快多 LAN IP 两侧填写方向</strong>
                「旁路由网关」填与 CubeX 同网段的<strong>爱快主 LAN IP</strong>；「爱快静态路由下一跳」填<strong>CubeX 本机 IP（<span class="font-mono tabular-nums">{{ manualGatewayIP }}</span>）</strong>，两侧切勿填反。
              </div>
              <div class="p-2.5 rounded-lg border" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
                <strong class="cbx-text-main block">华硕梅林</strong>
                静态路由「接口」选 LAN，关闭「LAN IPv6 DNS 推送」，仅留 IPv4 DHCP 首选 DNS 指本机，禁用备用 DNS。
              </div>
              <div class="p-2.5 rounded-lg border" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
                <strong class="cbx-text-main block">LEDE / 小米</strong>
                关闭 Turbo ACC / SFE 硬件分载；手机端关闭系统「私人 DNS」。
              </div>
            </div>

            <div class="p-2.5 rounded-lg border space-y-2" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-card);">
              <div class="text-[11px] font-bold cbx-text-main">一键复制排查命令（确认第一跳是否经过 {{ manualGatewayIP }}）</div>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <div class="flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-md border" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-sub);">
                  <code class="text-[11px] font-mono cbx-text-main truncate">tracert -d 149.154.167.50</code>
                  <button
                    type="button"
                    data-testid="copy-diag-win-btn"
                    @click="copyDiagnosticCmd('tracert -d 149.154.167.50', 'Windows 路由追踪命令')"
                    class="px-2 py-1 rounded border cbx-btn-ghost text-[11px] font-semibold cursor-pointer shrink-0"
                  >复制</button>
                </div>
                <div class="flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-md border" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-sub);">
                  <code class="text-[11px] font-mono cbx-text-main truncate">ip route get 149.154.167.50</code>
                  <button
                    type="button"
                    data-testid="copy-diag-linux-btn"
                    @click="copyDiagnosticCmd('ip route get 149.154.167.50', 'Linux 路由查询命令')"
                    class="px-2 py-1 rounded border cbx-btn-ghost text-[11px] font-semibold cursor-pointer shrink-0"
                  >复制</button>
                </div>
              </div>
            </div>
          </section>

          <!-- Section 2: 30s Self-Check -->
          <section class="p-4 rounded-xl border space-y-2.5" style="border-color: var(--cbx-warn-border); background: var(--cbx-warn-bg);">
            <div class="text-xs sm:text-sm font-bold flex items-center gap-2" style="color: var(--cbx-warn-fg);">
              <CbxIcon name="alert" :size="15" />
              <span>二、30 秒外网不通自查清单（高频问题先看这里）</span>
            </div>
            <ul class="list-disc list-inside space-y-2 cbx-text-main">
              <li>
                <strong>【高频主因】检查上级主路由是否残留旧代理插件：</strong>
                若上级主路由曾开启 OpenClash / Nikki / ShellCrash 等透明代理插件，请先将其关闭或将 CubeX 本机 IP 加入直连绕过白名单，避免双重劫持导致全部节点测速归零。
              </li>
              <li>
                <strong>节点显示 0 可用或测速全超时：</strong>
                先点击下方或顶栏的 <strong class="cbx-text-main">「日志」</strong> 查看报错关键字（例如 <code class="font-mono text-[11px]">dialer-proxy</code> / <code class="font-mono text-[11px]">not_found</code> / <code class="font-mono text-[11px]">DNS解析失败</code> / <code class="font-mono text-[11px]">TLS握手异常</code>），核对宿主机系统时间与 DNS 是否指向本机造成自环。
              </li>
              <li>
                <strong>本机体检通过但手机/电脑连不上外网：</strong>
                检查主路由是否遗漏 <code class="font-mono text-[11px]">198.18.0.0/15</code> 静态回指路由，以及 LAN DHCP 是否填写了「备用 DNS」（备用 DNS 抢答会导致域名解析不到 Fake-IP 网段）。
              </li>
              <li>
                <strong>宿主机环境与 TUN 权限验证：</strong>
                前往【宿主共生 → 一键网络与环境体检】核对 <code class="font-mono text-[11px]">/dev/net/tun</code>、<code class="font-mono text-[11px]">ip_forward=1</code> 与 <code class="font-mono text-[11px]">/etc/resolv.conf</code> 防自环状态，异常项支持安全一键代修。
              </li>
              <li>
                <strong>浏览器打不开 <code class="font-mono text-[11px]">http://cubex.local:2026</code>：</strong>
                Chrome / Edge 若开启「使用安全 DNS (DoH)」会绕过局域网 mDNS，请暂时关闭浏览器安全 DNS 或直接使用局域网 IP 访问。
              </li>
            </ul>
          </section>
        </div>

        <!-- Footer -->
        <div
          class="px-4 sm:px-6 py-3 border-t flex items-center justify-between gap-2 flex-wrap shrink-0"
          style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-sub);"
        >
          <div class="flex items-center gap-2 flex-wrap">
            <button
              type="button"
              @click="openLogs"
              class="px-3 py-1.5 rounded-lg cbx-btn-primary text-xs font-semibold cursor-pointer inline-flex items-center gap-1.5"
            >
              <CbxIcon name="logs" :size="13" />
              <span>打开实时系统日志</span>
            </button>
            <button
              type="button"
              @click="goSystemDoctor"
              class="px-3 py-1.5 rounded-lg border cbx-btn-ghost text-xs font-medium cursor-pointer"
            >
              前往环境体检
            </button>
            <a
              href="/deploy"
              class="px-3 py-1.5 rounded-lg border cbx-btn-ghost text-xs font-medium"
            >
              打开部署向导 ↗
            </a>
          </div>
        </div>
      </div>
    </div>
  </dialog>
</template>

<script setup>
import { computed, inject, onMounted, onUnmounted, ref } from 'vue'
import CbxIcon from '../CbxIcon.vue'
import { copyTextToClipboard } from '../../utils/clipboard.js'

const app = inject('cubexApp', null)
const dialogRef = ref(null)
const copyState = ref('')
const copyStatusMsg = ref('')
let copyResetTimer = null

const manualRouteRows = [
  { label: 'Fake-IP 主分流', cidr: '198.18.0.0/15', network: '198.18.0.0', mask: '255.254.0.0' },
  { label: 'TG 官方 DC #1', cidr: '91.105.192.0/23', network: '91.105.192.0', mask: '255.255.254.0' },
  { label: 'TG 官方 DC #2', cidr: '91.108.4.0/22', network: '91.108.4.0', mask: '255.255.252.0' },
  { label: 'TG 官方 DC #3', cidr: '91.108.8.0/22', network: '91.108.8.0', mask: '255.255.252.0' },
  { label: 'TG 官方 DC #4', cidr: '91.108.12.0/22', network: '91.108.12.0', mask: '255.255.252.0' },
  { label: 'TG 官方 DC #5', cidr: '91.108.16.0/22', network: '91.108.16.0', mask: '255.255.252.0' },
  { label: 'TG 官方 DC #6', cidr: '91.108.20.0/22', network: '91.108.20.0', mask: '255.255.252.0' },
  { label: 'TG 官方 DC #7', cidr: '91.108.56.0/22', network: '91.108.56.0', mask: '255.255.252.0' },
  { label: 'TG 官方 DC #8', cidr: '149.154.160.0/20', network: '149.154.160.0', mask: '255.255.240.0' },
  { label: 'TG 官方 DC #9', cidr: '185.76.151.0/24', network: '185.76.151.0', mask: '255.255.255.0' },
]

const manualGatewayIP = computed(() => {
  const fromHost = String(app?.hostInfo?.local_ip || app?.systemStatus?.host_ip || '').trim()
  if (fromHost && fromHost !== '-' && !fromHost.includes('<')) return fromHost
  if (typeof window !== 'undefined' && window.location?.hostname) return window.location.hostname
  return '<CubeX 本机 IP>'
})

async function copyManualBypassRoutes() {
  const gw = manualGatewayIP.value
  const lines = [
    `CubeX 纯旁路手动静态路由清单（下一跳网关: ${gw}）`,
    `DHCP 首选 DNS: ${gw}（备用 DNS 必须留空）`,
    '',
    ...manualRouteRows.map(r => `${r.label} | 网络: ${r.network} | 掩码: ${r.mask} (${r.cidr}) | 网关: ${gw}`),
    '',
    '避坑提示: 华硕梅林关 IPv6 DNS；爱快多 LAN 选同网段；LEDE 关 Turbo ACC/SFE，手机关私人 DNS。',
  ]
  const ok = await copyTextToClipboard(lines.join('\n'))
  if (copyResetTimer) clearTimeout(copyResetTimer)
  copyState.value = ok ? 'copied' : 'failed'
  copyStatusMsg.value = ok ? '已复制到剪贴板' : '复制受限，请手动选中表格'
  if (ok && app?.showToast) app.showToast('✅ 纯旁路静态路由与 Telegram 9 段清单已复制')
  copyResetTimer = setTimeout(() => {
    copyState.value = ''
    copyStatusMsg.value = ''
  }, 2200)
}

async function copyDiagnosticCmd(cmd, label) {
  const ok = await copyTextToClipboard(cmd)
  if (copyResetTimer) clearTimeout(copyResetTimer)
  copyState.value = ok ? 'copied' : 'failed'
  copyStatusMsg.value = ok ? `已复制 ${label}` : '复制受限，请手动选中命令'
  if (ok && app?.showToast) app.showToast(`✅ 已复制：${cmd}`)
  copyResetTimer = setTimeout(() => {
    copyState.value = ''
    copyStatusMsg.value = ''
  }, 2200)
}

function closeModal() {
  if (dialogRef.value?.open) {
    dialogRef.value.close()
  }
  if (app) {
    app.showGuideModal = false
  }
}

function handleBackdropClick(e) {
  if (e.target === dialogRef.value) {
    closeModal()
  }
}

function openLogs() {
  closeModal()
  if (app) {
    app.showLogsModal = true
  }
}

function goSystemDoctor() {
  closeModal()
  if (app) {
    app.activeMasterTab = 'system'
  }
}

onMounted(() => {
  if (dialogRef.value && !dialogRef.value.open) {
    dialogRef.value.showModal()
  }
})

onUnmounted(() => {
  if (copyResetTimer) clearTimeout(copyResetTimer)
})
</script>
