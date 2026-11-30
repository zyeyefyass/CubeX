/**
 * Subscription SLA normalization, conservation & Calm Precision v2.0 display helpers.
 * Enforces healthy + offline + untested === total across all states.
 */

export function normalizeSubQualityReport(sub) {
  const total = Math.max(0, Math.floor(Number(sub?.total_nodes) || 0))
  const rawMedian = Number(sub?.median_latency_ms)
  const medianLatencyMs = Number.isFinite(rawMedian) && rawMedian > 0 ? Math.round(rawMedian) : 0

  const hasExplicitTested = sub?.tested_nodes !== undefined && sub?.tested_nodes !== null
  const rawTested = hasExplicitTested ? Math.max(0, Math.floor(Number(sub.tested_nodes) || 0)) : null
  const hasExplicitUntested = sub?.untested_nodes !== undefined && sub?.untested_nodes !== null
  const rawUntested = hasExplicitUntested ? Math.max(0, Math.floor(Number(sub.untested_nodes) || 0)) : null

  const isStandby =
    total === 0 ||
    sub?.state === 'STANDBY' ||
    sub?.health_grade === '待命就绪' ||
    (rawTested !== null && rawTested === 0) ||
    (rawUntested !== null && rawUntested >= total)

  if (isStandby) {
    return {
      total,
      healthy: 0,
      offline: 0,
      untested: total,
      tested: 0,
      isStandby: true,
      availabilityRate: null,
      medianLatencyMs: 0,
    }
  }

  const healthy = Math.min(total, Math.max(0, Math.floor(Number(sub?.online_nodes) || 0)))
  const offline = Math.min(total - healthy, Math.max(0, Math.floor(Number(sub?.offline_nodes) || 0)))
  const untested = Math.max(0, total - healthy - offline)
  const tested = healthy + offline
  const availabilityRate = total > 0 ? (healthy / total) * 100 : null

  return {
    total,
    healthy,
    offline,
    untested,
    tested,
    isStandby: false,
    availabilityRate,
    medianLatencyMs,
  }
}

