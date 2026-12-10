import test from 'node:test'
import assert from 'node:assert/strict'
import { buildPdfPageText, locatePdfTextRects, type PdfTextContentLike, type PdfViewportLike } from './pdfTextGeometry.ts'

// Standard unrotated A4-like viewport (scale = 1, origin bottom-left in PDF -> top-left in viewport).
const stdViewport: PdfViewportLike = {
  width: 600,
  height: 800,
  transform: [1, 0, 0, -1, 0, 800],
}

test('full TextItem match uses exact PDF advance width and clamped font ascent/descent', () => {
  const content: PdfTextContentLike = {
    styles: {
      f5: { fontFamily: 'serif', ascent: 0.989, descent: -0.36, vertical: false },
    },
    items: [
      {
        str: 'The search results were reviewed at a meeting of the working',
        width: 220,
        height: 10,
        transform: [10, 0, 0, 10, 60, 500],
        fontName: 'f5',
        hasEOL: true,
      },
    ],
  }
  const pageText = buildPdfPageText(content)
  const rects = locatePdfTextRects(
    pageText,
    stdViewport,
    'The search results were reviewed at a meeting of the working',
  )
  assert.ok(rects && rects.length === 1)
  const r = rects[0]!
  // Horizontal span is exact PDF [60, 280] / 600 — never truncated on the right.
  assert.ok(Math.abs(r.left - 60 / 600) < 1e-6)
  assert.ok(Math.abs(r.width - 220 / 600) < 1e-6)
  // Vertical span uses clamped ascent (0.95) and descent (-0.25) around baseline y=500 -> vp y=300.
  assert.ok(Math.abs(r.top - (300 - 9.5) / 800) < 1e-6)
  assert.ok(Math.abs(r.height - 12 / 800) < 1e-6)
})

test('partial substring inside one TextItem preserves exact right edge and uses measureWidth ratio', () => {
  const content: PdfTextContentLike = {
    styles: {
      f5: { fontFamily: 'serif', ascent: 0.85, descent: -0.2, vertical: false },
    },
    items: [
      {
        str: 'by reputable institutions. The AASM, ESRS, and the American',
        width: 240,
        height: 10,
        transform: [10, 0, 0, 10, 60, 490],
        fontName: 'f5',
        hasEOL: true,
      },
    ],
  }
  // Simulate proportional font where narrow prefix is 40% of total width.
  const measureWidth = (text: string) =>
    text === 'by reputable institutions. ' ? 40 : text.length === 59 ? 100 : text.length
  const pageText = buildPdfPageText(content)
  const rects = locatePdfTextRects(pageText, stdViewport, 'The AASM, ESRS, and the American', {
    measureWidth,
  })
  assert.ok(rects && rects.length === 1)
  const r = rects[0]!
  assert.ok(Math.abs(r.left - (60 + 240 * 0.4) / 600) < 1e-6)
  // Right edge lands cleanly at 60 + 240 = 300.
  assert.ok(Math.abs(r.left + r.width - 300 / 600) < 1e-6)
})

test('double-column lines at the same baseline remain separate rects', () => {
  const content: PdfTextContentLike = {
    styles: { f1: { fontFamily: 'sans-serif', ascent: 0.88, descent: -0.2 } },
    items: [
      { str: 'Left column phrase', width: 200, height: 10, transform: [10, 0, 0, 10, 50, 600], fontName: 'f1', hasEOL: false },
      { str: 'Right column text', width: 200, height: 10, transform: [10, 0, 0, 10, 320, 600], fontName: 'f1', hasEOL: true },
    ],
  }
  const pageText = buildPdfPageText(content)
  const rects = locatePdfTextRects(pageText, stdViewport, 'Left column phrase Right column text')
  assert.ok(rects && rects.length === 2)
  assert.ok(rects[0]!.left < 0.2 && rects[1]!.left > 0.5)
})

test('rotated 90-degree viewport and non-zero CropBox transform coordinates accurately', () => {
  // 90deg clockwise rotation of a 600x800 page with CropBox origin (10, 20):
  // vp dimensions become 800x600; transform maps (x, y) -> (y - 20, x - 10)
  const rotatedVp: PdfViewportLike = {
    width: 800,
    height: 600,
    transform: [0, 1, 1, 0, -20, -10],
  }
  const content: PdfTextContentLike = {
    styles: { f1: { fontFamily: 'sans-serif', ascent: 0.8, descent: -0.2 } },
    items: [
      { str: 'Rotated line', width: 100, height: 10, transform: [10, 0, 0, 10, 110, 220], fontName: 'f1', hasEOL: true },
    ],
  }
  const pageText = buildPdfPageText(content)
  const rects = locatePdfTextRects(pageText, rotatedVp, 'Rotated line')
  assert.ok(rects && rects.length === 1)
  const r = rects[0]!
  // Under (x, y) -> (y - 20, x - 10):
  // PDF x in [110, 210] -> vp y in [100, 200] -> height = 100/600
  // PDF y in [218, 228] -> vp x in [198, 208] -> width = 10/800
  assert.ok(Math.abs(r.left - 198 / 800) < 1e-6)
  assert.ok(Math.abs(r.width - 10 / 800) < 1e-6)
  assert.ok(Math.abs(r.top - 100 / 600) < 1e-6)
  assert.ok(Math.abs(r.height - 100 / 600) < 1e-6)
})

test('duplicate quotes are disambiguated by bbox or occurrence and never guessed when ambiguous', () => {
  const content: PdfTextContentLike = {
    styles: { f1: { fontFamily: 'sans-serif', ascent: 0.88, descent: -0.2 } },
    items: [
      { str: 'Repeated heading', width: 120, height: 12, transform: [12, 0, 0, 12, 60, 700], fontName: 'f1', hasEOL: true },
      { str: 'Repeated heading', width: 120, height: 12, transform: [12, 0, 0, 12, 60, 200], fontName: 'f1', hasEOL: true },
    ],
  }
  const pageText = buildPdfPageText(content)

  // Ambiguous without bbox or occurrence -> null
  assert.equal(locatePdfTextRects(pageText, stdViewport, 'Repeated heading'), null)

  // Selected by occurrence = 1 -> lower item (baseline y=200 -> vp y=600 -> top ~0.737)
  const byOcc = locatePdfTextRects(pageText, stdViewport, 'Repeated heading', { occurrence: 1 })
  assert.ok(byOcc && byOcc.length === 1 && byOcc[0]!.top > 0.7)

  // Selected by bbox around top item (vp y ~100 -> fraction ~0.125)
  const byBox = locatePdfTextRects(pageText, stdViewport, 'Repeated heading', { bbox: [0.05, 0.05, 0.4, 0.2] })
  assert.ok(byBox && byBox.length === 1 && byBox[0]!.top < 0.2)
})

test('malformed font metrics fall back cleanly and scanned pages return null', () => {
  const malformed: PdfTextContentLike = {
    styles: { bad: { ascent: NaN, descent: 0 } },
    items: [
      { str: 'Valid text', width: 80, height: 10, transform: [10, 0, 0, 10, 50, 500], fontName: 'bad', hasEOL: true },
    ],
  }
  const rects = locatePdfTextRects(buildPdfPageText(malformed), stdViewport, 'Valid text')
  assert.ok(rects && rects.length === 1 && rects[0]!.height > 0)

  const scanned: PdfTextContentLike = { styles: {}, items: [] }
  assert.equal(locatePdfTextRects(buildPdfPageText(scanned), stdViewport, 'OCR only text'), null)
})
