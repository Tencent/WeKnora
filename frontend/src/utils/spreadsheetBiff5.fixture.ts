// Builds a real Excel 5.0/95 (BIFF5) workbook for tests: an OLE file with a "Book"
// stream of BIFF5 records, CODEPAGE 936, sheet name and labels as GBK bytes.
// SheetJS writes this format as cp1252, so it is assembled by hand.
import * as XLSX from 'xlsx'
import * as cpexcel from 'xlsx/dist/cpexcel.full.mjs'

function record(type: number, data: Uint8Array): Uint8Array {
  const out = new Uint8Array(4 + data.length)
  const view = new DataView(out.buffer)
  view.setUint16(0, type, true)
  view.setUint16(2, data.length, true)
  out.set(data, 4)
  return out
}

function u16(...values: number[]): Uint8Array {
  const out = new Uint8Array(values.length * 2)
  values.forEach((v, i) => new DataView(out.buffer).setUint16(i * 2, v, true))
  return out
}

function concat(parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0))
  let offset = 0
  for (const p of parts) {
    out.set(p, offset)
    offset += p.length
  }
  return out
}

// The type declarations miss the `utils` export that the module really has.
const { utils: cp } = cpexcel as unknown as { utils: { encode(cp: number, text: string): ArrayLike<number> } }
const gbk = (text: string): Uint8Array => Uint8Array.from(cp.encode(936, text))

export type Cell = string | number

export function buildBiff5(sheetName: string, rows: Cell[][]): Uint8Array {
  const bof = (dt: number) => record(0x0809, u16(0x0500, dt, 0x0dbb, 0x07cc))
  const eof = record(0x000a, new Uint8Array())

  const cells: Uint8Array[] = []
  rows.forEach((row, r) =>
    row.forEach((value, c) => {
      if (typeof value === 'number') {
        const num = new Uint8Array(8)
        new DataView(num.buffer).setFloat64(0, value, true)
        cells.push(record(0x0203, concat([u16(r, c, 0), num])))
      } else {
        const bytes = gbk(value)
        cells.push(record(0x0204, concat([u16(r, c, 0, bytes.length), bytes])))
      }
    }),
  )
  const sheet = concat([bof(0x0010), ...cells, eof])

  const name = gbk(sheetName)
  const boundSheet = (offset: number) => {
    const data = new Uint8Array(4 + 2 + 1 + name.length)
    new DataView(data.buffer).setUint32(0, offset, true)
    data[6] = name.length
    data.set(name, 7)
    return record(0x0085, data)
  }
  const globalsWithout = [bof(0x0005), record(0x0042, u16(936))]
  const globalsLength = concat(globalsWithout).length + boundSheet(0).length + eof.length
  const book = concat([...globalsWithout, boundSheet(globalsLength), eof, sheet])

  const cfb = XLSX.CFB.utils.cfb_new()
  XLSX.CFB.utils.cfb_add(cfb, 'Book', book)
  return XLSX.CFB.write(cfb, { type: 'buffer' } as any) as Uint8Array
}
