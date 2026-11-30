<template>
  <header
    class="macos-topbar shrink-0 h-14 md:h-16 px-2.5 sm:px-5 md:px-6 flex items-center justify-between gap-1.5 sm:gap-3 select-none z-30 transition-colors duration-200"
    style="contain: layout style paint;"
  >
    <!-- 左侧：CubeX 品牌 -->
    <div class="flex items-center gap-2 sm:gap-2.5 shrink-0 min-w-0">
      <img
        src="/logo-cubex.svg"
        class="w-7 h-7 sm:w-8 sm:h-8 shrink-0 transition-transform duration-200 cursor-pointer"
        alt="CubeX Logo"
      />
      <span class="text-sm md:text-base font-semibold tracking-wide cbx-text-main font-mono hidden min-[360px]:inline">
        CubeX
      </span>
    </div>

    <!-- 中间：双核热切胶囊 -->
    <div class="flex-1 flex items-center justify-center px-1 sm:px-2 min-w-0">
      <div
        id="cubex-topbar-engine-switch"
        class="flex items-center p-0.5 sm:p-1 rounded-full macos-capsule max-w-full"
      >
        <button
          @click="$emit('switch-engine', 'singbox')"
          :disabled="isSwitchingEngine"
          :class="[
            'min-h-[32px] sm:min-h-[34px] px-2.5 sm:px-3.5 py-1 rounded-full text-[11px] sm:text-xs font-mono transition-colors flex items-center gap-1.5 sm:gap-2 cursor-pointer select-none font-semibold shrink-0',
            activeEngine === 'singbox' ? 'active-engine' : ''
          ]"
          :title="coreVersions?.sing_box ? `切换至 sing-box ${coreVersions.sing_box} 极速内核` : '切换至 sing-box 极速内核'"
        >
          <img
            src="/logo-singbox.svg"
            class="w-4 h-4 sm:w-4.5 sm:h-4.5 object-contain shrink-0"
            alt="sing-box"
          />
          <span class="lg:hidden">SB</span>
          <span class="hidden lg:inline">sing-box</span>
        </button>
        <button
          @click="$emit('switch-engine', 'mihomo')"
          :disabled="isSwitchingEngine"
          :class="[
            'min-h-[32px] sm:min-h-[34px] px-2.5 sm:px-3.5 py-1 rounded-full text-[11px] sm:text-xs font-mono transition-colors flex items-center gap-1.5 sm:gap-2 cursor-pointer select-none font-semibold shrink-0',
            activeEngine === 'mihomo' ? 'active-engine' : ''
          ]"
          :title="coreVersions?.mihomo ? `切换至 Mihomo ${coreVersions.mihomo} 规则完备内核` : '切换至 Mihomo 规则完备内核'"
        >
          <img
            src="/logo-mihomo.svg"
            class="w-4 h-4 sm:w-4.5 sm:h-4.5 object-contain shrink-0"
            alt="Mihomo"
          />
          <span class="lg:hidden">MH</span>
          <span class="hidden lg:inline">Mihomo</span>
        </button>
      </div>

      <!-- 热切中状态提示 -->
      <span
        v-if="isSwitchingEngine"
        class="text-[11px] font-mono font-semibold ml-2 hidden lg:inline-flex items-center gap-1"
        style="color: var(--cbx-accent-fg);"
      >
        <CbxIcon name="refresh" :size="13" class="animate-spin" />
        <span>切换中...</span>
      </span>
    </div>

    <!-- 右侧：部署向导 + 主路由胶囊 + 主题切换 -->
    <div class="flex items-center gap-1.5 sm:gap-2.5 shrink-0">
      <a
        href="/deploy"
        class="px-2.5 sm:px-3 py-1.5 rounded-full macos-capsule text-xs font-semibold cbx-text-main inline-flex items-center gap-1.5 transition-colors cursor-pointer whitespace-nowrap shrink-0"
        title="打开 CubeX 独立部署与主路由联动向导"
      >
        <CbxIcon name="rocket" :size="14" style="color: var(--cbx-accent-fg);" class="shrink-0" />
        <span class="hidden sm:inline">部署向导</span>
      </a>

      <div
        class="flex items-center gap-1 sm:gap-1.5 px-2.5 sm:px-3 py-1.5 rounded-full macos-capsule text-xs select-none transition-colors cursor-default max-w-[130px] sm:max-w-none whitespace-nowrap shrink-0"
        :title="`主路由: ${routerName} ${routerVersion}`"
      >
        <img :src="routerLogo" class="w-4 h-4 object-contain shrink-0" :alt="routerName" />
        <span class="font-semibold cbx-text-main hidden lg:inline truncate">{{ routerName }}</span>
        <span class="cbx-text-muted font-mono text-[10px] hidden lg:inline">·</span>
        <span class="font-mono text-[11px] font-semibold truncate tabular-nums" style="color: var(--cbx-accent-fg);">{{ routerVersion }}</span>
      </div>

      <!-- 深色哑光 / 浅色陶瓷 一键切换 -->
      <button
        @click.stop="$emit('toggle-color-mode')"
        class="w-8 h-8 sm:w-9 sm:h-9 rounded-full macos-capsule cbx-text-main flex items-center justify-center transition-colors duration-150 cursor-pointer select-none shrink-0 cbx-touch-extend"
        :aria-label="colorMode === 'dark' ? '切换为温润浅色模式' : '切换为哑光深色模式'"
        :title="colorMode === 'dark' ? '当前：哑光深色 · 点击切换为温润浅色' : '当前：温润浅色 · 点击切换为哑光深色'"
      >
        <CbxIcon :name="colorMode === 'dark' ? 'sun' : 'moon'" :size="16" />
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
