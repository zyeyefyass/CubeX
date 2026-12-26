<template>
  <dialog
    ref="dialogRef"
    closedby="any"
    aria-labelledby="backup-migration-title"
    class="modern-dialog w-[95vw] sm:w-[92vw] max-w-xl p-0 bg-transparent border-0"
    @cancel.prevent="closeModal"
    @pointerdown="handlePointerDown"
    @pointerup="handlePointerUp"
  >
    <div class="cbx-modal-shell p-5 sm:p-6 max-h-[88dvh] flex flex-col gap-4">
      <!-- Header -->
      <div class="flex items-start justify-between gap-3 border-b pb-3" style="border-color: var(--cbx-border-sub);">
        <div class="flex items-center gap-3 min-w-0">
          <span class="p-2 rounded-xl cbx-badge-info border inline-flex items-center justify-center shrink-0">
            <CbxIcon name="archive" :size="18" />
          </span>
          <div class="min-w-0">
            <h1 id="backup-migration-title" class="text-base sm:text-lg font-bold cbx-text-main truncate">
              整机配置备份与跨架构迁移 (.cubex-backup.json)
            </h1>
            <p class="text-xs cbx-text-muted mt-0.5 truncate">
              AES-256-GCM 加密换机无损保留密钥 · 无口令模式自动脱敏分享
            </p>
          </div>
        </div>
        <button
          type="button"
          data-testid="backup-v2-close-btn"
          aria-label="关闭迁移备份弹窗"
          @click="closeModal"
          class="cbx-btn-ghost min-w-[36px] min-h-[36px] px-2.5 py-1.5 rounded-xl text-sm font-bold cursor-pointer shrink-0 flex items-center justify-center"
        >
          ✕
        </button>
      </div>

      <!-- Mode Tabs -->
      <div class="grid grid-cols-2 gap-1.5 p-1 rounded-xl cbx-sub-card text-xs">
        <button
          type="button"
          data-testid="backup-v2-tab-export"
          @click="activeTab = 'export'; statusErr = ''; statusOk = ''"
          :class="activeTab === 'export' ? 'cbx-btn-primary font-bold' : 'cbx-btn-ghost font-semibold'"
          class="py-2 px-3 rounded-lg transition cursor-pointer"
        >
          导出配置 (.cubex-backup.json)
        </button>
        <button
          type="button"
          data-testid="backup-v2-tab-import"
          @click="activeTab = 'import'; statusErr = ''; statusOk = ''"
          :class="activeTab === 'import' ? 'cbx-btn-primary font-bold' : 'cbx-btn-ghost font-semibold'"
          class="py-2 px-3 rounded-lg transition cursor-pointer"
        >
          导入恢复迁移包
        </button>
      </div>

      <!-- Tab 1: Export -->
      <div v-if="activeTab === 'export'" class="space-y-3.5 overflow-y-auto pr-1 flex-1 min-h-0">
        <div class="grid grid-cols-2 gap-2">
          <button
            type="button"
            data-testid="backup-export-mode-enc"
            @click="exportMode = 'encrypted'; statusErr = ''"
            :class="exportMode === 'encrypted' ? 'cbx-badge-ok border-2 font-bold' : 'cbx-btn-ghost border font-semibold'"
            class="p-3 rounded-xl text-left text-xs transition cursor-pointer space-y-1"
          >
            <div class="flex items-center gap-1.5">
              <CbxIcon name="lock" :size="14" />
              <span>加密换机模式</span>
            </div>
            <div class="text-[11px] opacity-85">无损保留订阅链接与节点密钥，适合换机还原</div>
          </button>

          <button
            type="button"
            data-testid="backup-export-mode-share"
            @click="exportMode = 'share'; includeHostCreds = false; statusErr = ''"
            :class="exportMode === 'share' ? 'cbx-badge-info border-2 font-bold' : 'cbx-btn-ghost border font-semibold'"
            class="p-3 rounded-xl text-left text-xs transition cursor-pointer space-y-1"
          >
            <div class="flex items-center gap-1.5">
              <CbxIcon name="share" :size="14" />
              <span>无口令脱敏分享</span>
            </div>
            <div class="text-[11px] opacity-85">所有凭据自动替换为 ******，仅共享分流策略</div>
          </button>
        </div>

        <div v-if="exportMode === 'encrypted'" class="space-y-3 p-3.5 rounded-xl border" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
          <div class="space-y-1.5">
            <label for="backup-export-passphrase" class="block text-xs font-bold cbx-text-main">设置恢复口令（至少 6 位字符）</label>
            <input
              id="backup-export-passphrase"
              v-model="exportPassphrase"
              type="password"
              autofocus
              minlength="6"
              placeholder="请输入不少于 6 位的恢复口令"
              class="w-full h-10 px-3 rounded-xl text-xs font-mono border focus:outline-none"
              style="border-color: var(--cbx-border); background: var(--cbx-surface);"
            />
          </div>
          <div class="space-y-1.5">
            <label for="backup-export-passphrase2" class="block text-xs font-bold cbx-text-main">确认恢复口令</label>
            <input
              id="backup-export-passphrase2"
              v-model="exportPassphraseConfirm"
              type="password"
              minlength="6"
              placeholder="再次输入以确认口令一致"
              class="w-full h-10 px-3 rounded-xl text-xs font-mono border focus:outline-none"
              style="border-color: var(--cbx-border); background: var(--cbx-surface);"
            />
          </div>
          <label class="flex items-start gap-2 text-xs cbx-text-sub cursor-pointer select-none pt-1">
            <input
              v-model="includeHostCreds"
              data-testid="backup-include-host-creds"
              type="checkbox"
              class="mt-0.5 rounded accent-cyan-500 cursor-pointer"
            />
            <span>包含主路由联动凭据（RouterOS / 爱快 / OpenWrt 密码，默认关闭）</span>
          </label>
        </div>

        <div v-else class="p-3 rounded-xl cbx-badge-info border text-xs leading-relaxed">
          无口令脱敏模式将导出明文 JSON（标记 <code class="font-mono">desensitized: true</code>），订阅地址、节点密码及主路由凭据全部自动抹除，可安全发给他人排障。
        </div>

        <div v-if="statusErr" class="p-3 rounded-xl cbx-badge-danger border text-xs">{{ statusErr }}</div>
        <div v-if="statusOk" class="p-3 rounded-xl cbx-badge-ok border text-xs">{{ statusOk }}</div>

        <div class="flex items-center justify-end gap-2 pt-2 border-t" style="border-color: var(--cbx-border-soft);">
          <button type="button" @click="closeModal" class="px-4 py-2 rounded-xl cbx-btn-ghost text-xs font-semibold cursor-pointer">取消</button>
          <button
            type="button"
            data-testid="backup-v2-export-submit"
            :disabled="busy"
            @click="submitExport"
            class="px-4 py-2 rounded-xl cbx-btn-primary text-xs font-bold cursor-pointer disabled:opacity-50 inline-flex items-center gap-1.5"
          >
            <CbxIcon :name="busy ? 'refresh' : 'download'" :size="14" :class="busy ? 'animate-spin' : ''" />
            <span>{{ busy ? '正在加密打包...' : '立即导出 (.cubex-backup.json)' }}</span>
          </button>
        </div>
      </div>

      <!-- Tab 2: Import -->
      <div v-else class="space-y-3.5 overflow-y-auto pr-1 flex-1 min-h-0">
        <label
          class="flex flex-col items-center justify-center p-4 rounded-xl border-2 border-dashed cursor-pointer text-center gap-1.5 transition hover:opacity-90"
          style="border-color: var(--cbx-border-strong); background: var(--cbx-surface-sub);"
        >
          <CbxIcon name="upload" :size="20" style="color: var(--cbx-accent-fg);" />
          <span class="text-xs font-bold cbx-text-main">
            {{ selectedFileName ? `已选择: ${selectedFileName}` : '点击选择 .cubex-backup.json 备份文件' }}
          </span>
          <span class="text-[11px] cbx-text-muted">导入前自动留存快照并经双核预检，异常自动原子回滚</span>
          <input
            ref="fileInputRef"
            data-testid="backup-v2-file-input"
            type="file"
            accept=".json,.cubex-backup.json,application/json"
            @change="handleFileSelect"
            class="hidden"
          />
        </label>

        <div v-if="detectedMeta" class="p-3 rounded-xl border text-xs space-y-1.5"
          :class="detectedMeta.encrypted ? 'cbx-badge-ok' : 'cbx-badge-info'">
          <div class="font-bold">
            {{ detectedMeta.encrypted ? '检测到 AEAD 加密换机备份包' : '检测到无口令脱敏分享包' }}
          </div>
          <div class="text-[11px] opacity-90 font-mono tabular-nums">
            来源版本: {{ detectedMeta.version || '--' }} · 来源架构: {{ detectedMeta.arch || '--' }}
          </div>
          <div v-if="detectedMeta.desensitized && !detectedMeta.encrypted" class="text-[11px] opacity-95">
            仅恢复规则与策略组结构，绝不以 <code class="font-mono">******</code> 覆盖本机既有真实订阅链接与节点密钥。
          </div>
        </div>

        <div v-if="detectedMeta?.encrypted" class="space-y-1.5">
          <label for="backup-import-passphrase" class="block text-xs font-bold cbx-text-main">输入恢复口令进行解密</label>
          <input
            id="backup-import-passphrase"
            v-model="importPassphrase"
            type="password"
            autofocus
            placeholder="请输入导出时设置的恢复口令"
            class="w-full h-10 px-3 rounded-xl text-xs font-mono border focus:outline-none"
            style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);"
          />
        </div>

        <div v-if="statusErr" class="p-3 rounded-xl cbx-badge-danger border text-xs">{{ statusErr }}</div>
        <div v-if="statusOk" class="p-3 rounded-xl cbx-badge-ok border text-xs">{{ statusOk }}</div>

        <div class="flex items-center justify-end gap-2 pt-2 border-t" style="border-color: var(--cbx-border-soft);">
          <button type="button" @click="closeModal" class="px-4 py-2 rounded-xl cbx-btn-ghost text-xs font-semibold cursor-pointer">取消</button>
          <button
            type="button"
            data-testid="backup-v2-import-submit"
            :disabled="busy || !rawFileText"
            @click="submitImport"
            class="px-4 py-2 rounded-xl cbx-btn-primary text-xs font-bold cursor-pointer disabled:opacity-50 inline-flex items-center gap-1.5"
          >
            <CbxIcon :name="busy ? 'refresh' : 'upload'" :size="14" :class="busy ? 'animate-spin' : ''" />
            <span>{{ busy ? '正在校验并恢复...' : '验证并恢复配置' }}</span>
          </button>
        </div>
      </div>
    </div>
  </dialog>
