<template>
  <dialog
    ref="dialogRef"
    closedby="any"
    aria-labelledby="portable-export-title"
    class="modern-dialog w-[95vw] sm:w-[92vw] max-w-2xl p-0 bg-transparent border-0"
    @cancel.prevent="close"
  >
    <div class="cbx-modal-shell p-5 sm:p-6 max-h-[88dvh] flex flex-col space-y-4">
      <!-- Header -->
      <div class="flex items-start justify-between gap-3 border-b pb-3" style="border-color: var(--cbx-border-sub);">
        <div class="flex items-center gap-3 min-w-0">
          <span class="p-2.5 rounded-2xl cbx-badge-info border inline-flex items-center justify-center shrink-0">
            <CbxIcon name="globe" :size="20" />
          </span>
          <div class="min-w-0">
            <h1 id="portable-export-title" class="text-base sm:text-lg font-bold cbx-text-main truncate">
              随身同源配置导出 (扫码即用)
            </h1>
            <p class="text-xs cbx-text-muted mt-0.5 truncate font-tabular">
              独立令牌保护 · 已剥离网关 TProxy / TUN 绑定与本机回环节点，外出切换 4G/5G 秒连
            </p>
          </div>
        </div>
        <button
          type="button"
          @click="close"
          aria-label="关闭随身配置导出弹窗"
          class="cbx-btn-ghost min-w-[36px] min-h-[36px] px-2.5 py-1.5 rounded-xl text-sm font-bold transition cursor-pointer shrink-0 flex items-center justify-center cbx-touch-extend"
        >
          ✕
        </button>
      </div>

      <!-- Loading -->
      <div v-if="state.loading" class="py-12 text-center text-sm cbx-text-sub flex flex-col items-center gap-2">
        <CbxIcon name="refresh" :size="22" class="animate-spin" style="color: var(--cbx-accent-fg);" />
        <span>正在生成随身同源订阅入口与二维码...</span>
      </div>

      <!-- Error -->
      <div v-else-if="state.error" class="p-4 rounded-xl cbx-badge-danger border text-xs leading-relaxed">
        {{ state.error }}
      </div>

      <!-- Body -->
      <div v-else class="space-y-3.5 overflow-y-auto pr-1 flex-1">
        <!-- 非局域网明文 HTTP 高危安全告警 -->
        <div
          v-if="isNonLANPlainHTTP"
          data-testid="portable-http-warning"
          class="p-3 rounded-xl cbx-badge-danger border text-xs leading-relaxed flex items-start gap-2.5"
        >
          <CbxIcon name="shield" :size="16" class="shrink-0 mt-0.5" />
          <div class="space-y-1 min-w-0">
            <div class="font-bold">高危安全提示：当前检测到非局域网明文 HTTP 暴露风险</div>
            <p class="opacity-95">
              公网/DDNS 域名下明文传输含令牌（Token）的随身订阅链接易被中间人截获。建议配置 HTTPS 反向代理后，在下方访问基址填写 <code class="font-mono px-1 rounded bg-black/20">https://...</code> 再扫码分发，或使用完随时点击「轮换令牌」。
            </p>
          </div>
        </div>

        <!-- 家庭 Wi-Fi 缓存与零环路使用指引 -->
        <div class="p-3 rounded-xl cbx-badge-ok border text-xs leading-relaxed flex items-start gap-2.5">
          <CbxIcon name="bolt" :size="16" class="shrink-0 mt-0.5" />
          <div class="space-y-1 min-w-0">
            <div class="font-semibold">
              已同步同源节点 <span class="font-mono font-bold tabular-nums">{{ state.usable_nodes }}</span> 个
              <span v-if="state.filtered_local_nodes > 0" class="opacity-90">
                （已自动剔除 <span class="font-mono font-bold tabular-nums">{{ state.filtered_local_nodes }}</span> 个本机/私网级联前置节点防外出失联）
              </span>
            </div>
            <p class="opacity-90">
              局域网扫码导入手机后，建议先在家庭 Wi-Fi 下开启连接更新一次以完成 MRS/SRS 规则集本地缓存，外出切换 5G 或外网即可离线秒开；回到家中 Wi-Fi 亦自动绕过私有网段防环路。
            </p>
          </div>
        </div>

        <!-- 开关与令牌状态条 -->
        <div class="p-3 rounded-xl cbx-sub-card flex flex-wrap items-center justify-between gap-2.5">
          <div class="flex items-center gap-2 min-w-0">
            <span
              class="px-2 py-0.5 rounded-lg text-[11px] font-bold border"
              :class="state.enabled ? 'cbx-badge-ok' : 'cbx-badge-danger'"
            >
              {{ state.enabled ? '令牌服务已启用' : '令牌服务已停用' }}
            </span>
            <span class="text-xs cbx-text-muted font-mono tabular-nums truncate">
              连续 5 次错码自动触发防爆破冷却 (429)
            </span>
          </div>
          <div class="flex items-center gap-2 shrink-0">
            <button
              type="button"
              data-testid="portable-rotate-btn"
              @click="app.rotatePortableSubToken"
              :disabled="state.busy"
              class="min-h-[38px] px-3 py-1.5 rounded-xl cbx-btn-ghost text-xs font-semibold cursor-pointer disabled:opacity-50 inline-flex items-center gap-1.5"
            >
              <CbxIcon name="refresh" :size="14" :class="state.busy ? 'animate-spin' : ''" />
              <span>轮换令牌</span>
            </button>
            <button
              type="button"
              data-testid="portable-toggle-btn"
              @click="app.togglePortableSubEnabled"
              :disabled="state.busy"
              class="min-h-[38px] px-3 py-1.5 rounded-xl text-xs font-bold cursor-pointer disabled:opacity-50 border transition"
              :class="state.enabled ? 'cbx-badge-danger' : 'cbx-btn-primary text-white border-transparent'"
            >
              {{ state.enabled ? '停用导出' : '启用导出' }}
            </button>
          </div>
        </div>

        <!-- 客户端格式切换 -->
        <div class="grid grid-cols-2 sm:grid-cols-4 gap-2" role="tablist" aria-label="客户端配置格式">
          <button
            v-for="fmt in formatOptions"
            :key="fmt.id"
            type="button"
            role="tab"
            :aria-selected="selectedFormat === fmt.id"
            :data-testid="`portable-fmt-${fmt.id}`"
            @click="selectedFormat = fmt.id"
            class="min-h-[42px] px-2.5 py-2 rounded-xl text-xs font-bold border transition cursor-pointer text-center"
            :class="selectedFormat === fmt.id ? 'cbx-btn-primary text-white border-transparent shadow-sm' : 'cbx-btn-ghost cbx-text-sub'"
          >
            {{ fmt.label }}
          </button>
        </div>

        <!-- 主体两栏：左二维码 + 右访问基址与复制链接 -->
        <div class="grid grid-cols-1 sm:grid-cols-[auto_1fr] gap-4 items-center p-3.5 rounded-2xl cbx-sub-card">
          <div class="flex flex-col items-center justify-center gap-1.5 mx-auto">
            <div
              class="p-3 rounded-2xl bg-white shadow-inner border border-slate-200/80 flex items-center justify-center"
              style="width: 176px; height: 176px;"
            >
              <svg
                v-if="qrResult && state.enabled"
                data-testid="portable-qr-svg"
                xmlns="http://www.w3.org/2000/svg"
                :viewBox="qrResult.viewBox"
                shape-rendering="crispEdges"
                role="img"
                :aria-label="`${currentFormatLabel} 随身订阅二维码`"
                class="w-full h-full block"
              >
                <rect :width="qrResult.totalSize" :height="qrResult.totalSize" fill="#ffffff" />
                <path :d="qrResult.pathData" fill="#0f172a" />
              </svg>
              <div v-else class="text-xs text-slate-500 text-center px-2 font-medium">
                {{ state.enabled ? '链接过长或不可用' : '导出服务已停用' }}
              </div>
            </div>
            <span v-if="qrResult && state.enabled" class="text-[11px] font-mono cbx-text-muted tabular-nums">
              QR V{{ qrResult.version }}-{{ qrResult.eccLevel }} ({{ qrResult.size }}×{{ qrResult.size }})
            </span>
          </div>

          <div class="space-y-3 min-w-0">
            <!-- 可覆盖访问基址（适配 HTTPS 反代场景） -->
            <div class="space-y-1">
              <div class="flex items-center justify-between gap-2">
                <label for="portable-base-url-input" class="text-xs font-semibold cbx-text-main">
                  访问基址 (支持填写 HTTPS 反代域名)
                </label>
                <button
                  v-if="baseUrlInput !== state.base_url"
                  type="button"
                  @click="baseUrlInput = state.base_url"
                  class="text-[11px] font-semibold cursor-pointer underline"
                  style="color: var(--cbx-accent-fg);"
                >
                  恢复检测地址
                </button>
              </div>
              <input
                id="portable-base-url-input"
                v-model.trim="baseUrlInput"
                type="url"
                placeholder="例如 https://home.example.com"
                class="w-full min-h-[42px] px-3 py-2 rounded-xl text-xs font-mono outline-none"
              />
            </div>

            <!-- 生成订阅链接与复制按钮 -->
            <div class="space-y-1.5">
              <div class="text-xs font-semibold cbx-text-main flex items-center justify-between gap-2">
                <span>{{ currentFormatLabel }} 随身订阅链接</span>
                <span role="status" class="text-[11px] font-bold" style="color: var(--cbx-accent-fg);">
                  {{ copyStatusText }}
                </span>
              </div>
              <div class="flex items-stretch gap-2">
                <input
                  id="portable-export-url"
                  type="text"
                  readonly
                  :value="activeExportUrl"
                  @focus="$event.target.select()"
                  class="flex-1 min-w-0 min-h-[42px] px-3 py-2 rounded-xl text-xs font-mono outline-none select-all"
                  aria-label="随身同源订阅完整地址"
                />
                <button
                  type="button"
                  data-testid="portable-copy-btn"
                  @click="copyExportUrl"
                  aria-label="复制随身同源订阅链接"
                  class="min-h-[42px] px-3.5 py-2 rounded-xl cbx-btn-primary text-white text-xs font-bold cursor-pointer shrink-0 inline-flex items-center gap-1.5 active:scale-95 transition"
                >
                  <CbxIcon name="clipboard" :size="14" />
                  <span>复制</span>
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Footer -->
      <div class="flex items-center justify-end gap-2 pt-2 border-t" style="border-color: var(--cbx-border-sub);">
        <button
          type="button"
          @click="close"
          class="px-4 py-2 rounded-xl cbx-btn-ghost text-xs font-bold cursor-pointer min-h-[40px]"
        >
          关闭
        </button>
      </div>
    </div>
  </dialog>
