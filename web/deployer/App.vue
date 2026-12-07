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
      :is-manual="isManualPlatform"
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

    <!-- 主内容视区（宽屏 max-w-7xl / 2xl:max-w-[1400px] 均衡舒展，消除左右大黑边） -->
    <main class="flex-1 w-full max-w-7xl 2xl:max-w-[1400px] mx-auto px-4 sm:px-6 py-6 space-y-6">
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

      <!-- 已鉴权主工作台：左 8 列编排流 + 右 4 列吸顶实时底座快照与速查排障 -->
      <div v-else class="grid grid-cols-1 lg:grid-cols-12 gap-5 lg:gap-6 items-start">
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

          <!-- 阶段 1 & 2：底座选择 + 目标参数与预检 / 传统硬路由手动引导 -->
          <section v-if="currentStep <= 2" class="cbx-card p-5 sm:p-6 space-y-6">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b pb-4" style="border-color: var(--cbx-border-soft);">
              <div>
                <div class="flex items-center gap-2 flex-wrap">
                  <h1 class="text-base sm:text-lg font-semibold cbx-text-main">选择主路由并检查环境</h1>
                  <span class="cbx-dot-badge font-mono whitespace-nowrap">
                    <span class="cbx-dot" style="background: var(--cbx-active-indicator);" aria-hidden="true"></span>
                    <span>{{ isManualPlatform ? '手动引导 · 无需填写路由器密码' : '三大主路由一键共生自愈' }}</span>
                  </span>
                </div>
                <p class="text-xs cbx-text-sub mt-1">支持 RouterOS / 爱快 iKuai / OpenWrt 自动一键共生，同时提供小米 / 华硕 / 梅林 / TP-Link 等普通硬路由操作引导</p>
              </div>
              <span class="text-xs font-mono tabular-nums cbx-text-muted">
                {{ isManualPlatform ? '手动引导 · 2 步完成' : `步骤 ${currentStep} / 5` }}
              </span>
            </div>

            <!-- 2x2 主路由单选矩阵 -->
            <fieldset class="space-y-2.5">
              <legend class="text-xs font-semibold cbx-text-main mb-2">1. 选择目标主路由系统</legend>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                <label
                  v-for="plat in routerPlatforms"
                  :key="plat.id"
                  class="p-3.5 rounded-lg flex items-start gap-3 cursor-pointer cbx-choice-card"
                  :class="targetForm.platform === plat.id ? 'cbx-choice-active' : ''"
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
                    <div class="text-[11px] font-mono cbx-text-muted mt-1">{{ plat.storageHint }}</div>
                  </div>
                </label>
              </div>
              <div class="p-3 rounded-lg cbx-badge-info border text-xs leading-relaxed space-y-1">
                <div><strong>FTTR / 光猫组网与 OpenWrt Docker 提示：</strong></div>
                <div>• 若主路由为运营商光猫 / FTTR（无静态路由入口），可按下方「手工 2 步」仅将 DHCP 首选 DNS 与网关协调好，或改由二级软路由统一接管。</div>
                <div>• OpenWrt / iStoreOS（含 Docker v29 overlayfs2 新版内核）若遇镜像拉取或权限受限，建议直接选用主机原生 <code>.run</code> 一键包，零内核兼容包袱。</div>
              </div>
            </fieldset>

            <!-- 传统 / 普通硬路由：纯手动操作引导（不要求密码、不走远端写操作预检） -->
            <div
              v-if="isManualPlatform"
              aria-labelledby="manual-guide-heading"
              class="space-y-5 pt-4 border-t"
              style="border-color: var(--cbx-border-soft);"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h2 id="manual-guide-heading" class="text-xs sm:text-sm font-semibold cbx-text-main">
                    2. 普通 / 传统硬路由手动配置指南（2 步生效 · 无需密码）
                  </h2>
                  <p class="text-xs cbx-text-sub mt-1">
                    无需向 CubeX 提供路由器密码，也不会远程改写路由器系统；登录你家主路由后台，照下面填入 2 项标准参数即可。
                  </p>
                </div>
                <a
                  v-if="detectedGatewayIP"
                  :href="`http://${detectedGatewayIP}/`"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="px-3 py-1.5 rounded-lg cbx-btn-ghost text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 font-mono tabular-nums"
                >
                  <CbxIcon name="external" :size="13" class="shrink-0" />
                  <span>打开主路由后台 ({{ detectedGatewayIP }})</span>
                </a>
              </div>

              <!-- 本机 CubeX IP 实时探测状态条 -->
              <div
                class="p-3.5 rounded-lg border flex flex-wrap items-center justify-between gap-3 text-xs"
                :style="{
                  background: detectedCubeXIP ? 'var(--cbx-surface-sub)' : 'var(--cbx-warn-bg)',
                  borderColor: detectedCubeXIP ? 'var(--cbx-border)' : 'var(--cbx-warn-border)',
                }"
              >
                <div class="space-y-0.5 min-w-0">
                  <div class="flex items-center gap-2 flex-wrap">
                    <span
                      class="cbx-dot"
                      :style="{ background: detectedCubeXIP ? 'var(--cbx-ok-fg)' : 'var(--cbx-warn-fg)' }"
                      aria-hidden="true"
                    ></span>
                    <span class="font-semibold cbx-text-main">本机 CubeX 局域网 IP（下一跳与 DNS 目标）</span>
                  </div>
                  <p v-if="detectedCubeXIP" class="cbx-text-sub font-mono tabular-nums">
                    已自动探测到本机地址 <strong class="cbx-text-main">{{ detectedCubeXIP }}</strong>，下方参数已自动代入，直接一键复制即可。
                  </p>
                  <p v-else class="text-xs" style="color: var(--cbx-warn-fg);">
                    暂未自动探测到本机 CubeX IP，请在路由器后台将下方「填入本机 CubeX IP」替换为当前运行 CubeX 设备的固定局域网 IP。
                  </p>
                </div>
                <button
                  v-if="detectedCubeXIP"
                  type="button"
                  @click="copyManualValue('cubex-ip', detectedCubeXIP)"
                  class="px-3 py-1.5 rounded-lg cbx-btn-ghost text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap shrink-0 font-mono tabular-nums"
                >
                  <CbxIcon :name="copiedFieldKey === 'cubex-ip' ? 'check' : 'clipboard'" :size="13" class="shrink-0" />
                  <span>{{ copiedFieldKey === 'cubex-ip' ? '已复制 IP' : `复制 ${detectedCubeXIP}` }}</span>
                </button>
              </div>

              <!-- 步骤 A：静态回指路由 -->
              <div class="rounded-lg border divide-y" style="border-color: var(--cbx-border);">
                <div class="px-4 py-3 flex flex-wrap items-center justify-between gap-2" style="background: var(--cbx-surface-sub); border-color: var(--cbx-border-soft);">
                  <div class="flex items-center gap-2">
                    <span class="cbx-dot-badge font-mono tabular-nums">第 1 步</span>
                    <span class="text-xs sm:text-sm font-semibold cbx-text-main">在主路由添加「静态回指路由」</span>
                  </div>
                  <span class="text-[11px] font-mono cbx-text-muted">仅把海外虚拟地址交给 CubeX</span>
                </div>

                <!-- 推荐单条 /15 -->
                <div class="p-4 space-y-3" style="border-color: var(--cbx-border-soft);">
                  <div class="text-xs cbx-text-sub leading-relaxed">
                    优先只加 <strong class="cbx-text-main">1 条</strong> 汇总路由（接口若需选择则选 <span class="font-mono cbx-text-main">LAN</span>，跃点数留默认即可）：
                  </div>
                  <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                    <div
                      v-for="item in manualPrimaryRouteFields"
                      :key="item.key"
                      class="px-3 py-2.5 rounded-lg border flex items-center justify-between gap-2"
                      style="background: var(--cbx-surface-sub); border-color: var(--cbx-border-soft);"
                    >
                      <div class="min-w-0">
                        <div class="text-[11px] cbx-text-muted">{{ item.label }}</div>
                        <div class="text-xs font-mono font-semibold cbx-text-main tabular-nums truncate mt-0.5">{{ item.value }}</div>
                      </div>
                      <button
                        type="button"
                        :disabled="!item.copyValue"
                        @click="copyManualValue(item.key, item.copyValue)"
                        class="px-2.5 py-1 rounded-md cbx-btn-ghost text-[11px] font-semibold inline-flex items-center gap-1 cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed whitespace-nowrap shrink-0"
                      >
                        <CbxIcon :name="copiedFieldKey === item.key ? 'check' : 'clipboard'" :size="12" class="shrink-0" />
                        <span>{{ copiedFieldKey === item.key ? '已复制' : '复制' }}</span>
                      </button>
                    </div>
                  </div>
                </div>

                <!-- 不支持 /15 时的双 /16 拆分备选（紧凑两列排布） -->
                <div class="px-4 py-3 space-y-2" style="border-color: var(--cbx-border-soft);">
                  <div class="flex items-center gap-2 text-xs font-semibold cbx-text-main">
                    <CbxIcon name="bulb" :size="14" style="color: var(--cbx-warn-fg);" class="shrink-0" />
                    <span>如果路由器不支持 /15（提示掩码 255.254.0.0 无效），拆成下面 2 条 /16 路由即可：</span>
                  </div>
                  <div class="rounded-lg border divide-y text-xs font-mono tabular-nums" style="border-color: var(--cbx-border-soft); background: var(--cbx-surface-sub);">
                    <div
                      v-for="row in manualSplitRoutes"
                      :key="row.key"
                      class="px-3 py-2 flex flex-wrap items-center justify-between gap-2"
                      style="border-color: var(--cbx-border-soft);"
                    >
                      <div class="flex flex-wrap items-center gap-x-3 gap-y-1 min-w-0">
                        <span class="font-semibold cbx-text-main">{{ row.title }}</span>
                        <span class="cbx-text-sub">目标: <strong class="cbx-text-main">{{ row.dest }}</strong></span>
                        <span class="cbx-text-sub">掩码: <strong class="cbx-text-main">{{ row.mask }}</strong></span>
                        <span class="cbx-text-sub">下一跳: <strong class="cbx-text-main">{{ displayCubeXIP }}</strong></span>
                      </div>
                      <div class="flex items-center gap-1.5 shrink-0">
                        <button
                          type="button"
                          @click="copyManualValue(row.destKey, row.dest)"
                          class="px-2 py-1 rounded-md cbx-btn-ghost text-[11px] font-sans font-semibold cursor-pointer whitespace-nowrap"
                        >
                          {{ copiedFieldKey === row.destKey ? '已复制目标' : '复制目标' }}
                        </button>
                        <button
                          type="button"
                          @click="copyManualValue(row.maskKey, row.mask)"
                          class="px-2 py-1 rounded-md cbx-btn-ghost text-[11px] font-sans font-semibold cursor-pointer whitespace-nowrap"
                        >
                          {{ copiedFieldKey === row.maskKey ? '已复制掩码' : '复制掩码' }}
                        </button>
                      </div>
                    </div>
                  </div>
                  <div class="px-3 py-2 rounded-lg border text-[11px] leading-relaxed cbx-text-sub" style="background: var(--cbx-surface-sub); border-color: var(--cbx-border-soft);">
                    <strong class="cbx-text-main">路由器 Web 后台没有「静态路由」入口？</strong>如小米 / Redmi 路由器已开启 SSH，请直接展开右侧<strong class="cbx-text-main">「硬路由 SSH 静态回指与排障命令」</strong>，一键复制静态路由写入与开机持久化指令。
                  </div>
                </div>
              </div>

              <!-- 步骤 B：LAN DHCP 首选 DNS -->
              <div class="rounded-lg border divide-y" style="border-color: var(--cbx-border);">
                <div class="px-4 py-3 flex flex-wrap items-center justify-between gap-2" style="background: var(--cbx-surface-sub); border-color: var(--cbx-border-soft);">
                  <div class="flex items-center gap-2">
                    <span class="cbx-dot-badge font-mono tabular-nums">第 2 步</span>
                    <span class="text-xs sm:text-sm font-semibold cbx-text-main">把主路由 LAN 口 DHCP「首选 DNS」指向 CubeX</span>
                  </div>
                  <span class="cbx-dot-badge font-mono whitespace-nowrap">
                    <span class="cbx-dot" style="background: var(--cbx-ok-fg);" aria-hidden="true"></span>
                    <span>默认网关保持原样不变</span>
                  </span>
                </div>

                <div class="p-4 space-y-3" style="border-color: var(--cbx-border-soft);">
                  <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                    <div
                      v-for="item in manualDnsFields"
                      :key="item.key"
                      class="px-3 py-2.5 rounded-lg border flex items-center justify-between gap-2"
                      style="background: var(--cbx-surface-sub); border-color: var(--cbx-border-soft);"
                    >
                      <div class="min-w-0">
                        <div class="text-[11px] cbx-text-muted">{{ item.label }}</div>
                        <div class="text-xs font-mono font-semibold cbx-text-main tabular-nums truncate mt-0.5">{{ item.value }}</div>
                      </div>
                      <button
                        v-if="item.copyValue"
                        type="button"
                        @click="copyManualValue(item.key, item.copyValue)"
                        class="px-2.5 py-1 rounded-md cbx-btn-ghost text-[11px] font-semibold inline-flex items-center gap-1 cursor-pointer whitespace-nowrap shrink-0"
                      >
                        <CbxIcon :name="copiedFieldKey === item.key ? 'check' : 'clipboard'" :size="12" class="shrink-0" />
                        <span>{{ copiedFieldKey === item.key ? '已复制' : '复制' }}</span>
                      </button>
                    </div>
                  </div>
                  <div role="alert" class="p-2.5 rounded-lg border text-xs leading-relaxed" style="background: var(--cbx-warn-bg); border-color: var(--cbx-warn-border); color: var(--cbx-warn-fg);">
                    <strong>防 DNS 抢答警示（备用 DNS 强烈建议留空）：</strong>多数手机与电脑在同时收到主、备两个 DNS 时会<strong>并发请求或随机轮询</strong>，而非等主 DNS 宕机才切换。若填写主路由或运营商 IP 作为备用 DNS，容易触发抢答并返回真实 IP、绕过 <span class="font-mono">198.18.0.0/15</span> 映射，表现为<strong>国际站点时好时坏、偶发打不开</strong>。如非必须，请务必将备用 DNS 留空。
                  </div>
                  <ul class="text-xs cbx-text-sub space-y-1.5 list-disc pl-4 leading-relaxed">
                    <li><strong class="cbx-text-main">默认网关不要改</strong>：继续保持主路由自身网关不变，国内网站/视频/下载直接走主路由物理线速直出，完全不绕路。</li>
                    <li><strong class="cbx-text-main">立即生效办法</strong>：路由器点「保存」后，把手机/电脑的 Wi-Fi 断开重连一次（或重启路由器），即可拿到新 DNS。</li>
                  </ul>
                </div>
              </div>

              <!-- 底部操作区：一键体检验证 + 前往主控台（品牌速查与硬路由排障已均衡移入右侧吸顶对照栏） -->
              <div class="flex flex-wrap items-center justify-between gap-3 pt-1">
                <span class="text-xs cbx-text-muted">配置保存并重连 Wi-Fi 后，可立即运行体检验证链路是否畅通</span>
                <div class="flex flex-wrap items-center gap-2.5 shrink-0">
                  <a
                    v-if="deployerMode === 'integrated'"
                    href="/"
                    class="px-3.5 py-2 rounded-lg cbx-btn-ghost text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap shrink-0"
                  >
                    <CbxIcon name="overview" :size="14" class="shrink-0" />
                    <span>前往 CubeX 主控台</span>
                  </a>
                  <button
                    type="button"
                    :disabled="!isBackendOnline"
                    @click="openDoctorModal"
                    class="px-4 py-2 rounded-lg cbx-btn-primary text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50 whitespace-nowrap shrink-0"
                  >
                    <CbxIcon name="radar" :size="14" class="shrink-0" />
                    <span>打开「一键体检」验证生效</span>
                  </button>
                </div>
              </div>
            </div>

            <!-- 目标连接与拓扑配置表单（三大主路由自动共生） -->
            <form
              v-else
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
                  <div class="flex items-center justify-between gap-2">
                    <label for="field-host" class="block text-xs font-medium cbx-text-main">
                      目标宿主机 / 主路由 IP <span aria-hidden="true" style="color: var(--cbx-danger-fg);">*</span>
                    </label>
                    <button
                      v-if="detectedGatewayIP && targetForm.host !== detectedGatewayIP"
                      type="button"
                      @click="onUseDetectedGateway"
                      class="text-[11px] font-mono underline cursor-pointer shrink-0"
                      style="color: var(--cbx-accent-fg);"
                    >
                      带入探测网关 ({{ detectedGatewayIP }})
                    </button>
                  </div>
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
                    placeholder="已自动探测或输入主路由局域网 IP"
                    class="w-full px-3 py-2 text-xs font-mono tabular-nums"
                    @blur="validateHostField"
                    @input="onHostInput"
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
                  <label
                    for="opt-ipv6"
                    class="text-xs cbx-text-main cursor-pointer"
                    title="仅加固防 IPv6 DNS 泄露，绝不改动主路由原有 IPv6 地址池与工作模式"
                  >启用 IPv6 防 DNS 泄露加固（仅防泄露，不改原地址池与模式）</label>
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
                    <span>{{ activeJobPhaseLabel }} · {{ activeJob.progress_pct }}%</span>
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
                  {{ STEP_STATUS_LABELS[st.status] || st.status || '等待中' }}<template v-if="st.duration_ms"> ({{ st.duration_ms }}ms)</template>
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

        <!-- 右侧 4 列（桌面吸顶）：当前运行环境信息 + 速查对照 / 两层守护原则 -->
        <aside class="lg:col-span-4 lg:sticky lg:top-20 space-y-4 min-w-0">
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
              <div v-if="bootstrap.router_fingerprint?.brand" class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">识别到的主路由</span>
                <span class="cbx-text-main font-semibold font-sans truncate">{{ bootstrap.router_fingerprint.brand }}</span>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">免查 IP 快捷入口</span>
                <button
                  type="button"
                  @click="copyManualValue('cubex-local', bootstrap.cubex_local_url || 'http://cubex.local:2026')"
                  class="cbx-text-main font-semibold hover:underline cursor-pointer truncate"
                  title="点击复制局域网免查 IP 访问地址"
                >{{ copiedFieldKey === 'cubex-local' ? '已复制' : 'cubex.local:2026' }}</button>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">局域网网段</span>
                <span class="cbx-text-main font-semibold">{{ bootstrap.subnet_cidr || '--' }}</span>
              </div>
              <div class="py-2 flex items-center justify-between gap-2">
                <span class="cbx-text-sub">数据存放模式</span>
                <span class="cbx-text-main font-semibold font-sans">{{ storageModeLabel }}</span>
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
                <span>已识别历史安装记录</span>
              </div>
              <div class="cbx-text-sub font-sans">运行环境：{{ manifestPlatformLabel }} · 版本：{{ bootstrap.existing_manifest.version }}</div>
            </div>
          </div>

          <!-- 普通硬路由模式右栏：品牌后台路径速查 + 纯 IP 补充 + 可折叠排障模板，与左栏第 1/2 步并排对照 -->
          <template v-if="isManualPlatform">
            <div class="cbx-card overflow-hidden divide-y" style="border-color: var(--cbx-border);">
              <div class="px-4 py-3 flex items-center justify-between gap-2" style="background: var(--cbx-surface-sub); border-color: var(--cbx-border-soft);">
                <span class="text-xs sm:text-sm font-semibold cbx-text-main">常见品牌后台路径速查</span>
                <span class="text-[11px] cbx-text-muted">按固件略有差异</span>
              </div>
              <div
                v-for="brand in ROUTER_BRAND_PATHS"
                :key="brand.id"
                class="px-4 py-2.5 text-xs space-y-1"
                :style="{
                  borderColor: 'var(--cbx-border-soft)',
                  background: bootstrap.router_fingerprint?.manual_guide_key === brand.id ? 'var(--cbx-surface-hover)' : 'transparent'
                }"
              >
                <div class="font-semibold cbx-text-main flex items-center justify-between gap-2">
                  <span>{{ brand.name }}</span>
                  <span v-if="bootstrap.router_fingerprint?.manual_guide_key === brand.id" class="cbx-dot-badge text-[11px]">当前主路由</span>
                </div>
                <div class="cbx-text-sub leading-relaxed">
                  <span class="font-medium cbx-text-main">静态路由：</span>{{ brand.routePath }}
                </div>
                <div class="cbx-text-sub leading-relaxed">
                  <span class="font-medium cbx-text-main">DHCP DNS：</span>{{ brand.dnsPath }}
                </div>
              </div>
              <div class="px-4 py-3 text-xs space-y-1" style="background: var(--cbx-surface-sub); border-color: var(--cbx-border-soft);">
                <div class="font-semibold cbx-text-main flex items-center gap-1.5">
                  <CbxIcon name="tip" :size="14" style="color: var(--cbx-accent-fg);" class="shrink-0" />
                  <span>补充提示：极少数纯 IP 直连应用</span>
                </div>
                <p class="cbx-text-sub leading-relaxed">
                  绝大多数网页、视频与 AI 应用走域名解析，配好左栏 2 步即自动生效；少数直连固定 IP 的客户端可在应用内置代理填写 <span class="font-mono font-semibold cbx-text-main tabular-nums">{{ displayCubeXIP }}</span>（端口见主控台设置），或仅把该台设备网关指向本机。
                </p>
              </div>
            </div>

            <details class="cbx-card overflow-hidden">
              <summary class="px-4 py-3 text-xs font-semibold cbx-text-main cursor-pointer select-none flex items-center justify-between gap-2" style="background: var(--cbx-surface-sub);">
                <span class="inline-flex items-center gap-1.5 min-w-0">
                  <CbxIcon name="terminal" :size="14" style="color: var(--cbx-accent-fg);" class="shrink-0" />
                  <span class="truncate">硬路由 SSH 静态回指与排障命令（小米 / Redmi）</span>
                </span>
                <span class="text-[11px] font-mono cbx-text-muted shrink-0">展开命令</span>
              </summary>
              <div class="p-4 border-t space-y-3.5 text-xs" style="border-color: var(--cbx-border-soft);">
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] font-mono tabular-nums cbx-text-sub">
                  <span>CubeX = <strong class="cbx-text-main">{{ templateCubeXIP }}</strong></span>
                  <span>主路由 = <strong class="cbx-text-main">{{ templateGatewayIP }}</strong></span>
                </div>
                <div class="space-y-1.5">
                  <div class="flex items-center justify-between gap-2">
                    <span class="font-semibold cbx-text-main">1. SSH 添加并持久化 198.18.0.0/15 静态回指路由</span>
                    <button
                      type="button"
                      @click="copyManualValue('xiaomi-static-route', xiaomiStaticRouteCmd)"
                      class="px-2 py-0.5 rounded-md cbx-btn-ghost text-[11px] font-semibold cursor-pointer whitespace-nowrap shrink-0"
                    >
                      {{ copiedFieldKey === 'xiaomi-static-route' ? '已复制' : '复制命令' }}
                    </button>
                  </div>
                  <p class="text-[11px] cbx-text-sub leading-relaxed">
                    若小米 / Redmi 等硬路由管理网页无「静态路由」入口，登录路由器 SSH 后可直接写入并持久化（重启生效）：
                  </p>
                  <pre class="cbx-terminal-box p-2.5 text-[11px] font-mono cbx-term-text overflow-x-auto whitespace-pre-wrap break-all leading-relaxed">{{ xiaomiStaticRouteCmd }}</pre>
                </div>
                <div class="space-y-1.5 pt-2 border-t" style="border-color: var(--cbx-border-soft);">
                  <div class="flex items-center justify-between gap-2">
                    <span class="font-semibold cbx-text-main">2. 小米 / Redmi（已开 SSH）顶层回环豁免</span>
                    <button
                      type="button"
                      @click="copyManualValue('xiaomi-postrouting', xiaomiPostroutingCmd)"
                      class="px-2 py-0.5 rounded-md cbx-btn-ghost text-[11px] font-semibold cursor-pointer whitespace-nowrap shrink-0"
                    >
                      {{ copiedFieldKey === 'xiaomi-postrouting' ? '已复制' : '复制命令' }}
                    </button>
                  </div>
                  <p class="text-[11px] cbx-text-sub leading-relaxed">
                    若能通解析但打不开海外网页，可在路由器 SSH 注入顶层放行与 <span class="font-mono cbx-text-main">POSTROUTING 1</span> 豁免：
                  </p>
                  <pre class="cbx-terminal-box p-2.5 text-[11px] font-mono cbx-term-text overflow-x-auto whitespace-pre-wrap break-all leading-relaxed">{{ xiaomiPostroutingCmd }}</pre>
                </div>
                <div class="space-y-2 pt-2 border-t" style="border-color: var(--cbx-border-soft);">
                  <div class="flex items-center justify-between gap-2">
                    <span class="font-semibold cbx-text-main">3. DHCP Option 121 / 249 静态路由模板</span>
                    <button
                      type="button"
                      @click="copyManualValue('dhcp-opt-121', dhcpOption121Cmd)"
                      class="px-2 py-0.5 rounded-md cbx-btn-ghost text-[11px] font-semibold cursor-pointer whitespace-nowrap shrink-0"
                    >
                      {{ copiedFieldKey === 'dhcp-opt-121' ? '已复制' : '复制模板' }}
                    </button>
                  </div>
                  <div role="alert" class="p-2.5 rounded-lg border text-[11px] leading-relaxed" style="background: var(--cbx-warn-bg); border-color: var(--cbx-warn-border); color: var(--cbx-warn-fg);">
                    <strong>防断网提醒：</strong>下发 Option 121 / 249 时必须同时保留 <span class="font-mono">0.0.0.0/0</span> 指向主路由 <span class="font-mono tabular-nums">{{ templateGatewayIP }}</span>，否则终端会丢失默认网关。
                  </div>
                  <pre class="cbx-terminal-box p-2.5 text-[11px] font-mono cbx-term-text overflow-x-auto whitespace-pre-wrap break-all leading-relaxed">{{ dhcpOption121Cmd }}</pre>
                </div>
              </div>
            </details>
          </template>

          <!-- 三大主路由一键共生模式右栏：轻量两层架构守护原则卡片，消除右栏空洞 -->
          <div v-else class="cbx-card p-5 space-y-3 text-xs">
            <div class="flex items-center gap-2 font-semibold cbx-text-main">
              <CbxIcon name="shield" :size="15" style="color: var(--cbx-ok-fg);" class="shrink-0" />
              <span>两层共生防断网原则</span>
            </div>
            <ul class="space-y-2 cbx-text-sub leading-relaxed list-disc pl-4">
              <li><strong class="cbx-text-main">国内流量满血直出</strong>：全屋设备默认网关保持主路由不变，国内影音、游戏、NAS 传输零绕路。</li>
              <li><strong class="cbx-text-main">仅需精准回指</strong>：只将 <span class="font-mono cbx-text-main">198.18.0.0/15</span> 虚拟分流网段指向 CubeX，容器重启或停机自动切回主路由不断网。</li>
              <li><strong class="cbx-text-main">20 秒失联自动回滚</strong>：高危联动下发前自动快照，若失联或未确认会在 20 秒内自动还原。</li>
            </ul>
          </div>
        </aside>
      </div>
    </main>

    <!-- 原生 <dialog> 一键体检与安全代修弹窗 -->
    <DoctorDrawerModal
      :open="doctorModalOpen"
      :loading="loadingDoctor"
      :fixing="fixingDoctor"
      :fix-report="doctorFixReport"
      :report="doctorData.report"
      :markdown="doctorData.markdown"
      @close="doctorModalOpen = false"
      @refresh="fetchDoctorReport"
      @auto-fix="runDoctorAutoFix"
    />
  </div>
