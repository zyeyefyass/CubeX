import test from 'node:test'
import assert from 'node:assert/strict'
import {
  normalizeSubQualityReport,
  resolveSlaDisplayState,
  computeSlaSummary,
} from './subscriptionSla.js'

test('部分节点超时 (healthy < total): 守恒计数、禁止满分文案与伪 100%', () => {
  const rawSubs = [
    {
      subscription_id: 's1',
      subscription_name: 'Sub-35.9',
      total_nodes: 39,
      online_nodes: 14,
      offline_nodes: 25,
      untested_nodes: 0,
      tested_nodes: 39,
      median_latency_ms: 140,
      state: 'DEGRADED',
    },
    {
      subscription_id: 's2',
      subscription_name: 'Sub-50.0',
      total_nodes: 62,
      online_nodes: 31,
      offline_nodes: 31,
      untested_nodes: 0,
      tested_nodes: 62,
      median_latency_ms: 110,
      state: 'DEGRADED',
    },
    {
      subscription_id: 's3',
      subscription_name: 'Sub-28.6',
      total_nodes: 21,
      online_nodes: 6,
      offline_nodes: 15,
      untested_nodes: 0,
      tested_nodes: 21,
      median_latency_ms: 180,
      state: 'OFFLINE',
    },
    {
      subscription_id: 's4',
      subscription_name: 'Sub-9.1',
      total_nodes: 22,
      online_nodes: 2,
      offline_nodes: 20,
      untested_nodes: 0,
      tested_nodes: 22,
      median_latency_ms: 210,
      state: 'OFFLINE',
    },
  ]

  const enhanced = rawSubs.map((s) => {
    const norm = normalizeSubQualityReport(s)
    return { ...s, norm, displayState: resolveSlaDisplayState(norm) }
  })

  for (const item of enhanced) {
    assert.equal(
      item.norm.healthy + item.norm.offline + item.norm.untested,
      item.norm.total,
      'must conserve healthy + offline + untested === total'
    )
    assert.notEqual(item.displayState.footerKind, 'PERFECT')
    assert.ok(!item.displayState.footerText.includes('满分可用'))
    assert.ok(item.displayState.footerText.includes('失联'))
  }

  // Calm Precision v2.0: 9.1% / 2/22 must NOT hard-paint accent blue or ok green
  const worst = enhanced[3]
  assert.equal(worst.displayState.rateText, '9.1%')
  assert.equal(worst.displayState.rateColor, 'var(--cbx-danger-fg)')
  assert.equal(worst.displayState.healthyColor, 'var(--cbx-text-primary)')

  // Weighted summary across 53 / 144 = 36.8%
  const summary = computeSlaSummary(enhanced)
  assert.equal(summary.evaluatedCount, 4)
  assert.ok(Math.abs(summary.avgRate - (53 / 144) * 100) < 0.05)
  assert.equal(summary.text, '4 个订阅源 · 平均可用率 36.8%')
  assert.equal(summary.badgeClass, 'cbx-badge-warn')

  // Defensive check: even if backend sent offline=0 with healthy < total, never show 满分可用
  const partialNorm = normalizeSubQualityReport({
    total_nodes: 39,
    online_nodes: 14,
    offline_nodes: 0,
    state: 'DEGRADED',
  })
  assert.equal(partialNorm.untested, 25)
  const partialDisp = resolveSlaDisplayState(partialNorm)
  assert.equal(partialDisp.footerKind, 'PARTIAL')
  assert.equal(partialDisp.footerText, '尚有 25 个节点未测速')
})

test('全未测速 (STANDBY): 健康节点显示 -- / N、灰条归零、顶部显示待测速', () => {
  const mtice = {
    subscription_id: 'mtice',
    subscription_name: 'Mtice',
    total_nodes: 44,
    online_nodes: 0,
    offline_nodes: 0,
    untested_nodes: 44,
    tested_nodes: 0,
    median_latency_ms: 0,
    state: 'STANDBY',
    health_grade: '待命就绪',
  }

  const norm = normalizeSubQualityReport(mtice)
  assert.equal(norm.isStandby, true)
  assert.equal(norm.healthy + norm.offline + norm.untested, 44)
  assert.equal(norm.availabilityRate, null)

  const disp = resolveSlaDisplayState(norm)
  assert.equal(disp.healthyText, '-- / 44')
  assert.equal(disp.offlineText, '--')
  assert.equal(disp.rateText, '待测速')
  assert.equal(disp.progressWidth, 0)
  assert.ok(!disp.barClass.includes('emerald') && !disp.barClass.includes('sky'))
  assert.equal(disp.footerKind, 'STANDBY')

  const summary = computeSlaSummary([{ ...mtice, norm, displayState: disp }])
  assert.equal(summary.avgRate, null)
  assert.equal(summary.text, '1 个订阅源 · 待测速')
  assert.equal(summary.badgeClass, 'cbx-btn-ghost')
})

test('混合已测 + 未测: 顶部均值剔除待命源，仅统计已测源真实可用率', () => {
  const items = [
    {
      subscription_id: 's1',
      total_nodes: 39,
      online_nodes: 14,
      offline_nodes: 25,
      untested_nodes: 0,
      tested_nodes: 39,
      state: 'DEGRADED',
    },
    {
      subscription_id: 's2',
      total_nodes: 62,
      online_nodes: 31,
      offline_nodes: 31,
      untested_nodes: 0,
      tested_nodes: 62,
      state: 'DEGRADED',
    },
    {
      subscription_id: 's3',
      total_nodes: 21,
      online_nodes: 6,
      offline_nodes: 15,
      untested_nodes: 0,
      tested_nodes: 21,
      state: 'OFFLINE',
    },
    {
      subscription_id: 's4',
      total_nodes: 22,
      online_nodes: 2,
      offline_nodes: 20,
      untested_nodes: 0,
      tested_nodes: 22,
      state: 'OFFLINE',
    },
    {
      subscription_id: 'mtice',
      total_nodes: 44,
      online_nodes: 44, // even if legacy payload sent 44, STANDBY must normalize to 0/--
      offline_nodes: 0,
      state: 'STANDBY',
      health_grade: '待命就绪',
    },
  ].map((s) => {
    const norm = normalizeSubQualityReport(s)
    return { ...s, norm, displayState: resolveSlaDisplayState(norm) }
  })

  assert.equal(items[4].displayState.healthyText, '-- / 44')
  assert.equal(items[4].displayState.progressWidth, 0)

  const summary = computeSlaSummary(items)
  assert.equal(summary.evaluatedCount, 4)
  assert.equal(summary.text, '5 个订阅源（4 已测） · 平均可用率 36.8%')
  assert.equal(summary.badgeClass, 'cbx-badge-warn')
})

test('全节点 100% 满分可用: 仅在 tested > 0 && healthy === total && offline === 0 && untested === 0 时成立', () => {
  const perfect = {
    subscription_id: 'ok',
    total_nodes: 12,
    online_nodes: 12,
    offline_nodes: 0,
    untested_nodes: 0,
    tested_nodes: 12,
    median_latency_ms: 42,
    state: 'HEALTHY',
  }
  const norm = normalizeSubQualityReport(perfect)
  const disp = resolveSlaDisplayState(norm)
  assert.equal(disp.footerKind, 'PERFECT')
  assert.equal(disp.footerText, '全节点 100% 满分可用')
  assert.equal(disp.rateText, '100.0%')
  assert.equal(disp.healthyText, '12 / 12')
})
