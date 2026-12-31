<template>
  <section class="cbx-card p-5 space-y-4" data-testid="family-scenes-card">
    <!-- Header -->
    <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 border-b pb-3.5" style="border-color: var(--cbx-border-soft);">
      <div class="space-y-1 min-w-0">
        <div class="flex items-center gap-2 flex-wrap">
          <h3 class="text-sm sm:text-base font-semibold cbx-text-main tracking-wide flex items-center gap-2">
            <CbxIcon name="shield" :size="17" style="color: var(--cbx-accent-fg);" class="shrink-0" />
            <span>四大家庭场景一键开关</span>
          </h3>
          <span class="cbx-dot-badge text-[11px]">
            <span class="cbx-dot" style="background: var(--cbx-ok-fg);" aria-hidden="true"></span>
            <span>修改即时生效</span>
          </span>
        </div>
        <p class="text-xs cbx-text-sub">
          按需点选即刻生效 · 自动下发双核引擎
        </p>
      </div>

      <!-- cubex.local zero-IP access capsule -->
      <div class="flex flex-col sm:items-end gap-1 shrink-0">
        <button
          type="button"
          @click="copyLocalURL"
          class="px-2.5 py-1.5 rounded-lg border text-xs font-mono cbx-btn-ghost inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap self-start sm:self-end"
          :title="cubexLocalTip"
        >
          <span class="cbx-dot" :style="{ background: cubexLocal.running ? 'var(--cbx-ok-fg)' : 'var(--cbx-accent-fg)' }" aria-hidden="true"></span>
          <span class="tabular-nums">{{ cubexLocal.access_url || 'http://cubex.local:2026' }}</span>
          <span class="text-[11px] cbx-text-muted">{{ copiedURL ? '已复制' : '复制' }}</span>
        </button>
        <span class="text-[11px] cbx-text-muted">若 .local 打不开，请关闭浏览器「安全 DNS(DoH)」或改用局域网 IP</span>
      </div>
    </div>

    <!-- 2x2 Household Scene Switches -->
    <div class="grid grid-cols-1 md:grid-cols-2 gap-3.5">
      <!-- 1. 家人与智能家居纯直连保护伞 (Scheme A) -->
      <div class="p-4 rounded-xl border space-y-3 flex flex-col justify-between" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
        <div class="flex items-start justify-between gap-3">
          <div class="space-y-1 min-w-0">
            <div class="text-xs sm:text-sm font-semibold cbx-text-main flex items-center gap-2 flex-wrap">
              <span>家人与智能家居直连保护</span>
              <span class="text-[11px] font-mono tabular-nums cbx-text-muted">已识别 {{ summary.iot_count }} 台</span>
            </div>
            <p class="text-xs cbx-text-sub leading-relaxed">
              仅将识别的摄像头/音箱设为直连，不改电脑和手机。
            </p>
            <div v-if="summary.iot_candidates.length" class="flex items-center gap-1.5 flex-wrap pt-0.5">
              <span
                v-for="dev in visibleIotCandidates"
                :key="dev.mac || dev.ip"
                class="inline-flex items-center gap-1 px-2 py-0.5 rounded-md border text-[11px] font-mono tabular-nums max-w-[200px]"
                style="border-color: var(--cbx-border); background: var(--cbx-surface);"
              >
                <span class="w-1.5 h-1.5 rounded-full shrink-0" :style="{ background: dev.online ? 'var(--cbx-ok-fg)' : 'var(--cbx-border-strong)' }"></span>
                <span class="truncate font-sans cbx-text-main">{{ dev.name || dev.mac || dev.ip }}</span>
                <span class="cbx-text-muted shrink-0">{{ dev.ip }}</span>
              </span>
              <button
                v-if="summary.iot_candidates.length > 2"
                type="button"
                @click="toggleExpand('iot')"
                class="text-[11px] cbx-btn-ghost px-1.5 py-0.5 rounded cursor-pointer"
              >{{ expanded.iot ? '收起' : `+${summary.iot_candidates.length - 2}` }}</button>
            </div>
          </div>
          <label class="relative inline-flex items-center cursor-pointer shrink-0 mt-0.5">
            <input
              type="checkbox"
              class="sr-only"
              :checked="scenes.iot_direct_umbrella"
              :disabled="saving"
              @change="toggleField('iot_direct_umbrella', $event.target.checked)"
            />
            <div
              class="w-10 h-5 rounded-full transition-colors duration-200"
              :style="{ backgroundColor: scenes.iot_direct_umbrella ? 'var(--cubex-primary)' : 'var(--cbx-border-strong)' }"
            ></div>
            <div :class="['absolute top-0.5 left-0.5 w-4 h-4 rounded-full bg-white transition-transform duration-200', scenes.iot_direct_umbrella ? 'translate-x-5' : 'translate-x-0']"></div>
          </label>
        </div>

        <div class="pt-2.5 border-t space-y-2" style="border-color: var(--cbx-border-soft);">
          <label class="flex items-center justify-between gap-2 text-xs cursor-pointer select-none">
            <span class="cbx-text-sub font-medium">按设备白名单代理（新设备默认直连）</span>
            <input
              type="checkbox"
              data-testid="whitelist-mode-toggle"
              class="rounded cursor-pointer"
              :checked="scenes.new_devices_default_direct"
              :disabled="saving"
              @change="toggleField('new_devices_default_direct', $event.target.checked)"
            />
          </label>
          <div v-if="scenes.new_devices_default_direct" class="space-y-1.5 text-[11px]" data-testid="whitelist-status-panel">
            <div class="flex items-center justify-between gap-2 flex-wrap">
              <span class="font-mono tabular-nums cbx-text-main font-semibold">白名单已放行 {{ whitelistSummary.allowed_count }} 台</span>
              <span class="cbx-text-muted">黑/白切换保留既有策略</span>
            </div>
            <div
              v-if="whitelistSummary.allowed_count === 0"
              role="alert"
              class="p-2 rounded-lg border cbx-badge-warn space-y-1.5"
              data-testid="whitelist-empty-alert"
            >
              <div>当前无已放行设备（0 台），所有设备将全员直连保底。</div>
              <button
                v-if="whitelistSummary.caller_ip"
                type="button"
                data-testid="whitelist-add-caller-btn"
                :disabled="saving"
                @click="addCallerToWhitelist"
                class="px-2.5 py-1 rounded-md cbx-btn-primary text-[11px] font-semibold cursor-pointer tabular-nums"
              >
                把本机加入白名单 ({{ whitelistSummary.caller_ip }})
              </button>
            </div>
            <div v-else-if="whitelistSummary.caller_ip && !whitelistSummary.caller_whitelisted" class="flex items-center justify-between gap-2 flex-wrap">
              <span class="cbx-text-muted font-mono tabular-nums">本机 {{ whitelistSummary.caller_ip }} 尚未加入白名单</span>
              <button
                type="button"
                :disabled="saving"
                @click="addCallerToWhitelist"
                class="px-2 py-0.5 rounded cbx-btn-ghost border text-[11px] font-semibold cursor-pointer"
              >
                加入本机
              </button>
            </div>
            <div class="cbx-text-muted leading-snug">
              建议在主路由为白名单设备绑定 DHCP 静态租约与固定 IPv6；
              <span v-if="whitelistSummary.openwrt_forwarder_mode">OpenWrt dnsmasq 转发模式下已自动豁免转发源 IP 防共享缓存断网。</span>
              <span v-else>未勾选设备默认兜底直连。</span>
            </div>
          </div>
        </div>
      </div>

      <!-- 2. NAS 刮削与 PT 纯直连锁死 -->
      <div class="p-4 rounded-xl border space-y-3 flex flex-col justify-between" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
        <div class="flex items-start justify-between gap-3">
          <div class="space-y-1 min-w-0">
            <div class="text-xs sm:text-sm font-semibold cbx-text-main flex items-center gap-2 flex-wrap">
              <span>NAS 刮削加速与 PT 直连锁死</span>
              <span class="text-[11px] font-mono tabular-nums cbx-text-muted">已识别 {{ summary.nas_count }} 台</span>
            </div>
            <p class="text-xs cbx-text-sub leading-relaxed">
              自动为 NAS 启用「影音」档：刮削/镜像走加速，PT/BT 全直通。
            </p>
            <div v-if="summary.nas_candidates.length" class="flex items-center gap-1.5 flex-wrap pt-0.5">
              <span
                v-for="dev in visibleNasCandidates"
                :key="dev.mac || dev.ip"
                class="inline-flex items-center gap-1 px-2 py-0.5 rounded-md border text-[11px] font-mono tabular-nums max-w-[200px]"
                style="border-color: var(--cbx-border); background: var(--cbx-surface);"
              >
                <span class="w-1.5 h-1.5 rounded-full shrink-0" :style="{ background: dev.online ? 'var(--cbx-ok-fg)' : 'var(--cbx-border-strong)' }"></span>
                <span class="truncate font-sans cbx-text-main">{{ dev.name || dev.mac || dev.ip }}</span>
                <span class="cbx-text-muted shrink-0">{{ dev.ip }}</span>
              </span>
              <button
                v-if="summary.nas_candidates.length > 2"
                type="button"
                @click="toggleExpand('nas')"
                class="text-[11px] cbx-btn-ghost px-1.5 py-0.5 rounded cursor-pointer"
              >{{ expanded.nas ? '收起' : `+${summary.nas_candidates.length - 2}` }}</button>
            </div>
          </div>
          <label class="relative inline-flex items-center cursor-pointer shrink-0 mt-0.5">
            <input
              type="checkbox"
              class="sr-only"
              :checked="scenes.nas_media_pt_guard"
              :disabled="saving"
              @change="toggleField('nas_media_pt_guard', $event.target.checked)"
            />
            <div
              class="w-10 h-5 rounded-full transition-colors duration-200"
              :style="{ backgroundColor: scenes.nas_media_pt_guard ? 'var(--cubex-primary)' : 'var(--cbx-border-strong)' }"
            ></div>
            <div :class="['absolute top-0.5 left-0.5 w-4 h-4 rounded-full bg-white transition-transform duration-200', scenes.nas_media_pt_guard ? 'translate-x-5' : 'translate-x-0']"></div>
          </label>
        </div>

        <div class="pt-2.5 border-t text-[11px] cbx-text-muted flex items-center justify-between gap-2" style="border-color: var(--cbx-border-soft);">
          <span>覆盖 TMDB / TVDB / Emby / Plex / Docker / GitHub</span>
          <span class="font-mono shrink-0">6881-6889 直连</span>
        </div>
      </div>

      <!-- 3. 主机游戏低延迟 -->
      <div class="p-4 rounded-xl border space-y-3 flex flex-col justify-between" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
        <div class="flex items-start justify-between gap-3">
          <div class="space-y-1 min-w-0">
            <div class="text-xs sm:text-sm font-semibold cbx-text-main flex items-center gap-2 flex-wrap">
              <span>主机游戏低延迟优先</span>
              <span class="text-[11px] font-mono tabular-nums cbx-text-muted">已识别 {{ summary.game_count }} 台</span>
            </div>
            <p class="text-xs cbx-text-sub leading-relaxed">
              优化 PS5 / Switch / Xbox UDP 与 STUN 一致性（NAT A 需节点支持 UDP）。
            </p>
            <div v-if="summary.game_candidates.length" class="flex items-center gap-1.5 flex-wrap pt-0.5">
              <span
                v-for="dev in visibleGameCandidates"
                :key="dev.mac || dev.ip"
                class="inline-flex items-center gap-1 px-2 py-0.5 rounded-md border text-[11px] font-mono tabular-nums max-w-[200px]"
                style="border-color: var(--cbx-border); background: var(--cbx-surface);"
              >
                <span class="w-1.5 h-1.5 rounded-full shrink-0" :style="{ background: dev.online ? 'var(--cbx-ok-fg)' : 'var(--cbx-border-strong)' }"></span>
                <span class="truncate font-sans cbx-text-main">{{ dev.name || dev.mac || dev.ip }}</span>
                <span class="cbx-text-muted shrink-0">{{ dev.ip }}</span>
              </span>
              <button
                v-if="summary.game_candidates.length > 2"
                type="button"
                @click="toggleExpand('game')"
                class="text-[11px] cbx-btn-ghost px-1.5 py-0.5 rounded cursor-pointer"
              >{{ expanded.game ? '收起' : `+${summary.game_candidates.length - 2}` }}</button>
            </div>
          </div>
          <label class="relative inline-flex items-center cursor-pointer shrink-0 mt-0.5">
            <input
              type="checkbox"
              class="sr-only"
              :checked="scenes.gaming_low_latency"
              :disabled="saving"
              @change="toggleField('gaming_low_latency', $event.target.checked)"
            />
            <div
              class="w-10 h-5 rounded-full transition-colors duration-200"
              :style="{ backgroundColor: scenes.gaming_low_latency ? 'var(--cubex-primary)' : 'var(--cbx-border-strong)' }"
            ></div>
            <div :class="['absolute top-0.5 left-0.5 w-4 h-4 rounded-full bg-white transition-transform duration-200', scenes.gaming_low_latency ? 'translate-x-5' : 'translate-x-0']"></div>
          </label>
        </div>

        <div class="pt-2.5 border-t text-[11px] cbx-text-muted flex items-center justify-between gap-2" style="border-color: var(--cbx-border-soft);">
          <span>PlayStation / Nintendo / Xbox / Steam 联机加速</span>
          <span class="font-mono shrink-0">UDP 3478-3479 直通</span>
        </div>
      </div>

      <!-- 4. 普通硬路由 / 光猫单设备按需接管向导 -->
      <div class="p-4 rounded-xl border space-y-3 flex flex-col justify-between" style="border-color: var(--cbx-border); background: var(--cbx-surface-sub);">
        <div class="flex items-start justify-between gap-3">
          <div class="space-y-1 min-w-0">
            <div class="text-xs sm:text-sm font-semibold cbx-text-main flex items-center gap-2 flex-wrap">
              <span>光猫 / 硬路由单设备按需接入</span>
              <span class="text-[11px] font-mono tabular-nums cbx-text-muted">在线 {{ summary.online_devices }} 台</span>
            </div>
            <p class="text-xs cbx-text-sub leading-relaxed">
              路由器不支持改 DHCP 或静态路由时，哪台手机/电脑需要加速就单独填参数，全家零影响。
            </p>
          </div>
          <button
            type="button"
            @click="guideOpen = !guideOpen"
            class="px-2.5 py-1 rounded-lg cbx-btn-ghost text-xs font-semibold shrink-0 cursor-pointer whitespace-nowrap"
          >
            {{ guideOpen ? '收起步骤' : '查看填法' }}
          </button>
        </div>

        <div v-if="guideOpen" class="pt-2.5 border-t space-y-2 text-xs font-mono tabular-nums" style="border-color: var(--cbx-border-soft);">
          <div class="flex items-center justify-between gap-2">
            <span class="cbx-text-sub font-sans">手机/电脑手动网关与 DNS：</span>
            <button type="button" @click="copyText(guide.gateway_ip, 'gw')" class="cbx-btn-ghost px-2 py-0.5 rounded text-[11px] cursor-pointer">
              {{ guide.gateway_ip || '待探测' }} · {{ copiedKey === 'gw' ? '已复制' : '复制' }}
            </button>
          </div>
          <div class="flex items-center justify-between gap-2">
            <span class="cbx-text-sub font-sans">HTTP / SOCKS5 混合代理：</span>
            <button type="button" @click="copyText(`${guide.gateway_ip}:${guide.mixed_port}`, 'proxy')" class="cbx-btn-ghost px-2 py-0.5 rounded text-[11px] cursor-pointer">
              {{ guide.gateway_ip || '--' }}:{{ guide.mixed_port || 7890 }} · {{ copiedKey === 'proxy' ? '已复制' : '复制' }}
            </button>
          </div>
          <div class="text-[11px] cbx-text-muted font-sans leading-relaxed">
            步骤：在目标设备 Wi-Fi 详情中将 IP 改为静态（或仅配置 HTTP 代理），填入上方地址即可立即生效，完成后可在下方设备列表看到该设备上线。
          </div>
        </div>
        <div v-else class="pt-2.5 border-t text-[11px] cbx-text-muted flex items-center justify-between gap-2 font-mono tabular-nums" style="border-color: var(--cbx-border-soft);">
          <span>网关/DNS: {{ guide.gateway_ip || '自动探测' }}</span>
          <span>代理端口: {{ guide.mixed_port || 7890 }}</span>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import CbxIcon from './CbxIcon.vue'