</template>

<script setup>
import { ref, reactive, computed, onUnmounted } from 'vue'
import CbxIcon from '../src/components/CbxIcon.vue'
import { useColorMode } from '../src/composables/useColorMode'
import { copyTextToClipboard } from '../src/utils/clipboard'
import DeployerTopBar from './components/DeployerTopBar.vue'
import DoctorDrawerModal from './components/DoctorDrawerModal.vue'
import { PLATFORM_CATALOG, useDeployerState } from './composables/useDeployerState'

const { colorMode, toggleColorMode } = useColorMode()
const routerPlatforms = PLATFORM_CATALOG

const PHASE_LABELS = {
  pending: '准备中',
  running: '正在执行',
  completed: '已完成',
  failed: '执行失败',
  rolling_back: '正在还原',
  rolled_back: '已还原',
}

const STEP_STATUS_LABELS = {
  pending: '等待中',
  running: '执行中',
  succeeded: '已完成',
  failed: '失败',
  skipped: '已跳过',
}

const ROUTER_BRAND_PATHS = [
  {
    id: 'xiaomi',
    name: '小米 / Redmi（MiWiFi）',
    routePath: '高级设置 → 路由设置 / 静态路由（部分原厂固件若无静态路由项，可仅在需要加速的终端手动指定网关）',
    dnsPath: '常用设置 → 局域网设置 → DHCP 服务器 / DNS 设置',
  },
  {
    id: 'asus',
    name: '华硕 / 梅林（ASUSWRT / Merlin）',
    routePath: '内部网络 (LAN) → 路由 → 启用静态路由 → 添加路由表',
    dnsPath: '内部网络 (LAN) → DHCP 服务器 → DNS 服务器 1',
  },
  {
    id: 'tplink',
    name: 'TP-Link / 水星 / 迅捷',
    routePath: '高级用户 / 路由设置 → 路由功能 → 静态路由表',
    dnsPath: '路由设置 → LAN 口设置 / DHCP 服务器 → 首选 DNS 服务器',
  },
  {
    id: 'huawei',
    name: '华为 / 荣耀路由',
    routePath: '更多功能 → 网络设置 → 静态路由（入门机型若未开放静态路由，可对单台终端手动指定网关）',
    dnsPath: '更多功能 → 网络设置 → 局域网 → DHCP 首选 DNS',
  },
]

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
  fixingDoctor,
  doctorFixReport,
  actionError,
  bootstrap,
  targetForm,
  selectedPlatformMeta,
  isManualPlatform,
  preflightReport,
  deployPlan,
  activeJob,
  logLines,
  doctorData,
  selectPlatform,
  markHostManuallyEdited,
  applyDetectedGatewayToHost,
  checkHeartbeat,
  submitSessionToken,
  runPreflight,
  buildDeployPlan,
  startJob,
  triggerRollback,
  fetchDoctorReport,
  runDoctorAutoFix,
} = useDeployerState()

