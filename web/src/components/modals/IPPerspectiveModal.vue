<template>
  <dialog
    ref="dialogRef"
    closedby="any"
    aria-labelledby="ip-perspective-title"
    class="modern-dialog select-none p-3 sm:p-5 w-full max-w-2xl"
    @pointerdown="handlePointerDown"
    @pointerup="handlePointerUp"
    @cancel.prevent="close"
  >
    <div class="cbx-modal-shell w-full flex flex-col overflow-hidden relative" @click.stop>
      <!-- Modal Header -->
      <div class="cbx-modal-header px-4 sm:px-5 py-3.5 sm:py-4 flex items-center justify-between gap-3 select-none">
        <div class="flex items-center gap-2.5 min-w-0">
          <div class="w-9 h-9 rounded-xl cbx-badge-info flex items-center justify-center font-bold shrink-0">
            <CbxIcon name="search" :size="18" />
          </div>
          <div class="min-w-0">
            <div class="flex items-center gap-2 flex-wrap">
              <h3 id="ip-perspective-title" class="text-sm sm:text-base font-extrabold cbx-text-main tracking-wide truncate max-w-[200px] sm:max-w-[340px]">
                {{ nodeName || '节点透视' }}
              </h3>
              <span
                class="text-[11px] font-mono px-2 py-0.5 rounded-full font-bold font-tabular shrink-0"
                :class="overallBadgeClass"
              >
                {{ q1.stability_grade || (overallScore >= 90 ? 'S 极致稳定' : (overallScore >= 80 ? 'A+ 极高品质' : (overallScore >= 60 ? 'A 优质推荐' : 'C 波动劣化'))) }}
              </span>
              <span v-if="q1.degraded" class="text-[11px] px-2 py-0.5 rounded-full font-bold cbx-badge-danger shrink-0">
                劣化
              </span>
              <span v-if="q1.protected_ref" class="text-[11px] px-2 py-0.5 rounded-full font-bold cbx-badge-purple shrink-0" title="被链式代理或单设备绑定引用，自动优选组不会静默摘除">
                受保护引用
              </span>
            </div>
            <p class="text-[11px] cbx-text-muted font-mono mt-0.5 truncate">
              综合评分融合稳定三角与被动熔断状态 · 未探测项诚实显示「未探测」
            </p>
          </div>
        </div>

        <div class="flex items-center gap-2 shrink-0 flex-wrap justify-end">
          <button
            type="button"
            @click="fetchPerspective(nodeName, true)"
            :disabled="loading || testingBurst"
            class="min-h-[36px] sm:min-h-0 px-3 py-1.5 rounded-xl text-xs font-bold cbx-badge-info flex items-center gap-1.5 transition active:scale-95 cursor-pointer disabled:opacity-50"
            title="复用探测槽位真实检测出口地区与 AI/流媒体可达性（10s 冷却 · 1h 缓存）"
          >
            <CbxIcon v-if="loading" name="refresh" :size="13" class="animate-spin" />
            <CbxIcon v-else name="globe" :size="13" />
            <span>{{ loading ? '探测中...' : (perspectiveData?.probed ? '重新探测' : '真实探测') }}</span>
          </button>
          <button
            type="button"
            @click="triggerBurst"
            :disabled="testingBurst"
            class="min-h-[36px] sm:min-h-0 px-3 py-1.5 rounded-xl text-xs font-bold cbx-badge-warn flex items-center gap-1.5 transition active:scale-95 cursor-pointer font-tabular disabled:opacity-50"
            title="单次 ≤2MB 闪电突发测速，零额外流量损耗"
          >
            <CbxIcon v-if="testingBurst" name="refresh" :size="13" class="animate-spin" />
            <CbxIcon v-else name="bolt" :size="13" />
            <span>{{ testingBurst ? '测速中...' : '闪电测速' }}</span>
          </button>
          <button
            type="button"
            @click="close"
            aria-label="关闭节点详情"
            class="min-w-[36px] min-h-[36px] px-2.5 py-1.5 rounded-xl cbx-btn-ghost text-xs font-bold transition cursor-pointer flex items-center justify-center cbx-touch-extend"
          >
            ✕
          </button>
        </div>
      </div>

      <!-- Modal Body -->
      <div class="p-4 sm:p-5 space-y-4 max-h-[78dvh] overflow-y-auto">
        <div v-if="loading && !perspectiveData" class="py-10 text-center text-xs cbx-text-muted font-mono">
          正在读取节点实时透视指标...
        </div>

        <div v-else-if="loadError" class="p-3 rounded-xl cbx-badge-danger text-xs font-mono flex items-center justify-between gap-3">
          <span class="flex items-center gap-1.5"><CbxIcon name="alert" :size="14" class="shrink-0" /><span>{{ loadError }}</span></span>
          <button type="button" @click="fetchPerspective(nodeName, false)" class="px-3 py-1 rounded-lg cbx-btn-ghost text-xs font-bold cursor-pointer">
            重试
          </button>
        </div>

        <template v-if="perspectiveData">
          <!-- Top Score Banner -->
          <div class="p-4 rounded-2xl cbx-sub-card flex flex-col sm:flex-row sm:items-center justify-between gap-3">
            <div>
              <div class="text-[11px] font-mono cbx-text-muted font-semibold">节点综合质量得分</div>
              <div class="text-3xl font-black font-mono tracking-tight font-tabular mt-0.5" :style="{ color: overallScoreColor }">
                {{ Math.round(overallScore) }}
                <span class="text-sm font-normal cbx-text-muted">/ 100</span>
              </div>
              <div v-if="q1.degrade_reason" class="text-[11px] mt-1 font-semibold" style="color: var(--cbx-danger-fg);">
                劣化原因：{{ q1.degrade_reason }}
              </div>
            </div>
            <div class="sm:text-right text-xs font-mono space-y-1 font-tabular">
              <div class="cbx-text-sub">延时中位数: <span class="font-bold cbx-text-main">{{ formatMetric(q1.latency_median_ms, 'ms') }}</span></div>
              <div class="cbx-text-sub">相邻抖动差: <span class="font-bold cbx-text-main">{{ formatMetric(q1.jitter_avg_ms, 'ms') }}</span></div>
              <div class="cbx-text-sub">峰值吞吐量: <span class="font-bold cbx-text-main">{{ q2.bandwidth_mbps ? q2.bandwidth_mbps.toFixed(1) + ' Mbps' : '未采样' }}</span></div>
              <div class="cbx-text-sub">熔断器状态: <span class="font-bold cbx-text-main">{{ q1.circuit_state === 'open' ? '隔离中' : (q1.circuit_state === 'half_open' ? '半开试探' : '正常') }}</span></div>
            </div>
          </div>

          <div v-if="perspectiveData.probe_error" class="p-3 rounded-xl cbx-badge-warn text-xs font-mono">
            真实出口探测提示：{{ perspectiveData.probe_error }}
          </div>

          <!-- 4-Quadrant Grid -->
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
            <!-- Quadrant 1: Latency & Jitter -->
            <div class="p-4 rounded-2xl cbx-sub-card flex flex-col justify-between modern-cv-card">
              <div class="flex items-center justify-between gap-2 text-xs font-bold" style="color: var(--cbx-accent-fg);">
                <span class="flex items-center gap-1.5"><CbxIcon name="clock" :size="14" /><span>延时中位数 & 抖动</span></span>
                <span class="text-[11px] font-mono px-2 py-0.5 rounded-md cbx-badge-info font-tabular">
                  {{ q1.samples || 0 }}/10 采样
                </span>
              </div>
              <div class="mt-3 space-y-2 text-xs font-mono font-tabular">
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>10次探测中位数:</span>
                  <span class="font-bold cbx-text-main">{{ formatMetric(q1.latency_median_ms, 'ms') }}</span>
                </div>
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>相邻抖动均值:</span>
                  <span class="font-bold" style="color: var(--cbx-ok-fg);">{{ formatMetric(q1.jitter_avg_ms, 'ms') }}</span>
                </div>
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>线路稳定性:</span>
                  <span class="font-bold" style="color: var(--cbx-accent-fg);">{{ q1.stability_grade || '未评估' }}</span>
                </div>
              </div>
            </div>

            <!-- Quadrant 2: Throughput & Passive Bandwidth -->
            <div class="p-4 rounded-2xl cbx-sub-card flex flex-col justify-between modern-cv-card">
              <div class="flex items-center justify-between gap-2 text-xs font-bold" style="color: var(--cbx-accent-fg);">
                <span class="flex items-center gap-1.5"><CbxIcon name="bolt" :size="14" /><span>被动吞吐 & 闪电测速</span></span>
                <span
                  class="text-[11px] font-mono px-2 py-0.5 rounded-md font-tabular"
                  :class="q2.unmeasured ? 'cbx-btn-ghost cbx-text-muted' : 'cbx-badge-info'"
                >
                  {{ q2.unmeasured ? '未采样' : '业务流已采样' }}
                </span>
              </div>
              <div class="mt-3 space-y-2 text-xs font-mono font-tabular">
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>峰值带宽估算:</span>
                  <span class="font-bold cbx-text-main">{{ q2.bandwidth_mbps ? q2.bandwidth_mbps.toFixed(1) + ' Mbps' : '未采样' }}</span>
                </div>
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>采样触发门槛:</span>
                  <span class="cbx-text-muted font-semibold">单次传输 ≥ 256KB</span>
                </div>
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>微量突发限流:</span>
                  <span class="font-bold" style="color: var(--cbx-warn-fg);">≤ 2MB 强制熔断</span>
                </div>
              </div>
            </div>

            <!-- Quadrant 3: Exit IP & Region (Real probe only) -->
            <div class="p-4 rounded-2xl cbx-sub-card flex flex-col justify-between modern-cv-card">
              <div class="flex items-center justify-between gap-2 text-xs font-bold" style="color: var(--cbx-purple-fg);">
                <span class="flex items-center gap-1.5"><CbxIcon name="globe" :size="14" /><span>出口 IP 与归属</span></span>
                <span class="text-[11px] font-mono px-2 py-0.5 rounded-md" :class="q3.probed ? 'cbx-badge-purple' : 'cbx-btn-ghost cbx-text-muted'">
                  {{ q3.probed ? (q3.country_code || '已探测') : '未探测' }}
                </span>
              </div>
              <div class="mt-3 space-y-2 text-xs font-mono">
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>真实出口 IP:</span>
                  <span class="font-bold cbx-text-main font-tabular">{{ q3.exit_ip || '未探测' }}</span>
                </div>
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>地理位置:</span>
                  <span class="font-bold cbx-text-main">{{ q3.region || '未探测' }}</span>
                </div>
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>接入节点 / ASN:</span>
                  <span class="font-bold cbx-text-main truncate max-w-[160px]">{{ q3.colo ? `CF ${q3.colo}` : (q3.asn || '未探测') }}</span>
                </div>
              </div>
            </div>

            <!-- Quadrant 4: Cleanliness (honest untested) -->
            <div class="p-4 rounded-2xl cbx-sub-card flex flex-col justify-between modern-cv-card">
              <div class="flex items-center justify-between gap-2 text-xs font-bold" style="color: var(--cbx-ok-fg);">
                <span class="flex items-center gap-1.5"><CbxIcon name="shield" :size="14" /><span>纯净度与风险信息</span></span>
                <span class="text-[11px] font-mono px-2 py-0.5 rounded-md cbx-btn-ghost cbx-text-muted">
                  {{ q4.probed ? (q4.ip_type || '已探测') : '未探测' }}
                </span>
              </div>
              <div class="mt-3 space-y-2 text-xs font-mono font-tabular">
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>欺诈风险指数:</span>
                  <span class="font-bold cbx-text-main">{{ q4.fraud_score === null || q4.fraud_score === undefined ? '未探测' : `${q4.fraud_score} / 100` }}</span>
                </div>
                <div class="flex justify-between items-center cbx-text-sub">
                  <span>IP 类型:</span>
                  <span class="font-bold cbx-text-main">{{ q4.ip_type || '未探测' }}</span>
                </div>
                <div class="text-[11px] cbx-text-muted leading-snug">
                  不再依据节点名称猜测运营商或原生属性；请以实际探测为准。
                </div>
              </div>
            </div>
          </div>

          <!-- Lightweight AI & Streaming Reachability -->
          <div class="p-4 rounded-2xl cbx-sub-card space-y-2.5">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-bold cbx-text-main">AI / 流媒体代表端点可达性（按需真实探测）</span>
              <span class="text-[11px] font-mono cbx-text-muted">{{ unlockChecks.length ? `已测 ${unlockChecks.length} 项` : '未探测' }}</span>
            </div>
            <div v-if="unlockChecks.length > 0" class="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <div
                v-for="item in unlockChecks"
                :key="item.name"
                class="px-3 py-2 rounded-xl border flex items-center justify-between gap-2 text-xs font-mono"
                style="border-color: var(--cbx-border-soft); background: var(--cbx-surface);"
              >
                <span class="font-semibold cbx-text-main truncate">{{ item.name }}</span>
                <span
                  class="text-[11px] px-2 py-0.5 rounded-md font-bold shrink-0 font-tabular"
                  :class="item.status === 'reachable' ? 'cbx-badge-ok' : (item.status === 'restricted' ? 'cbx-badge-warn' : 'cbx-badge-danger')"
                >
                  {{ item.detail }}
                </span>
              </div>
            </div>
            <div v-else class="text-[11px] cbx-text-muted">
              点击右上角「真实探测」，将通过隔离槽位 <code class="font-mono">cubex-probe-slot</code> 实测出口地区与端点 HTTP 状态（零影响其它终端）。
            </div>
          </div>
        </template>
      </div>
    </div>
  </dialog>
