/**
 * CubeX 离线零依赖标准 QR Code (ISO/IEC 18004) 生成器
 * 支持 Version 1–10 Byte-mode (UTF-8)、完整 Version 2+ Alignment Patterns 对齐图案、
 * Version 7+ BCH(18,6) 版本信息、Format BCH(15,5) 与全 8 种 Mask 惩罚度寻优。
 */

const EXP_TABLE = new Uint8Array(512)
const LOG_TABLE = new Uint8Array(256)
;(function initGaloisField() {
  let x = 1
  for (let i = 0; i < 255; i++) {
    EXP_TABLE[i] = x
    LOG_TABLE[x] = i
    x <<= 1
    if (x & 0x100) x ^= 0x11d
  }
  for (let i = 255; i < 512; i++) {
    EXP_TABLE[i] = EXP_TABLE[i - 255]
  }
})()

function gfMul(a, b) {
  if (a === 0 || b === 0) return 0
  return EXP_TABLE[LOG_TABLE[a] + LOG_TABLE[b]]
}

function rsGeneratorPoly(ecLen) {
  let poly = [1]
  for (let i = 0; i < ecLen; i++) {
    const next = new Array(poly.length + 1).fill(0)
    const root = EXP_TABLE[i]
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j]
      next[j + 1] ^= gfMul(poly[j], root)
    }
    poly = next
  }
  return poly
}

function rsComputeECC(data, ecLen) {
  const gen = rsGeneratorPoly(ecLen)
  const buf = new Uint8Array(data.length + ecLen)
  buf.set(data, 0)
  for (let i = 0; i < data.length; i++) {
    const coef = buf[i]
    if (coef !== 0) {
      for (let j = 0; j < gen.length; j++) {
        buf[i + j] ^= gfMul(gen[j], coef)
      }
    }
  }
  return buf.slice(data.length)
}

// Level M (eccIdx=0 -> format bits 0b00) & Level L (eccIdx=1 -> format bits 0b01)
// blocks: [[totalCount, dataCount], ...]
const VERSION_SPECS = [
  // V1..V10 Level M (preferred: ~15% ECC recovery)
  { ver: 1, eccBits: 0, align: [], blocks: [[26, 16]] },
  { ver: 2, eccBits: 0, align: [6, 18], blocks: [[44, 28]] },
  { ver: 3, eccBits: 0, align: [6, 22], blocks: [[70, 44]] },
  { ver: 4, eccBits: 0, align: [6, 26], blocks: [[50, 32], [50, 32]] },
  { ver: 5, eccBits: 0, align: [6, 30], blocks: [[67, 43], [67, 43]] },
  { ver: 6, eccBits: 0, align: [6, 34], blocks: [[43, 27], [43, 27], [43, 27], [43, 27]] },
  { ver: 7, eccBits: 0, align: [6, 22, 38], blocks: [[49, 31], [49, 31], [49, 31], [49, 31]] },
  { ver: 8, eccBits: 0, align: [6, 24, 42], blocks: [[60, 38], [60, 38], [61, 39], [61, 39]] },
  { ver: 9, eccBits: 0, align: [6, 26, 46], blocks: [[58, 36], [58, 36], [58, 36], [59, 37], [59, 37]] },
  { ver: 10, eccBits: 0, align: [6, 28, 50], blocks: [[69, 43], [69, 43], [69, 43], [69, 43], [70, 44]] },
  // V10 Level L fallback for unusually long reverse-proxy URLs (up to 271 UTF-8 bytes)
  { ver: 10, eccBits: 1, align: [6, 28, 50], blocks: [[86, 68], [86, 68], [87, 69], [87, 69]] },
]

function totalDataCodewords(spec) {
  let sum = 0
  for (const [, dc] of spec.blocks) sum += dc
  return sum
}

function maxByteCapacity(spec) {
  const countBits = spec.ver >= 10 ? 16 : 8
  const totalBits = totalDataCodewords(spec) * 8
  return Math.floor((totalBits - 4 - countBits) / 8)
}

function selectSpec(byteLen) {
  for (const spec of VERSION_SPECS) {
    if (byteLen <= maxByteCapacity(spec)) return spec
  }
  throw new Error(`QR payload too long (${byteLen} bytes > max 271 bytes)`)
}

function bchDigit(data) {
  let d = 0
  while (data !== 0) {
    d++
    data >>>= 1
  }
  return d
}

