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

    <!-- alert / warning -->
    <svg v-else-if="iconKey === 'alert' || iconKey === 'warning'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
      <path d="M12 9v4" />
      <path d="M12 17h.01" />
    </svg>

    <!-- check / success -->
    <svg v-else-if="iconKey === 'check' || iconKey === 'success'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <path d="M8.5 12.5l2.5 2.5 4.5-5" />
    </svg>

    <!-- clipboard / copy -->
    <svg v-else-if="iconKey === 'clipboard' || iconKey === 'copy'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="8" y="2" width="8" height="4" rx="1" />
      <path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2" />
      <path d="M9 12h6M9 16h4" />
    </svg>

    <!-- play -->
    <svg v-else-if="iconKey === 'play'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <polygon points="7 4 20 12 7 20 7 4" />
    </svg>

    <!-- pause -->
    <svg v-else-if="iconKey === 'pause'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="6" y="4" width="4" height="16" rx="1" />
      <rect x="14" y="4" width="4" height="16" rx="1" />
    </svg>

    <!-- wrench / tool / heal -->
    <svg v-else-if="iconKey === 'wrench' || iconKey === 'tool' || iconKey === 'heal'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z" />
    </svg>

    <!-- sliders / control -->
    <svg v-else-if="iconKey === 'sliders' || iconKey === 'control'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M4 21v-7M4 10V3M12 21v-9M12 8V3M20 21v-5M20 12V3M1 14h6M9 8h6M17 16h6" />
    </svg>

    <!-- film / media -->
    <svg v-else-if="iconKey === 'film' || iconKey === 'media'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="2" y="4" width="20" height="16" rx="2" />
      <path d="M7 4v16M17 4v16M2 12h20M2 8h5M2 16h5M17 8h5M17 16h5" />
    </svg>

    <!-- home / direct -->
    <svg v-else-if="iconKey === 'home' || iconKey === 'direct'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M3 10.5L12 3l9 7.5" />
      <path d="M5 9.5V20a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V9.5" />
      <path d="M9 21v-6h6v6" />
    </svg>

    <!-- device / phone -->
    <svg v-else-if="iconKey === 'device' || iconKey === 'phone'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="6" y="2" width="12" height="20" rx="2.5" />
      <path d="M11 18h2" />
    </svg>

    <!-- cube / server / nas -->
    <svg v-else-if="iconKey === 'cube' || iconKey === 'server' || iconKey === 'nas'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
      <path d="M3.27 6.96L12 12.01l8.73-5.05M12 22.08V12" />
    </svg>

    <!-- block / stop / reject -->
    <svg v-else-if="iconKey === 'block' || iconKey === 'stop' || iconKey === 'reject'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <path d="M5.64 5.64l12.72 12.72" />
    </svg>

    <!-- plus / add -->
    <svg v-else-if="iconKey === 'plus' || iconKey === 'add'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 5v14M5 12h14" />
    </svg>

    <!-- bulb / tip -->
    <svg v-else-if="iconKey === 'bulb' || iconKey === 'tip'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M9 18h6M10 21h4" />
      <path d="M15.09 14c.18-.98.65-1.74 1.41-2.5A4.65 4.65 0 0 0 18 8 6 6 0 0 0 6 8c0 1 .23 2.23 1.5 3.5A4.61 4.61 0 0 1 8.91 14" />
    </svg>

    <!-- book / library -->
    <svg v-else-if="iconKey === 'book' || iconKey === 'library'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" />
      <path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" />
    </svg>

    <!-- plane / sub -->
    <svg v-else-if="iconKey === 'plane' || iconKey === 'sub'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M22 2L11 13" />
      <path d="M22 2l-7 20-4-9-9-4 20-7z" />
    </svg>

    <!-- edit / pencil -->
    <svg v-else-if="iconKey === 'edit' || iconKey === 'pencil'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 20h9" />
      <path d="M16.5 3.5a2.121 2.121 0 1 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
    </svg>

    <!-- trash / delete -->
    <svg v-else-if="iconKey === 'trash' || iconKey === 'delete'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M3 6h18" />
      <path d="M8 6V4h8v2" />
      <path d="M6 6l1 14h10l1-14" />
      <path d="M10 11v5M14 11v5" />
    </svg>

    <!-- tag -->
    <svg v-else-if="iconKey === 'tag'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M20.59 13.41l-7.17 7.17a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z" />
      <circle cx="7" cy="7" r="1.2" fill="currentColor" />
    </svg>

    <!-- link -->
    <svg v-else-if="iconKey === 'link'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
      <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
    </svg>

    <!-- sparkle -->
    <svg v-else-if="iconKey === 'sparkle'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8L12 3z" />
      <path d="M19 16l.8 2.2L22 19l-2.2.8L19 22l-.8-2.2L16 19l2.2-.8L19 16z" />
    </svg>

    <!-- ai / bot -->
    <svg v-else-if="iconKey === 'ai' || iconKey === 'bot'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="4" y="7" width="16" height="12" rx="3" />
      <path d="M12 3v4M9 13h.01M15 13h.01M9 16h6" />
    </svg>

    <!-- flame / hot -->
    <svg v-else-if="iconKey === 'flame' || iconKey === 'hot'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 2c.5 3.5-2 5.5-2 8.5a3.5 3.5 0 0 0 7 0c0-1.5-.8-2.8-1.5-3.8C18 8.5 20 11.5 20 14.5a8 8 0 1 1-16 0c0-4.5 3.5-8.5 8-12.5z" />
    </svg>

    <!-- target -->
    <svg v-else-if="iconKey === 'target'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <circle cx="12" cy="12" r="5" />
      <circle cx="12" cy="12" r="1.5" fill="currentColor" />
    </svg>

    <!-- pin -->
    <svg v-else-if="iconKey === 'pin'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 17v5" />
      <path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z" />
    </svg>

    <!-- shuffle / rewrite -->
    <svg v-else-if="iconKey === 'shuffle' || iconKey === 'rewrite'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M16 3h5v5M4 20L21 3M21 16v5h-5M15 15l6 6M4 4l5 5" />
    </svg>

    <!-- message / comment -->
    <svg v-else-if="iconKey === 'message' || iconKey === 'comment'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z" />
    </svg>

    <!-- tree / connections -->
    <svg v-else-if="iconKey === 'tree' || iconKey === 'connections'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="3" y="3" width="6" height="6" rx="1" />
      <rect x="15" y="3" width="6" height="6" rx="1" />
      <rect x="15" y="15" width="6" height="6" rx="1" />
      <path d="M6 9v9h9M6 12h9" />
    </svg>

    <!-- desktop / pc -->
    <svg v-else-if="iconKey === 'desktop' || iconKey === 'pc'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="2" y="3" width="20" height="14" rx="2" />
      <path d="M8 21h8M12 17v4" />
    </svg>

    <!-- tv -->
    <svg v-else-if="iconKey === 'tv'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="2" y="7" width="20" height="14" rx="2" />
      <path d="M17 2l-5 5-5-5" />
    </svg>

    <!-- gamepad / gaming -->
    <svg v-else-if="iconKey === 'gamepad' || iconKey === 'gaming'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="2" y="6" width="20" height="12" rx="4" />
      <path d="M6 12h4M8 10v4M15 11h.01M18 13h.01" />
    </svg>

    <!-- speaker / audio -->
    <svg v-else-if="iconKey === 'speaker' || iconKey === 'audio'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
      <path d="M15.54 8.46a5 5 0 0 1 0 7.07M19.07 4.93a10 10 0 0 1 0 14.14" />
    </svg>

    <!-- disc -->
    <svg v-else-if="iconKey === 'disc'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <circle cx="12" cy="12" r="2.5" />
    </svg>

    <!-- plug -->
    <svg v-else-if="iconKey === 'plug'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 22v-5M9 8V2M15 8V2M7 8h10v4a5 5 0 0 1-10 0V8z" />
    </svg>

    <!-- inbox / empty -->
    <svg v-else-if="iconKey === 'inbox' || iconKey === 'empty'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <polyline points="22 12 16 12 14 15 10 15 8 12 2 12" />
      <path d="M5.45 5.11L2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z" />
    </svg>

    <!-- eye-off -->
    <svg v-else-if="iconKey === 'eye-off'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-6.5 0-10-8-10-8a18.45 18.45 0 0 1 5.06-5.94M9.9 4.24A9.12 9.12 0 0 1 12 4c6.5 0 10 8 10 8a18.5 18.5 0 0 1-2.16 3.19" />
      <path d="M14.12 14.12a3 3 0 1 1-4.24-4.24M2 2l20 20" />
    </svg>

    <!-- calendar -->
    <svg v-else-if="iconKey === 'calendar'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <rect x="3" y="4" width="18" height="18" rx="2" />
      <path d="M16 2v4M8 2v4M3 10h18" />
    </svg>

    <!-- coin / finance -->
    <svg v-else-if="iconKey === 'coin' || iconKey === 'finance'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v10M15 9.5c0-1.1-1.3-2-3-2s-3 .9-3 2 1.3 2 3 2 3 .9 3 2-1.3 2-3 2-3-.9-3-2" />
    </svg>

    <!-- cloud -->
    <svg v-else-if="iconKey === 'cloud'" :width="computedSize" :height="computedSize" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M18 10h-1.26A8 8 0 1 0 9 20h9a5 5 0 0 0 0-10z" />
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
