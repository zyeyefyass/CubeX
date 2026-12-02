// 统一剪贴板复制工具（优先使用安全上下文 Clipboard API，HTTP 局域网管理台自动回退 textarea）
export async function copyTextToClipboard(text) {
  if (!text) return false

  if (typeof navigator !== 'undefined' && navigator?.clipboard && typeof window !== 'undefined' && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // fallback below
    }
  }

  try {
    const el = document.createElement('textarea')
    el.value = text
    el.setAttribute('readonly', '')
    el.style.position = 'fixed'
    el.style.left = '-9999px'
    el.style.top = '0'
    el.style.opacity = '0'
    // When a native modal <dialog> is open (top-layer), document.body is inert and cannot receive focus.
    // Mount the fallback textarea inside the active open <dialog> so focus()/select()/execCommand('copy') work.
    const openDialogs = typeof document !== 'undefined' ? document.querySelectorAll('dialog[open]') : []
    const container = (openDialogs.length > 0 ? openDialogs[openDialogs.length - 1] : null) || document.body
    container.appendChild(el)
    el.focus({ preventScroll: true })
    el.select()
    el.setSelectionRange(0, el.value.length)
    const copied = document.execCommand('copy')
    container.removeChild(el)
    return !!copied
  } catch {
    return false
  }
}