</template>

<script setup>
import { inject, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import CbxIcon from '../CbxIcon.vue'
import { apiFetch } from '../../utils/apiFetch'

const app = inject('cubexApp')
const dialogRef = ref(null)
const fileInputRef = ref(null)
const activeTab = ref(app.backupMigrationModal?.mode || 'export')
const exportMode = ref('encrypted')
const exportPassphrase = ref('')
const exportPassphraseConfirm = ref('')
const includeHostCreds = ref(false)
const importPassphrase = ref('')
const selectedFileName = ref('')
const rawFileText = ref('')
const detectedMeta = ref(null)
const busy = ref(false)
const statusErr = ref('')
const statusOk = ref('')
let pressedOutside = false

function isOutsideDialog(e) {
  const dlg = dialogRef.value
  if (!dlg) return false
  const rect = dlg.getBoundingClientRect()
  return e.clientX < rect.left || e.clientX > rect.right || e.clientY < rect.top || e.clientY > rect.bottom
}

function handlePointerDown(e) {
  pressedOutside = isOutsideDialog(e)
}

function handlePointerUp(e) {
  if (pressedOutside && isOutsideDialog(e)) {
    closeModal()
  }
  pressedOutside = false
}

function closeModal() {
  if (dialogRef.value?.open) {
    dialogRef.value.close()
  }
  app.closeBackupMigrationModal()
}

watch(
  () => app.backupMigrationModal?.mode,
  (mode) => {
    if (mode === 'export' || mode === 'import') {
      activeTab.value = mode
    }
  }
)

onMounted(async () => {
  await nextTick()
  if (dialogRef.value && !dialogRef.value.open) {
    dialogRef.value.showModal()
  }
})

onUnmounted(() => {
  if (dialogRef.value?.open) {
    dialogRef.value.close()
  }
})

async function submitExport() {
  statusErr.value = ''
  statusOk.value = ''
  if (exportMode.value === 'encrypted') {
    if (!exportPassphrase.value || exportPassphrase.value.length < 6) {
      statusErr.value = '加密换机模式下恢复口令至少需要 6 位字符'
      return
    }
    if (exportPassphrase.value !== exportPassphraseConfirm.value) {
      statusErr.value = '两次输入的恢复口令不一致'
      return
    }
  }
  busy.value = true
  try {
    const pass = exportMode.value === 'encrypted' ? exportPassphrase.value : ''
    const res = await apiFetch('/api/v1/system/backup/v2/export', {
      method: 'POST',
      json: {
        passphrase: pass,
        include_host_creds: exportMode.value === 'encrypted' ? Boolean(includeHostCreds.value) : false
      },
      timeoutMs: 60000
    })
    if (!res.ok) {
      const errData = await res.json().catch(() => ({}))
      throw new Error(errData?.error || `导出失败 (${res.status})`)
    }
    const blob = await res.blob()
    const disp = res.headers?.get?.('Content-Disposition') || ''
    const fnMatch = disp.match(/filename="?([^";]+)"?/i)
    const filename = (fnMatch && fnMatch[1]) ? fnMatch[1] : 'cubex-backup.cubex-backup.json'
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    a.click()
    URL.revokeObjectURL(url)
    statusOk.value = exportMode.value === 'encrypted'
      ? '已生成加密迁移包 (.cubex-backup.json)，请妥善保管恢复口令。'
      : '已生成无口令脱敏分享包 (.cubex-backup.json)。'
    app.showToast(statusOk.value)
  } catch (e) {
    statusErr.value = e?.message || '导出失败'
  } finally {
    busy.value = false
  }
}