</template>

<script setup>
import { ref, computed, watch, nextTick } from 'vue'
import { apiFetch } from '../../utils/apiFetch'
import CbxIcon from '../CbxIcon.vue'

const props = defineProps({
  visible: Boolean,
  nodeName: String
})

const emit = defineEmits(['update:visible', 'burst-done'])

const dialogRef = ref(null)
const perspectiveData = ref(null)
const testingBurst = ref(false)
const loading = ref(false)
const loadError = ref('')

const q1 = computed(() => perspectiveData.value?.quadrant_1_latency || {})
const q2 = computed(() => perspectiveData.value?.quadrant_2_bandwidth || {})
const q3 = computed(() => perspectiveData.value?.quadrant_3_asn || {})
const q4 = computed(() => perspectiveData.value?.quadrant_4_cleanliness || {})
const unlockChecks = computed(() => perspectiveData.value?.unlock_checks || [])
const overallScore = computed(() => perspectiveData.value?.overall_score ?? 75.0)

const overallBadgeClass = computed(() => {
  if (overallScore.value >= 80) return 'cbx-badge-ok'
  if (overallScore.value < 60) return 'cbx-badge-danger'
  return 'cbx-badge-warn'
})

const overallScoreColor = computed(() => {
  if (overallScore.value >= 80) return 'var(--cbx-accent-fg)'
  if (overallScore.value < 60) return 'var(--cbx-danger-fg)'
  return 'var(--cbx-warn-fg)'
})

