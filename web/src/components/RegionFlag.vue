<template>
  <div :class="asBackground ? 'w-full h-full block relative overflow-hidden select-none' : 'inline-flex items-center justify-center shrink-0 select-none'">
    <!-- Full-Bleed Twilight Crystal Geometric Card (Zero Country Flags) -->
    <template v-if="asBackground">
      <div class="absolute inset-0" :style="{ background: palette.bg }"></div>
      <div
        class="absolute -top-6 -right-6 w-20 h-20 rounded-full blur-xl opacity-55"
        :style="{ background: palette.glow }"
      ></div>
      <div
        class="absolute -bottom-8 -left-6 w-20 h-20 rounded-full blur-xl opacity-35"
        :style="{ background: palette.accent }"
      ></div>
      <div class="absolute top-2.5 right-2.5 flex items-center gap-1 px-1.5 py-0.5 rounded-md border border-white/15 bg-black/25 backdrop-blur-xs text-white/90">
        <CbxIcon :name="badgeIcon" :size="11" />
        <span class="font-mono font-black text-[11px] tracking-wider uppercase tabular-nums">{{ badgeLabel }}</span>
      </div>
    </template>

    <!-- Compact Inline Pill Badge (Zero Country Flags) -->
    <span
      v-else
      :class="[sizeClass, 'inline-flex items-center justify-center gap-0.5 rounded px-1 font-mono font-black tracking-tight border text-[11px] leading-none shrink-0 overflow-hidden uppercase tabular-nums']"
      :style="{ background: palette.pillBg, borderColor: palette.pillBorder, color: palette.pillText }"
    >
      <CbxIcon v-if="showInlineIconOnly" :name="badgeIcon" :size="11" />
      <span v-else>{{ badgeLabel }}</span>
    </span>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import CbxIcon from './CbxIcon.vue'

const props = defineProps({
  id: { type: String, default: '' },
  code: { type: String, default: '' },
  countryCode: { type: String, default: '' },
  name: { type: String, default: '' },
  type: { type: String, default: 'region' },
  flag: { type: String, default: '' },
  sizeClass: { type: String, default: 'w-7 h-4.5' },
  asBackground: { type: Boolean, default: false }
})

const CHINESE_NAME_MAP = {
  '俄罗斯': 'RU', '俄国': 'RU', '英国': 'GB', '德国': 'DE', '法国': 'FR', '加拿大': 'CA',
  '澳大利亚': 'AU', '澳洲': 'AU', '荷兰': 'NL', '印度': 'IN', '马来西亚': 'MY',
  '大马': 'MY', '泰国': 'TH', '越南': 'VN', '菲律宾': 'PH', '印尼': 'ID',
  '印度尼西亚': 'ID', '土耳其': 'TR', '阿根廷': 'AR', '巴西': 'BR', '瑞士': 'CH',
  '瑞典': 'SE', '意大利': 'IT', '西班牙': 'ES', '澳门': 'MO', '中国': 'CN',
  '阿联酋': 'AE', '迪拜': 'AE', '爱尔兰': 'IE', '乌克兰': 'UA', '香港': 'HK',
  '台湾': 'TW', '日本': 'JP', '韩国': 'KR', '新加坡': 'SG', '美国': 'US'
}

const SINGLE_CHAR_ABBRS = [
  { k: '港', code: 'HK' }, { k: '台', code: 'TW' }, { k: '日', code: 'JP' },
  { k: '韩', code: 'KR' }, { k: '新', code: 'SG' }, { k: '马', code: 'MY' },
  { k: '泰', code: 'TH' }, { k: '美', code: 'US' }, { k: '加', code: 'CA' },
  { k: '英', code: 'GB' }, { k: '法', code: 'FR' }, { k: '德', code: 'DE' },
  { k: '俄', code: 'RU' }, { k: '越', code: 'VN' }, { k: '菲', code: 'PH' },
  { k: '土', code: 'TR' }, { k: '巴', code: 'BR' }, { k: '意', code: 'IT' },
  { k: '西', code: 'ES' }, { k: '荷', code: 'NL' }, { k: '中', code: 'CN' },
  { k: '华', code: 'CN' }
]

function parseCountryCode(val) {
  if (!val) return ''
  val = String(val).trim()
  if (/^[A-Za-z]{2}$/.test(val)) return val.toUpperCase()
  const codePoints = [...val].map(c => c.codePointAt(0))
  if (codePoints.length === 2 && codePoints[0] >= 0x1F1E6 && codePoints[0] <= 0x1F1FF && codePoints[1] >= 0x1F1E6 && codePoints[1] <= 0x1F1FF) {
    return String.fromCharCode(codePoints[0] - 0x1F1E6 + 65, codePoints[1] - 0x1F1E6 + 65)
  }
  for (const [k, code] of Object.entries(CHINESE_NAME_MAP)) {
    if (val.includes(k)) return code
  }
  return ''
}

