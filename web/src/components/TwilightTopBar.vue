<template>
  <header
    class="macos-topbar shrink-0 flex items-center justify-between gap-2 sm:gap-3 2xl:gap-4 select-none z-30 transition-colors duration-200"
    style="contain: layout style;"
  >
    <!-- 左侧：CubeX 醒目品牌与常驻版本徽标 -->
    <div class="flex items-center gap-2 sm:gap-3 shrink-0 min-w-0">
      <img
        src="/logo-cubex.svg"
        class="shrink-0 object-contain transition-transform duration-200"
        style="width: var(--cbx-brand-icon-size); height: var(--cbx-brand-icon-size);"
        alt="CubeX Logo"
      />
      <div class="flex items-center gap-2 sm:gap-2.5 min-w-0">
        <span
          class="cbx-text-main font-mono whitespace-nowrap inline-block"
          style="font-size: var(--cbx-wordmark-fs); font-weight: var(--cbx-wordmark-fw); letter-spacing: var(--cbx-wordmark-ls); line-height: var(--cbx-wordmark-lh);"
        >
          CubeX
        </span>
        <span
          v-if="appVersion && appVersion !== '--' && appVersion !== 'vcheck'"
          class="cbx-dot-badge font-mono tabular-nums text-xs font-semibold px-2.5 py-1 hidden sm:inline-flex items-center gap-1.5 whitespace-nowrap shrink-0"
          title="CubeX 控制面当前运行版本"
        >
          <span class="cbx-dot" style="background: var(--cbx-ok-fg);" aria-hidden="true"></span>
          <span>{{ appVersion }}</span>
        </span>
      </div>
    </div>

    <!-- 中间：双核热切下凹轨道（正在使用的内核放大提亮 + 实时版本 + 在线状态点，待命内核主动收敛） -->
    <div class="flex-1 flex items-center justify-center px-0.5 sm:px-2 min-w-0">
      <div
        id="cubex-topbar-engine-switch"
        role="group"
        aria-label="双核引擎切换"
        class="cbx-engine-track flex items-center gap-1 h-10 sm:h-11 md:h-[48px] px-1.5 rounded-full shrink-0 max-w-full"
      >
        <button
          type="button"
          :aria-pressed="activeEngine === 'singbox'"
          @click="$emit('switch-engine', 'singbox')"
          :disabled="isSwitchingEngine"
          :class="[
            'rounded-full font-mono transition-all duration-150 flex items-center cursor-pointer select-none whitespace-nowrap shrink-0',
            activeEngine === 'singbox'
              ? 'active-engine h-8 sm:h-9 md:h-[40px] px-2.5 sm:px-3.5 2xl:px-4 gap-1.5 text-xs sm:text-sm md:text-[15px] font-extrabold'
              : 'standby-engine h-7 sm:h-8 md:h-[34px] px-2 sm:px-3 2xl:px-3.5 gap-1 text-[11px] sm:text-xs md:text-[13px] font-medium'
          ]"
          :title="singboxVer ? (activeEngine === 'singbox' ? `当前运行内核：sing-box ${singboxVer}` : `切换至 sing-box ${singboxVer} 极速内核`) : '切换至 sing-box 极速内核'"
        >
          <span
            v-if="activeEngine === 'singbox'"
            class="cbx-engine-live-dot shrink-0"
            aria-hidden="true"
          ></span>
          <img
            src="/logo-singbox.svg"
            :class="[
              'object-contain shrink-0 transition-transform duration-150',
              activeEngine === 'singbox'
                ? 'w-[22px] h-[22px] md:w-6 md:h-6'
                : 'w-4 h-4 md:w-[17px] md:h-[17px] cbx-standby-logo'
            ]"
            alt=""
            aria-hidden="true"
          />
          <span class="lg:hidden">SB</span>
          <span class="hidden lg:inline tracking-tight">sing-box</span>
          <span
            v-if="activeEngine === 'singbox' && singboxVer"
            class="cbx-engine-ver-pill font-mono tabular-nums text-[11px] font-bold px-1.5 py-0.5 rounded-md leading-none hidden md:inline-flex items-center"
          >
            {{ singboxVer }}
          </span>
          <span v-if="activeEngine === 'singbox'" class="sr-only">（当前运行中）</span>
        </button>

        <button
          type="button"
          :aria-pressed="activeEngine === 'mihomo'"
          @click="$emit('switch-engine', 'mihomo')"
          :disabled="isSwitchingEngine"
          :class="[
            'rounded-full font-mono transition-all duration-150 flex items-center cursor-pointer select-none whitespace-nowrap shrink-0',
            activeEngine === 'mihomo'
              ? 'active-engine h-8 sm:h-9 md:h-[40px] px-2.5 sm:px-3.5 2xl:px-4 gap-1.5 text-xs sm:text-sm md:text-[15px] font-extrabold'
              : 'standby-engine h-7 sm:h-8 md:h-[34px] px-2 sm:px-3 2xl:px-3.5 gap-1 text-[11px] sm:text-xs md:text-[13px] font-medium'
          ]"
          :title="mihomoVer ? (activeEngine === 'mihomo' ? `当前运行内核：Mihomo ${mihomoVer}` : `切换至 Mihomo ${mihomoVer} 规则完备内核`) : '切换至 Mihomo 规则完备内核'"
        >
          <span
            v-if="activeEngine === 'mihomo'"
            class="cbx-engine-live-dot shrink-0"
            aria-hidden="true"
          ></span>
          <img
            src="/logo-mihomo.svg"
            :class="[
              'object-contain shrink-0 transition-transform duration-150',
              activeEngine === 'mihomo'
                ? 'w-[22px] h-[22px] md:w-6 md:h-6'
                : 'w-4 h-4 md:w-[17px] md:h-[17px] cbx-standby-logo'
            ]"
            alt=""
            aria-hidden="true"
          />
          <span class="lg:hidden">MH</span>
          <span class="hidden lg:inline tracking-tight">Mihomo</span>
          <span
            v-if="activeEngine === 'mihomo' && mihomoVer"
            class="cbx-engine-ver-pill font-mono tabular-nums text-[11px] font-bold px-1.5 py-0.5 rounded-md leading-none hidden md:inline-flex items-center"
          >
            {{ mihomoVer }}
          </span>
          <span v-if="activeEngine === 'mihomo'" class="sr-only">（当前运行中）</span>
        </button>
      </div>

      <!-- 热切中状态提示 -->
      <span
        v-if="isSwitchingEngine"
        class="text-xs font-mono font-semibold ml-2.5 hidden xl:inline-flex items-center gap-1.5 whitespace-nowrap shrink-0"
        style="color: var(--cbx-accent-fg);"
      >
        <CbxIcon name="refresh" :size="15" class="animate-spin" />
        <span>切换中...</span>
      </span>
    </div>

    <!-- 右侧：<640px 精简为「日志 + 更多工具 + 主题」3 钮；>=640px 展开完整实用胶囊 -->
    <div id="cubex-topbar-actions" class="flex items-center gap-1.5 sm:gap-2 shrink-0 relative">
      <button
        type="button"
        data-testid="topbar-guide-btn"
        @click="$emit('open-guide')"
        class="hidden sm:inline-flex h-10 w-10 lg:w-auto lg:px-2.5 2xl:px-3.5 rounded-full macos-capsule text-[13px] font-semibold cbx-text-main items-center justify-center gap-1.5 transition-colors cursor-pointer whitespace-nowrap shrink-0 cbx-touch-extend"
        title="查看内置使用说明与 30 秒外网不通自查"
        aria-label="使用说明"
      >
        <CbxIcon name="book" :size="16" style="color: var(--cbx-accent-fg);" class="shrink-0" />
        <span class="hidden lg:inline cbx-topbar-label-secondary">使用说明</span>
      </button>

      <a
        href="/deploy"
        class="hidden sm:inline-flex sm:w-auto sm:h-10 sm:px-2.5 2xl:px-3.5 rounded-full macos-capsule text-[13px] font-semibold cbx-text-main items-center justify-center gap-1.5 transition-colors cursor-pointer whitespace-nowrap shrink-0 cbx-touch-extend"
        title="打开 CubeX 独立部署与主路由联动向导"
      >
        <CbxIcon name="rocket" :size="16" style="color: var(--cbx-accent-fg);" class="shrink-0" />
        <span class="hidden sm:inline cbx-topbar-label-secondary">部署向导</span>
      </a>

      <button
        type="button"
        data-testid="topbar-logs-btn"
        @click="$emit('open-logs')"
        class="h-10 w-10 sm:w-auto sm:px-2.5 2xl:px-3.5 rounded-full macos-capsule text-[13px] font-semibold cbx-text-main inline-flex items-center justify-center gap-1.5 transition-colors cursor-pointer whitespace-nowrap shrink-0"
        title="查看实时系统日志、活跃连接树与复制脱敏诊断报告"
        aria-label="查看系统日志"
      >
        <CbxIcon name="logs" :size="16" style="color: var(--cbx-accent-fg);" class="shrink-0" />
        <span class="hidden sm:inline">日志</span>
      </button>

      <div
        class="hidden sm:flex h-10 items-center justify-center gap-1.5 px-2.5 2xl:px-3.5 rounded-full macos-capsule text-[13px] select-none transition-colors cursor-default whitespace-nowrap shrink-0"
        :title="`主路由: ${routerName} ${routerVersion}`"
      >
        <img :src="routerLogo" class="w-5 h-5 object-contain shrink-0" alt="" aria-hidden="true" />
        <span class="font-semibold cbx-text-main hidden lg:inline cbx-topbar-label-secondary truncate max-w-[88px] 2xl:max-w-[104px]">{{ routerName }}</span>
        <span v-if="routerVersion && routerVersion !== '--'" class="cbx-text-muted font-mono text-xs hidden lg:inline cbx-topbar-label-secondary" aria-hidden="true">·</span>
        <span v-if="routerVersion && routerVersion !== '--'" class="font-mono text-xs 2xl:text-[13px] font-semibold truncate max-w-[76px] sm:max-w-none tabular-nums" style="color: var(--cbx-accent-fg);">{{ routerVersion }}</span>
      </div>

      <!-- 手机竖屏 (<640px) 收纳「使用说明 + 部署向导 + 主路由状态」原生 Popover 菜单 -->
      <button
        type="button"
        popovertarget="cbx-mobile-tools-popover"
        popovertargetaction="toggle"
        @click="!supportsPopover && (mobileToolsFallbackOpen = !mobileToolsFallbackOpen)"
        class="sm:hidden w-10 h-10 rounded-full macos-capsule cbx-text-main flex items-center justify-center cursor-pointer shrink-0"
        style="anchor-name: --cbx-more-tools;"
        aria-label="更多工具与主路由状态"
        aria-controls="cbx-mobile-tools-popover"
        title="使用说明、部署向导与主路由信息"
      >
        <CbxIcon name="sliders" :size="17" style="color: var(--cbx-accent-fg);" />
      </button>

      <div
        id="cbx-mobile-tools-popover"
        ref="mobileToolsPopoverRef"
        :popover="supportsPopover ? 'auto' : undefined"
        v-show="supportsPopover || mobileToolsFallbackOpen"
        class="cbx-mobile-tools-popover cbx-modal-shell rounded-2xl border p-3 shadow-2xl space-y-2 text-[13px]"
        style="border-color: var(--cbx-border-strong); position-anchor: --cbx-more-tools;"
      >
        <div class="flex items-center justify-between gap-2 px-2 py-1.5 rounded-lg" style="background: var(--cbx-surface-sub);">
          <div class="flex items-center gap-2 min-w-0">
            <img :src="routerLogo" class="w-5 h-5 object-contain shrink-0" alt="" aria-hidden="true" />
            <span class="font-semibold cbx-text-main truncate">{{ routerName }}</span>
          </div>
          <span v-if="routerVersion && routerVersion !== '--'" class="font-mono text-xs font-semibold tabular-nums shrink-0" style="color: var(--cbx-accent-fg);">{{ routerVersion }}</span>
        </div>

        <button
          type="button"
          @click="closeMobileTools(); $emit('open-guide')"
          class="w-full min-h-[44px] px-3 rounded-xl cbx-btn-ghost font-semibold flex items-center gap-2.5 text-left cursor-pointer"
        >
          <CbxIcon name="book" :size="17" style="color: var(--cbx-accent-fg);" class="shrink-0" />
          <span>内置使用说明与自查</span>
        </button>

        <a
          href="/deploy"
          class="w-full min-h-[44px] px-3 rounded-xl cbx-btn-ghost font-semibold flex items-center gap-2.5 text-left cursor-pointer"
        >
          <CbxIcon name="rocket" :size="17" style="color: var(--cbx-accent-fg);" class="shrink-0" />
          <span>打开独立部署向导</span>
        </a>
      </div>

      <!-- 深色哑光 / 浅色陶瓷 一键切换 -->
      <button
        type="button"
        @click.stop="$emit('toggle-color-mode')"
        class="w-10 h-10 rounded-full macos-capsule cbx-text-main flex items-center justify-center transition-colors duration-150 cursor-pointer select-none shrink-0"
        :aria-label="colorMode === 'dark' ? '切换为温润浅色模式' : '切换为哑光深色模式'"
        :title="colorMode === 'dark' ? '当前：哑光深色 · 点击切换为温润浅色' : '当前：温润浅色 · 点击切换为哑光深色'"
      >
        <CbxIcon :name="colorMode === 'dark' ? 'sun' : 'moon'" :size="19" />
      </button>
    </div>
  </header>