import { apiFetch } from '../utils/apiFetch'

import { copyTextToClipboard } from '../utils/clipboard'

const emit = defineEmits(['updated', 'notify'])

const saving = ref(false)
const guideOpen = ref(false)
const copiedURL = ref(false)
const copiedKey = ref('')

const scenes = reactive({
  iot_direct_umbrella: false,
  new_devices_default_direct: false,
  nas_media_pt_guard: false,
  custom_media_domains: [],
  custom_pt_domains: [],
  gaming_low_latency: false,
  gaming_device_ips: [],
  single_device_guide_expanded: false,
})

const summary = reactive({
  iot_count: 0,
  nas_count: 0,
  game_count: 0,
  online_devices: 0,
  iot_candidates: [],
  nas_candidates: [],
  game_candidates: [],
})

const expanded = reactive({
  iot: false,
  nas: false,
  game: false,
})

const visibleIotCandidates = computed(() => expanded.iot ? summary.iot_candidates : summary.iot_candidates.slice(0, 2))
const visibleNasCandidates = computed(() => expanded.nas ? summary.nas_candidates : summary.nas_candidates.slice(0, 2))
const visibleGameCandidates = computed(() => expanded.game ? summary.game_candidates : summary.game_candidates.slice(0, 2))

function toggleExpand(kind) {
  expanded[kind] = !expanded[kind]
}