const code = computed(() => {
  if (props.code) {
    const uc = props.code.toUpperCase().trim()
    if (uc === 'REJECT' || uc === 'BLOCK') return 'REJECT'
    if (uc === 'CUSTOM') return 'CUSTOM'
    if (uc === 'OTHERS' || uc === 'OTHER') return 'OTHERS'
    if (uc === 'SUB') return 'SUB'
    const c = parseCountryCode(uc)
    if (c) return c
  }
  if (props.id === 'REJECT' || props.name === '拒绝' || props.name === 'REJECT') return 'REJECT'
  if (props.id === 'CUSTOM' || props.countryCode === 'CUSTOM') return 'CUSTOM'
  if (props.id === 'OTHERS' || props.countryCode === 'OTHERS') return 'OTHERS'
  if (props.type === 'sub' || props.flag === '\u2708\uFE0F' || props.flag === 'SUB') return 'SUB'

  for (const field of [props.code, props.countryCode, props.flag, props.name, props.id]) {
    const c = parseCountryCode(field)
    if (c) return c
  }

  if (props.id && props.id.toUpperCase().startsWith('CUSTOM')) {
    if (props.type === 'sub' || (props.name && (props.name.includes('专属') || props.name.includes('订阅') || props.name.includes('Sub')))) {
      return 'SUB'
    }
    return 'CUSTOM'
  }
  if (props.id && props.id.toUpperCase().startsWith('OTHER')) return 'OTHERS'
  if (props.name && (props.name.includes('专属') || props.name.includes('订阅'))) return 'SUB'
  return (props.countryCode || props.id || props.code || '').toUpperCase().trim()
})

const multiCodes = computed(() => {
  if (props.code && /^[A-Za-z]{2}$/.test(props.code.trim())) return []
  const parseCodeList = (raw) => {
    if (!raw) return []
    const parts = raw.split(/[/,_ |、·•\-]+/).map(c => c.trim().toUpperCase()).filter(c => /^[A-Z]{2}$/.test(c))
    return parts.length > 1 ? parts : []
  }
  const fromCountry = parseCodeList(props.countryCode)
  if (fromCountry.length > 1) return fromCountry
  const fromCode = parseCodeList(props.code)
  if (fromCode.length > 1) return fromCode

  const name = props.name || ''
  if (!name || name.length < 2) return []

  const positions = []
  const isoRegex = /(?:^|[^A-Za-z])(HK|TW|JP|KR|SG|US|GB|UK|DE|FR|CA|AU|NL|RU|IN|MY|TH|VN|PH|ID|TR|AR|BR|CH|SE|IT|ES|MO|CN|AE|IE|UA)(?=$|[^A-Za-z])/gi
  let m
  while ((m = isoRegex.exec(name)) !== null) {
    let c = m[1].toUpperCase()
    if (c === 'UK') c = 'GB'
    positions.push({ idx: m.index + (m[0].length - m[1].length), len: c.length, code: c })
  }
  for (const [k, c] of Object.entries(CHINESE_NAME_MAP).sort((a, b) => b[0].length - a[0].length)) {
    let s = 0
    while ((s = name.indexOf(k, s)) !== -1) {
      const e = s + k.length
      if (!positions.some(p => Math.max(p.idx, s) < Math.min(p.idx + p.len, e))) {
        positions.push({ idx: s, len: k.length, code: c })
      }
      s = e
    }
  }
  const aoCode = (name.includes('港澳') || name.includes('澳台') || ((name.includes('港') || name.includes('台')) && !name.includes('新') && !name.includes('澳洲'))) ? 'MO' : 'AU'
  for (const item of [...SINGLE_CHAR_ABBRS, { k: '澳', code: aoCode }]) {
    let s = 0
    while ((s = name.indexOf(item.k, s)) !== -1) {
      if (!positions.some(p => Math.max(p.idx, s) < Math.min(p.idx + p.len, s + 1))) {
        positions.push({ idx: s, len: 1, code: item.code })
      }
      s += 1
    }
  }
  positions.sort((a, b) => a.idx - b.idx)
  const found = [...new Set(positions.map(p => p.code))]
  return found.length > 1 ? found : []
})