</template>

<script setup>
import { computed, inject, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import CbxIcon from '../CbxIcon.vue'
import { renderQRCodeSVG } from '../../utils/qrcode.js'
import { copyTextToClipboard } from '../../utils/clipboard.js'

const app = inject('cubexApp')
const dialogRef = ref(null)
const selectedFormat = ref('mihomo')
const baseUrlInput = ref('')
const copyStatusText = ref('')
let copyResetTimer = null
let pressedOutside = false

const state = computed(() => app?.portableExportModal || reactive({
  visible: false,
  loading: false,
  busy: false,
  error: '',
  enabled: true,
  token: '',
  base_url: '',
  non_lan_plain_http: false,
  usable_nodes: 0,
  filtered_local_nodes: 0,
}))

const formatOptions = [
  { id: 'mihomo', label: 'Mihomo / Clash', path: '/sub/clash' },
  { id: 'singbox', label: 'sing-box v1.14+', path: '/sub/singbox' },
  { id: 'karing', label: 'Karing', path: '/sub/karing' },
  { id: 'shadowrocket', label: 'Shadowrocket', path: '/sub/shadowrocket' },
]

const currentFormatObj = computed(() => formatOptions.find(f => f.id === selectedFormat.value) || formatOptions[0])
const currentFormatLabel = computed(() => currentFormatObj.value.label)

watch(
  () => state.value.base_url,
  (val) => {
    if (val && !baseUrlInput.value) {
      baseUrlInput.value = val
    }
  },
  { immediate: true }
)

const normalizedBaseUrl = computed(() => {
  const raw = String(baseUrlInput.value || state.value.base_url || window.location.origin || '').trim()
  return raw.replace(/\/+$/, '')
})

const activeExportUrl = computed(() => {
  const base = normalizedBaseUrl.value
  const tok = String(state.value.token || '').trim()
  if (!base || !tok) return ''
  return `${base}${currentFormatObj.value.path}?token=${encodeURIComponent(tok)}`
})

function isPrivateOrLANHost(hostname) {
  const h = String(hostname || '').toLowerCase().replace(/^\[|\]$/g, '')
  if (!h || h === 'localhost' || h === '127.0.0.1' || h === '::1') return true
  if (h.endsWith('.local') || h.endsWith('.lan') || h.endsWith('.internal')) return true
  if (/^10\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(h)) return true
  if (/^192\.168\.\d{1,3}\.\d{1,3}$/.test(h)) return true
  if (/^169\.254\.\d{1,3}\.\d{1,3}$/.test(h)) return true
  const m172 = h.match(/^172\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/)
  if (m172 && Number(m172[1]) >= 16 && Number(m172[1]) <= 31) return true
  return false
}

const isNonLANPlainHTTP = computed(() => {
  const target = normalizedBaseUrl.value || window.location.origin
  try {
    const u = new URL(target)
    if (u.protocol === 'https:') return false
    if (u.protocol === 'http:') {
      if (!isPrivateOrLANHost(u.hostname)) return true
      // 若用户输入保持内网域名但通过外部 HTTP 访问，且后端判定当前浏览器请求来自公网 HTTP，也保持告警
      if (normalizedBaseUrl.value === String(state.value.base_url || '').replace(/\/+$/, '') && state.value.non_lan_plain_http) {
        return true
      }
      return false
    }
  } catch {
    return Boolean(state.value.non_lan_plain_http)
  }
  return Boolean(state.value.non_lan_plain_http)
})

const qrResult = computed(() => {
  if (!activeExportUrl.value || !state.value.enabled) return null
  try {
    return renderQRCodeSVG(activeExportUrl.value, { margin: 2 })
  } catch {
    return null
  }
})

async function copyExportUrl() {
  if (!activeExportUrl.value) return
  const ok = await copyTextToClipboard(activeExportUrl.value)
  if (copyResetTimer) clearTimeout(copyResetTimer)
  const msg = ok ? '已复制链接' : '复制失败'
  copyStatusText.value = copyStatusText.value === msg ? msg + '\u00A0' : msg
  if (app?.showToast) {
    app.showToast(ok ? '已复制随身同源订阅链接' : '复制失败，请手动选中复制', ok ? 'success' : 'error')
  }
  copyResetTimer = setTimeout(() => {
    copyStatusText.value = ''
  }, 2200)
}

function close() {
  if (app?.closePortableExportModal) {
    app.closePortableExportModal()
  } else if (app?.portableExportModal) {
    app.portableExportModal.visible = false
  }
}

function isPointerOutsideDialog(e, el) {
  const r = el.getBoundingClientRect()
  return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
}

function handlePointerDown(e) {
  const el = dialogRef.value
  if (!el || 'closedBy' in HTMLDialogElement.prototype) return
  pressedOutside = isPointerOutsideDialog(e, el)
}

function handlePointerUp(e) {
  const el = dialogRef.value
  if (!el || 'closedBy' in HTMLDialogElement.prototype) return
  if (pressedOutside && isPointerOutsideDialog(e, el)) {
    close()
  }
  pressedOutside = false
}

watch(
  () => state.value.visible,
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

onMounted(() => {
  const el = dialogRef.value
  if (!el) return
  if (state.value.visible && !el.open) {
    el.showModal()
  }
  if (!('closedBy' in HTMLDialogElement.prototype)) {
    el.addEventListener('pointerdown', handlePointerDown)
    el.addEventListener('pointerup', handlePointerUp)
  }
})

onUnmounted(() => {
  if (copyResetTimer) clearTimeout(copyResetTimer)
  const el = dialogRef.value
  if (el) {
    el.removeEventListener('pointerdown', handlePointerDown)
    el.removeEventListener('pointerup', handlePointerUp)
    if (el.open) el.close()
  }
})
</script>