const STORAGE_MODE_LABELS = {
  single_store: '单目录标准模式',
  legacy_dual: '双目录兼容模式',
}

const PLATFORM_DISPLAY_LABELS = {
  routeros: 'RouterOS 主路由',
  ikuai: '爱快 iKuai 主路由',
  openwrt: 'OpenWrt / iStoreOS',
  pve_lxc: 'PVE LXC 轻量容器',
  fnos: '飞牛 fnOS',
  linux: 'Linux 宿主机',
  docker: 'Docker 容器',
}

const storageModeLabel = computed(() => {
  const mode = String(bootstrap.value.storage_layout?.mode || 'single_store').trim()
  return STORAGE_MODE_LABELS[mode] || '单目录标准模式'
})

const manifestPlatformLabel = computed(() => {
  const pid = String(bootstrap.value.existing_manifest?.platform_id || '').trim().toLowerCase()
  return PLATFORM_DISPLAY_LABELS[pid] || '标准 Linux 环境'
})

const bootTokenInput = ref('')
const doctorModalOpen = ref(false)
const hostInputRef = ref(null)
const copiedFieldKey = ref('')
let copyResetTimer = null
const fieldErrors = reactive({
  host: '',
})

const detectedCubeXIP = computed(() => String(bootstrap.value.local_ip || '').trim())
const detectedGatewayIP = computed(() => String(bootstrap.value.gateway_ip || '').trim())
const displayCubeXIP = computed(() => detectedCubeXIP.value || '填入本机 CubeX IP')
const templateCubeXIP = computed(() => detectedCubeXIP.value || '<CubeX_IP>')
const templateGatewayIP = computed(() => detectedGatewayIP.value || '<主路由网关_IP>')
const templateSubnetCIDR = computed(() => String(bootstrap.value.subnet_cidr || '').trim() || '<局域网网段_CIDR>')

