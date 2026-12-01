<template>
  <header class="deployer-topbar shrink-0 h-14 sm:h-16 px-3 sm:px-6 flex items-center justify-between gap-2 select-none z-30">
    <!-- 左侧：品牌标识 -->
    <div class="flex items-center gap-2.5 shrink-0 min-w-0">
      <img src="/logo-cubex.svg" class="w-7 h-7 sm:w-8 sm:h-8 shrink-0" alt="CubeX Logo" />
      <div class="flex items-center gap-2 min-w-0">
        <span class="text-sm sm:text-base font-semibold tracking-wide cbx-text-main font-mono whitespace-nowrap">CubeX 部署向导</span>
        <span class="cbx-dot-badge font-mono tabular-nums hidden sm:inline-flex">
          <span class="cbx-dot" :style="{ background: online ? 'var(--cbx-ok-fg)' : 'var(--cbx-danger-fg)' }" aria-hidden="true"></span>
          <span>{{ version }}</span>
        </span>
      </div>
    </div>

    <!-- 中间：5 步线性进度指示（768px 平板与桌面零挤压自适应） -->
    <nav aria-label="部署步骤" class="hidden xl:flex items-center gap-1.5 min-w-0">
      <template v-for="(step, idx) in visibleSteps" :key="step.num">
        <button
          type="button"
          :disabled="step.disabled"
          :aria-current="step.active ? 'step' : undefined"
          @click="$emit('select-step', step.num)"
          class="px-2.5 py-1 rounded-md text-xs font-medium flex items-center gap-1.5 transition-colors cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed whitespace-nowrap shrink-0"
          :class="step.active ? 'cbx-badge-info font-semibold' : 'cbx-text-sub hover:bg-[var(--cbx-surface-hover)]'"
        >
          <span class="font-mono tabular-nums text-[11px]">{{ step.num }}.</span>
          <span>{{ step.label }}</span>
        </button>
        <span v-if="idx < visibleSteps.length - 1" class="cbx-text-muted text-xs font-mono" aria-hidden="true">/</span>
      </template>
    </nav>

    <!-- 右侧：一键体检 + 返回控制台 + 深浅主题切换 -->
    <div class="flex items-center gap-2 shrink-0">
      <button
        type="button"
        @click="$emit('open-doctor')"
        class="px-2.5 sm:px-3 py-1.5 rounded-lg cbx-btn-ghost text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap shrink-0"
        title="运行一键网络与环境体检"
      >
        <CbxIcon name="radar" :size="14" style="color: var(--cbx-accent-fg);" class="shrink-0" />
        <span>一键体检</span>
      </button>

      <a
        v-if="mode === 'integrated'"
        href="/"
        class="px-2.5 sm:px-3 py-1.5 rounded-lg cbx-btn-ghost text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap shrink-0"
        title="返回 CubeX 主后台"
      >
        <CbxIcon name="overview" :size="14" class="shrink-0" />
        <span class="hidden sm:inline">返回主控台</span>
      </a>

      <button
        type="button"
        @click="$emit('toggle-theme')"
        class="w-8 h-8 sm:w-9 sm:h-9 rounded-full deployer-capsule flex items-center justify-center cursor-pointer shrink-0 cbx-touch-extend"
        :aria-label="colorMode === 'dark' ? '切换为温润浅色模式' : '切换为哑光深色模式'"
        :title="colorMode === 'dark' ? '切换为浅色主题' : '切换为深色主题'"
      >
        <CbxIcon :name="colorMode === 'dark' ? 'sun' : 'moon'" :size="16" />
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