function encodeBCHFormatInfo(eccBits, maskPattern) {
  const g15 = (1 << 10) | (1 << 8) | (1 << 5) | (1 << 4) | (1 << 2) | (1 << 1) | 1
  const g15Mask = (1 << 14) | (1 << 12) | (1 << 10) | (1 << 4) | (1 << 1)
  const data = (eccBits << 3) | maskPattern
  let d = data << 10
  while (bchDigit(d) - bchDigit(g15) >= 0) {
    d ^= g15 << (bchDigit(d) - bchDigit(g15))
  }
  return ((data << 10) | d) ^ g15Mask
}

function encodeBCHVersionInfo(version) {
  const g18 = (1 << 12) | (1 << 11) | (1 << 10) | (1 << 9) | (1 << 8) | (1 << 5) | (1 << 2) | 1
  let d = version << 12
  while (bchDigit(d) - bchDigit(g18) >= 0) {
    d ^= g18 << (bchDigit(d) - bchDigit(g18))
  }
  return (version << 12) | d
}

function buildDataAndECC(bytes, spec) {
  const countBits = spec.ver >= 10 ? 16 : 8
  const totalDataBytes = totalDataCodewords(spec)
  const bits = []

  const pushBits = (val, len) => {
    for (let i = len - 1; i >= 0; i--) {
      bits.push((val >>> i) & 1)
    }
  }

  // Byte mode indicator (0100) + length
  pushBits(0b0100, 4)
  pushBits(bytes.length, countBits)
  for (let i = 0; i < bytes.length; i++) {
    pushBits(bytes[i], 8)
  }

  const maxBits = totalDataBytes * 8
  for (let i = 0; i < 4 && bits.length < maxBits; i++) bits.push(0)
  while (bits.length % 8 !== 0) bits.push(0)

  const padBytes = [0xec, 0x11]
  let padIdx = 0
  while (bits.length < maxBits) {
    pushBits(padBytes[padIdx % 2], 8)
    padIdx++
  }

  const dataBytes = new Uint8Array(totalDataBytes)
  for (let i = 0; i < totalDataBytes; i++) {
    let b = 0
    for (let k = 0; k < 8; k++) {
      b = (b << 1) | bits[i * 8 + k]
    }
    dataBytes[i] = b
  }

  // Split blocks & compute per-block Reed-Solomon ECC
  let offset = 0
  let maxDc = 0
  let maxEc = 0
  const dcBlocks = []
  const ecBlocks = []
  for (const [tot, dc] of spec.blocks) {
    const ecLen = tot - dc
    maxDc = Math.max(maxDc, dc)
    maxEc = Math.max(maxEc, ecLen)
    const slice = dataBytes.slice(offset, offset + dc)
    offset += dc
    dcBlocks.push(slice)
    ecBlocks.push(rsComputeECC(slice, ecLen))
  }

  // Interleave codewords per ISO/IEC 18004
  const out = []
  for (let i = 0; i < maxDc; i++) {
    for (let b = 0; b < dcBlocks.length; b++) {
      if (i < dcBlocks[b].length) out.push(dcBlocks[b][i])
    }
  }
  for (let i = 0; i < maxEc; i++) {
    for (let b = 0; b < ecBlocks.length; b++) {
      if (i < ecBlocks[b].length) out.push(ecBlocks[b][i])
    }
  }
  return out
}

