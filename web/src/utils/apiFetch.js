// Unified lightweight API fetch wrapper for CubeX Web Console

const clientConfig = {
  onUnauthorized: null,
  onError: null,
  defaultTimeoutMs: 15000,
}

export function configureApiClient({ onUnauthorized, onError, defaultTimeoutMs } = {}) {
  if (typeof onUnauthorized === 'function') clientConfig.onUnauthorized = onUnauthorized
  if (typeof onError === 'function') clientConfig.onError = onError
  if (typeof defaultTimeoutMs === 'number' && defaultTimeoutMs > 0) {
    clientConfig.defaultTimeoutMs = defaultTimeoutMs
  }
}

export function translateRequestError(err, fallback = '网络请求异常') {
  if (!err) return fallback
  if (typeof err === 'string') {
    if (/signal is aborted|aborted without reason|The user aborted a request/i.test(err)) {
      return '请求等待超时或连接被浏览器中断，后台仍会自动收尾，请稍候刷新查看状态'
    }
    return err || fallback
  }
  const msg = String(err.message || '')
  if (
    err.name === 'AbortError' ||
    err.name === 'TimeoutError' ||
    err.isAborted ||
    /signal is aborted|aborted without reason|The user aborted a request/i.test(msg)
  ) {
    if (err.isTimeout || err.name === 'TimeoutError') {
      return '请求等待超时，服务端仍在后台处理或网络链路较慢，请稍候查看结果'
    }
    return '请求连接已中断或等待超时，后台仍将继续执行，请稍候刷新查看结果'
  }
  return msg || fallback
}

function normalizeAbortError(err, didTimeout = false) {
  const msg = String(err?.message || '')
  const isAbortLike =
    didTimeout ||
    err?.name === 'AbortError' ||
    err?.name === 'TimeoutError' ||
    /signal is aborted|aborted without reason|The user aborted a request/i.test(msg)
  if (!isAbortLike) return err

  const friendly = didTimeout
    ? '请求等待超时，服务端仍在后台处理或网络链路较慢，请稍候查看结果'
    : '请求连接已中断或等待超时，请稍后刷新查看状态'
  const normalized = new Error(friendly)
  normalized.name = err?.name || (didTimeout ? 'TimeoutError' : 'AbortError')
  normalized.isAborted = true
  normalized.isTimeout = Boolean(didTimeout || err?.name === 'TimeoutError')
  return normalized
}

export async function apiFetch(url, options = {}) {
  const {
    timeoutMs = clientConfig.defaultTimeoutMs,
    skipWhenHidden = false,
    notifyError = false,
    json: jsonBody,
    headers: rawHeaders = {},
    ...fetchOpts
  } = options

  if (skipWhenHidden && typeof document !== 'undefined' && document.visibilityState === 'hidden') {
    return new Response(JSON.stringify({ ok: false, hidden: true }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })
  }

  const headers = { ...rawHeaders }
  let body = fetchOpts.body
  if (jsonBody !== undefined) {
    if (!headers['Content-Type']) headers['Content-Type'] = 'application/json'
    body = JSON.stringify(jsonBody)
  }

  let controller = null
  let timer = null
  let didTimeout = false
  let signal = fetchOpts.signal
  if (!signal && timeoutMs > 0 && typeof AbortController !== 'undefined') {
    controller = new AbortController()
    signal = controller.signal
    timer = setTimeout(() => {
      didTimeout = true
      try {
        if (typeof DOMException !== 'undefined') {
          controller.abort(new DOMException('请求等待超时', 'TimeoutError'))
        } else {
          controller.abort()
        }
      } catch (_) {
        controller.abort()
      }
    }, timeoutMs)
  }

  const requester = (typeof window !== 'undefined' && window.__cubexNativeFetch)
    ? window.__cubexNativeFetch
    : fetch

  try {
    const res = await requester(url, { ...fetchOpts, headers, body, signal })
    if (res.status === 401 && !String(url).includes('/api/v1/auth/') && clientConfig.onUnauthorized) {
      try { clientConfig.onUnauthorized() } catch (_) {}
    }
    if (!res.ok && notifyError && clientConfig.onError) {
      clientConfig.onError(`请求失败 (${res.status})`)
    }
    return res
  } catch (err) {
    const normalizedErr = normalizeAbortError(err, didTimeout)
    if (notifyError && clientConfig.onError && !normalizedErr?.isAborted && normalizedErr?.name !== 'AbortError') {
      clientConfig.onError(translateRequestError(normalizedErr))
    }
    throw normalizedErr
  } finally {
    if (timer) clearTimeout(timer)
  }
}

export async function apiJson(url, options = {}) {
  const res = await apiFetch(url, options)
  const data = await res.json().catch(() => null)
  return { ok: res.ok, status: res.status, data, response: res }
}