const xiaomiStaticRouteCmd = computed(() => {
  const cubex = templateCubeXIP.value
  return [
    `# 1. 立即生效（临时写入内核路由表）`,
    `ip route replace 198.18.0.0/15 via ${cubex}`,
    `# 2. 小米 / OpenWrt 类固件持久化（拆分 target 与 netmask，仅 commit 不重载无线）`,
    `uci -q delete network.cubex_fakeip || true`,
    `uci set network.cubex_fakeip=route`,
    `uci set network.cubex_fakeip.interface='lan'`,
    `uci set network.cubex_fakeip.target='198.18.0.0'`,
    `uci set network.cubex_fakeip.netmask='255.254.0.0'`,
    `uci set network.cubex_fakeip.gateway='${cubex}'`,
    `uci commit network`,
  ].join('\n')
})

const xiaomiPostroutingCmd = computed(() => [
  'iptables -C FORWARD -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -d 198.18.0.0/15 -j ACCEPT',
  'iptables -C FORWARD -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -s 198.18.0.0/15 -j ACCEPT',
  'iptables -t nat -C POSTROUTING -d 198.18.0.0/15 -j MASQUERADE 2>/dev/null || iptables -t nat -I POSTROUTING 1 -d 198.18.0.0/15 -j MASQUERADE',
].join('\n'))

