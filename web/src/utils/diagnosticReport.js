import { apiFetch } from './apiFetch'

export async function getDesensitizedDiagnosticData() {
  const res = await apiFetch('/api/v1/system/diagnose/export?mode=json')
  if (!res.ok) throw new Error('Failed to fetch diagnostic data')
  return await res.json()
}

export function buildDiagnosticMarkdown(data) {
  const meta = data?.meta || {}
  const eng = data?.engine || {}
  const h = data?.local_host || data?.host || {}
  const gw = data?.gateway_router || {}
  const ros = data?.routeros || {}
  const logs = (data?.recent_logs || []).slice(-15).map(l => `[${l.time}] [${l.level}] [${l.module}] ${l.msg}`).join('\n')

  const ipFwdText = typeof h.ip_forward === 'boolean' ? (h.ip_forward ? '已开启' : '未开启') : '未知'
  let gwText = '未连接/独立运行'
  if (ros.connected) {
    gwText = `RouterOS 已连通 (v${ros.version || ''})`
  } else if (gw.connected) {
    gwText = `${gw.os_name || gw.platform_id || '主路由'} (已连通)`
  }

  return `### 🌌 CubeX 运行环境诊断报告 (已脱敏)

- **系统版本**: CubeX ${meta.version || '--'} (${meta.os || 'linux'}/${meta.arch || 'amd64'})

- **双核状态**: 活动内核 \`${eng.active_engine || 'mihomo'}\` (运行正常: ${eng.running ? '是' : '否'})

- **宿主底座**: ${h.os_name || 'Linux'} (${h.kernel_version || 'Linux 6.x'}, ${h.cpu_cores || 4}核)

- **内核转发 (ip_forward)**: ${ipFwdText}

- **主路由联动**: ${gwText}

- **内存占用**: 堆分配 ${(meta.memory_alloc_mb || 0).toFixed(1)} MB / 系统申请 ${(meta.memory_sys_mb || 0).toFixed(1)} MB

- **脱敏合规**: 严格剔除所有网络订阅 URL、Token、节点真实 IP/密码与私钥。

#### 📜 关键日志尾部 (最后15条)

\`\`\`log

${logs || '无近期异常日志'}

\`\`\`

> 💡 导出的完整脱敏 JSON 诊断包可直接拖入 GitHub Issue 描述框附件中。`
}