</template>

<script setup>
import { computed, ref } from 'vue'
import CbxIcon from './CbxIcon.vue'

const props = defineProps({
  routerName: {
    type: String,
    default: '自适应网关'
  },
  routerVersion: {
    type: String,
    default: '--'
  },
  routerLogo: {
    type: String,
    default: '/logo-cubex.svg'
  },
  appVersion: {
    type: String,
    default: '--'
  },
  coreVersions: {
    type: Object,
    default: () => ({})
  },
  activeEngine: {
    type: String,
    default: 'singbox'
  },
  isSwitchingEngine: {
    type: Boolean,
    default: false
  },
  colorMode: {
    type: String,
    default: 'dark'
  }
})

defineEmits(['switch-engine', 'toggle-color-mode', 'open-logs', 'open-guide'])

const supportsPopover = typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover')
const mobileToolsPopoverRef = ref(null)
const mobileToolsFallbackOpen = ref(false)

function closeMobileTools() {
  mobileToolsFallbackOpen.value = false
  try {
    if (supportsPopover && mobileToolsPopoverRef.value?.hidePopover) {
      mobileToolsPopoverRef.value.hidePopover()
    }
  } catch (_) {}
}

function normalizeCoreVersion(raw) {
  if (!raw || typeof raw !== 'string') return ''
  const v = raw.trim()
  if (!v || v === '--' || v === 'vcheck') return ''
  return v.startsWith('v') || v.startsWith('V') ? v : `v${v}`
}

const singboxVer = computed(() => normalizeCoreVersion(props.coreVersions?.sing_box || props.coreVersions?.singbox))
const mihomoVer = computed(() => normalizeCoreVersion(props.coreVersions?.mihomo))
</script>