const dhcpOption121Cmd = computed(() => {
  const cubex = templateCubeXIP.value
  const gw = templateGatewayIP.value
  return [
    `uci add_list dhcp.lan.dhcp_option="121,198.18.0.0/15,${cubex},0.0.0.0/0,${gw}"`,
    `uci add_list dhcp.lan.dhcp_option="249,198.18.0.0/15,${cubex},0.0.0.0/0,${gw}"`,
    'uci commit dhcp && /etc/init.d/dnsmasq restart',
  ].join('\n')
})

const manualPrimaryRouteFields = computed(() => [
  { key: 'cidr-15', label: '目标网段 (CIDR 写法)', value: '198.18.0.0/15', copyValue: '198.18.0.0/15' },
  { key: 'dest-15', label: '目标地址 (分开填写)', value: '198.18.0.0', copyValue: '198.18.0.0' },
  { key: 'mask-15', label: '子网掩码 (/15 对应)', value: '255.254.0.0', copyValue: '255.254.0.0' },
  { key: 'gw-15', label: '下一跳 / 网关 (本机 CubeX IP)', value: displayCubeXIP.value, copyValue: detectedCubeXIP.value },
])

const manualSplitRoutes = computed(() => [
  { key: 'split-1', title: '路由 1 (198.18.0.0/16)', dest: '198.18.0.0', mask: '255.255.0.0', destKey: 'split-1-dest', maskKey: 'split-1-mask' },
  { key: 'split-2', title: '路由 2 (198.19.0.0/16)', dest: '198.19.0.0', mask: '255.255.0.0', destKey: 'split-2-dest', maskKey: 'split-2-mask' },
])

