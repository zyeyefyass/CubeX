<template>
  <div class="min-h-[100dvh] flex flex-col w-full max-w-full overflow-x-hidden">
    <!-- 顶部操作栏 -->
    <DeployerTopBar
      :version="bootstrap.version"
      :online="isBackendOnline"
      :mode="deployerMode"
      :current-step="currentStep"
      :has-plan="Boolean(deployPlan)"
      :has-job="Boolean(activeJob)"
      :color-mode="colorMode"
      @select-step="currentStep = $event"
      @open-doctor="openDoctorModal"
      @toggle-theme="toggleColorMode"
    />

    <!-- 文档流离线降级横幅（绝不 fixed 遮挡顶栏 · DoD #3） -->
    <div
      v-if="!isBackendOnline"
      role="status"
      aria-live="polite"
      class="shrink-0 w-full px-4 sm:px-6 py-2.5 border-b flex items-center justify-between gap-3 text-xs"
      style="background: var(--cbx-danger-bg); border-color: var(--cbx-danger-border); color: var(--cbx-danger-fg);"
    >
      <div class="flex items-center gap-2 min-w-0 font-mono tabular-nums">
        <span class="cbx-dot" style="background: var(--cbx-danger-fg);" aria-hidden="true"></span>
        <span class="font-semibold shrink-0">离线静态快照 · 等待重连</span>
        <span class="cbx-text-sub truncate hidden sm:inline">后端连接暂时中断，界面已锁定为只读保护态（自动重连尝试 {{ offlineRetryCount }} 次）</span>
      </div>
      <button type="button" @click="checkHeartbeat" class="px-2.5 py-1 rounded-md cbx-btn-ghost text-xs font-semibold shrink-0 cursor-pointer">
        立即重连
      </button>
    </div>

    <!-- 主内容视区 -->
    <main class="flex-1 w-full max-w-6xl mx-auto px-4 sm:px-6 py-6 space-y-6">
      <!-- 独立模式启动令牌解锁门禁 -->
      <section v-if="authRequired && !authenticated" class="max-w-md mx-auto cbx-card p-6 space-y-4">
        <div class="flex items-center gap-2.5">
          <CbxIcon name="key" :size="20" style="color: var(--cbx-accent-fg);" />
          <h1 class="text-base font-semibold cbx-text-main">验证部署向导启动令牌</h1>
        </div>
        <p class="text-xs cbx-text-sub leading-relaxed">
          独立部署模式下需要输入一次性的安全口令。请把终端启动画面里显示的 64 位口令粘贴到下面：
        </p>
        <form action="/api/v1/deployer/auth/session" method="POST" @submit.prevent="onSubmitBootToken" class="space-y-4">
          <div class="space-y-1.5">
            <label for="deployer-boot-token" class="block text-xs font-semibold cbx-text-main">
              一次性安全口令 <span aria-hidden="true" style="color: var(--cbx-danger-fg);">*</span>
            </label>
            <input
              id="deployer-boot-token"
              v-model="bootTokenInput"
              name="token"
              type="password"
              required
              autocomplete="one-time-code"
              autocorrect="off"
              autocapitalize="none"
              spellcheck="false"
              :aria-invalid="Boolean(authError)"
              aria-describedby="boot-token-help"
              placeholder="粘贴终端显示的 64 位口令"
              class="w-full px-3 py-2 text-xs font-mono"
              @input="authError = ''"
            />
            <p id="boot-token-help" class="text-[11px] font-mono" :style="{ color: authError ? 'var(--cbx-danger-fg)' : 'var(--cbx-text-muted)' }">
              {{ authError || '验证通过后仅在本次浏览器会话中有效，密码用完就清、绝不存硬盘。' }}
            </p>
          </div>
          <button type="submit" :disabled="authenticating" class="w-full py-2 rounded-lg cbx-btn-primary text-xs font-semibold cursor-pointer disabled:opacity-50 whitespace-nowrap">
            {{ authenticating ? '正在验证口令...' : '进入部署向导' }}
          </button>
        </form>
      </section>

      <!-- 已鉴权主工作台：左 8 列编排流 + 右 4 列实时底座快照 -->
      <div v-else class="grid grid-cols-1 lg:grid-cols-12 gap-5 items-start">
        <div class="lg:col-span-8 space-y-5 min-w-0">
          <!-- 全局错误提示条 -->
          <div
            v-if="actionError"
            role="alert"
            aria-live="polite"
            class="p-3.5 rounded-lg cbx-badge-danger flex items-center justify-between gap-3 text-xs font-medium"
          >
            <div class="flex items-center gap-2 min-w-0">
              <CbxIcon name="alert" :size="16" class="shrink-0" />
              <span>{{ actionError }}</span>
            </div>
            <button type="button" @click="actionError = ''" class="text-xs font-mono underline shrink-0 cursor-pointer">关闭</button>
          </div>

          <!-- 阶段 1 & 2：底座选择 + 目标参数与预检 -->
          <section v-if="currentStep <= 2" class="cbx-card p-5 sm:p-6 space-y-6">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b pb-4" style="border-color: var(--cbx-border-soft);">
              <div>
                <div class="flex items-center gap-2 flex-wrap">
                  <h1 class="text-base sm:text-lg font-semibold cbx-text-main">选择主路由并检查环境</h1>
                  <span class="cbx-dot-badge font-mono whitespace-nowrap">
                    <span class="cbx-dot" style="background: var(--cubex-primary);" aria-hidden="true"></span>
                    <span>三大主路由一键共生自愈</span>
                  </span>
                </div>
                <p class="text-xs cbx-text-sub mt-1">支持自动检测并联动 RouterOS / 爱快 iKuai / OpenWrt 三大主路由，配好分流回指与断网秒级逃生保护</p>
              </div>
              <span class="text-xs font-mono tabular-nums cbx-text-muted">步骤 {{ currentStep }} / 5</span>
            </div>

            <!-- 三大主路由单选矩阵 -->
            <fieldset class="space-y-2.5">
              <legend class="text-xs font-semibold cbx-text-main mb-2">1. 选择目标主路由系统</legend>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                <label
                  v-for="plat in routerPlatforms"
                  :key="plat.id"
                  class="p-3.5 rounded-lg border flex items-start gap-3 cursor-pointer transition-colors"
                  :style="{
                    background: targetForm.platform === plat.id ? 'var(--cbx-active-pill)' : 'var(--cbx-surface-sub)',
                    borderColor: targetForm.platform === plat.id ? 'var(--cubex-primary)' : 'var(--cbx-border)',
                  }"
                >
                  <input
                    type="radio"
                    name="platform"
                    :value="plat.id"
                    :checked="targetForm.platform === plat.id"
                    class="mt-1 shrink-0"
                    @change="onChoosePlatform(plat.id)"
                  />
                  <img :src="plat.logo" :alt="plat.name" class="w-6 h-6 object-contain shrink-0 mt-0.5" />
                  <div class="min-w-0 flex-1">
                    <div class="text-xs sm:text-sm font-semibold cbx-text-main">{{ plat.name }}</div>
                    <div class="text-[11px] cbx-text-sub mt-0.5">{{ plat.subtitle }}</div>
                    <div class="text-[10px] font-mono cbx-text-muted mt-1">{{ plat.storageHint }}</div>
                  </div>
                </label>
              </div>
            </fieldset>

            <!-- 目标连接与拓扑配置表单 -->
            <form
              id="deployer-preflight-form"
              aria-labelledby="preflight-form-heading"
              action="/api/v1/deployer/preflight"
              method="POST"
              @submit.prevent="onSubmitPreflightAndPlan"
              class="space-y-4 pt-2 border-t"
              style="border-color: var(--cbx-border-soft);"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <h2 id="preflight-form-heading" class="text-xs font-semibold cbx-text-main">
                  2. 配置 {{ selectedPlatformMeta.name }} 连接与网络参数
                </h2>
                <div v-if="selectedPlatformMeta.supportsLocal" class="flex items-center gap-2">
                  <input
                    id="local-mode-toggle"
                    v-model="targetForm.local_mode"
                    name="local_mode"
                    type="checkbox"
                    class="w-4 h-4 cursor-pointer"
                  />
                  <label for="local-mode-toggle" class="text-xs font-medium cbx-text-main cursor-pointer">
                    在当前本机/容器内直接编排
                  </label>
                </div>
              </div>

              <!-- 远端或主路由凭据输入区 -->
              <div
                v-if="!targetForm.local_mode || targetForm.platform === 'ikuai' || targetForm.platform === 'openwrt'"
                class="grid grid-cols-1 sm:grid-cols-2 gap-3.5"
              >
                <div class="space-y-1">
                  <label for="field-host" class="block text-xs font-medium cbx-text-main">
                    目标宿主机 / 主路由 IP <span aria-hidden="true" style="color: var(--cbx-danger-fg);">*</span>
                  </label>
                  <input
                    id="field-host"
                    ref="hostInputRef"
                    v-model="targetForm.host"
                    name="host"
                    type="text"
                    required
                    autocorrect="off"
                    autocapitalize="none"
                    spellcheck="false"
                    :aria-invalid="Boolean(fieldErrors.host)"
                    placeholder="动态探测或输入局域网 IP"
                    class="w-full px-3 py-2 text-xs font-mono tabular-nums"
                    @blur="validateHostField"
                    @input="fieldErrors.host = ''"
                  />
                  <span v-if="fieldErrors.host" class="block text-[11px]" style="color: var(--cbx-danger-fg);">{{ fieldErrors.host }}</span>
                </div>

                <div class="space-y-1">
                  <label for="field-port" class="block text-xs font-medium cbx-text-main">
                    {{ selectedPlatformMeta.portLabel }}
                  </label>
                  <input
                    id="field-port"
                    v-model="targetForm.port"
                    name="port"
                    type="text"
                    inputmode="numeric"
                    autocorrect="off"
                    spellcheck="false"
                    class="w-full px-3 py-2 text-xs font-mono tabular-nums"
                  />
                </div>

                <div class="space-y-1">
                  <label for="field-username" class="block text-xs font-medium cbx-text-main">管理员账号</label>
                  <input
                    id="field-username"
                    v-model="targetForm.username"
                    name="username"
                    type="text"
                    autocomplete="username"
                    autocorrect="off"
                    autocapitalize="none"
                    spellcheck="false"
                    class="w-full px-3 py-2 text-xs font-mono"
                  />
                </div>

                <div class="space-y-1">
                  <label for="field-password" class="block text-xs font-medium cbx-text-main">管理密码 (仅内存态使用，绝不落盘)</label>
                  <input
                    id="field-password"
                    v-model="targetForm.password"
                    name="password"
                    type="password"
                    autocomplete="current-password"
                    placeholder="输入 SSH / REST / Web-RPC 密码"
                    class="w-full px-3 py-2 text-xs font-mono"
                  />
                </div>
              </div>

              <!-- 平台专项参数：ROS / 爱快 / OpenWrt 节点 IP 与 PVE CTID -->
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
                <div v-if="['routeros', 'ikuai', 'openwrt', 'pve_lxc'].includes(targetForm.platform)" class="space-y-1">
                  <label for="field-container-ip" class="block text-xs font-medium cbx-text-main">
                    CubeX 节点 IP (198.18.0.0/15 下一跳)
                  </label>
                  <input
                    id="field-container-ip"
                    v-model="targetForm.container_ip"
                    name="container_ip"
                    type="text"
                    autocorrect="off"
                    autocapitalize="none"
                    spellcheck="false"
                    placeholder="确认分配给 CubeX 的静态 IP"
                    class="w-full px-3 py-2 text-xs font-mono tabular-nums"
                  />
                </div>

                <div v-if="targetForm.platform === 'ikuai'" class="space-y-1">
                  <label for="field-isolated-subnet" class="block text-xs font-medium cbx-text-main">
                    可选隔离容器私网段（自动避让主路由网段）
                  </label>
                  <input
                    id="field-isolated-subnet"
                    v-model="targetForm.isolated_subnet"
                    name="isolated_subnet"
                    type="text"
                    autocorrect="off"
                    spellcheck="false"
                    placeholder="预检后自动填入无冲突私网段模板"
                    class="w-full px-3 py-2 text-xs font-mono tabular-nums"
                  />
                </div>

                <div v-if="targetForm.platform === 'pve_lxc'" class="space-y-1">
                  <label for="field-ctid" class="block text-xs font-medium cbx-text-main">
                    指定空闲 CTID (留空自动分配，严禁覆盖已有容器)
                  </label>
                  <input
                    id="field-ctid"
                    v-model="targetForm.ctid"
                    name="ctid"
                    type="text"
                    inputmode="numeric"
                    autocorrect="off"
                    placeholder="留空由 PVE 自动分配空闲编号"
                    class="w-full px-3 py-2 text-xs font-mono tabular-nums"
                  />
                </div>

                <div class="space-y-1">
                  <label for="field-listen-port" class="block text-xs font-medium cbx-text-main">
                    Web 控制台监听端口
                  </label>
                  <input
                    id="field-listen-port"
                    v-model="targetForm.listen_port"
                    name="listen_port"
                    type="text"
                    inputmode="numeric"
                    class="w-full px-3 py-2 text-xs font-mono tabular-nums"
                  />
                </div>
              </div>

              <!-- 双核偏好与防泄露开关 -->
              <div class="flex flex-wrap items-center gap-5 pt-1">
                <div class="flex items-center gap-2">
                  <input id="opt-host-link" v-model="targetForm.enable_host_link" name="enable_host_link" type="checkbox" class="w-4 h-4 cursor-pointer" />
                  <label for="opt-host-link" class="text-xs cbx-text-main cursor-pointer">自动注入 198.18.0.0/15 回指路由</label>
                </div>
                <div class="flex items-center gap-2">
                  <input id="opt-ipv6" v-model="targetForm.enable_ipv6" name="enable_ipv6" type="checkbox" class="w-4 h-4 cursor-pointer" />
                  <label for="opt-ipv6" class="text-xs cbx-text-main cursor-pointer">启用 IPv6 双栈防 DNS 泄露加固</label>
                </div>
              </div>

              <!-- 预检结果列表（1px 分割线，零嵌套卡片） -->
              <div v-if="preflightReport" class="rounded-lg border divide-y" style="border-color: var(--cbx-border);">
                <div class="px-3.5 py-2.5 flex items-center justify-between gap-2 text-xs" style="background: var(--cbx-surface-sub); border-color: var(--cbx-border-soft);">
                  <span class="font-semibold cbx-text-main">环境预检报告 ({{ preflightReport.detected_os || selectedPlatformMeta.name }})</span>
                  <span class="cbx-dot-badge font-mono tabular-nums">
                    <span class="cbx-dot" :style="{ background: preflightReport.ready ? 'var(--cbx-ok-fg)' : 'var(--cbx-danger-fg)' }" aria-hidden="true"></span>
                    <span>{{ preflightReport.ready ? '预检通过' : `${preflightReport.blocker_count} 项阻断` }}</span>
                  </span>
                </div>
                <div v-for="chk in preflightReport.checks" :key="chk.id" class="px-3.5 py-2.5 space-y-1 text-xs" style="border-color: var(--cbx-border-soft);">
                  <div class="flex items-center justify-between gap-2">
                    <span class="font-semibold cbx-text-main flex items-center gap-2">
                      <span
                        class="cbx-dot"
                        :style="{ background: chk.severity === 'blocker' ? 'var(--cbx-danger-fg)' : (chk.severity === 'warning' ? 'var(--cbx-warn-fg)' : 'var(--cbx-ok-fg)') }"
                        aria-hidden="true"
                      ></span>
                      <span>{{ chk.title }}</span>
                    </span>
                    <span class="font-mono text-[11px] cbx-text-muted uppercase">{{ chk.severity }}</span>
                  </div>
                  <p class="cbx-text-sub font-mono">{{ chk.summary }}</p>
                  <p v-if="chk.remediation" class="text-[11px]" style="color: var(--cbx-warn-fg);">修复建议：{{ chk.remediation }}</p>
                </div>
              </div>

              <!-- 操作按钮区：单区唯一 .cbx-btn-primary -->
              <div class="flex flex-wrap items-center justify-end gap-2.5 pt-2">
                <button
                  type="button"
                  :disabled="runningPreflight || !isBackendOnline"
                  @click="onOnlyPreflight"
                  class="px-3.5 py-2 rounded-lg cbx-btn-ghost text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50"
                >
                  <CbxIcon v-if="runningPreflight" name="refresh" :size="14" class="animate-spin" />
                  <CbxIcon v-else name="radar" :size="14" />
                  <span>仅执行只读预检</span>
                </button>
                <button
                  type="submit"
                  :disabled="runningPreflight || buildingPlan || !isBackendOnline"
                  class="px-4 py-2 rounded-lg cbx-btn-primary text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap shrink-0"
                >
                  <CbxIcon v-if="buildingPlan" name="refresh" :size="14" class="animate-spin shrink-0" />
                  <CbxIcon v-else name="rocket" :size="14" class="shrink-0" />
                  <span>{{ buildingPlan ? '正在检查并生成操作清单...' : '检查环境并生成操作清单' }}</span>
                </button>
              </div>
            </form>
          </section>

          <!-- 阶段 3：审阅透明执行计划 -->
          <section v-else-if="currentStep === 3 && deployPlan" class="cbx-card p-5 sm:p-6 space-y-5">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b pb-4" style="border-color: var(--cbx-border-soft);">
              <div>
                <h1 class="text-base sm:text-lg font-semibold cbx-text-main">确认即将执行的操作</h1>
                <p class="text-xs cbx-text-sub mt-1">以下操作会在你确认后按顺序执行；如果中途出错，可一键完整还原</p>
              </div>
              <span class="cbx-dot-badge font-mono tabular-nums whitespace-nowrap">{{ deployPlan.plan_id }}</span>
            </div>

            <div class="rounded-lg border divide-y" style="border-color: var(--cbx-border);">
              <div v-for="(act, idx) in deployPlan.actions" :key="act.step_id" class="p-4 space-y-1.5" style="border-color: var(--cbx-border-soft);">
                <div class="flex items-center justify-between gap-2">
                  <span class="text-xs sm:text-sm font-semibold cbx-text-main font-mono tabular-nums">
                    {{ idx + 1 }}. {{ act.title }}
                  </span>
                  <span class="cbx-dot-badge font-mono whitespace-nowrap shrink-0">
                    <span class="cbx-dot" style="background: var(--cbx-ok-fg);" aria-hidden="true"></span>
                    <span>支持还原</span>
                  </span>
                </div>
                <p class="text-xs cbx-text-sub">{{ act.description }}</p>
                <div v-if="act.command_hint" class="cbx-terminal-box px-3 py-2 text-[11px] font-mono overflow-x-auto">
                  $ {{ act.command_hint }}
                </div>
              </div>
            </div>

            <div class="flex items-center justify-between gap-3 pt-2">
              <button type="button" @click="currentStep = 2" class="px-3.5 py-2 rounded-lg cbx-btn-ghost text-xs font-semibold cursor-pointer whitespace-nowrap shrink-0">
                返回调整参数
              </button>
              <button
                type="button"
                :disabled="startingJob || !isBackendOnline"
                @click="startJob"
                class="px-4 py-2 rounded-lg cbx-btn-primary text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap shrink-0"
              >
                <CbxIcon v-if="startingJob" name="refresh" :size="14" class="animate-spin shrink-0" />
                <CbxIcon v-else name="play" :size="14" class="shrink-0" />
                <span>确认无误 · 立即开始</span>
              </button>
            </div>
          </section>

          <!-- 阶段 4 & 5：实时安装与联动终端 + 失败还原 + 三灯验收 -->
          <section v-else-if="activeJob" class="cbx-card p-5 sm:p-6 space-y-5">
            <div class="flex flex-wrap items-center justify-between gap-3 border-b pb-4" style="border-color: var(--cbx-border-soft);">
              <div>
                <div class="flex items-center gap-2 flex-wrap">
                  <h1 class="text-base sm:text-lg font-semibold cbx-text-main">
                    {{ activeJob.phase === 'completed' ? '部署与网络验收全部通过' : '实时安装与网络验收' }}
                  </h1>
                  <span class="cbx-dot-badge font-mono tabular-nums whitespace-nowrap">
                    <span
                      class="cbx-dot"
                      :style="{
                        background: activeJob.phase === 'completed'
                          ? 'var(--cbx-ok-fg)'
                          : (activeJob.phase === 'failed' ? 'var(--cbx-danger-fg)' : 'var(--cbx-accent-fg)')
                      }"
                      aria-hidden="true"
                    ></span>
                    <span>{{ formatPhaseLabel(activeJob.phase) }} · {{ activeJob.progress_pct }}%</span>
                  </span>
                </div>
                <p class="text-xs cbx-text-sub mt-1 font-mono tabular-nums">任务编号: {{ activeJob.job_id }}</p>
              </div>
            </div>

            <!-- 线性进度条 -->
            <div class="h-2 rounded-full cbx-progress-track overflow-hidden">
              <div
                class="h-full transition-all duration-300"
                :style="{
                  width: `${Math.min(100, Math.max(2, activeJob.progress_pct || 0))}%`,
                  background: activeJob.phase === 'failed' ? 'var(--cbx-danger-fg)' : (activeJob.phase === 'completed' ? 'var(--cbx-ok-fg)' : 'var(--cubex-primary)')
                }"
              ></div>
            </div>

            <!-- 步骤状态列表 -->
            <div class="rounded-lg border divide-y" style="border-color: var(--cbx-border);">
              <div v-for="st in activeJob.steps" :key="st.step_id" class="px-3.5 py-2.5 flex items-center justify-between gap-3 text-xs" style="border-color: var(--cbx-border-soft);">
                <div class="flex items-center gap-2 min-w-0">
                  <span
                    class="cbx-dot shrink-0"
                    :style="{
                      background: st.status === 'succeeded'
                        ? 'var(--cbx-ok-fg)'
                        : (st.status === 'failed' ? 'var(--cbx-danger-fg)' : (st.status === 'running' ? 'var(--cbx-accent-fg)' : 'var(--cbx-text-muted)'))
                    }"
                    aria-hidden="true"
                  ></span>
                  <span class="font-medium cbx-text-main truncate">{{ st.title }}</span>
                </div>
                <span class="font-mono tabular-nums cbx-text-sub shrink-0 whitespace-nowrap">
                  {{ formatStepStatus(st.status) }}<template v-if="st.duration_ms"> ({{ st.duration_ms }}ms)</template>
                </span>
              </div>
            </div>

            <!-- 实时脱敏日志终端 -->
            <div class="cbx-terminal-box p-3.5 max-h-60 overflow-y-auto font-mono text-xs space-y-1">
              <div v-if="logLines.length === 0" class="cbx-term-muted">等待实时日志输出...</div>
              <div v-for="line in logLines" :key="line.seq" class="flex items-start gap-2">
                <span class="cbx-term-muted shrink-0 tabular-nums">[{{ line.time }}]</span>
                <span :class="line.level === 'error' ? 'cbx-term-danger' : 'cbx-term-text'" class="min-w-0 break-words" style="overflow-wrap: break-word; word-break: normal;">{{ line.text }}</span>
              </div>
            </div>

            <!-- 四维三灯闭环验收面板 -->
            <div
              v-if="activeJob.verification"
              class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 divide-y sm:divide-y-0 sm:divide-x rounded-lg border"
              style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);"
            >
              <div v-for="item in verificationCards" :key="item.key" class="p-3.5 space-y-1" style="border-color: var(--cbx-border-soft);">
                <div class="flex items-center justify-between gap-2 text-xs">
                  <span class="font-semibold cbx-text-main flex items-center gap-1.5">
                    <span class="cbx-dot" :style="{ background: item.passed ? 'var(--cbx-ok-fg)' : 'var(--cbx-warn-fg)' }" aria-hidden="true"></span>
                    <span>{{ item.title }}</span>
                  </span>
                  <span v-if="item.latencyMs > 0" class="font-mono tabular-nums text-[11px] cbx-text-sub">{{ item.latencyMs }} ms</span>
                </div>
                <div class="text-[11px] cbx-text-muted truncate" :title="item.detail">{{ item.detail }}</div>
              </div>
            </div>

            <!-- 底部收尾与失败回滚控制 -->
            <div class="flex flex-wrap items-center justify-between gap-3 pt-2">
              <button type="button" @click="currentStep = 1" class="px-3.5 py-2 rounded-lg cbx-btn-ghost text-xs font-semibold cursor-pointer whitespace-nowrap shrink-0">
                安装或联动其他设备
              </button>
              <div class="flex items-center gap-2 shrink-0">
                <button
                  v-if="activeJob.phase === 'failed'"
                  type="button"
                  :disabled="rollingBack || !isBackendOnline"
                  @click="triggerRollback"
                  class="px-3.5 py-2 rounded-lg cbx-badge-danger text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap shrink-0"
                >
                  <CbxIcon name="withdraw" :size="14" class="shrink-0" />
                  <span>{{ rollingBack ? '正在还原清理...' : '一键还原系统设置' }}</span>
                </button>
                <a
                  v-if="activeJob.phase === 'completed'"
                  :href="activeJob.receipt?.panel_url || '/'"
                  class="px-4 py-2 rounded-lg cbx-btn-primary text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap shrink-0"
                >
                  <CbxIcon name="overview" :size="14" class="shrink-0" />
                  <span>进入 CubeX 主后台</span>
                </a>
              </div>
            </div>
          </section>
        </div>

        <!-- 右侧 4 列：当前运行环境信息 -->
        <aside class="lg:col-span-4 space-y-4 min-w-0">
          <div class="cbx-card p-5 space-y-4">
            <div class="flex items-center justify-between gap-2 border-b pb-3" style="border-color: var(--cbx-border-soft);">
              <span class="text-sm font-semibold cbx-text-main">当前运行环境</span>
              <span class="cbx-dot-badge font-mono whitespace-nowrap">实时检测</span>
            </div>

            <div class="divide-y text-xs font-mono tabular-nums" style="border-color: var(--cbx-border-soft);">
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">系统架构</span>
                <span class="cbx-text-main font-semibold">{{ bootstrap.os }} / {{ bootstrap.arch }}</span>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">本机局域网 IP</span>
                <span class="cbx-text-main font-semibold">{{ bootstrap.local_ip || '待探测' }}</span>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">上级主路由 IP</span>
                <span class="cbx-text-main font-semibold">{{ bootstrap.gateway_ip || '待探测' }}</span>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">局域网网段</span>
                <span class="cbx-text-main font-semibold">{{ bootstrap.subnet_cidr || '--' }}</span>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">数据存放模式</span>
                <span class="cbx-text-main font-semibold">{{ bootstrap.storage_layout?.mode === 'single_store' ? '单文件夹集中存放' : (bootstrap.storage_layout?.mode || '单文件夹集中存放') }}</span>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">sing-box 内核</span>
                <span class="cbx-text-main font-semibold">{{ bootstrap.core_versions?.sing_box || '--' }}</span>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">Mihomo 内核</span>
                <span class="cbx-text-main font-semibold">{{ bootstrap.core_versions?.mihomo || '--' }}</span>
              </div>
            </div>

            <div v-if="bootstrap.existing_manifest" class="p-3 rounded-lg border text-xs space-y-1 font-mono" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
              <div class="font-semibold cbx-text-main flex items-center gap-1.5">
                <span class="cbx-dot" style="background: var(--cbx-ok-fg);" aria-hidden="true"></span>
                <span>已检出 install.manifest.json</span>
              </div>
              <div class="cbx-text-sub">平台: {{ bootstrap.existing_manifest.platform_id }} · 版本: {{ bootstrap.existing_manifest.version }}</div>
            </div>
          </div>
        </aside>
      </div>
    </main>

    <!-- 原生 <dialog> 一键体检弹窗 -->
    <DoctorDrawerModal
      :open="doctorModalOpen"
      :loading="loadingDoctor"
      :report="doctorData.report"
      :markdown="doctorData.markdown"
      @close="doctorModalOpen = false"
      @refresh="fetchDoctorReport"
    />
  </div>
