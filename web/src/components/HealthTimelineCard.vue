<template>
  <section class="cbx-card p-5 space-y-3.5" data-testid="health-timeline-card">
    <!-- Header -->
    <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 border-b pb-3" style="border-color: var(--cbx-border-soft);">
      <div class="space-y-1 min-w-0">
        <div class="flex items-center gap-2 flex-wrap">
          <h3 class="text-sm sm:text-base font-semibold cbx-text-main tracking-wide flex items-center gap-2">
            <CbxIcon name="telemetry" :size="17" style="color: var(--cbx-accent-fg);" class="shrink-0" />
            <span>24 小时网络健康时间轴</span>
          </h3>
          <span class="cbx-dot-badge text-[11px] tabular-nums">
            <span class="cbx-dot" :style="{ background: hasCrit ? '#ef4444' : (hasAlert ? 'var(--cbx-warn-fg, #f59e0b)' : 'var(--cbx-ok-fg)') }" aria-hidden="true"></span>
            <span>{{ timeline.total_24h || 0 }} 条记录</span>
          </span>
          <span v-if="viewMode === 'expert'" class="text-[11px] font-mono tabular-nums cbx-text-muted">
            纯内存环形上限 {{ timeline.capacity || 256 }} 条 · 零闪存磨损
          </span>
        </div>
        <p class="text-xs cbx-text-sub leading-relaxed">
          {{ timeline.headline || '过去 24 小时网络运行平稳，未检测到异常抖动或切线' }}
        </p>
      </div>

      <div class="flex items-center gap-2 shrink-0">
        <button
          type="button"
          @click="fetchTimeline(false)"
          :disabled="loading"
          title="刷新最近 24 小时事件"
          class="px-2.5 py-1.5 rounded-lg border text-xs cbx-btn-ghost inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap"
        >
          <CbxIcon name="refresh" :size="13" :class="{ 'animate-spin': loading }" />
          <span>刷新</span>
        </button>
        <button
          type="button"
          @click="openModal"
          data-testid="open-timeline-modal-btn"
          class="px-3 py-1.5 rounded-lg text-xs font-semibold cbx-btn-primary inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap"
        >
          <span>查看 24h 全部</span>
        </button>
      </div>
    </div>

    <!-- Expert Mode Category Filter Pills -->
    <div v-if="viewMode === 'expert'" class="flex items-center gap-1.5 flex-wrap">
      <button
        v-for="cat in categoryTabs"
        :key="cat.id"
        type="button"
        @click="selectCategory(cat.id)"
        class="px-2.5 py-1 rounded-md border text-xs transition-colors cursor-pointer whitespace-nowrap tabular-nums"
        :class="activeCategory === cat.id ? 'cbx-badge-info font-semibold' : 'cbx-btn-ghost'"
      >
        <span>{{ cat.label }}</span>
        <span v-if="cat.id !== 'all'" class="ml-1 opacity-75">{{ (timeline.counts && timeline.counts[cat.id]) || 0 }}</span>
      </button>
    </div>

    <!-- Compact Preview Event List (3-5 items in simple mode, up to 6 in expert mode) -->
    <div v-if="previewEvents.length > 0" class="space-y-2">
      <div
        v-for="ev in previewEvents"
        :key="ev.seq"
        class="timeline-row px-3.5 py-2.5 rounded-xl border flex items-start justify-between gap-3"
        style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);"
      >
        <div class="flex items-start gap-2.5 min-w-0">
          <span
            class="mt-1.5 w-2 h-2 rounded-full shrink-0"
            :style="{ background: levelDotColor(ev.level) }"
            aria-hidden="true"
          ></span>
          <div class="min-w-0 space-y-0.5">
            <div class="flex items-center gap-2 flex-wrap">
              <span class="text-[11px] font-semibold px-1.5 py-0.5 rounded border" style="border-color: var(--cbx-border-soft); color: var(--cbx-accent-fg);">
                {{ groupLabel(ev.group) }}
              </span>
              <span v-if="ev.repeat_count > 1" class="text-[11px] font-mono tabular-nums cbx-text-muted">
                ×{{ ev.repeat_count }}
              </span>
              <span v-if="viewMode === 'expert' && ev.cost_ms > 0" class="text-[11px] font-mono tabular-nums cbx-text-muted">
                {{ ev.cost_ms }}ms
              </span>
            </div>
            <p class="text-xs cbx-text-main leading-relaxed break-words">{{ ev.summary }}</p>
          </div>
        </div>
        <span class="text-[11px] font-mono tabular-nums cbx-text-muted shrink-0 pt-0.5">
          {{ formatLocalTime(ev.ts_ms) }}
        </span>
      </div>
    </div>

    <!-- Quiet Empty State -->
    <div
      v-else
      class="px-4 py-3 rounded-xl border text-xs cbx-text-sub flex items-center justify-between gap-2"
      style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-sub);"
    >
      <span>过去 24 小时未发生切线、重拨或异常波动，系统正在静默守护家庭网络。</span>
      <span class="text-[11px] font-mono tabular-nums cbx-text-muted shrink-0">0 异常</span>
    </div>

    <!-- Native Top-Layer <dialog> for Full 24h Timeline (Three-Close Contract: ✕ + Esc + Backdrop) -->
    <dialog
      ref="dialogRef"
      class="cbx-timeline-dialog p-0 rounded-2xl border shadow-2xl max-w-2xl w-[92vw] max-h-[82vh] overflow-hidden backdrop:bg-slate-950/65 backdrop:backdrop-blur-sm"
      style="background: var(--cbx-surface-card, #00223e); border-color: var(--cbx-border-strong, rgba(56,189,248,0.28)); color: var(--cbx-text-main, #e2e8f0);"
      @cancel.prevent="closeModal"
      @click.self="closeModal"
    >
      <div class="flex flex-col max-h-[82vh]" @click.stop>
        <div class="px-5 py-4 border-b flex items-center justify-between gap-3" style="border-color: var(--cbx-border-soft);">
          <div class="min-w-0">
            <h4 class="text-sm sm:text-base font-semibold cbx-text-main">24 小时网络健康黑匣子</h4>
            <p class="text-xs cbx-text-sub mt-0.5">{{ timeline.headline }}</p>
          </div>
          <button
            type="button"
            aria-label="关闭 24 小时网络健康时间轴"
            @click="closeModal"
            class="w-8 h-8 rounded-lg border cbx-btn-ghost flex items-center justify-center text-sm cursor-pointer shrink-0"
          >
            ✕
          </button>
        </div>

        <div class="px-5 py-3 border-b flex items-center gap-1.5 flex-wrap" style="border-color: var(--cbx-border-soft);">
          <button
            v-for="cat in categoryTabs"
            :key="cat.id"
            type="button"
            @click="selectCategory(cat.id)"
            class="px-2.5 py-1 rounded-md border text-xs transition-colors cursor-pointer whitespace-nowrap tabular-nums"
            :class="activeCategory === cat.id ? 'cbx-badge-info font-semibold' : 'cbx-btn-ghost'"
          >
            <span>{{ cat.label }}</span>
            <span v-if="cat.id !== 'all'" class="ml-1 opacity-75">{{ (timeline.counts && timeline.counts[cat.id]) || 0 }}</span>
          </button>
        </div>

        <div class="p-5 overflow-y-auto space-y-2.5 flex-1 custom-scrollbar">
          <div
            v-for="ev in modalEvents"
            :key="ev.seq"
            class="timeline-row px-3.5 py-2.5 rounded-xl border flex items-start justify-between gap-3"
            style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);"
          >
            <div class="flex items-start gap-2.5 min-w-0">
              <span
                class="mt-1.5 w-2 h-2 rounded-full shrink-0"
                :style="{ background: levelDotColor(ev.level) }"
                aria-hidden="true"
              ></span>
              <div class="min-w-0 space-y-1">
                <div class="flex items-center gap-2 flex-wrap">
                  <span class="text-[11px] font-semibold px-1.5 py-0.5 rounded border" style="border-color: var(--cbx-border-soft); color: var(--cbx-accent-fg);">
                    {{ groupLabel(ev.group) }}
                  </span>
                  <span v-if="ev.repeat_count > 1" class="text-[11px] font-mono tabular-nums cbx-text-muted">
                    60秒内合并 {{ ev.repeat_count }} 次
                  </span>
                  <span v-if="ev.cost_ms > 0" class="text-[11px] font-mono tabular-nums cbx-text-muted">
                    耗时 {{ ev.cost_ms }}ms
                  </span>
                </div>
                <p class="text-xs cbx-text-main leading-relaxed break-words">{{ ev.summary }}</p>
              </div>
            </div>
            <span class="text-[11px] font-mono tabular-nums cbx-text-muted shrink-0 pt-0.5">
              {{ formatLocalTime(ev.ts_ms, true) }}
            </span>
          </div>

          <div v-if="modalEvents.length === 0" class="py-10 text-center text-xs cbx-text-sub">
            当前分类在过去 24 小时内暂无记录。
          </div>
        </div>

        <div class="px-5 py-3 border-t flex items-center justify-between gap-2 text-[11px] cbx-text-muted" style="border-color: var(--cbx-border-soft);">
          <span class="font-mono tabular-nums">
            环形缓冲上限 {{ timeline.capacity || 256 }} 条 · 预计内存 &lt; {{ Math.max(timeline.est_memory_kb || 80, 1) }} KB · 零磁盘写入
          </span>
          <button
            type="button"
            @click="closeModal"
            class="px-3 py-1 rounded-lg border text-xs cbx-btn-ghost cursor-pointer"
          >
            关闭
          </button>
        </div>
      </div>
    </dialog>
  </section>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import CbxIcon from './CbxIcon.vue'
