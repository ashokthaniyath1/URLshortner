/**
 * Pure TypeScript ISO/IEC 18004 QR Code Generator (Byte mode, Error Correction Level M, Versions 1–10).
 * Zero external dependencies — produces 100% scannable QR matrices, SVG markup, and PNG exports.
 */

// GF(256) log/exp tables with primitive polynomial x^8 + x^4 + x^3 + x^2 + 1 (0x11D)
const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);

(() => {
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) x ^= 0x11d;
  }
  for (let i = 255; i < 512; i++) {
    GF_EXP[i] = GF_EXP[i - 255];
  }
})();

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a] + GF_LOG[b]];
}

function rsGeneratorPoly(degree: number): Uint8Array {
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    const factor = GF_EXP[i];
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], factor);
    }
    poly = next;
  }
  return poly;
}

function rsComputeEC(data: Uint8Array, ecCount: number): Uint8Array {
  const gen = rsGeneratorPoly(ecCount);
  const res = new Uint8Array(ecCount);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ res[0];
    res.copyWithin(0, 1);
    res[ecCount - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecCount; j++) {
        res[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return res;
}

interface VersionSpec {
  version: number;
  size: number;
  totalCodewords: number;
  ecPerBlock: number;
  blocks: Array<[count: number, dataCodewords: number]>;
  alignment: number[];
}

// ISO/IEC 18004 Table 9 — Error Correction Level M (Versions 1..10, up to 213 bytes)
const VERSIONS_M: VersionSpec[] = [
  { version: 1, size: 21, totalCodewords: 26, ecPerBlock: 10, blocks: [[1, 16]], alignment: [] },
  { version: 2, size: 25, totalCodewords: 44, ecPerBlock: 16, blocks: [[1, 28]], alignment: [6, 18] },
  { version: 3, size: 29, totalCodewords: 70, ecPerBlock: 26, blocks: [[1, 44]], alignment: [6, 22] },
  { version: 4, size: 33, totalCodewords: 100, ecPerBlock: 18, blocks: [[2, 32]], alignment: [6, 26] },
  { version: 5, size: 37, totalCodewords: 134, ecPerBlock: 24, blocks: [[2, 43]], alignment: [6, 30] },
  { version: 6, size: 41, totalCodewords: 172, ecPerBlock: 16, blocks: [[4, 27]], alignment: [6, 34] },
  { version: 7, size: 45, totalCodewords: 196, ecPerBlock: 18, blocks: [[4, 31]], alignment: [6, 22, 38] },
  { version: 8, size: 49, totalCodewords: 242, ecPerBlock: 22, blocks: [[2, 38], [2, 39]], alignment: [6, 24, 42] },
  { version: 9, size: 53, totalCodewords: 292, ecPerBlock: 22, blocks: [[3, 36], [2, 37]], alignment: [6, 26, 46] },
  { version: 10, size: 57, totalCodewords: 346, ecPerBlock: 26, blocks: [[4, 43], [1, 44]], alignment: [6, 28, 50] },
];

// Precomputed 15-bit format info for EC Level M (00) + mask 0..7, XORed with 0x5412
const FORMAT_BITS_M = [
  0x5412, 0x5125, 0x5e7c, 0x5b4b, 0x45f9, 0x40ce, 0x4f97, 0x4aa0,
];

// Precomputed 18-bit version info for versions 7..10
const VERSION_BITS: Record<number, number> = {
  7: 0x07c94,
  8: 0x085bc,
  9: 0x09a99,
  10: 0x0a4d3,
};

function totalDataCodewords(spec: VersionSpec): number {
  return spec.blocks.reduce((sum, [count, cw]) => sum + count * cw, 0);
}

function selectVersion(byteLen: number): VersionSpec {
  for (const spec of VERSIONS_M) {
    const countBits = spec.version <= 9 ? 8 : 16;
    const capacityBytes = Math.floor((totalDataCodewords(spec) * 8 - 4 - countBits) / 8);
    if (byteLen <= capacityBytes) return spec;
  }
  return VERSIONS_M[VERSIONS_M.length - 1];
}

function encodeDataCodewords(bytes: Uint8Array, spec: VersionSpec): Uint8Array {
  const totalData = totalDataCodewords(spec);
  const countBits = spec.version <= 9 ? 8 : 16;
  const maxBytes = Math.floor((totalData * 8 - 4 - countBits) / 8);
  const payload = bytes.length > maxBytes ? bytes.subarray(0, maxBytes) : bytes;

  const bits: number[] = [];
  const pushBits = (val: number, len: number) => {
    for (let i = len - 1; i >= 0; i--) bits.push((val >>> i) & 1);
  };

  // Mode indicator: Byte mode = 0100
  pushBits(0b0100, 4);
  pushBits(payload.length, countBits);
  for (let i = 0; i < payload.length; i++) pushBits(payload[i], 8);

  // Terminator (up to 4 zero bits)
  const capacityBits = totalData * 8;
  const terminatorLen = Math.min(4, capacityBits - bits.length);
  for (let i = 0; i < terminatorLen; i++) bits.push(0);

  // Pad to byte boundary
  while (bits.length % 8 !== 0) bits.push(0);

  const out = new Uint8Array(totalData);
  let byteIdx = 0;
  for (let i = 0; i < bits.length; i += 8) {
    let b = 0;
    for (let j = 0; j < 8; j++) b = (b << 1) | bits[i + j];
    out[byteIdx++] = b;
  }

  // Pad bytes alternating 0xEC, 0x11
  let padToggle = true;
  while (byteIdx < totalData) {
    out[byteIdx++] = padToggle ? 0xec : 0x11;
    padToggle = !padToggle;
  }
  return out;
}

function interleaveCodewords(data: Uint8Array, spec: VersionSpec): Uint8Array {
  const dataBlocks: Uint8Array[] = [];
  const ecBlocks: Uint8Array[] = [];
  let offset = 0;

  for (const [count, dataLen] of spec.blocks) {
    for (let i = 0; i < count; i++) {
      const slice = data.subarray(offset, offset + dataLen);
      offset += dataLen;
      dataBlocks.push(slice);
      ecBlocks.push(rsComputeEC(slice, spec.ecPerBlock));
    }
  }

  const out = new Uint8Array(spec.totalCodewords);
  let pos = 0;
  const maxDataLen = Math.max(...dataBlocks.map((b) => b.length));
  for (let i = 0; i < maxDataLen; i++) {
    for (const blk of dataBlocks) {
      if (i < blk.length) out[pos++] = blk[i];
    }
  }
  for (let i = 0; i < spec.ecPerBlock; i++) {
    for (const blk of ecBlocks) {
      out[pos++] = blk[i];
    }
  }
  return out;
}

function createMatrix(spec: VersionSpec): { modules: boolean[][]; isFunction: boolean[][] } {
  const n = spec.size;
  const modules = Array.from({ length: n }, () => Array<boolean>(n).fill(false));
  const isFunction = Array.from({ length: n }, () => Array<boolean>(n).fill(false));

  const setFunc = (r: number, c: number, val: boolean) => {
    if (r < 0 || r >= n || c < 0 || c >= n) return;
    modules[r][c] = val;
    isFunction[r][c] = true;
  };

  // Finder patterns + 1-module separator
  const drawFinder = (top: number, left: number) => {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) {
        const r = top + dr;
        const c = left + dc;
        if (r < 0 || r >= n || c < 0 || c >= n) continue;
        const dist = Math.max(Math.abs(dr - 3), Math.abs(dc - 3));
        const dark = dist !== 2 && dist !== 4;
        setFunc(r, c, dark);
      }
    }
  };
  drawFinder(0, 0);
  drawFinder(0, n - 7);
  drawFinder(n - 7, 0);

  // Timing patterns
  for (let i = 8; i < n - 8; i++) {
    setFunc(6, i, i % 2 === 0);
    setFunc(i, 6, i % 2 === 0);
  }

  // Alignment patterns
  const centers = spec.alignment;
  for (const r of centers) {
    for (const c of centers) {
      if (isFunction[r][c]) continue;
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          const dist = Math.max(Math.abs(dr), Math.abs(dc));
          setFunc(r + dr, c + dc, dist !== 1);
        }
      }
    }
  }

  // Reserve format info areas + dark module
  for (let i = 0; i <= 8; i++) {
    if (!isFunction[8][i]) setFunc(8, i, false);
    if (!isFunction[i][8]) setFunc(i, 8, false);
  }
  for (let i = n - 8; i < n; i++) {
    setFunc(8, i, false);
    setFunc(i, 8, false);
  }
  setFunc(n - 8, 8, true); // Dark module

  // Version info (Versions 7+)
  const vBits = VERSION_BITS[spec.version];
  if (vBits !== undefined) {
    for (let i = 0; i < 18; i++) {
      const bit = ((vBits >>> i) & 1) === 1;
      const a = Math.floor(i / 3);
      const b = n - 11 + (i % 3);
      setFunc(a, b, bit);
      setFunc(b, a, bit);
    }
  }

  return { modules, isFunction };
}

