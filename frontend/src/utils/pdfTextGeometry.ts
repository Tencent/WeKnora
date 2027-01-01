import { findTextMatches } from './sourceLocator'
import { mergeSourceRects, type SourceRect } from './pdfSourceLocate'

export type PdfTextItemLike = {
  str: string
  width: number
  height: number
  transform: number[]
  fontName: string
  hasEOL?: boolean
}

export type PdfTextStyleLike = {
  ascent?: number
  descent?: number
  vertical?: boolean
  fontFamily?: string
}

export type PdfTextContentLike = {
  items: ReadonlyArray<PdfTextItemLike | Record<string, unknown>>
  styles?: Record<string, PdfTextStyleLike>
}

export type PdfViewportLike = {
  width: number
  height: number
  transform: readonly number[]
}

export type PdfTextRun = {
  item: PdfTextItemLike
  style?: PdfTextStyleLike
  start: number
  end: number
}

export type PdfPageText = {
  text: string
  runs: PdfTextRun[]
}

export type NormalizedRect = {
  left: number
  top: number
  width: number
  height: number
}

export type PdfLocateTextOptions = {
  bbox?: [number, number, number, number]
  occurrence?: number
  measureWidth?: (text: string, fontFamily: string) => number
}

const DEFAULT_ASCENT = 0.88
const DEFAULT_DESCENT = -0.2
const MIN_ASCENT = 0.72
const MAX_ASCENT = 0.95
const MIN_DESCENT = -0.25
const MAX_DESCENT = -0.14

function isTextItem(item: PdfTextItemLike | Record<string, unknown>): item is PdfTextItemLike {
  return (
    typeof (item as PdfTextItemLike).str === 'string' &&
    Array.isArray((item as PdfTextItemLike).transform) &&
    (item as PdfTextItemLike).transform.length >= 6
  )
}

/**
 * Flatten a PDF.js TextContent into a searchable page string plus an offset
 * table back to each TextItem and its font style.
 */
export function buildPdfPageText(content: PdfTextContentLike): PdfPageText {
  const runs: PdfTextRun[] = []
  let text = ''
  const styles = content.styles || {}
  for (const raw of content.items) {
    if (!isTextItem(raw)) continue
    const start = text.length
    const end = start + raw.str.length
    if (raw.str.length > 0) {
      runs.push({ item: raw, style: styles[raw.fontName], start, end })
    }
    text += raw.str + (raw.hasEOL ? '\n' : ' ')
  }
  return { text, runs }
}

/** Multiply two 6-element 2D affine matrices (same convention as PDF.js Util.transform). */
export function multiplyAffine(m1: readonly number[], m2: readonly number[]): [number, number, number, number, number, number] {
  return [
    m1[0]! * m2[0]! + m1[2]! * m2[1]!,
    m1[1]! * m2[0]! + m1[3]! * m2[1]!,
    m1[0]! * m2[2]! + m1[2]! * m2[3]!,
    m1[1]! * m2[2]! + m1[3]! * m2[3]!,
    m1[0]! * m2[4]! + m1[2]! * m2[5]! + m1[4]!,
    m1[1]! * m2[4]! + m1[3]! * m2[5]! + m1[5]!,
  ]
}

function applyAffine(m: readonly number[], x: number, y: number): [number, number] {
  return [m[0]! * x + m[2]! * y + m[4]!, m[1]! * x + m[3]! * y + m[5]!]
}

function clamp(v: number, lo: number, hi: number): number {
  return Math.max(lo, Math.min(hi, v))
}

function resolveVerticalRatios(style?: PdfTextStyleLike): { ascent: number; descent: number } {
  const rawAsc = style?.ascent
  const rawDesc = style?.descent
  const ascent =
    typeof rawAsc === 'number' && Number.isFinite(rawAsc) && rawAsc > 0 && rawAsc < 2
      ? clamp(rawAsc, MIN_ASCENT, MAX_ASCENT)
      : DEFAULT_ASCENT
  const descent =
    typeof rawDesc === 'number' && Number.isFinite(rawDesc) && rawDesc < 0 && rawDesc > -1
      ? clamp(rawDesc, MIN_DESCENT, MAX_DESCENT)
      : DEFAULT_DESCENT
  return { ascent, descent }
}

function advanceFraction(
  str: string,
  index: number,
  fontFamily: string,
  measureWidth?: (text: string, fontFamily: string) => number,
): number {
  if (index <= 0) return 0
  if (index >= str.length) return 1
  if (measureWidth) {
    const total = measureWidth(str, fontFamily)
    if (total > 0 && Number.isFinite(total)) {
      const part = measureWidth(str.slice(0, index), fontFamily)
      if (part >= 0 && Number.isFinite(part)) {
        return clamp(part / total, 0, 1)
      }
    }
  }
  return index / str.length
}

/**
 * Compute the bounding rectangle in unscaled viewport coordinates for the
 * substring `[subStart, subEnd)` of one PDF TextItem using PDF.js's own
 * coordinate transforms and font descriptor ascent/descent.
 */