import { apiFetch } from '../utils/apiFetch.js'

const props = defineProps({
  viewMode: {
    type: String,
    default: 'simple'
  }
})

const categoryTabs = [
  { id: 'all', label: '全部' },
  { id: 'engine_switch', label: '内核热切' },
  { id: 'node_failover', label: '线路切线' },
  { id: 'wan_ip_change', label: '宽带重拨' },
  { id: 'router_ha', label: '主路由共生' },
  { id: 'dns_jitter', label: 'DNS 抖动' },
  { id: 'doctor_fix', label: '体检自愈' }
]

const groupLabelMap = {
  engine_switch: '内核热切',
  node_failover: '线路切线',
  wan_ip_change: '宽带重拨',
  router_ha: '主路由共生',
  dns_jitter: 'DNS 抖动',
  doctor_fix: '体检自愈'
}

const dialogRef = ref(null)
const loading = ref(false)
const activeCategory = ref('all')
const timeline = ref({
  headline: '过去 24 小时网络运行平稳，未检测到异常抖动或切线',
  total_24h: 0,
  warn_24h: 0,
  crit_24h: 0,
  capacity: 256,
  ram_tier_mb: 256,
  est_memory_kb: 80,
  counts: {},
  events: []
})

let pollTimer = null

const hasCrit = computed(() => {
  if (typeof timeline.value.crit_24h === 'number') {
    return timeline.value.crit_24h > 0
  }
  return (timeline.value.events || []).some((e) => e.level === 'CRIT')
})