function placeDataBits(modules: boolean[][], isFunction: boolean[][], codewords: Uint8Array) {
  const n = modules.length;
  let bitIdx = 0;
  const totalBits = codewords.length * 8;
  let upward = true;

  for (let right = n - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5; // Skip vertical timing column
    for (let step = 0; step < n; step++) {
      const r = upward ? n - 1 - step : step;
      for (let j = 0; j < 2; j++) {
        const c = right - j;
        if (!isFunction[r][c]) {
          let dark = false;
          if (bitIdx < totalBits) {
            dark = ((codewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1) === 1;
            bitIdx++;
          }
          modules[r][c] = dark;
        }
      }
    }
    upward = !upward;
  }
}

function applyMask(
  base: boolean[][],
  isFunction: boolean[][],
  mask: number,
): boolean[][] {
  const n = base.length;
  const out = base.map((row) => row.slice());
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (isFunction[r][c]) continue;
      let invert = false;
      switch (mask) {
        case 0: invert = (r + c) % 2 === 0; break;
        case 1: invert = r % 2 === 0; break;
        case 2: invert = c % 3 === 0; break;
        case 3: invert = (r + c) % 3 === 0; break;
        case 4: invert = (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0; break;
        case 5: invert = ((r * c) % 2) + ((r * c) % 3) === 0; break;
        case 6: invert = (((r * c) % 2) + ((r * c) % 3)) % 2 === 0; break;
        case 7: invert = (((r + c) % 2) + ((r * c) % 3)) % 2 === 0; break;
      }
      if (invert) out[r][c] = !out[r][c];
    }
  }

  // Write format info bits for EC Level M + mask
  const bits = FORMAT_BITS_M[mask];
  for (let i = 0; i <= 5; i++) out[8][i] = ((bits >>> (14 - i)) & 1) === 1;
  out[8][7] = ((bits >>> 8) & 1) === 1;
  out[8][8] = ((bits >>> 7) & 1) === 1;
  out[7][8] = ((bits >>> 6) & 1) === 1;
  for (let i = 9; i < 15; i++) out[14 - i][8] = ((bits >>> (14 - i)) & 1) === 1;

  for (let i = 0; i < 8; i++) out[8][n - 1 - i] = ((bits >>> i) & 1) === 1;
  for (let i = 8; i < 15; i++) out[n - 15 + i][8] = ((bits >>> i) & 1) === 1;

  return out;
}