async function handleFileSelect(ev) {
  statusErr.value = ''
  statusOk.value = ''
  const file = ev.target.files?.[0]
  if (!file) return
  if (file.size > 8 * 1024 * 1024) {
    statusErr.value = '备份文件超过 8 MiB 安全限制'
    return
  }
  selectedFileName.value = file.name
  try {
    const text = await file.text()
    const parsed = JSON.parse(text)
    if (parsed?.format !== 'cubex-backup-v1') {
      throw new Error('不支持的文件格式，请选择有效的 .cubex-backup.json 文件')
    }
    rawFileText.value = text
    detectedMeta.value = {
      encrypted: Boolean(parsed.encrypted),
      desensitized: Boolean(parsed.desensitized),
      version: parsed.version || '',
      arch: parsed.arch || ''
    }
  } catch (e) {
    rawFileText.value = ''
    detectedMeta.value = null
    statusErr.value = e?.message || '无法解析备份文件'
  }
}

async function submitImport() {
  statusErr.value = ''
  statusOk.value = ''
  if (!rawFileText.value) {
    statusErr.value = '请先选择有效的 .cubex-backup.json 文件'
    return
  }
  if (detectedMeta.value?.encrypted && !importPassphrase.value) {
    statusErr.value = '请输入导出时设置的恢复口令'
    return
  }
  busy.value = true
  try {
    const res = await apiFetch('/api/v1/system/backup/v2/import', {
      method: 'POST',
      json: {
        backup_json: rawFileText.value,
        passphrase: detectedMeta.value?.encrypted ? importPassphrase.value : ''
      },
      timeoutMs: 60000
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok || !data?.ok) {
      throw new Error(data?.error || `恢复失败 (${res.status})`)
    }
    const items = Array.isArray(data.restored_items) ? data.restored_items.join('、') : ''
    statusOk.value = `迁移恢复成功！已还原 ${items}${data.arch_normalized ? `（已从 ${data.source_arch} 自动对齐至 ${data.target_arch}）` : ''}`
    app.showToast(statusOk.value)
    await Promise.allSettled([
      app.fetchIR?.(),
      app.fetchHostConfig?.(),
      app.fetchSystemStatus?.(),
      app.fetchFakeIpFilters?.()
    ])
  } catch (e) {
    statusErr.value = e?.message || '备份恢复失败，已自动回滚原配置'
  } finally {
    busy.value = false
  }
}
</script>
