import { ref, computed, watch, onMounted } from 'vue'
import { apiFetch } from '../utils/apiFetch'

const themes = ref([])
const activeThemeID = ref('twilight-default')
const playbackMode = ref('auto')
const isImporting = ref(false)
const importError = ref('')
const isLoading = ref(false)

const COLOR_MODE_STORAGE_KEY = 'cubex_color_mode'
function getInitialColorMode() {
  if (typeof window === 'undefined') return 'dark'
  try {
    const saved = localStorage.getItem(COLOR_MODE_STORAGE_KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch (e) {}
  return 'dark'
}
const colorMode = ref(getInitialColorMode())

function applyColorMode(mode) {
  if (typeof document === 'undefined') return
  const normalized = mode === 'light' ? 'light' : 'dark'
  const canvasColor = normalized === 'light' ? '#F5F6F8' : '#111215'
  const root = document.documentElement
  root.setAttribute('data-theme', normalized)
  root.style.colorScheme = normalized
  root.style.backgroundColor = canvasColor
  const themeMeta = document.querySelector('meta[name="theme-color"]')
  if (themeMeta) {
    themeMeta.setAttribute('content', canvasColor)
  }
  const tileMeta = document.querySelector('meta[name="msapplication-TileColor"]')
  if (tileMeta) {
    tileMeta.setAttribute('content', canvasColor)
  }
}

function setColorMode(mode) {
  const normalized = mode === 'light' ? 'light' : 'dark'
  colorMode.value = normalized
  applyColorMode(normalized)
  if (typeof window !== 'undefined') {
    try {
      localStorage.setItem(COLOR_MODE_STORAGE_KEY, normalized)
    } catch (e) {}
  }
}

function toggleColorMode() {
  setColorMode(colorMode.value === 'dark' ? 'light' : 'dark')
}

applyColorMode(colorMode.value)

let themeStorageHandler = null

function bindThemeStorageListener() {
  if (typeof window === 'undefined' || themeStorageHandler) return
  themeStorageHandler = (e) => {
    if (e.key === COLOR_MODE_STORAGE_KEY && (e.newValue === 'light' || e.newValue === 'dark')) {
      colorMode.value = e.newValue
      applyColorMode(e.newValue)
    }
  }
  window.addEventListener('storage', themeStorageHandler)
}

export function disposeThemeStorageListener() {
  if (typeof window === 'undefined' || !themeStorageHandler) return
  window.removeEventListener('storage', themeStorageHandler)
  themeStorageHandler = null
}

bindThemeStorageListener()

const tokenKeyRegex = /^--cbx-[a-z0-9_-]+$/
const tokenColorRegex = /^(#[0-9a-fA-F]{3,8}|rgba?\([0-9.,\s%]+\)|hsla?\([0-9.,\s%deg]+\))$/

function applyTokens(tokens) {
  if (typeof document === 'undefined') return
  const root = document.documentElement
  if (!tokens || typeof tokens !== 'object') {
    // Reset to defaults
    root.style.removeProperty('--cbx-theme-accent')
    root.style.removeProperty('--cbx-theme-accent-glow')
    root.style.removeProperty('--cbx-theme-card-bg')
    root.style.removeProperty('--cbx-theme-card-border')
    return
  }

  // Double-ended whitelist validation against injection
  for (const [key, val] of Object.entries(tokens)) {
    if (!tokenKeyRegex.test(key)) continue
    const cleanVal = String(val).trim()
    const lower = cleanVal.toLowerCase()
    if (lower.includes('url(') || lower.includes(';') || lower.includes('expression') || lower.includes('<') || lower.includes('>')) {
      console.warn(`[ThemeEngine] Blocked unsafe CSS token: ${key} = ${val}`)
      continue
    }
    if (!tokenColorRegex.test(cleanVal)) {
      console.warn(`[ThemeEngine] Blocked invalid color CSS token: ${key} = ${val}`)
      continue
    }
    root.style.setProperty(key, cleanVal)
  }
}

export function useThemeEngine() {
  bindThemeStorageListener()
  const activeTheme = computed(() => {
    return themes.value.find(t => t.id === activeThemeID.value) || themes.value.find(t => t.id === 'twilight-default') || themes.value[0] || {
      id: 'twilight-default',
      name: 'Calm Precision (默认)',
      type: 'vector',
      tier: 'builtin',
      assets: {},
      tokens: {}
    }
  })

  async function fetchThemes() {
    isLoading.value = true
    try {
      const res = await apiFetch('/api/v1/themes')
      if (res.ok) {
        const data = await res.json()
        if (data && data.themes) {
          themes.value = data.themes
          if (data.active_theme_id) activeThemeID.value = data.active_theme_id
          if (data.playback_mode) playbackMode.value = data.playback_mode
          applyTokens(activeTheme.value.tokens)
        }
      }
    } catch (e) {
      console.warn('[ThemeEngine] Failed to load themes:', e)
    } finally {
      isLoading.value = false
    }
  }

  async function activateTheme(id, mode = null) {
    try {
      const payload = { id }
      if (mode) payload.playback_mode = mode
      const res = await apiFetch('/api/v1/themes/activate', {
        method: 'POST',
        json: payload
      })
      if (res.ok) {
        activeThemeID.value = id
        if (mode) playbackMode.value = mode
        applyTokens(activeTheme.value.tokens)
        // Refresh theme list
        await fetchThemes()
        return true
      }
    } catch (e) {
      console.error('[ThemeEngine] Failed to activate theme:', e)
    }
    return false
  }

  async function setPlaybackMode(mode) {
    if (!['auto', 'always', 'poster'].includes(mode)) return
    playbackMode.value = mode
    await activateTheme(activeThemeID.value, mode)
  }

  async function importThemeFile(file) {
    if (!file) return false
    isImporting.value = true
    importError.value = ''
    try {
      const formData = new FormData()
      formData.append('theme', file)

      const res = await apiFetch('/api/v1/themes/import', {
        method: 'POST',
        body: formData
      })
      const result = await res.json()
      if (res.ok && result.ok) {
        await fetchThemes()
        if (result.theme?.id) {
          activeThemeID.value = result.theme.id
          applyTokens(result.theme.tokens)
        }
        return true
      } else {
        importError.value = result.error || '主题导入失败，请检查文件格式'
      }
    } catch (e) {
      importError.value = e.message || '网络异常，导入失败'
    } finally {
      isImporting.value = false
    }
    return false
  }

  async function deleteTheme(id) {
    if (!id || id === 'twilight-default') return false
    try {
      const res = await apiFetch(`/api/v1/themes/${id}`, { method: 'DELETE' })
      if (res.ok) {
        await fetchThemes()
        return true
      }
    } catch (e) {
      console.error('[ThemeEngine] Failed to delete theme:', e)
    }
    return false
  }

  watch(activeTheme, (newTheme) => {
    if (newTheme) {
      applyTokens(newTheme.tokens)
    }
  })

  return {
    themes,
    activeThemeID,
    playbackMode,
    activeTheme,
    colorMode,
    setColorMode,
    toggleColorMode,
    isImporting,
    importError,
    isLoading,
    fetchThemes,
    activateTheme,
    setPlaybackMode,
    importThemeFile,
    deleteTheme,
    disposeThemeStorageListener
  }
}