function createMatrixWithFunctionPatterns(spec) {
  const n = 17 + 4 * spec.ver
  // -1: unset, 0: light, 1: dark; fixed track keeps reserved function cells
  const mat = Array.from({ length: n }, () => new Int8Array(n).fill(-1))
  const fixed = Array.from({ length: n }, () => new Uint8Array(n))

  const setFixed = (r, c, dark) => {
    if (r < 0 || r >= n || c < 0 || c >= n) return
    mat[r][c] = dark ? 1 : 0
    fixed[r][c] = 1
  }

  const placeFinderAndSeparator = (row, col) => {
    for (let r = -1; r <= 7; r++) {
      const rr = row + r
      if (rr < 0 || rr >= n) continue
      for (let c = -1; c <= 7; c++) {
        const cc = col + c
        if (cc < 0 || cc >= n) continue
        const isDark =
          (r >= 0 && r <= 6 && (c === 0 || c === 6)) ||
          (c >= 0 && c <= 6 && (r === 0 || r === 6)) ||
          (r >= 2 && r <= 4 && c >= 2 && c <= 4)
        setFixed(rr, cc, isDark)
      }
    }
  }

  placeFinderAndSeparator(0, 0)
  placeFinderAndSeparator(n - 7, 0)
  placeFinderAndSeparator(0, n - 7)

  // Alignment Patterns (Version 2+)
  const align = spec.align
  for (let i = 0; i < align.length; i++) {
    for (let j = 0; j < align.length; j++) {
      const row = align[i]
      const col = align[j]
      if (mat[row][col] !== -1) continue
      for (let r = -2; r <= 2; r++) {
        for (let c = -2; c <= 2; c++) {
          const isDark = r === -2 || r === 2 || c === -2 || c === 2 || (r === 0 && c === 0)
          setFixed(row + r, col + c, isDark)
        }
      }
    }
  }

  // Timing Patterns
  for (let r = 8; r < n - 8; r++) {
    if (!fixed[r][6]) setFixed(r, 6, r % 2 === 0)
  }
  for (let c = 8; c < n - 8; c++) {
    if (!fixed[6][c]) setFixed(6, c, c % 2 === 0)
  }

  // Reserve Format Information cells & Dark Module
  for (let i = 0; i < 15; i++) {
    if (i < 6) {
      setFixed(i, 8, false)
      setFixed(8, n - 1 - i, false)
    } else if (i < 8) {
      setFixed(i + 1, 8, false)
      setFixed(8, n - 1 - i, false)
    } else {
      setFixed(n - 15 + i, 8, false)
      if (i < 9) setFixed(8, 15 - i, false)
      else setFixed(8, 14 - i, false)
    }
  }
  setFixed(n - 8, 8, true) // Dark module

  // Version Information (Version >= 7)
  if (spec.ver >= 7) {
    const bits = encodeBCHVersionInfo(spec.ver)
    for (let i = 0; i < 18; i++) {
      const dark = ((bits >>> i) & 1) === 1
      const a = Math.floor(i / 3)
      const b = (i % 3) + n - 11
      setFixed(a, b, dark)
      setFixed(b, a, dark)
    }
  }

  return { mat, fixed, size: n }
}

function writeFormatInfo(mat, n, eccBits, maskPattern) {
  const bits = encodeBCHFormatInfo(eccBits, maskPattern)
  for (let i = 0; i < 15; i++) {
    const mod = ((bits >>> i) & 1) === 1 ? 1 : 0
    if (i < 6) mat[i][8] = mod
    else if (i < 8) mat[i + 1][8] = mod
    else mat[n - 15 + i][8] = mod

    if (i < 8) mat[8][n - 1 - i] = mod
    else if (i < 9) mat[8][15 - i] = mod
    else mat[8][14 - i] = mod
  }
}

function maskBit(maskPattern, row, col) {
  switch (maskPattern) {
    case 0: return (row + col) % 2 === 0
    case 1: return row % 2 === 0
    case 2: return col % 3 === 0
    case 3: return (row + col) % 3 === 0
    case 4: return (Math.floor(row / 2) + Math.floor(col / 3)) % 2 === 0
    case 5: return ((row * col) % 2) + ((row * col) % 3) === 0
    case 6: return (((row * col) % 2) + ((row * col) % 3)) % 2 === 0
    case 7: return (((row * col) % 3) + ((row + col) % 2)) % 2 === 0
    default: return false
  }
}

function placeDataBits(mat, fixed, n, codewords, maskPattern) {
  let dir = -1
  let row = n - 1
  let bitIdx = 7
  let byteIdx = 0

  for (let col = n - 1; col > 0; col -= 2) {
    if (col === 6) col--
    while (true) {
      for (let c = 0; c < 2; c++) {
        const cc = col - c
        if (!fixed[row][cc]) {
          let dark = false
          if (byteIdx < codewords.length) {
            dark = ((codewords[byteIdx] >>> bitIdx) & 1) === 1
          }
          if (maskBit(maskPattern, row, cc)) {
            dark = !dark
          }
          mat[row][cc] = dark ? 1 : 0
          bitIdx--
          if (bitIdx === -1) {
            byteIdx++
            bitIdx = 7
          }
        }
      }
      row += dir
      if (row < 0 || n <= row) {
        row -= dir
        dir = -dir
        break
      }
    }
  }
}