function formatMetric(val, unit) {
  if (val === undefined || val === null || val === '') return '--'
  return `${val} ${unit}`
}

watch(
  () => [props.visible, props.nodeName],
  async ([vis, node], [prevVis, prevNode] = []) => {
    await nextTick()
    if (vis) {
      if (node !== prevNode || !prevVis) {
        if (node !== prevNode) {
          perspectiveData.value = null
        }
        if (node) {
          fetchPerspective(node)
        }
      }
      if (dialogRef.value && !dialogRef.value.open) {
        try {
          dialogRef.value.showModal()
        } catch (e) {}
      }
    } else {
      if (dialogRef.value && dialogRef.value.open) {
        dialogRef.value.close()
      }
    }
  },
  { immediate: true }
)

let pressedOutside = false
function isOutsideDialog(e) {
  if (!dialogRef.value) return false
  const r = dialogRef.value.getBoundingClientRect()
  return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
}
function handlePointerDown(e) {
  pressedOutside = isOutsideDialog(e)
}
function handlePointerUp(e) {
  if (pressedOutside && isOutsideDialog(e)) {
    close()
  }
  pressedOutside = false
}

async function fetchPerspective(node, probe = false) {
  if (!node) return
  loading.value = true
  loadError.value = ''
  try {
    const qs = probe ? '&refresh=1&probe=1' : ''
    const res = await apiFetch(`/api/v1/config/proxies/ip-perspective?node=${encodeURIComponent(node)}${qs}&_t=${Date.now()}`, {
      timeoutMs: probe ? 25000 : 10000
    })
    const data = await res.json().catch(() => null)
    if (res.ok && data?.ok) {
      perspectiveData.value = data
    } else {
      loadError.value = data?.error || `获取节点透视数据失败 (${res.status})`
    }
  } catch (e) {
    loadError.value = e?.message || '网络请求异常'
  } finally {
    loading.value = false
  }
}

async function triggerBurst() {
  if (!props.nodeName || testingBurst.value) return
  testingBurst.value = true
  try {
    const res = await apiFetch('/api/v1/config/proxies/burst-speedtest', {
      method: 'POST',
      json: { node: props.nodeName },
      timeoutMs: 30000
    })
    const data = await res.json().catch(() => null)
    if (res.ok && data?.ok) {
      await fetchPerspective(props.nodeName, true)
      emit('burst-done', data)
    } else {
      loadError.value = data?.error || '闪电测速失败'
    }
  } catch (e) {
    loadError.value = e?.message || '测速请求异常'
  } finally {
    testingBurst.value = false
  }
}

function close() {
  emit('update:visible', false)
}

defineExpose({
  fetchPerspective
})
</script>