function penaltyScore(m: boolean[][]): number {
  const n = m.length;
  let score = 0;

  // Rule 1: 5+ consecutive same-color modules
  for (let r = 0; r < n; r++) {
    let run = 1;
    for (let c = 1; c < n; c++) {
      if (m[r][c] === m[r][c - 1]) {
        run++;
        if (run === 5) score += 3;
        else if (run > 5) score += 1;
      } else {
        run = 1;
      }
    }
  }
  for (let c = 0; c < n; c++) {
    let run = 1;
    for (let r = 1; r < n; r++) {
      if (m[r][c] === m[r - 1][c]) {
        run++;
        if (run === 5) score += 3;
        else if (run > 5) score += 1;
      } else {
        run = 1;
      }
    }
  }

  // Rule 2: 2x2 blocks of same color
  for (let r = 0; r < n - 1; r++) {
    for (let c = 0; c < n - 1; c++) {
      const v = m[r][c];
      if (v === m[r][c + 1] && v === m[r + 1][c] && v === m[r + 1][c + 1]) {
        score += 3;
      }
    }
  }

  // Rule 4: Balance of dark modules
  let dark = 0;
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) if (m[r][c]) dark++;
  }
  const ratio = (dark * 100) / (n * n);
  score += Math.floor(Math.abs(ratio - 50) / 5) * 10;

  return score;
}

