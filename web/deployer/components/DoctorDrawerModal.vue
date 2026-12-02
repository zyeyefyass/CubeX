<template>
  <dialog ref="dialogEl" closedby="any" aria-labelledby="doctor-modal-title" class="modern-dialog w-full max-w-2xl p-4" @close="$emit('close')" @cancel.prevent="closeDialog" @click="onBackdropClick">
    <div class="cbx-modal-shell overflow-hidden flex flex-col max-h-[85dvh]">
      <div class="cbx-modal-header px-5 py-3.5 flex items-center justify-between gap-3">
        <div class="flex items-center gap-2 min-w-0">
          <CbxIcon name="shield" :size="18" style="color: var(--cbx-accent-fg);" class="shrink-0" />
          <h2 id="doctor-modal-title" class="text-sm sm:text-base font-semibold cbx-text-main truncate">一键网络与环境体检</h2>
          <span v-if="report" class="cbx-dot-badge font-mono whitespace-nowrap shrink-0">
            <span class="cbx-dot" :style="{ background: report.all_ready ? 'var(--cbx-ok-fg)' : 'var(--cbx-warn-fg)' }" aria-hidden="true"></span>
            <span>{{ report.all_ready ? '全部就绪' : '有待处理项' }}</span>
          </span>
        </div>
        <button type="button" @click="closeDialog" aria-label="关闭体检弹窗" class="px-2.5 py-1 rounded-md cbx-btn-ghost text-xs font-mono cursor-pointer whitespace-nowrap shrink-0 inline-flex items-center gap-1">
          <span aria-hidden="true">✕</span>
          <span>关闭</span>
        </button>
      </div>

      <div class="p-5 overflow-y-auto space-y-4">
        <div v-if="loading" class="py-8 text-center text-xs font-mono cbx-text-sub flex items-center justify-center gap-2">
          <CbxIcon name="refresh" :size="15" class="animate-spin" />
          <span>正在检查内核状态、网卡权限与数据目录...</span>
        </div>

        <template v-else-if="report">
          <div class="grid grid-cols-2 sm:grid-cols-4 divide-y sm:divide-y-0 sm:divide-x rounded-lg border text-xs font-mono tabular-nums" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
            <div class="p-3" style="border-color: var(--cbx-border-soft);">
              <div class="cbx-text-muted text-[11px]">宿主架构</div>
              <div class="font-semibold cbx-text-main mt-0.5">{{ report.detected_arch || '--' }}</div>
            </div>
            <div class="p-3" style="border-color: var(--cbx-border-soft);">
              <div class="cbx-text-muted text-[11px]">网段标识 (已脱敏)</div>
              <div class="font-semibold cbx-text-main mt-0.5">{{ report.cubex_host_ip || '--' }}</div>
            </div>
            <div class="p-3" style="border-color: var(--cbx-border-soft);">
              <div class="cbx-text-muted text-[11px]">控制端口</div>
              <div class="font-semibold cbx-text-main mt-0.5">:{{ report.control_port || 2026 }}</div>
            </div>
            <div class="p-3" style="border-color: var(--cbx-border-soft);">
              <div class="cbx-text-muted text-[11px]">Fake-IP 子网</div>
              <div class="font-semibold cbx-text-main mt-0.5">{{ report.fake_ip_subnet || '198.18.0.0/15' }}</div>
            </div>
          </div>

          <div v-if="fixReport && fixReport.results && fixReport.results.length" class="p-3 rounded-lg border text-xs space-y-1.5" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
            <div class="font-semibold cbx-text-main flex items-center justify-between gap-2">
              <span>安全代修结果（已修复 {{ fixReport.fixed_count || 0 }} 项，已自动完成三灯复检）</span>
              <span class="cbx-dot-badge font-mono">{{ fixReport.transparent_forward_after?.ok ? '透明转发正常' : '请按提示人工核对' }}</span>
            </div>
            <div v-for="item in fixReport.results" :key="item.id" class="text-[11px] font-mono cbx-text-sub leading-relaxed">
              <strong class="cbx-text-main">{{ item.id }}:</strong> {{ item.message }}
            </div>
          </div>

          <div class="rounded-lg border divide-y" style="border-color: var(--cbx-border);">
            <div v-for="chk in report.checks" :key="chk.id" class="p-3.5 space-y-1.5" style="border-color: var(--cbx-border-soft);">
              <div class="flex items-center justify-between gap-2 flex-wrap">
                <div class="flex items-center gap-2 min-w-0">
                  <span
                    class="cbx-dot"
                    :style="{ background: chk.passed ? 'var(--cbx-ok-fg)' : (chk.severity === 'REQUIRED' ? 'var(--cbx-danger-fg)' : 'var(--cbx-warn-fg)') }"
                    aria-hidden="true"
                  ></span>
                  <span class="text-xs sm:text-sm font-semibold cbx-text-main">{{ chk.title }}</span>
                </div>
                <div class="flex items-center gap-2 shrink-0">
                  <button
                    v-if="!chk.passed && chk.auto_fixable"
                    type="button"
                    :disabled="fixing"
                    @click="$emit('auto-fix', [chk.id])"
                    class="px-2.5 py-1 rounded-md cbx-btn-primary text-[11px] font-semibold cursor-pointer disabled:opacity-50 whitespace-nowrap"
                  >
                    {{ fixing ? '修复中...' : '一键代修' }}
                  </button>
                  <span class="cbx-dot-badge font-mono whitespace-nowrap shrink-0">
                    {{ chk.passed ? '正常' : (chk.severity === 'REQUIRED' ? '必须处理' : '建议优化') }}
                  </span>
                </div>
              </div>
              <p class="text-xs cbx-text-sub font-mono">{{ chk.detail }}</p>
              <pre v-if="!chk.passed && chk.remediation" class="cbx-terminal-box p-2.5 text-[11px] font-mono whitespace-pre-wrap overflow-x-auto">{{ chk.remediation }}</pre>
            </div>
          </div>
        </template>
      </div>

      <div class="cbx-modal-footer px-5 py-3 flex items-center justify-between gap-3">
        <span class="text-[11px] cbx-text-muted font-mono">自动屏蔽订阅链接、私人节点与内网敏感 IP</span>
        <div class="flex items-center gap-2 shrink-0 flex-wrap justify-end">
          <button
            v-if="hasAutoFixableFailure"
            type="button"
            @click="$emit('auto-fix', [])"
            :disabled="fixing || loading"
            class="px-3 py-1.5 rounded-lg cbx-btn-primary text-xs font-semibold cursor-pointer disabled:opacity-50 whitespace-nowrap shrink-0"
          >
            {{ fixing ? '正在安全代修...' : '一键代修可修项' }}
          </button>
          <button type="button" @click="$emit('refresh')" :disabled="loading" class="px-3 py-1.5 rounded-lg cbx-btn-ghost text-xs font-semibold cursor-pointer disabled:opacity-50 whitespace-nowrap shrink-0">
            重新诊断
          </button>
          <button type="button" @click="copyReport" :disabled="!markdown" class="px-3.5 py-1.5 rounded-lg cbx-btn-primary text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap shrink-0">
            <CbxIcon name="clipboard" :size="13" class="shrink-0" />
            <span>{{ copied ? '已复制脱敏报告' : '复制脱敏诊断报告' }}</span>
          </button>
        </div>
      </div>
    </div>
  </dialog>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import CbxIcon from '../../src/components/CbxIcon.vue'