const hasAlert = computed(() => {
  if (typeof timeline.value.warn_24h === 'number' || typeof timeline.value.crit_24h === 'number') {
    return ((timeline.value.warn_24h || 0) + (timeline.value.crit_24h || 0)) > 0
  }
  const evs = timeline.value.events || []
  return evs.some((e) => e.level === 'WARN' || e.level === 'CRIT')
})

const previewEvents = computed(() => {
  const evs = timeline.value.events || []
  const maxItems = props.viewMode === 'expert' ? 6 : 4
  return evs.slice(0, maxItems)
})

const modalEvents = computed(() => {
  return timeline.value.events || []
})

function groupLabel(grp) {
  return groupLabelMap[grp] || '系统运维'
}

function levelDotColor(level) {
  if (level === 'CRIT') return '#ef4444'
  if (level === 'WARN') return '#f59e0b'
  return 'var(--cbx-ok-fg, #10b981)'
}

function formatLocalTime(tsMs, withSeconds = false) {
  if (!tsMs) return '--:--'
  try {
    const d = new Date(tsMs)
    const now = new Date()
    const hh = String(d.getHours()).padStart(2, '0')
    const mm = String(d.getMinutes()).padStart(2, '0')
    const timeStr = withSeconds ? `${hh}:${mm}:${String(d.getSeconds()).padStart(2, '0')}` : `${hh}:${mm}`
    const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
    const targetStart = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
    const dayDiff = Math.round((todayStart - targetStart) / 86400000)
    if (dayDiff === 0) return timeStr
    if (dayDiff === 1) return `昨天 ${timeStr}`
    const mon = String(d.getMonth() + 1).padStart(2, '0')
    const day = String(d.getDate()).padStart(2, '0')
    return `${mon}-${day} ${timeStr}`
  } catch {
    return '--:--'
  }
}

