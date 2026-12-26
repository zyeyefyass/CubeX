<template>
  <dialog
    ref="dialogRef"
    closedby="any"
    aria-label="连接与域名排障反查"
    class="modern-dialog w-[95vw] sm:w-[92vw] max-w-3xl p-0 bg-transparent border-0"
    @click="handleBackdropClick"
    @cancel.prevent="close"
  >
    <div class="cbx-modal-shell p-4 sm:p-6 max-h-[88dvh] flex flex-col gap-4">
      <!-- Header -->
      <div class="flex items-start justify-between gap-3 border-b pb-3" style="border-color: var(--cbx-border-sub);">
        <div class="flex items-center gap-3 min-w-0">
          <span class="p-2 rounded-xl cbx-badge-info border inline-flex items-center justify-center shrink-0">
            <CbxIcon name="radar" :size="18" />
          </span>
          <div class="min-w-0">
            <h3 class="text-base sm:text-lg font-bold cbx-text-main truncate">连接与域名排障反查</h3>
            <p class="text-xs cbx-text-muted mt-0.5 truncate">
              核对解析 IP、规则归因与实时出口，支持一键纠偏并热重载
            </p>
          </div>
        </div>
        <button
          type="button"
          @click="close"
          aria-label="关闭排障反查弹窗"
          class="cbx-btn-ghost min-w-[36px] min-h-[36px] px-2.5 py-1.5 rounded-xl text-sm font-bold cursor-pointer shrink-0 flex items-center justify-center"
        >
          ✕
        </button>
      </div>

      <!-- Tabs -->
      <div class="flex items-center gap-2 border-b pb-2" style="border-color: var(--cbx-border-soft);">
        <button
          type="button"
          data-testid="trace-tab-lookup"
          @click="activeTab = 'lookup'"
          :class="activeTab === 'lookup' ? 'cbx-btn-primary font-bold' : 'cbx-btn-ghost font-semibold'"
          class="px-3.5 py-1.5 rounded-lg text-xs cursor-pointer transition whitespace-nowrap"
        >
          域名一秒反查
        </button>
        <button
          type="button"
          data-testid="trace-tab-connections"
          @click="activeTab = 'connections'"
          :class="activeTab === 'connections' ? 'cbx-btn-primary font-bold' : 'cbx-btn-ghost font-semibold'"
          class="px-3.5 py-1.5 rounded-lg text-xs cursor-pointer transition whitespace-nowrap inline-flex items-center gap-1.5"
        >
          <span>实时活跃连接</span>
          <span class="text-[11px] font-mono tabular-nums opacity-85">{{ connList.length }}</span>
        </button>
      </div>

      <!-- Tab 1: Domain Lookup -->
      <div v-if="activeTab === 'lookup'" class="space-y-3 overflow-y-auto pr-1 flex-1 min-h-0">
        <div class="flex flex-col sm:flex-row gap-2">
          <input
            v-model="targetInput"
            @keyup.enter="runTrace"
            type="text"
            placeholder="输入域名、网址或 IP，例如 api.github.com 或 home.duckdns.org"
            class="flex-1 h-10 px-3.5 rounded-xl text-xs font-mono border focus:outline-none"
            style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);"
          />
          <button
            type="button"
            data-testid="trace-run-btn"
            @click="runTrace"
            :disabled="traceLoading || !targetInput.trim()"
            class="h-10 px-4 rounded-xl cbx-btn-primary text-xs font-bold cursor-pointer disabled:opacity-45 shrink-0 inline-flex items-center justify-center gap-1.5 whitespace-nowrap"
          >
            <CbxIcon :name="traceLoading ? 'refresh' : 'radar'" :size="14" :class="traceLoading ? 'animate-spin' : ''" />
            <span>{{ traceLoading ? '反查中...' : '开始反查' }}</span>
          </button>
        </div>

        <div v-if="traceError" class="p-3 rounded-xl cbx-badge-danger border text-xs leading-relaxed">
          {{ traceError }}
        </div>

        <div v-if="traceResult" class="space-y-3" data-testid="trace-result-panel">
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5 text-xs">
            <div class="p-3 rounded-xl border space-y-1 min-w-0" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
              <div class="text-[11px] cbx-text-muted">DNS 解析模式</div>
              <div class="font-bold cbx-text-main break-words">
                {{ traceResult.dns_mode === 'real-ip' ? '真实 IP 直连' : (traceResult.dns_mode === 'direct-ip' ? '直连 IP 输入' : 'Fake-IP 虚拟地址') }}
              </div>
              <div class="text-[11px] cbx-text-sub leading-snug">{{ traceResult.fakeip_reason }}</div>
              <div v-if="traceResult.no_aaaa_active" class="inline-block px-1.5 py-0.5 rounded cbx-badge-warn border text-[11px] font-semibold">
                已屏蔽 IPv6 (禁 AAAA)
              </div>
            </div>

            <div class="p-3 rounded-xl border space-y-1 min-w-0" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
              <div class="text-[11px] cbx-text-muted">命中来源与规则</div>
              <div class="font-bold cbx-text-main break-words">{{ sourceLabel(traceResult.match_source) }}</div>
              <div class="text-[11px] font-mono cbx-text-sub break-all">{{ traceResult.matched_rule || '交由内核内置 .mrs/.srs 动态匹配' }}</div>
            </div>

            <div class="p-3 rounded-xl border space-y-1 min-w-0" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
              <div class="text-[11px] cbx-text-muted">预计出口策略</div>
              <div class="font-bold cbx-text-main break-words">{{ traceResult.outbound }}</div>
              <div v-if="traceResult.resolved_ips?.length" class="text-[11px] font-mono cbx-text-sub break-all tabular-nums">
                解析: {{ traceResult.resolved_ips.join(', ') }}
              </div>
            </div>
          </div>

          <div class="p-3 rounded-xl border text-xs cbx-text-sub leading-relaxed space-y-1" style="border-color: var(--cbx-border-soft);">
            <div>{{ traceResult.explanation }}</div>
            <div v-if="traceResult.adblock_whitelisted" class="text-[11px] font-semibold" style="color: var(--cbx-ok-fg);">
              该域名已位于广告过滤白名单中。
            </div>
          </div>

          <div v-if="traceResult.live_match" class="p-3 rounded-xl cbx-badge-info border text-xs space-y-1">
            <div class="font-bold">当前实时连接命中（内核实测）</div>
            <div class="font-mono text-[11px] break-all tabular-nums">
              {{ traceResult.live_match.host || traceResult.live_match.dst_ip }}:{{ traceResult.live_match.dst_port }}
              → 规则: {{ traceResult.live_match.rule }} {{ traceResult.live_match.rule_payload }}
              → 出口: {{ (traceResult.live_match.chains || []).join(' → ') || traceResult.live_match.outbound }}
            </div>
          </div>

          <!-- One-click fixes -->
          <div class="pt-2 border-t flex flex-wrap items-center gap-2" style="border-color: var(--cbx-border-soft);">
            <span class="text-[11px] cbx-text-muted mr-1">一键纠偏：</span>
            <button
              type="button"
              @click="applyQuickOverride('DIRECT')"
              :disabled="fixBusy"
              class="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-700 text-white text-xs font-bold cursor-pointer disabled:opacity-50"
            >
              设为直连
            </button>
            <button
              type="button"
              @click="applyQuickOverride('PROXIES')"
              :disabled="fixBusy"
              class="px-3 py-1.5 rounded-lg cbx-btn-primary text-xs font-bold cursor-pointer disabled:opacity-50"
            >
              设为走代理
            </button>
            <button
              type="button"
              @click="addAdblockWhitelist"
              :disabled="fixBusy || traceResult.is_ip"
              class="px-3 py-1.5 rounded-lg cbx-btn-ghost border text-xs font-semibold cursor-pointer disabled:opacity-45"
            >
              移出广告拦截
            </button>
          </div>
        </div>

        <div v-else-if="!traceLoading && !traceError" class="py-8 text-center text-xs cbx-text-muted">
          输入域名后点击「开始反查」，或切换到「实时活跃连接」点击任意记录一键填入。
        </div>
      </div>

      <!-- Tab 2: Live Connections -->
      <div v-else class="flex flex-col gap-3 flex-1 min-h-0">
        <div class="flex flex-col sm:flex-row sm:items-center gap-2">
          <input
            v-model="connFilter"
            type="text"
            placeholder="筛选域名、IP、规则或出口..."
            class="flex-1 h-9 px-3 rounded-xl text-xs font-mono border focus:outline-none"
            style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);"
          />
          <div class="flex items-center gap-2 shrink-0">
            <span class="text-[11px] cbx-text-muted tabular-nums">每 3 秒自动刷新 · 最多 100 条</span>
            <button
              type="button"
              @click="fetchConnections"
              :disabled="connLoading"
              class="h-9 px-3 rounded-xl cbx-btn-ghost border text-xs font-semibold cursor-pointer disabled:opacity-50 whitespace-nowrap"
            >
              刷新
            </button>
          </div>
        </div>

        <div v-if="connError" class="p-3 rounded-xl cbx-badge-danger border text-xs">{{ connError }}</div>

        <div class="overflow-y-auto flex-1 min-h-0 space-y-1.5 pr-1">
          <button
            v-for="c in connList"
            :key="c.id"
            type="button"
            @click="inspectConn(c)"
            class="trace-conn-row w-full text-left p-2.5 rounded-xl border hover:opacity-95 transition cursor-pointer flex flex-col sm:flex-row sm:items-center justify-between gap-1.5"
            style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-sub);"
          >
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-1.5 flex-wrap">
                <span class="text-xs font-mono font-bold cbx-text-main break-all">{{ c.host || c.dst_ip }}</span>
                <span class="text-[11px] font-mono cbx-text-muted tabular-nums">:{{ c.dst_port }}</span>
                <span v-if="c.is_fakeip" class="text-[11px] px-1.5 py-0.5 rounded cbx-badge-info border font-mono">Fake-IP</span>
              </div>
              <div class="text-[11px] font-mono cbx-text-sub truncate tabular-nums mt-0.5">
                来源 {{ c.src_ip }} · {{ c.rule || '--' }} {{ c.rule_payload || '' }}
              </div>
            </div>
            <div class="text-[11px] font-mono cbx-text-main sm:text-right shrink-0 tabular-nums">
              <div class="font-bold truncate max-w-[180px]">{{ c.outbound || '--' }}</div>
              <div class="cbx-text-muted">↑{{ formatBytes(c.upload) }} ↓{{ formatBytes(c.download) }}</div>
            </div>
          </button>

          <div v-if="!connLoading && !connError && connList.length === 0" class="py-8 text-center text-xs cbx-text-muted">
            当前暂无匹配的活跃连接。
          </div>
        </div>
      </div>
    </div>
  </dialog>