</template>

<script setup>
import { ref, reactive, computed } from 'vue'
import CbxIcon from '../src/components/CbxIcon.vue'
import { useColorMode } from '../src/composables/useColorMode'
import DeployerTopBar from './components/DeployerTopBar.vue'
import DoctorDrawerModal from './components/DoctorDrawerModal.vue'
import { PLATFORM_CATALOG, useDeployerState } from './composables/useDeployerState'

const { colorMode, toggleColorMode } = useColorMode()
const routerPlatforms = PLATFORM_CATALOG

const {
  isBackendOnline,
  offlineRetryCount,
  deployerMode,
  authRequired,
  authenticated,
  authError,
  authenticating,
  currentStep,
  runningPreflight,
  buildingPlan,
  startingJob,
  rollingBack,
  loadingDoctor,
  actionError,
  bootstrap,
  targetForm,
  selectedPlatformMeta,
  preflightReport,
  deployPlan,
  activeJob,
  logLines,
  doctorData,
  selectPlatform,
  checkHeartbeat,
  submitSessionToken,
  runPreflight,
  buildDeployPlan,
  startJob,
  triggerRollback,
  fetchDoctorReport,
} = useDeployerState()

const bootTokenInput = ref('')
const doctorModalOpen = ref(false)
const hostInputRef = ref(null)
const fieldErrors = reactive({
  host: '',
})