async function fetchTimeline(fullLimit = false) {
  if (loading.value) return
  loading.value = true
  try {
    const isModalOpen = Boolean(dialogRef.value && dialogRef.value.open)
    const useFull = fullLimit || isModalOpen
    const cap = Math.max(Number(timeline.value.capacity) || 256, 256)
    const lim = useFull ? cap : 30
    const url = `/api/v1/telemetry/timeline?hours=24&category=${encodeURIComponent(activeCategory.value)}&limit=${lim}`
    const res = await apiFetch(url, { cache: 'no-store', skipWhenHidden: true, timeoutMs: 4000 })
    if (res.ok) {
      const body = await res.json()
      if (body && body.data) {
        timeline.value = body.data
      }
    }
  } catch {
    // Silent degradation during temporary restarts
  } finally {
    loading.value = false
  }
}

function selectCategory(catId) {
  activeCategory.value = catId
  fetchTimeline(Boolean(dialogRef.value && dialogRef.value.open))
}

function openModal() {
  if (dialogRef.value && !dialogRef.value.open) {
    dialogRef.value.showModal()
    fetchTimeline(true)
  }
}

function closeModal() {
  if (dialogRef.value && dialogRef.value.open) {
    dialogRef.value.close()
  }
}

function handleVisibilityChange() {
  if (document.visibilityState === 'hidden') {
    if (pollTimer) {
      clearInterval(pollTimer)
      pollTimer = null
    }
  } else {
    fetchTimeline(Boolean(dialogRef.value && dialogRef.value.open))
    if (pollTimer) clearInterval(pollTimer)
    pollTimer = setInterval(() => fetchTimeline(Boolean(dialogRef.value && dialogRef.value.open)), 30000)
  }
}

onMounted(() => {
  fetchTimeline(false)
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', handleVisibilityChange)
    if (document.visibilityState === 'visible') {
      pollTimer = setInterval(() => fetchTimeline(Boolean(dialogRef.value && dialogRef.value.open)), 30000)
    }
  }
})

onUnmounted(() => {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  if (typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', handleVisibilityChange)
  }
})
</script>

<style scoped>
.timeline-row {
  content-visibility: auto;
  contain: layout style paint;
  contain-intrinsic-size: 0 52px;
}

.cbx-timeline-dialog {
  margin: auto;
}
</style>