function calculatePenalty(mat, n) {
  let penalty = 0
  // N1: 5+ same-color adjacent modules in row/col
  for (let r = 0; r < n; r++) {
    let runColor = mat[r][0]
    let runLen = 1
    for (let c = 1; c < n; c++) {
      if (mat[r][c] === runColor) {
        runLen++
      } else {
        if (runLen >= 5) penalty += 3 + (runLen - 5)
        runColor = mat[r][c]
        runLen = 1
      }
    }
    if (runLen >= 5) penalty += 3 + (runLen - 5)
  }
  for (let c = 0; c < n; c++) {
    let runColor = mat[0][c]
    let runLen = 1
    for (let r = 1; r < n; r++) {
      if (mat[r][c] === runColor) {
        runLen++
      } else {
        if (runLen >= 5) penalty += 3 + (runLen - 5)
        runColor = mat[r][c]
        runLen = 1
      }
    }
    if (runLen >= 5) penalty += 3 + (runLen - 5)
  }

  // N2: 2x2 solid blocks
  for (let r = 0; r < n - 1; r++) {
    for (let c = 0; c < n - 1; c++) {
      const v = mat[r][c]
      if (v === mat[r + 1][c] && v === mat[r][c + 1] && v === mat[r + 1][c + 1]) {
        penalty += 3
      }
    }
  }

  // N3: 1:1:3:1:1 finder-like sequence (1011101 + 4 lights either side)
  const checkLine = (getVal) => {
    for (let i = 0; i <= n - 11; i++) {
      const p1 = getVal(i) === 1 && getVal(i + 1) === 0 && getVal(i + 2) === 1 && getVal(i + 3) === 1 &&
        getVal(i + 4) === 1 && getVal(i + 5) === 0 && getVal(i + 6) === 1 &&
        getVal(i + 7) === 0 && getVal(i + 8) === 0 && getVal(i + 9) === 0 && getVal(i + 10) === 0
      const p2 = getVal(i) === 0 && getVal(i + 1) === 0 && getVal(i + 2) === 0 && getVal(i + 3) === 0 &&
        getVal(i + 4) === 1 && getVal(i + 5) === 0 && getVal(i + 6) === 1 &&
        getVal(i + 7) === 1 && getVal(i + 8) === 1 && getVal(i + 9) === 0 && getVal(i + 10) === 1
      if (p1 || p2) penalty += 40
    }
  }
  for (let r = 0; r < n; r++) checkLine((c) => mat[r][c])
  for (let c = 0; c < n; c++) checkLine((r) => mat[r][c])

  // N4: dark ratio deviation from 50%
  let darkCount = 0
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (mat[r][c] === 1) darkCount++
    }
  }
  const ratio = Math.abs((darkCount * 100) / (n * n) - 50) / 5
  penalty += Math.floor(ratio) * 10
  return penalty
}

/**
 * 将 UTF-8 字符串编码为标准 ISO/IEC 18004 二维码矩阵（0=白，1=黑）
 */
export function encodeQRMatrix(text) {
  const bytes = new TextEncoder().encode(String(text || ''))
  const spec = selectSpec(bytes.length)
  const codewords = buildDataAndECC(bytes, spec)

  let bestMat = null
  let bestPenalty = Infinity
  let bestMask = 0

  for (let mask = 0; mask < 8; mask++) {
    const { mat, fixed, size } = createMatrixWithFunctionPatterns(spec)
    writeFormatInfo(mat, size, spec.eccBits, mask)
    placeDataBits(mat, fixed, size, codewords, mask)
    const p = calculatePenalty(mat, size)
    if (p < bestPenalty) {
      bestPenalty = p
      bestMat = mat
      bestMask = mask
    }
  }

  return {
    version: spec.ver,
    eccLevel: spec.eccBits === 0 ? 'M' : 'L',
    mask: bestMask,
    size: bestMat.length,
    matrix: bestMat,
  }
}

/**
 * 生成矢量纯离线 SVG 字符串（单 <path> 合并渲染，零网络请求与外部依赖）
 */
export function renderQRCodeSVG(text, options = {}) {
  const margin = Number.isFinite(options.margin) ? options.margin : 2
  const fg = options.fg || '#0f172a'
  const bg = options.bg || '#ffffff'
  const { size, matrix, version, eccLevel } = encodeQRMatrix(text)
  const total = size + margin * 2

  const parts = []
  for (let r = 0; r < size; r++) {
    const row = matrix[r]
    for (let c = 0; c < size; c++) {
      if (row[c] === 1) {
        parts.push(`M${c + margin},${r + margin}h1v1h-1z`)
      }
    }
  }

  return {
    version,
    eccLevel,
    size,
    totalSize: total,
    viewBox: `0 0 ${total} ${total}`,
    pathData: parts.join(''),
    svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${total} ${total}" shape-rendering="crispEdges" role="img" aria-label="随身配置订阅二维码"><rect width="${total}" height="${total}" fill="${bg}"/><path d="${parts.join('')}" fill="${fg}"/></svg>`,
  }
}