import { copyTextToClipboard } from '../../src/utils/clipboard'

const props = defineProps({
  open: { type: Boolean, default: false },
  loading: { type: Boolean, default: false },
  fixing: { type: Boolean, default: false },
  fixReport: { type: Object, default: null },
  report: { type: Object, default: null },
  markdown: { type: String, default: '' },
})

const emit = defineEmits(['close', 'refresh', 'auto-fix'])

const hasAutoFixableFailure = computed(() =>
  Boolean(props.report?.checks?.some((c) => !c.passed && c.auto_fixable))
)

const dialogEl = ref(null)
const copied = ref(false)

watch(
  () => props.open,
  (isOpen) => {
    const el = dialogEl.value
    if (!el) return
    if (isOpen && !el.open) {
      el.showModal()
    } else if (!isOpen && el.open) {
      el.close()
    }
  }
)

function closeDialog() {
  if (dialogEl.value?.open) {
    dialogEl.value.close()
  }
  emit('close')
}

function onBackdropClick(e) {
  if (e.target === dialogEl.value) {
    closeDialog()
  }
}

async function copyReport() {
  if (!props.markdown) return
  const ok = await copyTextToClipboard(props.markdown)
  if (ok) {
    copied.value = true
    setTimeout(() => { copied.value = false }, 2000)
  }
}
</script>
