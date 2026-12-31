<template>
  <div v-if="app.showImportModal" @click.self="app.showImportModal = false" class="fixed inset-0 z-50 bg-black/60 flex items-center justify-center p-3 sm:p-4 overflow-y-auto animate-in fade-in">
    <div class="cbx-modal-shell p-5 sm:p-7 max-w-3xl w-full space-y-5 shadow-2xl max-h-[92vh] flex flex-col">
      <!-- Modal Header -->
      <div class="flex items-center justify-between gap-2 pb-3.5 border-b" style="border-color: var(--cbx-border-soft);">
        <div class="flex items-center gap-3 min-w-0">
          <span class="p-2 rounded-xl cbx-badge-info inline-flex items-center justify-center shrink-0">
            <CbxIcon name="bolt" :size="18" />
          </span>
          <div class="min-w-0">
            <h3 class="text-base font-black cbx-text-main flex items-center gap-2 flex-wrap">
              <span>订阅源与自建节点批量导入中枢</span>
              <span class="text-[11px] px-2 py-0.5 rounded-full cbx-badge-info font-mono font-bold">
                Batch Multi-Import
              </span>
            </h3>
            <p class="text-[11px] cbx-text-sub mt-0.5">支持每行一条、直接指定名称，实时智能解析并一键合并挂载到核心代理集群</p>
          </div>
        </div>
        <button @click="app.showImportModal = false" class="cbx-btn-ghost px-3 py-1.5 rounded-xl text-sm font-bold shrink-0 cursor-pointer" aria-label="关闭导入弹窗">✕</button>
      </div>

      <!-- 3-Segment Navigation Capsule -->
      <div class="flex flex-wrap sm:flex-nowrap gap-1 p-1 cbx-sub-card text-xs font-mono shrink-0">
        <button @click="app.subModalTab = 'sub'" :class="['flex-1 min-w-[120px] py-2 px-2 rounded-lg font-bold transition flex items-center justify-center gap-1.5 cursor-pointer', app.subModalTab === 'sub' ? 'cbx-btn-primary' : 'cbx-text-sub hover:cbx-text-main']">
          <CbxIcon name="globe" :size="14" />
          <span>批量导入订阅</span>
          <span v-if="app.parsedBatchSubs.length > 0" class="px-1.5 py-0.5 rounded-full text-[11px] cbx-badge-ok font-mono tabular-nums">
            {{ app.parsedBatchSubs.length }}
          </span>
        </button>

        <button @click="app.subModalTab = 'node'" :class="['flex-1 min-w-[120px] py-2 px-2 rounded-lg font-bold transition flex items-center justify-center gap-1.5 cursor-pointer', app.subModalTab === 'node' ? 'cbx-btn-primary' : 'cbx-text-sub hover:cbx-text-main']">
          <CbxIcon name="link" :size="14" />
          <span>批量导入自建节点</span>
          <span v-if="app.parsedBatchNodes.length > 0" class="px-1.5 py-0.5 rounded-full text-[11px] cbx-badge-purple font-mono tabular-nums">
            {{ app.parsedBatchNodes.length }}
          </span>
        </button>

        <button @click="app.subModalTab = 'list'" :class="['flex-1 min-w-[160px] py-2 px-2 rounded-lg font-bold transition flex items-center justify-center gap-1.5 cursor-pointer', app.subModalTab === 'list' ? 'cbx-btn-primary' : 'cbx-text-sub hover:cbx-text-main']">
          <CbxIcon name="clipboard" :size="14" class="shrink-0" />
          <span class="truncate tabular-nums">清单 ({{ app.ir.subscriptions?.length || 0 }} 订阅 · {{ app.customNodes.length }} 节点)</span>
        </button>
      </div>

      <!-- Tab 1: 批量导入订阅 -->
      <div v-if="app.subModalTab === 'sub'" class="space-y-3.5 overflow-y-auto pr-1 flex-1">
        <!-- Format Helper Banner -->
        <div class="p-3 cbx-sub-card text-xs space-y-1.5">
          <div class="font-bold flex items-center gap-1.5 cbx-text-main font-mono">
            <CbxIcon name="clipboard" :size="14" class="shrink-0" />
            <span>多条订阅格式说明 (每行一条，可直接在行内指定自定义名称)：</span>
          </div>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-1.5 text-[11px] font-mono cbx-text-sub pl-1">
            <div>• <span class="cbx-text-main font-bold">名称, 订阅链接</span> (如: <code>香港主力, https://example.com/sub</code>)</div>
            <div>• <span class="cbx-text-main font-bold">名称 | 订阅链接</span> (如: <code>备用专线 | https://example.com/clash</code>)</div>
            <div>• <span class="cbx-text-main font-bold">订阅链接#名称</span> (如: <code>https://example.com/api#日本专线</code>)</div>
            <div>• <span class="cbx-text-main font-bold">直接粘贴纯链接</span> (系统自动按序号命名: <code>订阅源 1, 2...</code>)</div>
          </div>
        </div>

        <!-- Multi-line Textarea -->
        <div>
          <div class="flex flex-wrap items-center justify-between gap-2 text-xs font-semibold cbx-text-main mb-1.5">
            <span class="flex items-center gap-1.5 flex-wrap">
              <span>粘贴订阅源列表 (每行一条)</span>
              <span class="text-[11px] cbx-text-muted font-normal">支持 Clash / sing-box / V2Ray 协议</span>
            </span>
            <span v-if="app.parsedBatchSubs.length > 0" class="font-mono text-xs font-bold flex items-center gap-1">
              <span class="cbx-text-sub inline-flex items-center gap-1"><CbxIcon name="bolt" :size="12" /><span>实时识别:</span></span>
              <span class="px-2 py-0.5 rounded border cbx-badge-ok tabular-nums">{{ app.parsedBatchSubs.length }} 条有效订阅</span>
            </span>
          </div>

          <textarea v-model="app.batchSubText" rows="6"
            placeholder="每行一条配置订阅链接。支持直接在行内指定自定义标签，例如：&#10;业务分流-A, https://example.com/sub/profile1&#10;业务分流-B | https://example.com/sub/profile2&#10;https://example.com/sub/profile3#专属通道"
            class="w-full p-3 text-xs font-mono outline-none shadow-inner resize-y leading-relaxed" />
        </div>

        <!-- Real-time Live Preview List -->
        <div v-if="app.parsedBatchSubs.length > 0" class="space-y-1.5 cbx-sub-card p-3">
          <div class="text-[11px] font-bold cbx-text-main flex items-center justify-between font-mono">
            <span class="tabular-nums inline-flex items-center gap-1"><CbxIcon name="bolt" :size="12" /><span>实时解析预览 (共 {{ app.parsedBatchSubs.length }} 条订阅将一次性合并导入)：</span></span>
            <span class="cbx-text-muted text-[11px]">单次原子热重载 · 零频闪</span>
          </div>
          <div class="max-h-36 overflow-y-auto space-y-1.5 pr-1 font-mono text-[11px]">
            <div v-for="(item, idx) in app.parsedBatchSubs" :key="idx" class="flex items-center justify-between gap-2 p-2 cbx-sub-card">
              <div class="flex items-center gap-2 truncate">
                <span class="cbx-text-muted text-[11px] w-5 text-right shrink-0 tabular-nums">{{ idx + 1 }}.</span>
                <span class="px-2 py-0.5 rounded border cbx-badge-info text-xs font-bold shrink-0 inline-flex items-center gap-1">
                  <CbxIcon name="plane" :size="11" /><span>{{ item.name }}</span>
                </span>
                <span class="cbx-text-sub truncate text-[11px]">{{ item.url }}</span>
              </div>
            </div>
          </div>
        </div>

        <!-- Actions -->
        <div class="flex flex-wrap gap-2 pt-2 border-t" style="border-color: var(--cbx-border-soft);">
          <button @click="app.submitBatchSubs" :disabled="app.parsedBatchSubs.length === 0 || app.batchImportingSubs"
            class="flex-1 min-w-[180px] py-2.5 px-4 rounded-xl cbx-btn-primary font-bold text-xs active:scale-95 transition flex items-center justify-center gap-1.5 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer">
            <CbxIcon v-if="app.batchImportingSubs" name="refresh" :size="14" class="animate-spin" />
            <CbxIcon v-else name="rocket" :size="14" />
            <span class="tabular-nums">{{ app.batchImportingSubs ? '正在并发拉取并解析所有订阅...' : `立即一键导入 (${app.parsedBatchSubs.length} 条订阅源)` }}</span>
          </button>
          <button v-if="app.batchSubText" @click="app.batchSubText = ''" class="px-3.5 py-2.5 rounded-xl cbx-btn-ghost text-xs font-semibold transition cursor-pointer">
            清空
          </button>
          <button @click="app.showImportModal = false" class="px-4 py-2.5 rounded-xl cbx-btn-ghost text-xs font-semibold transition cursor-pointer">
            取消
          </button>
        </div>
      </div>

      <!-- Tab 2: 批量导入自建单节点 -->
      <div v-else-if="app.subModalTab === 'node'" class="space-y-3.5 overflow-y-auto pr-1 flex-1">
        <!-- Format Helper Banner -->
        <div class="p-3 cbx-sub-card text-xs space-y-1.5">
          <div class="font-bold flex items-center gap-1.5 cbx-text-main font-mono">
            <CbxIcon name="clipboard" :size="14" class="shrink-0" />
            <span>多条自建节点格式说明 (每行一条，可直接在行内指定自定义名称)：</span>
          </div>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-1.5 text-[11px] font-mono cbx-text-sub pl-1">
            <div>• <span class="cbx-text-main font-bold">自定义标签, 节点链接</span> (如: <code>节点A, 协议://...</code>)</div>
            <div>• <span class="cbx-text-main font-bold">自定义标签 | 节点链接</span> (如: <code>节点C | 协议://...</code>)</div>
            <div>• <span class="cbx-text-main font-bold">节点链接#自定义标签</span> (如: <code>协议://...#节点D</code>)</div>
            <div>• <span class="cbx-text-main font-bold">直接粘贴单节点链接</span> (支持 ss / vmess / vless / trojan / hy2 / tuic / socks5 / http(s))</div>
          </div>
        </div>

        <!-- Multi-line Textarea -->
        <div>
          <div class="flex flex-wrap items-center justify-between gap-2 text-xs font-semibold cbx-text-main mb-1.5">
            <span class="flex items-center gap-1.5 flex-wrap">
              <span>粘贴自建节点列表 (每行一条)</span>
              <span class="text-[11px] cbx-text-muted font-normal">支持 Shadowsocks, VMess, VLESS, Trojan, Hysteria2, TUIC</span>
            </span>
            <span v-if="app.parsedBatchNodes.length > 0" class="font-mono text-xs font-bold flex items-center gap-1">
              <span class="cbx-text-sub inline-flex items-center gap-1"><CbxIcon name="bolt" :size="12" /><span>实时识别:</span></span>
              <span class="px-2 py-0.5 rounded border cbx-badge-purple tabular-nums">{{ app.parsedBatchNodes.length }} 个有效节点</span>
            </span>
          </div>

          <textarea v-model="app.batchNodeText" rows="6"
            placeholder="每行一条自建节点链接，支持指定自定义名称与本地前置。例如：&#10;节点A, 协议://凭据@域名:端口#别名&#10;本地前置 | socks5://127.0.0.1:35230#SOCKS5&#10;HTTP代理, http://账号:密码@域名:8080#HTTP"
            class="w-full p-3 text-xs font-mono outline-none shadow-inner resize-y leading-relaxed" />
        </div>

        <!-- Optional Chained Proxy Dialer Hop -->
        <div class="p-3 cbx-sub-card flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs">
          <div class="min-w-0">
            <div class="font-bold cbx-text-main">前置中转跳板（链式代理 · 可选）</div>
            <div class="text-[11px] cbx-text-muted">适合「国内/机场节点中转 + 自建纯净住宅 IP 落地」</div>
          </div>
          <select
            v-model="app.batchNodeDialerProxy"
            aria-label="选择批量导入自建节点的前置中转跳板"
            class="h-9 px-2.5 rounded-lg text-xs font-mono border focus:outline-none sm:w-56 shrink-0"
            style="border-color: var(--cbx-border); background: var(--cbx-surface);"
          >
            <option value="">无中转（直连出站）</option>
            <optgroup v-if="app.chainHopOptions?.groups?.length" label="策略组中转">
              <option v-for="g in app.chainHopOptions.groups" :key="'bg-'+g" :value="g">{{ g }}</option>
            </optgroup>
            <optgroup v-if="app.chainHopOptions?.nodes?.length" label="指定实体节点中转">
              <option v-for="n in app.chainHopOptions.nodes" :key="'bn-'+n" :value="n">{{ n }}</option>
            </optgroup>
          </select>
        </div>

        <!-- Real-time Live Preview List -->
        <div v-if="app.parsedBatchNodes.length > 0" class="space-y-1.5 cbx-sub-card p-3">
          <div class="text-[11px] font-bold cbx-text-main flex items-center justify-between font-mono">
            <span class="tabular-nums inline-flex items-center gap-1"><CbxIcon name="bolt" :size="12" /><span>实时解析预览 (共 {{ app.parsedBatchNodes.length }} 个节点将合并导入并归入「自建」集群)：</span></span>
            <span class="cbx-text-muted text-[11px]">单次原子热重载 · 自动去重</span>
          </div>
          <div class="max-h-36 overflow-y-auto space-y-1.5 pr-1 font-mono text-[11px]">
            <div v-for="(item, idx) in app.parsedBatchNodes" :key="idx" class="flex items-center justify-between gap-2 p-2 cbx-sub-card">
              <div class="flex items-center gap-2 truncate">
                <span class="cbx-text-muted text-[11px] w-5 text-right shrink-0 tabular-nums">{{ idx + 1 }}.</span>
                <span class="px-1.5 py-0.5 rounded border cbx-badge-purple text-[11px] font-bold shrink-0 uppercase">
                  {{ item.protocol }}
                </span>
                <span class="px-2 py-0.5 rounded cbx-badge-info border text-xs font-bold shrink-0 truncate max-w-[140px] inline-flex items-center gap-1">
                  <CbxIcon name="link" :size="11" class="shrink-0" /><span class="truncate">{{ item.name }}</span>
                </span>
                <span class="cbx-text-sub truncate text-[11px]">{{ item.link }}</span>
              </div>
            </div>
          </div>
        </div>

        <!-- Actions -->
        <div class="flex flex-wrap gap-2 pt-2 border-t" style="border-color: var(--cbx-border-soft);">
          <button @click="app.submitBatchNodes" :disabled="app.parsedBatchNodes.length === 0 || app.batchAddingNodes"
            class="flex-1 min-w-[180px] py-2.5 px-4 rounded-xl cbx-btn-primary font-bold text-xs active:scale-95 transition flex items-center justify-center gap-1.5 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer">
            <CbxIcon v-if="app.batchAddingNodes" name="refresh" :size="14" class="animate-spin" />
            <CbxIcon v-else name="plus" :size="14" />
            <span class="tabular-nums">{{ app.batchAddingNodes ? '正在添加自建节点并重载核心...' : `立即一键添加 (${app.parsedBatchNodes.length} 个节点)` }}</span>
          </button>
          <button v-if="app.batchNodeText" @click="app.batchNodeText = ''" class="px-3.5 py-2.5 rounded-xl cbx-btn-ghost text-xs font-semibold transition cursor-pointer">
            清空
          </button>
          <button @click="app.showImportModal = false" class="px-4 py-2.5 rounded-xl cbx-btn-ghost text-xs font-semibold transition cursor-pointer">
            取消
          </button>
        </div>
      </div>

      <!-- Tab 3: 订阅源与自建节点清单 -->
      <div v-else class="space-y-3.5 pt-1 max-h-[60vh] overflow-y-auto pr-1 flex-1">
        <!-- Subscriptions list -->
        <div class="space-y-2">
          <div class="text-xs font-bold cbx-text-main flex items-center justify-between gap-2 flex-wrap">
            <span class="flex items-center gap-1.5">
              <CbxIcon name="plane" :size="14" style="color: var(--cbx-accent-fg);" />
              <span>已保存订阅源</span>
              <span class="cbx-badge-ok border px-1.5 py-0.2 rounded font-mono text-[11px] tabular-nums">{{ app.ir.subscriptions?.length || 0 }} 个</span>
            </span>
            <button @click="app.updateAllSubscriptions" class="cbx-btn-ghost px-2.5 py-1 rounded-lg text-[11px] font-mono flex items-center gap-1.5 font-bold cursor-pointer">
              <CbxIcon name="refresh" :size="12" />
              <span>并发拉取全部订阅源最新节点</span>
            </button>
          </div>

          <div v-if="app.lastSpeedTestErrorSummary" class="p-3 rounded-xl border cbx-badge-warn text-[11px] flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2 min-w-0">
              <CbxIcon name="alert" :size="14" class="shrink-0" />
              <span class="break-words">{{ app.lastSpeedTestErrorSummary }}</span>
            </div>
            <div class="flex items-center gap-1.5 shrink-0">
              <button type="button" @click="app.showImportModal = false; app.showLogsModal = true" class="px-2.5 py-1 rounded-lg cbx-btn-ghost font-semibold cursor-pointer whitespace-nowrap">查看错误日志</button>
              <button type="button" @click="app.lastSpeedTestErrorSummary = ''" class="px-1.5 py-1 rounded-lg cbx-btn-ghost cursor-pointer" aria-label="关闭测速诊断提示">✕</button>
            </div>
          </div>

          <div v-if="app.subBatchFailures && app.subBatchFailures.length > 0" class="p-3 rounded-xl border cbx-badge-warn text-[11px] space-y-1">
            <div class="font-bold">部分订阅拉取异常（共 {{ app.subBatchFailures.length }} 个，已保留原可用节点）：</div>
            <div v-for="(fail, fIdx) in app.subBatchFailures" :key="fail.id || fIdx" class="opacity-95">
              [{{ fail.name || fail.domain }}] {{ fail.hint || fail.error }}
            </div>
          </div>

          <div v-if="app.ir.subscriptions && app.ir.subscriptions.length > 0" class="space-y-3">
            <div v-for="sub in app.ir.subscriptions" :key="sub.id"
              class="cbx-sub-card transition-all p-3.5 space-y-2.5">
              <!-- Top Row: Name, count, status, health & actions -->
              <div class="flex items-start justify-between gap-2 flex-wrap">
                <div class="flex items-center gap-1.5 flex-wrap min-w-0">
                  <span class="text-xs font-black cbx-text-main flex items-center gap-1.5 truncate">
                    <CbxIcon name="plane" :size="13" class="shrink-0" style="color: var(--cbx-accent-fg);" />
                    <span class="truncate">{{ sub.name }}</span>
                  </span>
                  <span class="text-[11px] px-2 py-0.5 rounded-full font-mono cbx-badge-info border font-bold shrink-0 tabular-nums">
                    {{ sub.node_count || 0 }} 节点
                  </span>
                  <span :class="['text-[11px] px-1.5 py-0.5 rounded-full font-mono border shrink-0', sub.enabled ? 'cbx-badge-ok' : 'cbx-btn-ghost']">
                    {{ sub.enabled ? '● 启用' : '○ 停用' }}
                  </span>
                  <span v-if="app.subHealthMap[sub.id || sub.name]?.text" :class="['text-[11px] px-1.5 py-0.5 rounded-full font-mono font-bold border shrink-0 inline-flex items-center gap-1', app.subHealthMap[sub.id || sub.name]?.class]">
                    <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="app.subHealthMap[sub.id || sub.name]?.dotClass || 'bg-slate-400'"></span>
                    <span>{{ app.subHealthMap[sub.id || sub.name]?.text }}</span>
                  </span>
                  <span
                    v-if="sub.last_status === 'error' || sub.last_status === 'circuit_broken'"
                    :class="['text-[11px] px-1.5 py-0.5 rounded-full font-mono font-bold border shrink-0', sub.last_status === 'circuit_broken' ? 'cbx-badge-warn' : 'cbx-badge-danger']"
                  >
                    {{ sub.last_status === 'circuit_broken' ? '防暴跌保底' : '拉取失败' }}
                  </span>
                </div>

                <div class="flex items-center gap-1.5 shrink-0 flex-wrap justify-end w-full sm:w-auto font-mono">
                  <button @click="app.runSubSpeedTest(sub.id)" :disabled="app.subSpeedTesting[sub.id]" title="仅对该订阅源测速诊断"
                    class="px-2 py-1 rounded-lg cbx-badge-ok border text-xs cursor-pointer inline-flex items-center justify-center">
                    <CbxIcon name="bolt" :size="13" :class="{ 'animate-spin': app.subSpeedTesting[sub.id] }" />
                  </button>
                  <button @click="app.updateSubscription(sub.id)" title="更新此订阅" class="px-2 py-1 rounded-lg cbx-btn-ghost text-xs cursor-pointer inline-flex items-center justify-center">
                    <CbxIcon name="refresh" :size="13" />
                  </button>
                  <button
                    v-if="(app.subSnapshotCounts[sub.id] || 0) > 0"
                    type="button"
                    @click="app.openSubRollbackDialog(sub)"
                    title="从历史快照一键回退"
                    class="px-2 py-1 rounded-lg cbx-badge-warn border text-[11px] font-bold cursor-pointer inline-flex items-center justify-center tabular-nums whitespace-nowrap shrink-0"
                  >回退({{ app.subSnapshotCounts[sub.id] }})</button>
                  <button @click="app.toggleSubAutoUpdate(sub)" :title="sub.auto_update === false ? '当前仅手动更新，点击开启每 12 小时自动更新' : '每 12 小时自动更新中，点击切换为仅手动更新'" :class="['px-2 py-1 rounded-lg border text-[11px] font-bold cursor-pointer inline-flex items-center gap-1 whitespace-nowrap shrink-0', sub.auto_update === false ? 'cbx-btn-ghost' : 'cbx-badge-ok']">
                    <CbxIcon name="clock" :size="12" />
                    <span>{{ sub.auto_update === false ? '手动' : '12h自动' }}</span>
                  </button>
                  <button @click="app.toggleSubscription(sub.id, !sub.enabled)" :title="sub.enabled ? '停用此订阅' : '启用此订阅'" class="px-2 py-1 rounded-lg cbx-btn-ghost text-xs cursor-pointer inline-flex items-center justify-center">
                    <CbxIcon :name="sub.enabled ? 'eye' : 'eye-off'" :size="13" />
                  </button>
                  <button @click="app.deleteSubscription(sub.id)" title="删除此订阅" class="px-2 py-1 rounded-lg cbx-badge-danger border text-xs cursor-pointer inline-flex items-center justify-center">
                    <CbxIcon name="trash" :size="13" />
                  </button>
                </div>
              </div>

              <div
                v-if="sub.last_status === 'error' || sub.last_status === 'circuit_broken'"
                class="px-2.5 py-1.5 rounded-lg border text-[11px] leading-relaxed break-words flex flex-wrap items-center gap-1.5"
                :class="sub.last_status === 'circuit_broken' ? 'cbx-badge-warn' : 'cbx-badge-danger'"
              >
                <span class="font-bold">{{ app.SUB_ERR_LABELS[sub.last_error_category] || '拉取异常' }}：</span>
                <span>{{ sub.last_error_hint || sub.last_error_message }}</span>
                <button
                  v-if="sub.last_error_http === 403 || sub.last_error_category === 'http_403' || sub.last_error_category === 'waf_blocked'"
                  type="button"
                  @click="app.subModalTab = 'node'"
                  class="px-2 py-0.5 rounded-md cbx-btn-ghost border text-[11px] font-bold cursor-pointer whitespace-nowrap"
                >
                  改用手动/本地节点导入 ↗
                </button>
              </div>

              <!-- Telemetry Progress Bar & Data -->
              <div class="cbx-sub-card p-2.5 space-y-1.5">
                <div class="flex items-center justify-between text-[11px] font-mono flex-wrap gap-1">
                  <span class="cbx-text-sub">
                    剩余流量: <strong class="cbx-text-main tabular-nums">{{ app.subQuotaMap[sub.id || sub.name]?.remStr }}</strong>
                    <span class="cbx-text-muted tabular-nums" v-if="app.subQuotaMap[sub.id || sub.name]?.hasQuota"> / {{ app.subQuotaMap[sub.id || sub.name]?.totalStr }}</span>
                  </span>
                  <span :class="['px-1.5 py-0.5 rounded font-bold border tabular-nums', app.formatExpire(sub.expire_at).badgeClass]">
                    {{ app.subMetaMap[sub.id]?.expireObj?.text }}
                  </span>
                </div>

                <div class="w-full cbx-progress-track rounded-full h-1.5 overflow-hidden">
                  <div :class="['h-full rounded-full transition-all duration-500', app.subQuotaMap[sub.id || sub.name]?.barClass]"
                       :style="{ width: (app.subQuotaMap[sub.id || sub.name]?.percent || 0) + '%' }"></div>
                </div>

                <div class="flex items-center justify-between text-[11px] cbx-text-muted font-mono flex-wrap gap-1 tabular-nums">
                  <span class="inline-flex items-center gap-1"><CbxIcon name="calendar" :size="11" /><span>重置: {{ app.subMetaMap[sub.id]?.resetInfo }}</span></span>
                  <span class="inline-flex items-center gap-1"><CbxIcon name="clock" :size="11" /><span>更新于: {{ app.subMetaMap[sub.id]?.timeAgo }}</span></span>
                </div>
              </div>

              <!-- Regional distribution & Drawer toggle -->
              <div class="flex items-center justify-between text-[11px] font-mono pt-0.5 flex-wrap gap-2">
                <div class="flex items-center gap-1 flex-wrap">
                  <span class="cbx-text-muted">地区:</span>
                  <span v-for="reg in app.getSubRegions(sub).slice(0, 4)" :key="reg.name" class="px-1.5 py-0.5 rounded cbx-btn-ghost tabular-nums">
                    {{ reg.flag }} {{ reg.count }}
                  </span>
                </div>
                <button @click="app.toggleSubDrawer(sub.id)" class="font-bold underline cursor-pointer tabular-nums" style="color: var(--cbx-accent-fg);">
                  {{ app.isSubDrawerExpanded(sub.id) ? '收起详情' : `展开节点 (${sub.node_count || 0})` }}
                </button>
              </div>

              <!-- Modal In-place Drawer -->
              <div v-if="app.isSubDrawerExpanded(sub.id)" class="p-2.5 cbx-sub-card space-y-1.5 max-h-48 overflow-y-auto text-xs font-mono">
                <div v-for="(node, nIdx) in (app.subNodesMap[sub.id] || [])" :key="node.name"
                  class="p-2 cbx-sub-card flex items-center justify-between gap-1.5 flex-wrap sm:flex-nowrap">
                  <div class="flex items-center gap-1.5 min-w-0 truncate">
                    <span class="cbx-text-muted text-[11px] shrink-0 tabular-nums">{{ nIdx + 1 }}.</span>
                    <span class="text-[11px] px-1.5 py-0.2 rounded uppercase cbx-badge-info border font-bold shrink-0">{{ node.type }}</span>
                    <span v-if="node.ports || node.mport" class="text-[11px] px-1 py-0.2 rounded font-mono cbx-badge-warn border shrink-0 inline-flex items-center gap-0.5" :title="'端口跳跃: ' + (node.ports || node.mport)"><CbxIcon name="bolt" :size="10" /><span>跳跃</span></span>
                    <span class="cbx-text-main text-[11px] truncate">{{ node.name }}</span>
                  </div>
                  <div class="flex items-center gap-1.5 shrink-0">
                    <span
                      :class="['px-1.5 py-0.5 rounded text-[11px] font-bold border tabular-nums', app.getNodeDelayClass(node.delay, node.delay_status)]"
                      :title="app.getNodeDelayTooltip(node.delay, node.delay_status, node.delay_text)"
                    >
                      {{ node.delay > 0 ? app.formatNodeDelayLabel(node.delay, node.delay_status) : (node.delay_text || '未测速') }}
                    </span>
                    <button @click="app.setNodeAsPrimaryOutbound(node.name)" class="px-2 py-0.5 rounded cbx-badge-ok border text-[11px] font-bold cursor-pointer">
                      设为出口
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <div v-else class="text-xs cbx-text-muted p-4 text-center border border-dashed rounded-xl" style="border-color: var(--cbx-border-soft);">
            暂无保存的订阅源，点击「批量导入订阅」即可添加。
          </div>
        </div>

        <!-- Custom nodes list -->
        <div class="space-y-2 pt-2 border-t" style="border-color: var(--cbx-border-soft);">
          <div class="text-xs font-bold cbx-text-main flex items-center justify-between">
            <span class="flex items-center gap-1.5">
              <CbxIcon name="link" :size="14" style="color: var(--cbx-accent-fg);" />
              <span>自建单节点清单</span>
              <span class="cbx-badge-purple border px-1.5 py-0.2 rounded font-mono text-[11px] tabular-nums">{{ app.customNodes.length }} 个</span>
            </span>
          </div>

          <div v-if="app.customNodes.length > 0" class="space-y-2">
            <div v-for="node in app.customNodes" :key="node.name" class="p-2.5 cbx-sub-card flex flex-col sm:flex-row sm:items-center justify-between gap-2">
              <div class="min-w-0 flex-1">
                <div class="text-xs font-bold cbx-text-main flex items-center gap-1.5 flex-wrap">
                  <span class="text-[11px] px-1.5 py-0.5 rounded uppercase font-mono cbx-badge-purple border shrink-0">
                    {{ node.type }}
                  </span>
                  <span v-if="node.ports || node.mport" class="text-[11px] px-1.5 py-0.5 rounded font-mono cbx-badge-info border inline-flex items-center gap-1 shrink-0">
                    <CbxIcon name="bolt" :size="11" />
                    <span>跳频: {{ node.ports || node.mport }}</span>
                  </span>
                  <span v-if="node.dialer_proxy || node.raw_config?.['dialer-proxy']" class="text-[11px] px-1.5 py-0.5 rounded font-mono cbx-badge-info border shrink-0">
                    链式 → {{ node.dialer_proxy || node.raw_config?.['dialer-proxy'] }}
                  </span>
                  <span
                    v-if="app.nodeExitTestMap?.[node.name]"
                    class="text-[11px] px-1.5 py-0.5 rounded font-mono border shrink-0 tabular-nums"
                    :class="app.nodeExitTestMap[node.name].ok ? 'cbx-badge-ok' : 'cbx-badge-danger'"
                  >
                    {{ app.nodeExitTestMap[node.name].text }}
                  </span>
                  <span class="truncate">{{ node.name }}</span>
                </div>
                <div class="text-[11px] cbx-text-muted font-mono truncate mt-0.5 tabular-nums">{{ node.server }}:{{ node.port }}</div>
              </div>
              <div class="flex items-center gap-1.5 shrink-0 flex-wrap justify-end">
                <button
                  type="button"
                  @click="app.testNodeExit(node)"
                  :disabled="Boolean(app.nodeExitTestingMap?.[node.name])"
                  class="h-8 px-2.5 rounded-lg text-[11px] font-semibold cbx-btn-ghost border cursor-pointer disabled:opacity-50 whitespace-nowrap"
                >
                  {{ app.nodeExitTestingMap?.[node.name] ? '测速中...' : '测出口' }}
                </button>
                <select
                  :value="node.dialer_proxy || node.raw_config?.['dialer-proxy'] || ''"
                  @change="app.updateNodeDialerProxy(node, $event.target.value)"
                  aria-label="设置前置中转跳板"
                  class="h-8 px-2 rounded-lg text-[11px] font-mono border focus:outline-none max-w-[170px]"
                  style="border-color: var(--cbx-border); background: var(--cbx-surface);"
                >
                  <option value="">直连无中转</option>
                  <optgroup v-if="app.chainHopOptions?.groups?.length" label="策略组">
                    <option v-for="g in app.chainHopOptions.groups" :key="'cg-'+node.name+'-'+g" :value="g">{{ g }}</option>
                  </optgroup>
                  <optgroup v-if="app.chainHopOptions?.nodes?.length" label="实体节点">
                    <option
                      v-for="n in app.chainHopOptions.nodes"
                      :key="'cn-'+node.name+'-'+n"
                      :value="n"
                      :disabled="n === node.name"
                    >{{ n }}</option>
                  </optgroup>
                </select>
                <button @click="app.deleteNode(node.name)" title="删除此节点" class="p-1.5 rounded-lg cbx-badge-danger border text-xs shrink-0 cursor-pointer inline-flex items-center justify-center">
                  <CbxIcon name="trash" :size="13" />
                </button>
              </div>
            </div>
          </div>

          <div v-else class="text-xs cbx-text-muted p-3 text-center border border-dashed rounded-xl" style="border-color: var(--cbx-border-soft);">
            暂无自建单节点，点击「批量导入自建节点」即可导入落地专线。
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { inject, onMounted, onUnmounted } from 'vue'
import CbxIcon from '../CbxIcon.vue'
const app = inject('cubexApp')

function onKeyDown(e) {
  if (e.key === 'Escape' && app?.showImportModal) {
    app.showImportModal = false
  }
}

onMounted(() => window.addEventListener('keydown', onKeyDown))
onUnmounted(() => window.removeEventListener('keydown', onKeyDown))
</script>
