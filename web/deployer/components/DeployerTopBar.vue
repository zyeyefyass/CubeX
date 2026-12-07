<template>
  <header
    class="deployer-topbar shrink-0 flex items-center justify-between gap-2 sm:gap-3 lg:gap-4 select-none z-30 transition-colors duration-200"
    style="contain: layout style;"
  >
    <!-- 左侧：品牌标识与常驻状态版本 -->
    <div class="flex items-center gap-2 sm:gap-3 shrink-0 min-w-0">
      <img
        src="/logo-cubex.svg"
        class="shrink-0 object-contain"
        style="width: var(--cbx-brand-icon-size); height: var(--cbx-brand-icon-size);"
        alt="CubeX Logo"
      />
      <div class="flex items-center gap-2 sm:gap-2.5 min-w-0">
        <span
          class="cbx-text-main font-mono whitespace-nowrap"
          style="font-size: var(--cbx-wordmark-fs); font-weight: var(--cbx-wordmark-fw); letter-spacing: var(--cbx-wordmark-ls); line-height: var(--cbx-wordmark-lh);"
        >
          CubeX
        </span>
        <span class="text-sm sm:text-[15px] md:text-base font-semibold cbx-text-sub leading-none whitespace-nowrap hidden min-[380px]:inline">
          部署向导
        </span>
        <span
          v-if="version && version !== '--'"
          class="cbx-dot-badge font-mono tabular-nums text-xs font-semibold px-2.5 py-1 hidden sm:inline-flex items-center gap-1.5 whitespace-nowrap shrink-0"
        >
          <span class="cbx-dot" :style="{ background: online ? 'var(--cbx-ok-fg)' : 'var(--cbx-danger-fg)' }" aria-hidden="true"></span>
          <span>{{ version }}</span>
        </span>
      </div>
    </div>

    <!-- 中间：线性步骤指示（1280px+ 桌面展示，零挤压自适应） -->
    <nav aria-label="部署步骤" class="hidden xl:flex items-center gap-1.5 min-w-0">
      <template v-for="(step, idx) in visibleSteps" :key="step.num">
        <button
          type="button"
          :disabled="step.disabled"
          :aria-current="step.active ? 'step' : undefined"
          @click="$emit('select-step', step.num)"
          class="h-9 px-3 rounded-lg text-[13px] font-medium flex items-center gap-1.5 transition-colors cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed whitespace-nowrap shrink-0"
          :class="step.active ? 'cbx-badge-info font-semibold' : 'cbx-text-sub hover:bg-[var(--cbx-surface-hover)]'"
        >
          <span class="font-mono tabular-nums text-xs">{{ step.num }}.</span>
          <span>{{ step.label }}</span>
        </button>
        <span v-if="idx < visibleSteps.length - 1" class="cbx-text-muted text-xs font-mono" aria-hidden="true">/</span>
      </template>
    </nav>

    <!-- 右侧：一键体检 + 返回控制台 + 深浅主题切换（统一 36px-40px 高度） -->
    <div class="flex items-center gap-1.5 sm:gap-2.5 shrink-0">
      <button
        type="button"
        @click="$emit('open-doctor')"
        class="h-10 px-3 sm:px-4 rounded-full deployer-capsule text-[13px] md:text-sm font-semibold inline-flex items-center gap-1.5 sm:gap-2 cursor-pointer whitespace-nowrap shrink-0"
        title="运行一键网络与环境体检"
      >
        <CbxIcon name="radar" :size="18" style="color: var(--cbx-accent-fg);" class="shrink-0" />
        <span>一键体检</span>
      </button>

      <a
        v-if="mode === 'integrated'"
        href="/"
        class="h-10 w-10 sm:w-auto sm:px-4 rounded-full deployer-capsule text-[13px] md:text-sm font-semibold inline-flex items-center justify-center gap-2 cursor-pointer whitespace-nowrap shrink-0"
        title="返回 CubeX 主后台"
      >
        <CbxIcon name="overview" :size="18" class="shrink-0" />
        <span class="hidden sm:inline">返回主控台</span>
      </a>

      <button
        type="button"
        @click="$emit('toggle-theme')"
        class="w-10 h-10 rounded-full deployer-capsule flex items-center justify-center cursor-pointer shrink-0"
        :aria-label="colorMode === 'dark' ? '切换为温润浅色模式' : '切换为哑光深色模式'"
        :title="colorMode === 'dark' ? '切换为浅色主题' : '切换为深色主题'"
      >
        <CbxIcon :name="colorMode === 'dark' ? 'sun' : 'moon'" :size="19" />
      </button>
    </div>
  </header>
</template>

<script setup>
import { computed } from 'vue'
import CbxIcon from '../../src/components/CbxIcon.vue'

const props = defineProps({
  version: { type: String, default: '--' },
  online: { type: Boolean, default: true },
  mode: { type: String, default: 'integrated' },
  currentStep: { type: Number, default: 1 },
  hasPlan: { type: Boolean, default: false },
  hasJob: { type: Boolean, default: false },
  isManual: { type: Boolean, default: false },
  colorMode: { type: String, default: 'dark' },
})

defineEmits(['select-step', 'open-doctor', 'toggle-theme'])

const AUTO_STEPS = [
  { num: 1, label: '选择底座' },
  { num: 2, label: '目标与预检' },
  { num: 3, label: '变更计划' },
  { num: 4, label: '实时编排' },
  { num: 5, label: '三灯验收' },
]

const MANUAL_STEPS = [
  { num: 1, label: '选择主路由' },
  { num: 2, label: '手动配置与体检' },
]

const visibleSteps = computed(() => {
  if (props.isManual) {
    return MANUAL_STEPS.map((s) => ({
      ...s,
      disabled: false,
      active: s.num === 2 ? props.currentStep >= 2 : props.currentStep === 1,
    }))
  }
  return AUTO_STEPS.map((s) => ({
    ...s,
    disabled: s.num === 3 ? !props.hasPlan : (s.num >= 4 ? !props.hasJob : false),
    active: props.currentStep === s.num,
  }))
})
</script>