const badgeLabel = computed(() => {
  if (multiCodes.value.length >= 2) return multiCodes.value.slice(0, 2).join('+')
  const c = code.value || 'GLOBAL'
  if (c === 'CN') return 'DIRECT'
  if (c === 'OTHERS') return 'OTHER'
  return c.slice(0, 6)
})

const badgeIcon = computed(() => {
  if (multiCodes.value.length >= 2) return 'globe'
  const c = code.value
  if (c === 'CN') return 'lan'
  if (c === 'REJECT') return 'shield'
  if (c === 'SUB') return 'bolt'
  if (c === 'CUSTOM' || c === 'OTHERS') return 'routing'
  return 'globe'
})

const showInlineIconOnly = computed(() => multiCodes.value.length >= 2 || ['CN', 'REJECT', 'SUB', 'CUSTOM', 'OTHERS'].includes(code.value))

const PALETTES = {
  CN:     { bg: 'linear-gradient(135deg,#042f2e,#065f46 58%,#0f766e)', glow: '#10b981', accent: '#00f5d4', pillBg: 'rgba(16,185,129,0.18)', pillBorder: 'rgba(52,211,153,0.45)', pillText: '#6ee7b7' },
  REJECT: { bg: 'linear-gradient(135deg,#3b0714,#7f1d1d 55%,#9f1239)', glow: '#f43f5e', accent: '#fb7185', pillBg: 'rgba(244,63,94,0.18)', pillBorder: 'rgba(251,113,133,0.45)', pillText: '#fda4af' },
  MULTI:  { bg: 'linear-gradient(135deg,#0c1433,#2d124d 58%,#0a2a44)', glow: '#7b2cbf', accent: '#00f5d4', pillBg: 'rgba(123,44,191,0.2)', pillBorder: 'rgba(0,245,212,0.4)', pillText: '#5eead4' },
  SUB:    { bg: 'linear-gradient(135deg,#1e1b4b,#4c1d95 55%,#0e7490)', glow: '#a855f7', accent: '#38bdf8', pillBg: 'rgba(168,85,247,0.18)', pillBorder: 'rgba(192,132,252,0.45)', pillText: '#e9d5ff' },
  CUSTOM: { bg: 'linear-gradient(135deg,#0f172a,#1e3a5f 55%,#0369a1)', glow: '#38bdf8', accent: '#00d2ff', pillBg: 'rgba(56,189,248,0.18)', pillBorder: 'rgba(56,189,248,0.45)', pillText: '#7dd3fc' },
  HK:     { bg: 'linear-gradient(135deg,#081c3a,#1d3557 55%,#0284c7)', glow: '#38bdf8', accent: '#00f5d4', pillBg: 'rgba(14,165,233,0.18)', pillBorder: 'rgba(56,189,248,0.45)', pillText: '#7dd3fc' },
  TW:     { bg: 'linear-gradient(135deg,#091936,#1e3a8a 55%,#0f766e)', glow: '#60a5fa', accent: '#2dd4bf', pillBg: 'rgba(59,130,246,0.18)', pillBorder: 'rgba(96,165,250,0.45)', pillText: '#93c5fd' },
  JP:     { bg: 'linear-gradient(135deg,#1a1033,#4338ca 55%,#be185d)', glow: '#818cf8', accent: '#f472b6', pillBg: 'rgba(129,140,248,0.18)', pillBorder: 'rgba(165,180,252,0.45)', pillText: '#c7d2fe' },
  SG:     { bg: 'linear-gradient(135deg,#07233b,#0e7490 55%,#059669)', glow: '#22d3ee', accent: '#34d399', pillBg: 'rgba(6,182,212,0.18)', pillBorder: 'rgba(34,211,238,0.45)', pillText: '#67e8f9' },
  US:     { bg: 'linear-gradient(135deg,#0b132b,#1e40af 55%,#6d28d9)', glow: '#3b82f6', accent: '#a78bfa', pillBg: 'rgba(37,99,235,0.18)', pillBorder: 'rgba(96,165,250,0.45)', pillText: '#93c5fd' },
  KR:     { bg: 'linear-gradient(135deg,#111827,#312e81 55%,#0284c7)', glow: '#6366f1', accent: '#38bdf8', pillBg: 'rgba(99,102,241,0.18)', pillBorder: 'rgba(129,140,248,0.45)', pillText: '#a5b4fc' },
}

const palette = computed(() => {
  if (multiCodes.value.length >= 2) return PALETTES.MULTI
  return PALETTES[code.value] || PALETTES.CUSTOM
})
</script>
