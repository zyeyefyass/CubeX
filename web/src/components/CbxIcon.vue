<template>
  <span
    class="cbx-icon-container inline-flex items-center justify-center select-none shrink-0 transition-transform duration-200"
    :class="[
      active ? 'opacity-100' : 'opacity-90',
      customClass
    ]"
    :style="{ width: computedSize, height: computedSize }"
    :title="title || defaultTitle"
    aria-hidden="true"
  >
    <!-- overview -->
    <svg v-if="iconKey === 'overview'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="3" y="3" width="7" height="7" rx="1.5" />
      <rect x="14" y="3" width="7" height="7" rx="1.5" />
      <rect x="3" y="14" width="7" height="7" rx="1.5" />
      <rect x="14" y="14" width="7" height="7" rx="1.5" />
    </svg>

    <!-- routing -->
    <svg v-else-if="iconKey === 'routing'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" />
    </svg>

    <!-- rules / shield -->
    <svg v-else-if="iconKey === 'rules' || iconKey === 'shield'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 2.5L4 6v6c0 5.2 3.4 9.7 8 11 4.6-1.3 8-5.8 8-11V6l-8-3.5z" />
      <path d="M9 12l2 2 4-4" />
    </svg>

    <!-- system / core -->
    <svg v-else-if="iconKey === 'system' || iconKey === 'core'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.604.852.997 1.51 1H21a2 2 0 1 1 0 4h-.09c-.658.003-1.25.396-1.51 1z" />
    </svg>

    <!-- telemetry / chart -->
    <svg v-else-if="iconKey === 'telemetry' || iconKey === 'chart'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M3 12h4l3-7 4 14 3-7h4" />
    </svg>

    <!-- terminal / logs -->
    <svg v-else-if="iconKey === 'terminal' || iconKey === 'logs'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="3" y="4" width="18" height="16" rx="2" />
      <path d="M7 9l3 3-3 3" />
      <path d="M12 15h5" />
    </svg>

    <!-- key / auth-key -->
    <svg v-else-if="iconKey === 'key' || iconKey === 'auth-key'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="7.5" cy="15.5" r="4.5" />
      <path d="M10.7 12.3L19 4" />
      <path d="M15.5 7.5L18.5 10.5" />
      <path d="M18 5L20.5 7.5" />
    </svg>

    <!-- lock -->
    <svg v-else-if="iconKey === 'lock'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="5" y="11" width="14" height="10" rx="2" />
      <path d="M8 11V7a4 4 0 0 1 8 0v4" />
    </svg>

    <!-- unlock -->
    <svg v-else-if="iconKey === 'unlock'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="5" y="11" width="14" height="10" rx="2" />
      <path d="M8 11V7a4 4 0 0 1 7.6-1.7" />
    </svg>

    <!-- globe / wan -->
    <svg v-else-if="iconKey === 'globe'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <path d="M3.6 9h16.8M3.6 15h16.8" />
      <path d="M12 3a14 14 0 0 0 0 18 14 14 0 0 0 0-18z" />
    </svg>

    <!-- lan / network -->
    <svg v-else-if="iconKey === 'lan'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="3" y="4" width="18" height="6" rx="1.5" />
      <rect x="3" y="14" width="7" height="6" rx="1.5" />
      <rect x="14" y="14" width="7" height="6" rx="1.5" />
      <path d="M12 10v2m-5.5 2v-2h11v2" />
    </svg>

    <!-- clock / uptime -->
    <svg v-else-if="iconKey === 'clock'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v5l3 2" />
    </svg>

    <!-- bolt / cpu / speed -->
    <svg v-else-if="iconKey === 'bolt' || iconKey === 'speed'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M13 2L4 14h7l-1 8 9-12h-7l1-8z" />
    </svg>

    <!-- refresh / sync -->
    <svg v-else-if="iconKey === 'refresh' || iconKey === 'sync'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M21 12a9 9 0 0 0-15.5-6.3L3 8" />
      <path d="M3 3v5h5" />
      <path d="M3 12a9 9 0 0 0 15.5 6.3L21 16" />
      <path d="M21 21v-5h-5" />
    </svg>

    <!-- external -->
    <svg v-else-if="iconKey === 'external'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M14 4h6v6" />
      <path d="M10 14L20 4" />
      <path d="M18 13v5a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h5" />
    </svg>

    <!-- sun -->
    <svg v-else-if="iconKey === 'sun'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2m0 16v2M4.93 4.93l1.41 1.41m11.32 11.32l1.41 1.41M2 12h2m16 0h2M4.93 19.07l1.41-1.41m11.32-11.32l1.41-1.41" />
    </svg>

    <!-- moon -->
    <svg v-else-if="iconKey === 'moon'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
    </svg>

    <!-- eye -->
    <svg v-else-if="iconKey === 'eye'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6z" />
      <circle cx="12" cy="12" r="2.5" />
    </svg>

    <!-- radar / probe -->
    <svg v-else-if="iconKey === 'radar' || iconKey === 'probe'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <circle cx="12" cy="12" r="4" />
      <path d="M12 12l5-5" />
    </svg>

    <!-- rocket / upgrade -->
    <svg v-else-if="iconKey === 'rocket' || iconKey === 'upgrade'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 19V5" />
      <path d="M6 11l6-6 6 6" />
      <path d="M5 19h14" />
    </svg>

    <!-- bell -->
    <svg v-else-if="iconKey === 'bell'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" />
      <path d="M13.73 21a2 2 0 0 1-3.46 0" />
    </svg>

    <!-- download -->
    <svg v-else-if="iconKey === 'download'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 4v11" />
      <path d="M7 11l5 5 5-5" />
      <path d="M4 20h16" />
    </svg>

    <!-- upload -->
    <svg v-else-if="iconKey === 'upload'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 16V5" />
      <path d="M7 9l5-5 5 5" />
      <path d="M4 20h16" />
    </svg>

    <!-- power / reboot -->
    <svg v-else-if="iconKey === 'power'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 3v8" />
      <path d="M18.36 6.64a9 9 0 1 1-12.73 0" />
    </svg>

    <!-- broom / withdraw -->
    <svg v-else-if="iconKey === 'withdraw' || iconKey === 'broom'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M3 6h18" />
      <path d="M8 6V4h8v2" />
      <path d="M6 6l1 14h10l1-14" />
    </svg>

    <!-- search -->
    <svg v-else-if="iconKey === 'search'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="11" cy="11" r="7" />
      <path d="M20 20l-3.5-3.5" />
    </svg>

    <!-- archive / backup -->
    <svg v-else-if="iconKey === 'archive' || iconKey === 'backup'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="3" y="4" width="18" height="4" rx="1" />
      <path d="M5 8v11a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V8" />
      <path d="M10 12h4" />
    </svg>

    <!-- fallback -->
    <svg v-else :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="8" />
      <circle cx="12" cy="12" r="2.5" />
    </svg>
  </span>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  name: {
    type: String,
    required: true
  },
  size: {
    type: [Number, String],
    default: 20
  },
  active: {
    type: Boolean,
    default: false
  },
  customClass: {
    type: String,
    default: ''
  },
  title: {
    type: String,
    default: ''
  }
})

const iconKey = computed(() => (props.name || '').toLowerCase().trim())

const computedSize = computed(() => {
  const s = props.size
  return typeof s === 'number'
    ? `${s}px`
    : (s.endsWith('px') || s.endsWith('rem') || s.endsWith('%') ? s : `${s}px`)
})

const defaultTitle = computed(() => {
  const map = {
    overview: '网络中枢',
    routing: '应用分流',
    rules: '安全防护',
    system: '宿主共生',
    telemetry: '实时网络遥测',
    terminal: '实时日志终端'
  }
  return map[iconKey.value] || ''
})
</script>

<style scoped>
.cbx-icon-container {
  display: inline-flex;
  vertical-align: middle;
}
</style>
