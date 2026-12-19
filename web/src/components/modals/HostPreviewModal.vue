<template>
  <dialog
    ref="dialogRef"
    closedby="any"
    aria-label="主路由联动只读更改预览"
    class="modern-dialog w-[95vw] sm:w-[92vw] max-w-2xl p-0 bg-transparent border-0"
    @click="handleBackdropClick"
    @cancel.prevent="close"
  >
    <div class="cbx-modal-shell p-5 sm:p-6 max-h-[86dvh] flex flex-col space-y-4">
      <!-- Header -->
      <div class="flex items-start justify-between gap-3 border-b pb-3" style="border-color: var(--cbx-border-sub);">
        <div class="flex items-center gap-3 min-w-0">
          <span class="p-2.5 rounded-2xl cbx-badge-info border inline-flex items-center justify-center shrink-0">
            <CbxIcon name="eye" :size="20" />
          </span>
          <div class="min-w-0">
            <h3 class="text-base sm:text-lg font-bold cbx-text-main truncate">
              {{ app.hostPreviewModal.title || '主路由联动只读更改预览' }}
            </h3>
            <p class="text-xs cbx-text-muted mt-0.5 truncate font-mono tabular-nums">
              目标平台: {{ app.hostPreviewModal.platform || '--' }} · 本机网关 IP: {{ app.hostPreviewModal.local_ip || '--' }}
            </p>
          </div>
        </div>
        <button
          type="button"
          @click="close"
          aria-label="关闭预览弹窗"
          class="cbx-btn-ghost min-w-[36px] min-h-[36px] px-2.5 py-1.5 rounded-xl text-sm font-bold transition cursor-pointer shrink-0 flex items-center justify-center cbx-touch-extend"
        >
          ✕
        </button>
      </div>

      <!-- Body -->
      <div v-if="app.hostPreviewModal.loading" class="py-10 text-center text-sm cbx-text-sub flex flex-col items-center gap-2">
        <CbxIcon name="refresh" :size="22" class="animate-spin" style="color: var(--cbx-accent-fg);" />
        <span>正在只读模拟主路由静态路由与 DHCP 变更清单...</span>
      </div>

      <div v-else-if="app.hostPreviewModal.error" class="p-4 rounded-xl cbx-badge-danger border text-xs leading-relaxed">
        {{ app.hostPreviewModal.error }}
      </div>

      <div v-else class="space-y-3 overflow-y-auto pr-1 flex-1">
        <div class="p-3 rounded-xl cbx-badge-ok border text-xs leading-relaxed flex items-start gap-2">
          <CbxIcon name="shield" :size="15" class="shrink-0 mt-0.5" />
          <span>当前为 <strong>100% 只读预览</strong>，尚未向主路由下发任何写入请求。仅当您点击「保存凭据并立即联动」时，才会按下列明细原子执行。</span>
        </div>

        <div v-if="app.hostPreviewModal.preserve_host_dhcp" class="p-3 rounded-xl cbx-badge-warn border text-xs leading-relaxed flex items-start gap-2">
          <CbxIcon name="info" :size="15" class="shrink-0 mt-0.5" />
          <span>已启用<strong>「跳过修改主路由 DHCP」</strong>：本次联动与后续撤回均不修改主路由 DHCP DNS / Option 6，仅注入或清理 198.18.0.0/15 回指规则。</span>
        </div>

        <div v-if="app.hostPreviewModal.route_telegram_cidrs !== false" class="p-3 rounded-xl cbx-badge-info border text-xs leading-relaxed flex items-start gap-2">
          <CbxIcon name="shield" :size="15" class="shrink-0 mt-0.5" />
          <span>已启用<strong>「同步下发 Telegram 官方裸 IP 段回指路由」</strong>：联动时自动为主路由注入 9 段官方 CIDR 回指与转发放行（关闭或撤回时按标识精准回收）。</span>
        </div>

        <div class="space-y-2">
          <div class="text-xs font-bold cbx-text-main flex items-center justify-between">
            <span>预计下发的变更明细 ({{ (app.hostPreviewModal.items || []).length }} 项)</span>
            <span v-if="app.hostPreviewModal.router_host" class="text-[11px] font-mono cbx-text-muted tabular-nums">
              主路由: {{ app.hostPreviewModal.router_host }}
            </span>
          </div>
          <ol class="space-y-2">
            <li
              v-for="(item, idx) in (app.hostPreviewModal.items || [])"
              :key="idx"
              class="p-3 rounded-xl cbx-sub-card text-xs cbx-text-main font-mono leading-relaxed break-words flex items-start gap-2.5"
            >
              <span class="px-1.5 py-0.5 rounded-md cbx-badge-info text-[11px] font-bold tabular-nums shrink-0">{{ idx + 1 }}</span>
              <span class="flex-1 min-w-0">{{ item }}</span>
            </li>
          </ol>
        </div>

        <div v-if="app.hostPreviewModal.rollback_note" class="p-3 rounded-xl cbx-sub-card text-xs cbx-text-sub leading-relaxed flex items-start gap-2">
          <CbxIcon name="withdraw" :size="15" class="shrink-0 mt-0.5" />
          <span><strong>一键撤回承诺：</strong>{{ app.hostPreviewModal.rollback_note }}</span>
        </div>
      </div>

      <!-- Footer -->
      <div class="flex items-center justify-end gap-2 pt-2 border-t" style="border-color: var(--cbx-border-sub);">
        <button
          type="button"
          @click="close"
          class="px-4 py-2 rounded-xl cbx-btn-ghost text-xs font-bold cursor-pointer min-h-[38px]"
        >
          关闭预览
        </button>
      </div>
    </div>
  </dialog>
</template>

<script setup>
import { inject, ref, watch, onMounted, onUnmounted, nextTick } from 'vue'
import CbxIcon from '../CbxIcon.vue'

const app = inject('cubexApp')
const dialogRef = ref(null)

function close() {
  if (app?.closeHostPreviewModal) {
    app.closeHostPreviewModal()
  } else if (app?.hostPreviewModal) {
    app.hostPreviewModal.visible = false
  }
}

function handleBackdropClick(e) {
  if (e.target === dialogRef.value) {
    close()
  }
}

watch(
  () => app?.hostPreviewModal?.visible,
  async (visible) => {
    await nextTick()
    const el = dialogRef.value
    if (!el) return
    if (visible && !el.open) {
      el.showModal()
    } else if (!visible && el.open) {
      el.close()
    }
  },
  { immediate: true }
)

onMounted(async () => {
  await nextTick()
  const el = dialogRef.value
  if (el && app?.hostPreviewModal?.visible && !el.open) {
    el.showModal()
  }
})

onUnmounted(() => {
  const el = dialogRef.value
  if (el?.open) el.close()
})
</script>
