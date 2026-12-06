<template>
  <dialog
    ref="dialogRef"
    class="cbx-switch-dialog p-0 rounded-2xl border shadow-2xl max-w-2xl w-[92vw] max-h-[82vh] overflow-hidden backdrop:bg-slate-950/65 backdrop:backdrop-blur-sm"
    style="background: var(--cbx-surface-card, #00223e); border-color: var(--cbx-border-strong, rgba(56,189,248,0.28)); color: var(--cbx-text-main, #e2e8f0);"
    @cancel.prevent="closeModal"
    @click.self="closeModal"
  >
    <div class="flex flex-col max-h-[82vh]" @click.stop>
      <div class="px-5 py-4 border-b flex items-center justify-between gap-3 shrink-0" style="border-color: var(--cbx-border-soft);">
        <div class="min-w-0">
          <h3 class="text-sm sm:text-base font-bold cbx-text-main flex items-center gap-2">
            <CbxIcon name="telemetry" :size="18" style="color: var(--cbx-accent-fg);" class="shrink-0" />
            <span>最近自动换线记录</span>
            <span class="text-[11px] font-mono tabular-nums px-2 py-0.5 rounded-full cbx-badge-info border">
              {{ records.length }} 条
            </span>
          </h3>
          <p class="text-xs cbx-text-sub mt-0.5">展示智能选路系统近期为保障网络畅通而触发的线路切换与原因说明</p>
        </div>

        <div class="flex items-center gap-2 shrink-0">
          <button
            type="button"
            @click="fetchHistory"
            :disabled="loading"
            class="px-2.5 py-1.5 rounded-lg border text-xs cbx-btn-ghost inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
            title="刷新最近换线记录"
          >
            <CbxIcon name="refresh" :size="13" :class="{ 'animate-spin': loading }" />
            <span>刷新</span>
          </button>
          <button
            type="button"
            @click="closeModal"
            aria-label="关闭最近换线记录弹窗"
            class="px-2.5 py-1.5 rounded-xl cbx-btn-ghost text-xs font-bold cursor-pointer"
          >
            ✕
          </button>
        </div>
      </div>

      <div class="p-4 sm:p-5 overflow-y-auto custom-scrollbar space-y-2.5 flex-1">
        <div v-if="loading && records.length === 0" class="py-10 text-center text-xs cbx-text-sub">
          正在读取最近换线记录...
        </div>

        <div v-else-if="records.length === 0" class="py-10 text-center space-y-2 cbx-sub-card p-6">
          <div class="text-sm font-semibold cbx-text-main">暂无自动换线记录</div>
          <div class="text-xs cbx-text-sub">当前所选线路一直保持稳定畅通，系统无需干预换线</div>
        </div>

        <div
          v-for="(item, idx) in records"
          :key="item.timestamp + '-' + idx"
          class="switch-history-row p-3 rounded-xl border space-y-1.5"
          style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);"
        >
          <div class="flex items-center justify-between gap-2 flex-wrap">
            <div class="flex items-center gap-2 min-w-0 flex-wrap">
              <span
                class="text-[10px] px-2 py-0.5 rounded-full border font-bold shrink-0"
                :class="item.emergency ? 'cbx-badge-warn' : 'cbx-badge-ok'"
              >
                {{ item.emergency ? '故障避让' : '优选切线' }}
              </span>
              <span class="text-xs font-bold cbx-text-main truncate max-w-[140px]">{{ item.group || '自动策略组' }}</span>
            </div>
            <span class="text-[11px] font-mono tabular-nums cbx-text-muted shrink-0">{{ item.time_text || '--:--:--' }}</span>
          </div>

          <div class="text-xs font-mono flex items-center gap-1.5 flex-wrap cbx-text-main">
            <span class="px-2 py-0.5 rounded bg-slate-900/40 cbx-text-sub truncate max-w-[42%]" :title="item.from_node || '未选'">
              {{ item.from_node || '默认起始' }}
            </span>
            <span class="text-sky-400 shrink-0">→</span>
            <span class="px-2 py-0.5 rounded cbx-badge-info border font-semibold truncate max-w-[45%]" :title="item.to_node">
              {{ item.to_node }}
            </span>
          </div>

          <p class="text-xs cbx-text-sub leading-relaxed break-words">
            {{ item.reason }}
          </p>
        </div>
      </div>

      <div class="px-5 py-3 border-t flex items-center justify-between text-[11px] cbx-text-muted shrink-0" style="border-color: var(--cbx-border-soft);">
        <span>固定保存最近 64 条自动切线事件，内存零增长</span>
        <button type="button" @click="closeModal" class="px-3 py-1 rounded-lg cbx-btn-ghost text-xs font-semibold cursor-pointer">
          关闭
        </button>
      </div>
    </div>
  </dialog>
</template>

<script setup>
import { ref, onMounted, onUnmounted } from 'vue'
import CbxIcon from '../CbxIcon.vue'
import { apiFetch } from '../../utils/apiFetch'

const dialogRef = ref(null)
const isOpen = ref(false)
const loading = ref(false)
const records = ref([])
let refreshTimer = null

async function fetchHistory() {
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
    return
  }
  loading.value = true
  try {
    const res = await apiFetch('/api/v1/probe/switch-history?limit=64')
    if (res.ok) {
      const data = await res.json()
      records.value = Array.isArray(data.records) ? data.records : []
    }
  } catch (e) {
    // 静默忽略瞬时网络错误
  } finally {
    loading.value = false
  }
}

function startPolling() {
  stopPolling()
  refreshTimer = setInterval(() => {
    if (isOpen.value && typeof document !== 'undefined' && document.visibilityState === 'visible') {
      fetchHistory()
    }
  }, 15000)
}

function stopPolling() {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
}

function onVisibilityChange() {
  if (!isOpen.value) return
  if (document.visibilityState === 'visible') {
    fetchHistory()
    startPolling()
  } else {
    stopPolling()
  }
}

function openModal() {
  isOpen.value = true
  if (dialogRef.value && !dialogRef.value.open) {
    dialogRef.value.showModal()
  }
  fetchHistory()
  startPolling()
}

function closeModal() {
  isOpen.value = false
  stopPolling()
  if (dialogRef.value && dialogRef.value.open) {
    dialogRef.value.close()
  }
}

onMounted(() => {
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', onVisibilityChange)
  }
})

onUnmounted(() => {
  stopPolling()
  if (typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', onVisibilityChange)
  }
})

defineExpose({ openModal, closeModal, fetchHistory })
</script>

<style scoped>
.switch-history-row {
  content-visibility: auto;
  contain: layout style paint;
  contain-intrinsic-size: 0 76px;
}
.tabular-nums {
  font-variant-numeric: tabular-nums;
}
</style>
