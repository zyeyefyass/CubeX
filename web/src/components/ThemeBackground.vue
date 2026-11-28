<template>
  <div class="fixed inset-0 pointer-events-none z-0 overflow-hidden select-none" style="contain: layout style paint;">
    <!-- Mode 1: 动态视频背景 -->
    <template v-if="activeTheme.type === 'video'">
      <img
        v-if="playbackMode === 'poster' || isPosterFallback"
        :src="posterUrl"
        alt="CubeX Theme Poster"
        class="w-full h-full object-cover object-center transition-opacity duration-700 opacity-90 scale-105"
        style="contain: content;"
      />

      <video
        v-else
        ref="videoEl"
        class="w-full h-full object-cover object-center transition-opacity duration-700 opacity-90 scale-105 pointer-events-none select-none"
        autoplay
        loop
        muted
        playsinline
        preload="metadata"
        disablePictureInPicture
        disableRemotePlayback
        controlsList="nodownload nofullscreen noremoteplayback"
        data-idm-ignore="true"
        data-download-ignore="true"
        :poster="posterUrl"
        @error="onVideoError"
        style="contain: content; pointer-events: none; transform: translateZ(0);"
      >
        <source :src="blobVideoUrl || videoUrl" type="video/mp4" />
      </video>
    </template>

    <!-- Mode 2: 极简暮光双主题画布 (无高饱和光斑与点阵) -->
    <div v-else class="w-full h-full relative" style="background: var(--cbx-bg-canvas);"></div>

    <!-- 柔和压暗/柔光垫层 (双主题自适应，赏景模式淡出至 0) -->
    <div
      class="absolute inset-0 transition-all duration-500 pointer-events-none"
      style="background-color: var(--cbx-bg-scrim);"
      :class="isPeekMode ? 'opacity-0' : 'opacity-100'"
    ></div>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onUnmounted, nextTick } from 'vue'
import { useThemeEngine } from '../composables/useThemeEngine.js'
import { apiFetch } from '../utils/apiFetch.js'

defineProps({
  activeMasterTab: {
    type: String,
    default: 'overview'
  },
  isPeekMode: {
    type: Boolean,
    default: false
  }
})

const { activeTheme, playbackMode } = useThemeEngine()
const videoEl = ref(null)
const isPosterFallback = ref(false)
const blobVideoUrl = ref('')

const videoUrl = computed(() => {
  if (activeTheme.value.type !== 'video') return ''
  const assetName = activeTheme.value.assets?.video || 'bg.mp4'
  return `/api/v1/themes/${activeTheme.value.id}/assets/${assetName}`
})

async function resolveAntiIDMVideoBlob(url) {
  if (!url || typeof window === 'undefined') return
  try {
    const res = await apiFetch(url, { timeoutMs: 30000 })
    if (res.ok) {
      const blob = await res.blob()
      if (blobVideoUrl.value && blobVideoUrl.value.startsWith('blob:')) {
        URL.revokeObjectURL(blobVideoUrl.value)
      }
      blobVideoUrl.value = URL.createObjectURL(blob)
    }
  } catch (err) {
    blobVideoUrl.value = ''
  }
}

watch(videoUrl, (newUrl) => {
  if (newUrl) resolveAntiIDMVideoBlob(newUrl)
}, { immediate: true })

const posterUrl = computed(() => {
  if (activeTheme.value.type !== 'video') return ''
  const assetName = activeTheme.value.assets?.poster || 'poster.webp'
  return `/api/v1/themes/${activeTheme.value.id}/assets/${assetName}`
})

function onVideoError(e) {
  console.warn('[ThemeBackground] Video stream playback error, falling back to poster:', e)
  isPosterFallback.value = true
}

function setupVideoPlayback() {
  if (activeTheme.value.type !== 'video' || playbackMode.value === 'poster') return
  isPosterFallback.value = false

  nextTick(() => {
    if (videoEl.value) {
      videoEl.value.muted = true
      const playPromise = videoEl.value.play()
      if (playPromise !== undefined) {
        playPromise.catch((err) => {
          console.warn('[ThemeBackground] Autoplay prevented, smoothly displaying poster:', err)
          isPosterFallback.value = true
        })
      }
    }
  })
}

function onVisibilityChange() {
  if (!videoEl.value || activeTheme.value.type !== 'video') return
  if (document.hidden) {
    videoEl.value.pause()
  } else {
    if (playbackMode.value !== 'poster' && !isPosterFallback.value) {
      videoEl.value.play().catch(() => {
        isPosterFallback.value = true
      })
    }
  }
}

function updateVideoModeClass() {
  if (typeof document === 'undefined') return
  if (activeTheme.value.type === 'video') {
    document.body.classList.add('cbx-video-mode')
  } else {
    document.body.classList.remove('cbx-video-mode')
  }
}

watch(activeTheme, () => {
  updateVideoModeClass()
  setupVideoPlayback()
}, { immediate: true })

watch(playbackMode, () => {
  setupVideoPlayback()
})

onMounted(() => {
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', onVisibilityChange)
  }
  updateVideoModeClass()
  setupVideoPlayback()
})

onUnmounted(() => {
  if (typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', onVisibilityChange)
    document.body.classList.remove('cbx-video-mode')
  }
  if (blobVideoUrl.value && blobVideoUrl.value.startsWith('blob:')) {
    URL.revokeObjectURL(blobVideoUrl.value)
    blobVideoUrl.value = ''
  }
})
</script>