const verificationCards = computed(() => {
  const v = activeJob.value?.verification
  if (!v) return []
  return [
    { key: 'dom', title: '国内直连', passed: v.domestic_light?.passed, latencyMs: v.domestic_light?.latency_ms || 0, detail: v.domestic_light?.detail || '--' },
    { key: 'prx', title: '双核守护', passed: v.proxy_light?.passed, latencyMs: v.proxy_light?.latency_ms || 0, detail: v.proxy_light?.detail || '--' },
    { key: 'dns', title: 'Fake-IP DNS', passed: v.dns_light?.passed, latencyMs: v.dns_light?.latency_ms || 0, detail: v.dns_light?.detail || '--' },
    { key: 'lnk', title: '主路由联动', passed: v.host_link_light?.passed, latencyMs: 0, detail: v.host_link_light?.detail || '--' },
  ]
})

function onChoosePlatform(id) {
  fieldErrors.host = ''
  selectPlatform(id)
}

function needsHostInput() {
  return !targetForm.local_mode || targetForm.platform === 'ikuai' || targetForm.platform === 'openwrt'
}

function validateHostField() {
  if (!needsHostInput()) {
    fieldErrors.host = ''
    return true
  }
  if (!String(targetForm.host || '').trim()) {
    fieldErrors.host = '请填写目标宿主机或主路由的局域网 IP'
    return false
  }
  fieldErrors.host = ''
  return true
}

async function onSubmitBootToken() {
  await submitSessionToken(bootTokenInput.value)
}

async function onOnlyPreflight() {
  if (!validateHostField()) {
    hostInputRef.value?.focus()
    return
  }
  currentStep.value = 2
  await runPreflight()
}

async function onSubmitPreflightAndPlan() {
  if (!validateHostField()) {
    hostInputRef.value?.focus()
    return
  }
  currentStep.value = 2
  const ok = await runPreflight()
  if (ok) {
    await buildDeployPlan()
  }
}

async function openDoctorModal() {
  doctorModalOpen.value = true
  await fetchDoctorReport()
}

function formatPhaseLabel(phase) {
  const map = {
    pending: '准备中',
    running: '正在执行',
    completed: '已完成',
    failed: '执行失败',
    rolling_back: '正在还原',
    rolled_back: '已还原',
  }
  return map[phase] || phase || '处理中'
}

function formatStepStatus(status) {
  const map = {
    pending: '等待中',
    running: '执行中',
    succeeded: '已完成',
    failed: '失败',
    skipped: '已跳过',
  }
  return map[status] || status || '等待中'
}
</script>
