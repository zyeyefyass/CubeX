import { ref, reactive, computed, onMounted, onUnmounted } from 'vue'
import { apiFetch } from '../../src/utils/apiFetch'

export const PLATFORM_CATALOG = [
  {
    id: 'routeros',
    category: 'router',
    name: 'MikroTik RouterOS v7 (主路由一键共生自愈)',
    subtitle: '自动配好分流路由 · 断网秒切回原网络保底',
    logo: '/host-routeros.svg',
    defaultPort: 80,
    portLabel: '网页管理端口 (80/443)',
    supportsLocal: false,
    storageHint: '数据统一挂载: /app/store',
  },
  {
    id: 'ikuai',
    category: 'router',
    name: '爱快 iKuai 3.x / 4.0 (主路由一键共生自愈)',
    subtitle: '自动下发回指路由与 DNS · 断网自动保底',
    logo: '/host-ikuai.svg',
    defaultPort: 80,
    portLabel: '网页管理端口 (80/443)',
    supportsLocal: true,
    storageHint: '数据统一挂载: /app/store',
  },
  {
    id: 'openwrt',
    category: 'router',
    name: 'OpenWrt / iStoreOS (主路由一键共生自愈)',
    subtitle: '自动配置路由与防环路 · 断网秒切回原网络',
    logo: '/host-openwrt.svg',
    defaultPort: 22,
    portLabel: 'SSH / 网页管理端口',
    supportsLocal: true,
    manualOnly: false,
    storageHint: '.run 安装包或 Docker 单文件夹',
  },
  {
    id: 'generic',
    category: 'router',
    name: '普通 / 传统硬路由（手动引导）',
    subtitle: '小米 / 华硕 / 梅林 / TP-Link / 华为等 · 无需填写密码',
    logo: '/host-generic-router.svg',
    defaultPort: 80,
    portLabel: '',
    supportsLocal: false,
    manualOnly: true,
    storageHint: '静态回指路由 + LAN DHCP DNS（2 步生效）',
  },
]