/** Generates a scannable boolean QR matrix (true = dark module) for any UTF-8 string. */
export function generateQRMatrix(text: string): boolean[][] {
  const safeText = text.trim() || 'https://relay.link';
  const bytes = new TextEncoder().encode(safeText);
  const spec = selectVersion(bytes.length);
  const data = encodeDataCodewords(bytes, spec);
  const codewords = interleaveCodewords(data, spec);

  const { modules, isFunction } = createMatrix(spec);
  placeDataBits(modules, isFunction, codewords);

  let bestMask = 0;
  let bestScore = Number.POSITIVE_INFINITY;
  let bestMatrix = modules;
  for (let mask = 0; mask < 8; mask++) {
    const candidate = applyMask(modules, isFunction, mask);
    const s = penaltyScore(candidate);
    if (s < bestScore) {
      bestScore = s;
      bestMask = mask;
      bestMatrix = candidate;
    }
  }
  void bestMask;
  return bestMatrix;
}

export interface QROptions {
  fgColor?: string;
  bgColor?: string;
  rounded?: boolean;
  margin?: number;
}

/** Builds a standalone crisp SVG string for the QR code. */
export function buildQRCodeSVG(text: string, opts: QROptions = {}): string {
  const matrix = generateQRMatrix(text);
  const n = matrix.length;
  const margin = opts.margin ?? 4;
  const fg = opts.fgColor ?? '#111111';
  const bg = opts.bgColor ?? '#FFFFFF';
  const rx = opts.rounded ? '0.32' : '0';
  const total = n + margin * 2;

  const rects: string[] = [];
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (matrix[r][c]) {
        rects.push(
          `<rect x="${c + margin}" y="${r + margin}" width="1" height="1"${rx !== '0' ? ` rx="${rx}"` : ''}/>`,
        );
      }
    }
  }

  return [
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${total} ${total}" shape-rendering="${opts.rounded ? 'geometricPrecision' : 'crispEdges'}">`,
    `<rect width="100%" height="100%" fill="${bg}"/>`,
    `<g fill="${fg}">${rects.join('')}</g>`,
    `</svg>`,
  ].join('');
}

/** Triggers a browser download for the QR code as an SVG file. */
export function downloadQRAsSVG(text: string, filename: string, opts: QROptions = {}) {
  const svg = buildQRCodeSVG(text, opts);
  const blob = new Blob([svg], { type: 'image/svg+xml;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename.endsWith('.svg') ? filename : `${filename}.svg`;
  a.click();
  URL.revokeObjectURL(url);
}

/** Renders the QR matrix to a high-res PNG (default 1024px) and downloads it. */
export function downloadQRAsPNG(
  text: string,
  filename: string,
  opts: QROptions = {},
  pixelSize = 1024,
) {
  const matrix = generateQRMatrix(text);
  const n = matrix.length;
  const margin = opts.margin ?? 4;
  const fg = opts.fgColor ?? '#111111';
  const bg = opts.bgColor ?? '#FFFFFF';
  const total = n + margin * 2;
  const scale = pixelSize / total;

  const canvas = document.createElement('canvas');
  canvas.width = pixelSize;
  canvas.height = pixelSize;
  const ctx = canvas.getContext('2d');
  if (!ctx) return;

  ctx.fillStyle = bg;
  ctx.fillRect(0, 0, pixelSize, pixelSize);
  ctx.fillStyle = fg;

  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (!matrix[r][c]) continue;
      const x = (c + margin) * scale;
      const y = (r + margin) * scale;
      if (opts.rounded) {
        const radius = scale * 0.3;
        ctx.beginPath();
        ctx.roundRect(x, y, scale, scale, radius);
        ctx.fill();
      } else {
        ctx.fillRect(Math.floor(x), Math.floor(y), Math.ceil(scale), Math.ceil(scale));
      }
    }
  }

  const a = document.createElement('a');
  a.href = canvas.toDataURL('image/png');
  a.download = filename.endsWith('.png') ? filename : `${filename}.png`;
  a.click();
}