</template>

<script setup>
import { inject, ref, watch, onMounted, onUnmounted, nextTick } from 'vue'
import CbxIcon from '../CbxIcon.vue'
import { apiFetch } from '../../utils/apiFetch'
import { formatBytes } from '../../utils/format.js'

const app = inject('cubexApp')
const dialogRef = ref(null)
const activeTab = ref('lookup')
const targetInput = ref('')
const traceLoading = ref(false)
const traceError = ref('')
const traceResult = ref(null)
const fixBusy = ref(false)

const connFilter = ref('')
const connLoading = ref(false)
const connError = ref('')
const connList = ref([])
let pollTimer = null
let filterDebounce = null

function sourceLabel(src) {
  const m = {
    user_override: '用户强制覆写',
    custom_rule: '自定义规则',
    builtin_ddns: '内置 DDNS 直连',
    mode_direct: '临时直通/直连模式',
    mode_global: '全局出站模式',
    core_ruleset: '内核内置规则集',
  }
  return m[src] || src || '未知'
}

function close() {
  stopPolling()
  if (app?.closeRuleTraceModal) {
    app.closeRuleTraceModal()
  }
}

function handleBackdropClick(e) {
  const el = dialogRef.value
  if (!el || e.target !== el) return
  if ('closedBy' in HTMLDialogElement.prototype) {
    return
  }
  const rect = el.getBoundingClientRect()
  const inside = rect.top <= e.clientY && e.clientY <= rect.top + rect.height &&
    rect.left <= e.clientX && e.clientX <= rect.left + rect.width
  if (!inside) {
    close()
  }
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function startPollingIfActive() {
  stopPolling()
  if (!app?.ruleTraceModal?.visible || activeTab.value !== 'connections') return
  if (typeof document !== 'undefined' && document.hidden) return
  fetchConnections()
  pollTimer = setInterval(() => {
    if (!app?.ruleTraceModal?.visible || activeTab.value !== 'connections' || document.hidden) {
      stopPolling()
      return
    }
    fetchConnections()
  }, 3000)
}

function handleVisibilityChange() {
  if (document.hidden) {
    stopPolling()
  } else {
    startPollingIfActive()
  }
}

async function fetchConnections() {
  connLoading.value = true
  connError.value = ''
  try {
    const q = encodeURIComponent(connFilter.value.trim())
    const res = await apiFetch(`/api/v1/engine/connections?limit=100${q ? `&q=${q}` : ''}`, { timeoutMs: 4000 })
    const data = await res.json()
    if (!data?.ok) {
      connError.value = data?.error || '读取实时活跃连接失败'
      connList.value = []
    } else {
      connList.value = Array.isArray(data.connections) ? data.connections : []
    }
  } catch (e) {
    connError.value = e?.message || '网络请求异常'
    connList.value = []
  } finally {
    connLoading.value = false
  }
}

async function runTrace() {
  const t = targetInput.value.trim()
  if (!t) return
  traceLoading.value = true
  traceError.value = ''
  try {
    const res = await apiFetch('/api/v1/rules/trace', {
      method: 'POST',
      json: { target: t },
      timeoutMs: 6000,
    })
    const data = await res.json()
    if (!res.ok || !data?.ok) {
      traceResult.value = null
      traceError.value = data?.error || '反查失败，请检查输入格式'
    } else {
      traceResult.value = data
    }
  } catch (e) {
    traceResult.value = null
    traceError.value = e?.message || '反查请求异常'
  } finally {
    traceLoading.value = false
  }
}

async function applyQuickOverride(outbound) {
  const t = traceResult.value?.target
  if (!t) return
  fixBusy.value = true
  try {
    const res = await apiFetch('/api/v1/rules/override-target', {
      method: 'POST',
      json: { target: t, outbound },
    })
    const data = await res.json()
    if (!res.ok || !data?.ok) {
      app?.showToast?.('❌ 纠偏失败: ' + (data?.error || '未知错误'), true)
      return
    }
    app?.showToast?.(`已将 ${t} 设为${outbound === 'DIRECT' ? '直连' : '走代理'}并触发软重载`)
    await runTrace()
  } catch (e) {
    app?.showToast?.('❌ 纠偏异常: ' + (e?.message || '网络错误'), true)
  } finally {
    fixBusy.value = false
  }
}

async function addAdblockWhitelist() {
  const t = traceResult.value?.target
  if (!t) return
  fixBusy.value = true
  try {
    const res = await apiFetch('/api/v1/adblock/whitelist/add', {
      method: 'POST',
      json: { domain: t },
    })
    const data = await res.json()
    if (!res.ok || !data?.ok) {
      app?.showToast?.('❌ 加入白名单失败: ' + (data?.error || '未知错误'), true)
      return
    }
    app?.showToast?.(`已将 ${t} 移出广告拦截并加入放行白名单`)
    await runTrace()
  } catch (e) {
    app?.showToast?.('❌ 操作异常: ' + (e?.message || '网络错误'), true)
  } finally {
    fixBusy.value = false
  }
}

function inspectConn(c) {
  targetInput.value = c.host || c.dst_ip || ''
  activeTab.value = 'lookup'
  if (targetInput.value) {
    runTrace()
  }
}

watch(activeTab, () => {
  startPollingIfActive()
})

watch(connFilter, () => {
  if (filterDebounce) clearTimeout(filterDebounce)
  filterDebounce = setTimeout(() => {
    if (activeTab.value === 'connections' && app?.ruleTraceModal?.visible) {
      fetchConnections()
    }
  }, 250)
})

watch(
  () => app?.ruleTraceModal?.visible,
  async (visible) => {
    await nextTick()
    const el = dialogRef.value
    if (!el) return
    if (visible) {
      if (app?.ruleTraceModal?.initialTarget) {
        targetInput.value = app.ruleTraceModal.initialTarget
        activeTab.value = 'lookup'
        runTrace()
      }
      if (!el.open) el.showModal()
      startPollingIfActive()
    } else {
      stopPolling()
      if (el.open) el.close()
    }
  },
  { immediate: true }
)

onMounted(() => {
  document.addEventListener('visibilitychange', handleVisibilityChange)
  if (app?.ruleTraceModal?.visible && dialogRef.value && !dialogRef.value.open) {
    dialogRef.value.showModal()
    startPollingIfActive()
  }
})

onUnmounted(() => {
  stopPolling()
  if (filterDebounce) clearTimeout(filterDebounce)
  document.removeEventListener('visibilitychange', handleVisibilityChange)
})
</script>

<style scoped>
.trace-conn-row {
  content-visibility: auto;
  contain: layout style paint;
  contain-intrinsic-size: auto none auto 48px;
}
</style>
