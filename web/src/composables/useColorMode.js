import { ref } from 'vue'

export const COLOR_MODE_STORAGE_KEY = 'cubex_color_mode'

function resolveInitialColorMode() {
  if (typeof window === 'undefined') return 'dark'
  try {
    const saved = localStorage.getItem(COLOR_MODE_STORAGE_KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch (_) {}
  return 'dark'
}

export const colorMode = ref(resolveInitialColorMode())

export function applyColorMode(mode) {
  if (typeof document === 'undefined') return
  const normalized = mode === 'light' ? 'light' : 'dark'
  const canvasColor = normalized === 'light' ? '#EAECEF' : '#181C24'
  const root = document.documentElement
  root.setAttribute('data-theme', normalized)
  root.style.colorScheme = normalized
  root.style.backgroundColor = canvasColor
  const schemeMeta = document.querySelector('meta[name="color-scheme"]')
  if (schemeMeta) {
    schemeMeta.setAttribute('content', normalized)
  }
  const themeMeta = document.querySelector('meta[name="theme-color"]')
  if (themeMeta) {
    themeMeta.setAttribute('content', canvasColor)
  }
  const tileMeta = document.querySelector('meta[name="msapplication-TileColor"]')
  if (tileMeta) {
    tileMeta.setAttribute('content', canvasColor)
  }
}

export function setColorMode(mode) {
  const normalized = mode === 'light' ? 'light' : 'dark'
  colorMode.value = normalized
  applyColorMode(normalized)
  if (typeof window !== 'undefined') {
    try {
      localStorage.setItem(COLOR_MODE_STORAGE_KEY, normalized)
    } catch (_) {}
  }
}

export function toggleColorMode() {
  setColorMode(colorMode.value === 'dark' ? 'light' : 'dark')
}

applyColorMode(colorMode.value)

let themeStorageHandler = null

export function bindThemeStorageListener() {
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

export function useColorMode() {
  bindThemeStorageListener()
  return {
    colorMode,
    setColorMode,
    toggleColorMode,
    disposeThemeStorageListener,
  }
}