export function resolveSlaDisplayState(norm) {
  if (!norm || norm.isStandby) {
    const total = norm?.total || 0
    return {
      state: 'STANDBY',
      badgeText: total === 0 ? '暂无节点' : '已就绪 · 待测速',
      rateText: total === 0 ? '--' : '待测速',
      healthyText: total > 0 ? `-- / ${total}` : '--',
      offlineText: '--',
      latencyText: '--',
      toneClass: 'cbx-btn-ghost',
      barClass: 'bg-slate-400/40 dark:bg-slate-600/50',
      progressWidth: 0,
      rateColor: 'var(--cbx-text-muted)',
      healthyColor: 'var(--cbx-text-secondary)',
      latencyColor: 'var(--cbx-text-secondary)',
      offlineColor: 'var(--cbx-text-secondary)',
      footerKind: 'STANDBY',
      footerText: '待命就绪',
      footerSubText: '按需发起测速评估',
      footerColor: 'var(--cbx-text-secondary)',
    }
  }

  const ratio = typeof norm.availabilityRate === 'number' && !Number.isNaN(norm.availabilityRate) ? norm.availabilityRate : 0
  const isPerfect =
    norm.tested > 0 &&
    norm.total > 0 &&
    norm.healthy === norm.total &&
    norm.offline === 0 &&
    norm.untested === 0

  let state = 'OFFLINE'
  let badgeText = '节点不可达'
  let toneClass = 'cbx-badge-danger'
  let barClass = 'bg-rose-600'
  let rateColor = 'var(--cbx-danger-fg)'
  let healthyColor = 'var(--cbx-text-primary)'

  if (ratio >= 80) {
    state = 'HEALTHY'
    badgeText = norm.medianLatencyMs > 0 ? `健康 (${norm.medianLatencyMs}ms)` : '健康'
    toneClass = 'cbx-badge-ok'
    barClass = 'bg-emerald-600'
    rateColor = isPerfect ? 'var(--cbx-ok-fg)' : 'var(--cbx-text-primary)'
    healthyColor = isPerfect ? 'var(--cbx-ok-fg)' : 'var(--cbx-text-primary)'
  } else if (ratio >= 30) {
    state = 'DEGRADED'
    badgeText = '部分节点波动'
    toneClass = 'cbx-badge-warn'
    barClass = 'bg-amber-500'
    rateColor = 'var(--cbx-warn-fg)'
  }

  const offlineColor =
    norm.offline > 0
      ? ratio < 30
        ? 'var(--cbx-danger-fg)'
        : 'var(--cbx-warn-fg)'
      : 'var(--cbx-text-secondary)'

  let footerKind = 'PARTIAL'
  let footerText = `尚有 ${norm.untested} 个节点未测速`
  let footerSubText = '建议刷新全员测速'
  let footerColor = 'var(--cbx-text-secondary)'

  if (isPerfect) {
    footerKind = 'PERFECT'
    footerText = '全节点 100% 满分可用'
    footerSubText = ''
    footerColor = 'var(--cbx-ok-fg)'
  } else if (norm.offline > 0 && norm.untested > 0) {
    footerKind = 'MIXED'
    footerText = `存在 ${norm.offline} 个失联 · ${norm.untested} 个未测速`
    footerSubText = '失联节点已旁路隔离'
    footerColor = 'var(--cbx-warn-fg)'
  } else if (norm.offline > 0) {
    footerKind = 'OFFLINE'
    footerText = `存在 ${norm.offline} 个失联节点`
    footerSubText = '已智能旁路隔离'
    footerColor = ratio < 30 ? 'var(--cbx-danger-fg)' : 'var(--cbx-warn-fg)'
  }

  return {
    state,
    badgeText,
    rateText: `${ratio.toFixed(1)}%`,
    healthyText: `${norm.healthy} / ${norm.total}`,
    offlineText: String(norm.offline),
    latencyText: norm.medianLatencyMs > 0 ? `${norm.medianLatencyMs}ms` : '--',
    toneClass,
    barClass,
    progressWidth: Math.max(0, Math.min(ratio, 100)),
    rateColor,
    healthyColor,
    latencyColor: 'var(--cbx-text-primary)',
    offlineColor,
    footerKind,
    footerText,
    footerSubText,
    footerColor,
  }
}

export function computeSlaSummary(enhancedList) {
  if (!Array.isArray(enhancedList) || enhancedList.length === 0) {
    return {
      text: '未接入订阅',
      badgeClass: 'cbx-btn-ghost',
      avgRate: null,
      evaluatedCount: 0,
    }
  }

  const evaluated = enhancedList.filter(
    (item) => item?.norm && !item.norm.isStandby && item.norm.total > 0 && item.norm.tested > 0
  )

  if (evaluated.length === 0) {
    return {
      text: `${enhancedList.length} 个订阅源 · 待测速`,
      badgeClass: 'cbx-btn-ghost',
      avgRate: null,
      evaluatedCount: 0,
    }
  }

  const sumHealthy = evaluated.reduce((acc, r) => acc + r.norm.healthy, 0)
  const sumTotal = evaluated.reduce((acc, r) => acc + r.norm.total, 0)
  const weightedRate = sumTotal > 0 ? (sumHealthy / sumTotal) * 100 : 0

  const prefix =
    evaluated.length < enhancedList.length
      ? `${enhancedList.length} 个订阅源（${evaluated.length} 已测）`
      : `${enhancedList.length} 个订阅源`

  const badgeClass =
    weightedRate >= 80
      ? 'cbx-badge-ok'
      : weightedRate >= 30
        ? 'cbx-badge-warn'
        : 'cbx-badge-danger'

  return {
    text: `${prefix} · 平均可用率 ${weightedRate.toFixed(1)}%`,
    badgeClass,
    avgRate: weightedRate,
    evaluatedCount: evaluated.length,
  }
}