const guide = reactive({
  gateway_ip: '',
  dns_ip: '',
  dns_port: 53,
  mixed_port: 7890,
  cubex_local_url: 'http://cubex.local:2026',
})

const cubexLocal = reactive({
  access_url: 'http://cubex.local:2026',
  running: false,
  bound_ip: '',
  fallback_note: '',
})

const whitelistSummary = reactive({
  active: false,
  allowed_count: 0,
  caller_ip: '',
  caller_mac: '',
  caller_whitelisted: false,
  openwrt_forwarder_mode: false,
  dns_exempt_count: 0,
})

const cubexLocalTip = computed(() => {
  if (cubexLocal.running && cubexLocal.bound_ip) {
    return `免查 IP 访问已就绪（mDNS + 内置 DNS 双通道 -> ${cubexLocal.bound_ip}），点击复制`
  }
  return cubexLocal.fallback_note || '由内置 DNS 提供 cubex.local 解析，点击复制地址'
})

async function fetchFamilyScenes() {
  try {
    const res = await apiFetch('/api/v1/profile/family-scenes')
    if (!res.ok) return
    const data = await res.json()
    if (!data?.ok) return
    if (data.scenes) Object.assign(scenes, data.scenes)
    if (data.summary) {
      summary.iot_count = data.summary.iot_count || 0
      summary.nas_count = data.summary.nas_count || 0
      summary.game_count = data.summary.game_count || 0
      summary.online_devices = data.summary.online_devices || 0
      summary.iot_candidates = Array.isArray(data.summary.iot_candidates) ? data.summary.iot_candidates : []
      summary.nas_candidates = Array.isArray(data.summary.nas_candidates) ? data.summary.nas_candidates : []
      summary.game_candidates = Array.isArray(data.summary.game_candidates) ? data.summary.game_candidates : []
    }
    if (data.single_device_guide) Object.assign(guide, data.single_device_guide)
    if (data.cubex_local) Object.assign(cubexLocal, data.cubex_local)
    if (data.whitelist_summary) Object.assign(whitelistSummary, data.whitelist_summary)
  } catch (_) {}
}