export function useDeployerState() {
  const isBackendOnline = ref(true)
  const offlineRetryCount = ref(0)
  const deployerMode = ref('integrated')
  const authRequired = ref(false)
  const authenticated = ref(true)
  const authError = ref('')
  const authenticating = ref(false)

  const currentStep = ref(1)
  const loadingBootstrap = ref(false)
  const runningPreflight = ref(false)
  const buildingPlan = ref(false)
  const startingJob = ref(false)
  const rollingBack = ref(false)
  const loadingDoctor = ref(false)
  const fixingDoctor = ref(false)
  const doctorFixReport = ref(null)
  const hostManuallyEdited = ref(false)
  const platformManuallyChosen = ref(false)
  const actionError = ref('')

  const bootstrap = ref({
    version: '--',
    core_versions: { sing_box: '--', mihomo: '--' },
    os: '--',
    arch: '--',
    topology_ready: false,
    topology_warning: '',
    local_ip: '',
    gateway_ip: '',
    subnet_cidr: '',
    fake_ip_cidr: '198.18.0.0/15',
    interface_name: '',
    cubex_local_url: 'http://cubex.local:2026',
    router_fingerprint: null,
    storage_layout: { mode: 'single_store', data_dir: '/app/store/data' },
    existing_manifest: null,
    registered_drivers: [],
    active_job: null,
  })

  const targetForm = reactive({
    platform: 'routeros',
    local_mode: false,
    host: '',
    port: 80,
    username: 'admin',
    password: '',
    install_dir: '',
    listen_port: 2026,
    preferred_engine: 'sing-box',
    enable_host_link: true,
    enable_ipv6: true,
    isolated_subnet: '',
    container_ip: '',
    gateway_ip: '',
    ctid: '',
  })

  const preflightReport = ref(null)
  const deployPlan = ref(null)
  const activeJob = ref(null)
  const logLines = ref([])
  const doctorData = reactive({
    report: null,
    markdown: '',
  })

  let sseSource = null
  let lastSeqId = 0
  let heartbeatTimer = null

  const selectedPlatformMeta = computed(() =>
    PLATFORM_CATALOG.find(p => p.id === targetForm.platform) || PLATFORM_CATALOG[0]
  )

  const isManualPlatform = computed(() => Boolean(selectedPlatformMeta.value?.manualOnly))

  function isValidLanIP(ip) {
    const s = String(ip || '').trim()
    return /^(?:\d{1,3}\.){3}\d{1,3}$/.test(s) && !s.startsWith('127.') && s !== '0.0.0.0'
  }

  function autoFillHostFromGateway(platformId = targetForm.platform) {
    if (hostManuallyEdited.value) return
    if (!['routeros', 'ikuai', 'openwrt'].includes(platformId)) return
    const gw = String(bootstrap.value.gateway_ip || '').trim()
    if (!String(targetForm.host || '').trim() && isValidLanIP(gw)) {
      targetForm.host = gw
    }
  }

  function markHostManuallyEdited() {
    hostManuallyEdited.value = true
  }

  function applyDetectedGatewayToHost() {
    const gw = String(bootstrap.value.gateway_ip || '').trim()
    if (isValidLanIP(gw)) {
      targetForm.host = gw
      hostManuallyEdited.value = false
    }
  }

  function selectPlatform(platformId, userInitiated = true) {
    if (userInitiated) {
      platformManuallyChosen.value = true
    }
    const meta = PLATFORM_CATALOG.find(p => p.id === platformId)
    if (!meta) return
    targetForm.platform = platformId
    targetForm.port = meta.defaultPort
    if (meta.manualOnly) {
      targetForm.local_mode = false
      targetForm.password = ''
      preflightReport.value = null
      deployPlan.value = null
      actionError.value = ''
      if (currentStep.value > 2) {
        currentStep.value = 1
      }
      return
    }
    if (!meta.supportsLocal) {
      targetForm.local_mode = false
    } else if (platformId === 'fnos' || platformId === 'linux') {
      targetForm.local_mode = true
    }
    if (platformId === 'routeros' || platformId === 'ikuai') {
      targetForm.username = 'admin'
      autoFillHostFromGateway(platformId)
      if (!targetForm.container_ip && bootstrap.value.local_ip) {
        targetForm.container_ip = bootstrap.value.local_ip
      }
    } else {
      targetForm.username = 'root'
      autoFillHostFromGateway(platformId)
      if (!targetForm.container_ip && bootstrap.value.local_ip) {
        targetForm.container_ip = bootstrap.value.local_ip
      }
    }
    preflightReport.value = null
    deployPlan.value = null
    actionError.value = ''
  }

  function buildTargetPayload() {
    const extra = {}
    if (targetForm.platform === 'pve_lxc' && String(targetForm.ctid).trim()) {
      extra.ctid = String(targetForm.ctid).trim()
    }
    return {
      platform: targetForm.platform,
      local_mode: Boolean(targetForm.local_mode && selectedPlatformMeta.value.supportsLocal),
      host: String(targetForm.host || '').trim(),
      port: Number(targetForm.port) || selectedPlatformMeta.value.defaultPort,
      username: String(targetForm.username || '').trim(),
      password: targetForm.password || '',
      install_dir: String(targetForm.install_dir || '').trim(),
      storage_mode: 'single_store',
      listen_port: Number(targetForm.listen_port) || 2026,
      preferred_engine: targetForm.preferred_engine,
      enable_host_link: Boolean(targetForm.enable_host_link),
      enable_ipv6: Boolean(targetForm.enable_ipv6),
      isolated_subnet: String(targetForm.isolated_subnet || '').trim(),
      container_ip: String(targetForm.container_ip || '').trim(),
      gateway_ip: String(targetForm.gateway_ip || '').trim(),
      extra_options: extra,
    }
  }

  async function checkHeartbeat() {
    if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
    try {
      const res = await apiFetch('/api/health', { timeoutMs: 2500, skipWhenHidden: true, cache: 'no-store' })
      if (res.ok) {
        const wasOffline = !isBackendOnline.value
        isBackendOnline.value = true
        offlineRetryCount.value = 0
        if (wasOffline) {
          await initDeployer()
        }
      } else {
        markOfflineFailure()
      }
    } catch (_) {
      markOfflineFailure()
    }
  }

  function markOfflineFailure() {
    offlineRetryCount.value += 1
    if (offlineRetryCount.value >= 2) {
      isBackendOnline.value = false
    }
  }

  async function initDeployer() {
    loadingBootstrap.value = true
    actionError.value = ''
    try {
      const authRes = await apiFetch('/api/v1/deployer/auth/status', { timeoutMs: 4000 })
      if (authRes.ok) {
        const authJson = await authRes.json()
        isBackendOnline.value = true
        offlineRetryCount.value = 0
        deployerMode.value = authJson.mode || 'integrated'
        authRequired.value = Boolean(authJson.auth_required)
        authenticated.value = Boolean(authJson.authenticated)
        if (authRequired.value && !authenticated.value) {
          return
        }
      }
      await loadBootstrap()
    } catch (_) {
      isBackendOnline.value = false
    } finally {
      loadingBootstrap.value = false
    }
  }

  async function submitSessionToken(token) {
    authenticating.value = true
    authError.value = ''
    try {
      const res = await apiFetch('/api/v1/deployer/auth/session', {
        method: 'POST',
        json: { token: String(token || '').trim() },
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok || !data.ok) {
        authError.value = data?.error || '启动令牌验证未通过，请核对控制台输出的 64 位令牌'
        return false
      }
      authenticated.value = true
      await loadBootstrap()
      return true
    } catch (_) {
      authError.value = '无法连接本地部署服务，请检查进程是否在线'
      isBackendOnline.value = false
      return false
    } finally {
      authenticating.value = false
    }
  }

  async function loadBootstrap() {
    const res = await apiFetch('/api/v1/deployer/bootstrap', { timeoutMs: 5000 })
    if (res.status === 401) {
      authRequired.value = true
      authenticated.value = false
      return
    }
    if (!res.ok) return
    const json = await res.json()
    if (json?.ok && json.data) {
      bootstrap.value = { ...bootstrap.value, ...json.data }
      if (json.data.gateway_ip && !targetForm.gateway_ip) {
        targetForm.gateway_ip = json.data.gateway_ip
      }
      // Auto-select recommended platform from router fingerprint when user hasn't manually switched
      const fp = json.data.router_fingerprint
      if (!platformManuallyChosen.value && fp && fp.confidence === 'high') {
        const rec = fp.recommended_platform === 'manual' ? 'generic' : fp.recommended_platform
        if (['routeros', 'ikuai', 'openwrt', 'generic'].includes(rec) && targetForm.platform !== rec) {
          selectPlatform(rec, false)
        }
      }
      autoFillHostFromGateway(targetForm.platform)
      if (json.data.local_ip && !targetForm.container_ip) {
        targetForm.container_ip = json.data.local_ip
      }
      if (json.data.active_job) {
        activeJob.value = json.data.active_job
      }
    }
  }

  async function runPreflight() {
    if (isManualPlatform.value) return false
    runningPreflight.value = true
    actionError.value = ''
    try {
      const res = await apiFetch('/api/v1/deployer/preflight', {
        method: 'POST',
        timeoutMs: 12000,
        json: buildTargetPayload(),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok || !data.ok) {
        actionError.value = data?.error || '环境预检请求失败'
        return false
      }
      preflightReport.value = data.report
      if (data.report?.detected_lan && !targetForm.isolated_subnet) {
        targetForm.isolated_subnet = data.report.detected_lan
      }
      if (data.report?.suggested_ip && !targetForm.container_ip) {
        targetForm.container_ip = data.report.suggested_ip
      }
      return Boolean(data.report?.ready)
    } catch (_) {
      actionError.value = '网络中断，环境预检未能完成'
      checkHeartbeat()
      return false
    } finally {
      runningPreflight.value = false
    }
  }

  async function buildDeployPlan() {
    if (isManualPlatform.value) return false
    buildingPlan.value = true
    actionError.value = ''
    try {
      const res = await apiFetch('/api/v1/deployer/plan', {
        method: 'POST',
        timeoutMs: 12000,
        json: buildTargetPayload(),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok || !data.ok) {
        actionError.value = data?.error || '无法生成编排计划，请先排除预检阻断项'
        return false
      }
      deployPlan.value = data.plan
      currentStep.value = 3
      return true
    } catch (_) {
      actionError.value = '连接中断，生成计划失败'
      checkHeartbeat()
      return false
    } finally {
      buildingPlan.value = false
    }
  }

  async function startJob() {
    if (isManualPlatform.value) return false
    startingJob.value = true
    actionError.value = ''
    logLines.value = []
    lastSeqId = 0
    try {
      const res = await apiFetch('/api/v1/deployer/jobs', {
        method: 'POST',
        timeoutMs: 10000,
        json: {
          target: buildTargetPayload(),
          plan: deployPlan.value,
        },
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok || !data.ok || !data.job) {
        if (res.status === 403 || data?.passwordless_guard) {
          actionError.value = '为防误改主路由，请先在主后台「系统设置」设好登录密码后再操作'
        } else {
          actionError.value = data?.error || '启动任务失败，请检查填写的信息是否正确'
        }
        return false
      }
      activeJob.value = data.job
      // 凭据即用即焚：作业提交后立即清空浏览器内存态口令/私钥/Token
      targetForm.password = ''
      targetForm.ssh_private_key = ''
      targetForm.api_token = ''
      currentStep.value = 4
      connectJobStream(data.job.job_id)
      return true
    } catch (_) {
      actionError.value = '无法提交部署作业，后端连接异常'
      checkHeartbeat()
      return false
    } finally {
      startingJob.value = false
    }
  }

  async function refreshCurrentJob() {
    try {
      const res = await apiFetch('/api/v1/deployer/jobs/current', { timeoutMs: 4000 })
      if (!res.ok) return
      const data = await res.json()
      if (data?.ok && data.job) {
        activeJob.value = data.job
        if (data.job.phase === 'completed') {
          currentStep.value = 5
        }
      }
    } catch (_) {}
  }

  function closeJobStream() {
    if (sseSource) {
      sseSource.close()
      sseSource = null
    }
  }

  function connectJobStream(jobId) {
    closeJobStream()
    if (typeof EventSource === 'undefined') {
      refreshCurrentJob()
      return
    }
    const qs = new URLSearchParams({ job_id: jobId || '' })
    if (lastSeqId > 0) qs.set('after_seq', String(lastSeqId))
    const es = new EventSource(`/api/v1/deployer/jobs/stream?${qs.toString()}`)
    sseSource = es

    const handleEvent = (rawEvt) => {
      try {
        const ev = JSON.parse(rawEvt.data)
        if (ev.seq_id && ev.seq_id > lastSeqId) {
          lastSeqId = ev.seq_id
        }
        if (ev.message) {
          logLines.value.push({
            seq: ev.seq_id || logLines.value.length + 1,
            time: ev.timestamp ? new Date(ev.timestamp).toLocaleTimeString() : new Date().toLocaleTimeString(),
            level: ev.level || (ev.type === 'error' ? 'error' : 'info'),
            text: ev.message,
          })
          if (logLines.value.length > 250) {
            logLines.value.shift()
          }
        }
        if (ev.type === 'progress' && activeJob.value) {
          activeJob.value = { ...activeJob.value, progress_pct: ev.progress_pct }
        } else if (ev.type === 'verify' && activeJob.value) {
          activeJob.value = { ...activeJob.value, verification: ev.payload }
        } else if (ev.type === 'done' || ev.type === 'error') {
          if (ev.payload) {
            activeJob.value = ev.payload
          } else {
            refreshCurrentJob()
          }
          if (ev.type === 'done' && ev.phase === 'completed') {
            currentStep.value = 5
          }
          closeJobStream()
        } else {
          refreshCurrentJob()
        }
      } catch (_) {}
    }

    for (const evtName of ['phase', 'step', 'log', 'progress', 'verify', 'done', 'error']) {
      es.addEventListener(evtName, handleEvent)
    }
    es.onerror = () => {
      refreshCurrentJob()
    }
  }

  async function triggerRollback() {
    if (!activeJob.value?.job_id) return false
    rollingBack.value = true
    actionError.value = ''
    try {
      const res = await apiFetch('/api/v1/deployer/jobs/rollback', {
        method: 'POST',
        timeoutMs: 10000,
        json: {
          job_id: activeJob.value.job_id,
          target: buildTargetPayload(),
        },
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok || !data.ok) {
        if (res.status === 403 || data?.passwordless_guard) {
          actionError.value = '为防误改主路由，请先在主后台「系统设置」设好登录密码后再执行还原'
        } else {
          actionError.value = data?.error || '触发还原失败，请检查网络连接'
        }
        return false
      }
      activeJob.value = data.job
      connectJobStream(data.job.job_id)
      return true
    } catch (_) {
      actionError.value = '回滚请求发送失败，请检查网络连接'
      return false
    } finally {
      rollingBack.value = false
    }
  }

  async function fetchDoctorReport() {
    loadingDoctor.value = true
    try {
      const res = await apiFetch('/api/v1/deployer/doctor', { timeoutMs: 8000 })
      if (!res.ok) return false
      const data = await res.json()
      if (data?.ok) {
        doctorData.report = data.report || null
        doctorData.markdown = data.markdown || ''
        return true
      }
    } catch (_) {
      checkHeartbeat()
    } finally {
      loadingDoctor.value = false
    }
    return false
  }

  async function runDoctorAutoFix(checkIds = []) {
    fixingDoctor.value = true
    doctorFixReport.value = null
    try {
      const res = await apiFetch('/api/v1/doctor/auto-fix', {
        method: 'POST',
        timeoutMs: 12000,
        json: { check_ids: Array.isArray(checkIds) ? checkIds : [] },
      })
      const json = await res.json().catch(() => ({}))
      const data = json?.data || null
      if (data) {
        doctorFixReport.value = data
        if (data.doctor_after) {
          doctorData.report = data.doctor_after
        }
        return true
      }
    } catch (_) {
      checkHeartbeat()
    } finally {
      fixingDoctor.value = false
    }
    return false
  }

  function onVisibilityChange() {
    if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
      checkHeartbeat()
    }
  }

  onMounted(() => {
    if (typeof window !== 'undefined') {
      try {
        const params = new URLSearchParams(window.location.search)
        const initialPlat = params.get('platform')
        if (initialPlat && PLATFORM_CATALOG.some(p => p.id === initialPlat)) {
          selectPlatform(initialPlat)
        }
      } catch (_) {}
    }
    initDeployer()
    heartbeatTimer = setInterval(checkHeartbeat, 4000)
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange)
    }
  })

  onUnmounted(() => {
    closeJobStream()
    if (heartbeatTimer) clearInterval(heartbeatTimer)
    if (typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', onVisibilityChange)
    }
  })

  return {
    isBackendOnline,
    offlineRetryCount,
    deployerMode,
    authRequired,
    authenticated,
    authError,
    authenticating,
    currentStep,
    loadingBootstrap,
    runningPreflight,
    buildingPlan,
    startingJob,
    rollingBack,
    loadingDoctor,
    fixingDoctor,
    doctorFixReport,
    actionError,
    bootstrap,
    targetForm,
    selectedPlatformMeta,
    isManualPlatform,
    preflightReport,
    deployPlan,
    activeJob,
    logLines,
    doctorData,
    selectPlatform,
    markHostManuallyEdited,
    applyDetectedGatewayToHost,
    checkHeartbeat,
    submitSessionToken,
    runPreflight,
    buildDeployPlan,
    startJob,
    triggerRollback,
    fetchDoctorReport,
    runDoctorAutoFix,
  }
}