export function pdfRunViewportRect(
  run: PdfTextRun,
  viewport: PdfViewportLike,
  subStart: number,
  subEnd: number,
  measureWidth?: (text: string, fontFamily: string) => number,
): SourceRect | null {
  const { item, style } = run
  const len = item.str.length
  const s = clamp(subStart, 0, len)
  const e = clamp(subEnd, 0, len)
  if (e <= s) return null

  const t = item.transform
  const scaleX = Math.hypot(t[0]!, t[1]!)
  const scaleY = Math.hypot(t[2]!, t[3]!)
  const fontHeight = item.height > 0 ? item.height : scaleY || scaleX
  if (!(fontHeight > 0)) return null

  const fontFamily = style?.fontFamily || 'sans-serif'
  const f0 = advanceFraction(item.str, s, fontFamily, measureWidth)
  const f1 = advanceFraction(item.str, e, fontFamily, measureWidth)
  if (f1 <= f0) return null

  const { ascent, descent } = resolveVerticalRatios(style)

  // Build an orthonormal local frame at the item's PDF baseline origin (tx, ty)
  // aligned with the item's text direction so width/height stay in PDF user units.
  let ux = 1
  let uy = 0
  let vx = 0
  let vy = 1
  if (scaleX > 1e-6) {
    ux = t[0]! / scaleX
    uy = t[1]! / scaleX
  }
  if (scaleY > 1e-6) {
    vx = t[2]! / scaleY
    vy = t[3]! / scaleY
  } else {
    vx = -uy
    vy = ux
  }

  let localX0: number
  let localX1: number
  let localY0: number
  let localY1: number

  if (style?.vertical) {
    const advance = item.height > 0 ? item.height : fontHeight * len
    const colWidth = item.width > 0 ? item.width : fontHeight
    localX0 = -colWidth * 0.5
    localX1 = colWidth * 0.5
    localY0 = -advance * f1
    localY1 = -advance * f0
  } else {
    const advance = item.width > 0 ? item.width : fontHeight * len * 0.5
    localX0 = advance * f0
    localX1 = advance * f1
    localY0 = fontHeight * descent
    localY1 = fontHeight * ascent
  }

  const itemFrame: [number, number, number, number, number, number] = [ux, uy, vx, vy, t[4]!, t[5]!]
  const toViewport = multiplyAffine(viewport.transform, itemFrame)
  const corners = [
    applyAffine(toViewport, localX0, localY0),
    applyAffine(toViewport, localX1, localY0),
    applyAffine(toViewport, localX1, localY1),
    applyAffine(toViewport, localX0, localY1),
  ]

  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const [cx, cy] of corners) {
    if (cx < minX) minX = cx
    if (cy < minY) minY = cy
    if (cx > maxX) maxX = cx
    if (cy > maxY) maxY = cy
  }

  const width = maxX - minX
  const height = maxY - minY
  if (!(width > 0 && height > 0) || !Number.isFinite(width) || !Number.isFinite(height)) {
    return null
  }
  return { left: minX, top: minY, width, height }
}

function matchToViewportRects(
  pageText: PdfPageText,
  viewport: PdfViewportLike,
  matchStart: number,
  matchEnd: number,
  measureWidth?: (text: string, fontFamily: string) => number,
): SourceRect[] {
  const rawRects: SourceRect[] = []
  for (const run of pageText.runs) {
    if (run.end <= matchStart) continue
    if (run.start >= matchEnd) break
    const subStart = Math.max(0, matchStart - run.start)
    const subEnd = Math.min(run.item.str.length, matchEnd - run.start)
    const rect = pdfRunViewportRect(run, viewport, subStart, subEnd, measureWidth)
    if (rect) rawRects.push(rect)
  }
  return mergeSourceRects(rawRects)
}

/**
 * Locate `quote` inside a PDF page's TextContent and return normalized [0, 1]
 * line rectangles derived directly from PDF user-space geometry rather than
 * DOM text-layer fallback fonts.
 */
export function locatePdfTextRects(
  pageText: PdfPageText,
  viewport: PdfViewportLike,
  quote: string,
  options: PdfLocateTextOptions = {},
): NormalizedRect[] | null {
  if (!quote || !pageText.runs.length || !(viewport.width > 0) || !(viewport.height > 0)) {
    return null
  }
  const matches = findTextMatches(pageText.text, quote)
  if (!matches.length) return null

  const candidates = matches.map((hit) =>
    matchToViewportRects(pageText, viewport, hit.start, hit.end, options.measureWidth),
  )

  const { bbox, occurrence } = options
  const inside = (rects: SourceRect[]) => {
    if (!rects.length) return false
    if (!bbox) return true
    const [x0, y0, x1, y1] = bbox
    return rects.every((r) => {
      const x = (r.left + r.width / 2) / viewport.width
      const y = (r.top + r.height / 2) / viewport.height
      return x >= x0 && x <= x1 && y >= y0 && y <= y1
    })
  }

  const eligible = bbox ? candidates.filter(inside) : candidates
  const chosen = bbox
    ? eligible.length === 1
      ? eligible[0]
      : undefined
    : occurrence !== undefined && occurrence >= 0
      ? eligible[occurrence]
      : eligible.length === 1
        ? eligible[0]
        : undefined

  if (!chosen?.length) return null

  return chosen.map((r) => {
    const left = clamp(r.left / viewport.width, 0, 1)
    const top = clamp(r.top / viewport.height, 0, 1)
    const right = clamp((r.left + r.width) / viewport.width, 0, 1)
    const bottom = clamp((r.top + r.height) / viewport.height, 0, 1)
    return {
      left,
      top,
      width: Math.max(0, right - left),
      height: Math.max(0, bottom - top),
    }
  })
}