async function addCallerToWhitelist() {
  if (!whitelistSummary.caller_ip) return
  saving.value = true
  try {
    const res = await apiFetch('/api/v1/host/router/clients/toggle', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        ip: whitelistSummary.caller_ip,
        mac: whitelistSummary.caller_mac || '',
        enable: true,
        mode: 'proxy',
      }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok || data?.status === 'error') {
      emit('notify', { message: data?.error || '加入白名单失败', isError: true })
      return
    }
    emit('notify', { message: `已将本机 (${whitelistSummary.caller_ip}) 加入代理白名单`, isError: false })
    emit('updated')
    await fetchFamilyScenes()
  } catch (e) {
    emit('notify', { message: '加入白名单异常: ' + e.message, isError: true })
  } finally {
    saving.value = false
  }
}

async function toggleField(field, val) {
  const prev = scenes[field]
  scenes[field] = Boolean(val)
  saving.value = true
  try {
    const res = await apiFetch('/api/v1/profile/family-scenes', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...scenes }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok || !data?.ok) {
      scenes[field] = prev
      emit('notify', { message: data?.error || '家庭场景保存失败', isError: true })
      return
    }
    const extra = []
    if (data.affected_iot > 0) extra.push(`已将 ${data.affected_iot} 台智能家居设为直连`)
    if (data.affected_nas > 0) extra.push(`已将 ${data.affected_nas} 台 NAS 设为影音档位`)
    emit('notify', {
      message: extra.length > 0 ? `家庭场景已生效：${extra.join('，')}` : (data.message || '家庭场景配置已生效'),
      isError: false,
    })
    emit('updated')
    await fetchFamilyScenes()
  } catch (e) {
    scenes[field] = prev
    emit('notify', { message: '家庭场景请求异常: ' + e.message, isError: true })
  } finally {
    saving.value = false
  }
}

async function copyLocalURL() {
  const txt = cubexLocal.access_url || 'http://cubex.local:2026'
  const ok = await copyTextToClipboard(txt)
  if (ok) {
    copiedURL.value = true
    emit('notify', { message: `已复制面板地址: ${txt}`, isError: false })
    setTimeout(() => { copiedURL.value = false }, 1600)
  } else {
    emit('notify', { message: '复制失败，请手动选中地址复制', isError: true })
  }
}

async function copyText(txt, key) {
  if (!txt) return
  const ok = await copyTextToClipboard(txt)
  if (ok) {
    copiedKey.value = key
    emit('notify', { message: `已复制: ${txt}`, isError: false })
    setTimeout(() => { copiedKey.value = '' }, 1600)
  } else {
    emit('notify', { message: '复制失败，请手动选中复制', isError: true })
  }
}

onMounted(() => {
  fetchFamilyScenes()
})
</script>
