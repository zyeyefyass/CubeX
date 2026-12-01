<template>
  <header
    class="macos-topbar shrink-0 h-14 sm:h-16 md:h-[68px] px-2.5 sm:px-5 lg:px-7 flex items-center justify-between gap-2 sm:gap-3 lg:gap-4 select-none z-30 transition-colors duration-200"
    style="contain: layout style paint;"
  >
    <!-- 左侧：CubeX 醒目品牌与版本状态 -->
    <div class="flex items-center gap-2 sm:gap-3 shrink-0 min-w-0">
      <img
        src="/logo-cubex.svg"
        class="w-8 h-8 sm:w-9 sm:h-9 md:w-[38px] md:h-[38px] shrink-0 object-contain transition-transform duration-200"
        alt="CubeX Logo"
      />
      <div class="flex items-center gap-2.5 min-w-0">
        <span class="text-base sm:text-lg md:text-xl font-bold tracking-tight cbx-text-main font-mono leading-none whitespace-nowrap hidden min-[360px]:inline">
          CubeX
        </span>
        <span
          v-if="appVersion && appVersion !== '--'"
          class="cbx-dot-badge font-mono tabular-nums text-xs px-2.5 py-1 hidden xl:inline-flex items-center gap-1.5 whitespace-nowrap shrink-0"
        >
          <span class="cbx-dot" style="background: var(--cbx-ok-fg);" aria-hidden="true"></span>
          <span>{{ appVersion }}</span>
        </span>
      </div>
    </div>

    <!-- 中间：双核热切胶囊 -->
    <div class="flex-1 flex items-center justify-center px-0.5 sm:px-2 min-w-0">
      <div
        id="cubex-topbar-engine-switch"
        role="group"
        aria-label="双核代理引擎切换"
        class="flex items-center h-9 sm:h-10 md:h-[42px] p-1 rounded-full macos-capsule max-w-full"
      >
        <button
          type="button"
          :aria-pressed="activeEngine === 'singbox'"
          @click="$emit('switch-engine', 'singbox')"
          :disabled="isSwitchingEngine"
          :class="[
            'h-7 sm:h-8 md:h-[34px] px-2 sm:px-3.5 md:px-4 rounded-full text-xs sm:text-[13px] md:text-sm font-mono transition-colors flex items-center gap-1.5 sm:gap-2 cursor-pointer select-none font-semibold whitespace-nowrap shrink-0',
            activeEngine === 'singbox' ? 'active-engine' : ''
          ]"
          :title="coreVersions?.sing_box ? `切换至 sing-box ${coreVersions.sing_box} 极速内核` : '切换至 sing-box 极速内核'"
        >
          <img
            src="/logo-singbox.svg"
            class="w-[18px] h-[18px] md:w-5 md:h-5 object-contain shrink-0"
            alt="sing-box"
          />
          <span class="lg:hidden">SB</span>
          <span class="hidden lg:inline">sing-box</span>
        </button>
        <button
          type="button"
          :aria-pressed="activeEngine === 'mihomo'"
          @click="$emit('switch-engine', 'mihomo')"
          :disabled="isSwitchingEngine"
          :class="[
            'h-7 sm:h-8 md:h-[34px] px-2 sm:px-3.5 md:px-4 rounded-full text-xs sm:text-[13px] md:text-sm font-mono transition-colors flex items-center gap-1.5 sm:gap-2 cursor-pointer select-none font-semibold whitespace-nowrap shrink-0',
            activeEngine === 'mihomo' ? 'active-engine' : ''
          ]"
          :title="coreVersions?.mihomo ? `切换至 Mihomo ${coreVersions.mihomo} 规则完备内核` : '切换至 Mihomo 规则完备内核'"
        >
          <img
            src="/logo-mihomo.svg"
            class="w-[18px] h-[18px] md:w-5 md:h-5 object-contain shrink-0"
            alt="Mihomo"
          />
          <span class="lg:hidden">MH</span>
          <span class="hidden lg:inline">Mihomo</span>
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

    <!-- 右侧：部署向导 + 主路由胶囊 + 主题切换 -->
    <div class="flex items-center gap-1.5 sm:gap-2.5 shrink-0">
      <a
        href="/deploy"
        class="h-8 w-8 sm:w-auto sm:h-10 sm:px-3.5 rounded-full macos-capsule text-[13px] md:text-sm font-semibold cbx-text-main inline-flex items-center justify-center gap-2 transition-colors cursor-pointer whitespace-nowrap shrink-0 cbx-touch-extend"
        title="打开 CubeX 独立部署与主路由联动向导"
      >
        <CbxIcon name="rocket" :size="18" style="color: var(--cbx-accent-fg);" class="shrink-0" />
        <span class="hidden sm:inline">部署向导</span>
      </a>

      <div
        class="h-8 sm:h-10 flex items-center justify-center gap-1.5 sm:gap-2 px-2 sm:px-3.5 rounded-full macos-capsule text-[13px] md:text-sm select-none transition-colors cursor-default whitespace-nowrap shrink-0"
        :title="`主路由: ${routerName} ${routerVersion}`"
      >
        <img :src="routerLogo" class="w-[18px] h-[18px] sm:w-[22px] sm:h-[22px] object-contain shrink-0" :alt="routerName" />
        <span class="font-semibold cbx-text-main hidden xl:inline truncate max-w-[120px]">{{ routerName }}</span>
        <span class="cbx-text-muted font-mono text-xs hidden xl:inline" aria-hidden="true">·</span>
        <span class="font-mono text-xs sm:text-[13px] md:text-sm font-semibold truncate max-w-[96px] sm:max-w-none tabular-nums hidden min-[410px]:inline" style="color: var(--cbx-accent-fg);">{{ routerVersion }}</span>
      </div>

      <!-- 深色哑光 / 浅色陶瓷 一键切换 -->
      <button
        type="button"
        @click.stop="$emit('toggle-color-mode')"
        class="w-8 h-8 sm:w-10 sm:h-10 rounded-full macos-capsule cbx-text-main flex items-center justify-center transition-colors duration-150 cursor-pointer select-none shrink-0 cbx-touch-extend"
        :aria-label="colorMode === 'dark' ? '切换为温润浅色模式' : '切换为哑光深色模式'"
        :title="colorMode === 'dark' ? '当前：哑光深色 · 点击切换为温润浅色' : '当前：温润浅色 · 点击切换为哑光深色'"
      >
        <CbxIcon :name="colorMode === 'dark' ? 'sun' : 'moon'" :size="19" />
      </button>
    </div>
  </header>
</template>

<script setup>
import CbxIcon from './CbxIcon.vue'

defineProps({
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
    default: 'sing-box'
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

defineEmits(['switch-engine', 'toggle-color-mode', 'open-logs'])
</script>