const manualDnsFields = computed(() => [
  { key: 'dns-primary', label: 'LAN DHCP 首选 DNS', value: displayCubeXIP.value, copyValue: detectedCubeXIP.value },
  {
    key: 'dns-backup',
    label: '备用 DNS（强烈建议留空 · 防 DNS 抢答）',
    value: '留空（推荐，避免绕过分流）',
    copyValue: '',
  },
])

const activeJobPhaseLabel = computed(() => {
  const phase = activeJob.value?.phase
  return PHASE_LABELS[phase] || phase || '处理中'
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

async function copyManualValue(key, text) {
  if (!text) return
  const ok = await copyTextToClipboard(text)
  if (!ok) return
  copiedFieldKey.value = key
  if (copyResetTimer) clearTimeout(copyResetTimer)
  copyResetTimer = setTimeout(() => {
    copiedFieldKey.value = ''
  }, 1800)
}

onUnmounted(() => {
  if (copyResetTimer) clearTimeout(copyResetTimer)
})

function onChoosePlatform(id) {
  fieldErrors.host = ''
  selectPlatform(id)
}

function onHostInput() {
  fieldErrors.host = ''
  markHostManuallyEdited()
}

function onUseDetectedGateway() {
  fieldErrors.host = ''
  applyDetectedGatewayToHost()
}

function needsHostInput() {
  if (isManualPlatform.value) return false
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
  if (isManualPlatform.value) return
  if (!validateHostField()) {
    hostInputRef.value?.focus()
    return
  }
  currentStep.value = 2
  await runPreflight()
}

async function onSubmitPreflightAndPlan() {
  if (isManualPlatform.value) return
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
</script>
