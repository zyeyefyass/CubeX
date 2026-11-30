<template>
  <dialog ref="dialogEl" class="modern-dialog w-full max-w-2xl p-4" @close="$emit('close')" @click="onBackdropClick">
    <div class="cbx-modal-shell overflow-hidden flex flex-col max-h-[85dvh]">
      <div class="cbx-modal-header px-5 py-3.5 flex items-center justify-between gap-3">
        <div class="flex items-center gap-2 min-w-0">
          <CbxIcon name="shield" :size="18" style="color: var(--cbx-accent-fg);" class="shrink-0" />
          <h2 class="text-sm sm:text-base font-semibold cbx-text-main truncate">一键网络与环境体检</h2>
          <span v-if="report" class="cbx-dot-badge font-mono whitespace-nowrap shrink-0">
            <span class="cbx-dot" :style="{ background: report.all_ready ? 'var(--cbx-ok-fg)' : 'var(--cbx-warn-fg)' }" aria-hidden="true"></span>
            <span>{{ report.all_ready ? '全部就绪' : '有待处理项' }}</span>
          </span>
        </div>
        <button type="button" @click="closeDialog" class="px-2.5 py-1 rounded-md cbx-btn-ghost text-xs font-mono cursor-pointer whitespace-nowrap shrink-0">
          关闭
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
                <span class="cbx-dot-badge font-mono whitespace-nowrap shrink-0">
                  {{ chk.passed ? '正常' : (chk.severity === 'REQUIRED' ? '必须处理' : '建议优化') }}
                </span>
              </div>
              <p class="text-xs cbx-text-sub font-mono">{{ chk.detail }}</p>
              <pre v-if="!chk.passed && chk.remediation" class="cbx-terminal-box p-2.5 text-[11px] font-mono whitespace-pre-wrap overflow-x-auto">{{ chk.remediation }}</pre>
            </div>
          </div>
        </template>
      </div>

      <div class="cbx-modal-footer px-5 py-3 flex items-center justify-between gap-3">
        <span class="text-[11px] cbx-text-muted font-mono">自动屏蔽订阅链接、私人节点与内网敏感 IP</span>
        <div class="flex items-center gap-2 shrink-0">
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
import { ref, watch } from 'vue'
import CbxIcon from '../../src/components/CbxIcon.vue'
import { copyTextToClipboard } from '../../src/utils/clipboard'

const props = defineProps({
  open: { type: Boolean, default: false },
  loading: { type: Boolean, default: false },
  report: { type: Object, default: null },
  markdown: { type: String, default: '' },
})

const emit = defineEmits(['close', 'refresh'])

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
