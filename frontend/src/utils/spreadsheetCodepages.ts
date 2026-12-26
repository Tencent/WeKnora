// Legacy .xls (Excel 5.0/95, BIFF5) preview decodes text in the file's codepage.
//
// BIFF5 workbooks store text as 8-bit bytes in the workbook's codepage (GBK/936
// for Chinese Excel 95). SheetJS can only decode those after `set_cptable` is
// given the codepage tables; without them it falls back to Latin-1 and Chinese
// shows as mojibake. Excel 97+ .xls (BIFF8) and .xlsx store Unicode and are not
// affected. The tables are ~470 KB, so they are fetched only for .xls previews.

type CodepageTarget = { set_cptable: (cptable: any) => void }
type CodepageLoader = () => Promise<unknown>

const loadCodepages: CodepageLoader = () => import('xlsx/dist/cpexcel.full.mjs')

/**
 * Gives SheetJS the codepage tables before an .xls preview is read.
 * Returns true when the tables are in place. A failed load is logged and the
 * preview goes on as before (Unicode text is still correct).
 */
export async function prepareLegacyCodepages(
  xlsx: CodepageTarget,
  fileType: string | undefined,
  load: CodepageLoader = loadCodepages,
): Promise<boolean> {
  if (fileType?.toLowerCase() !== 'xls') return false
  try {
    // The module namespace carries `utils`, which SheetJS needs; its default export does not.
    xlsx.set_cptable(await load())
    return true
  } catch (error) {
    console.warn('[preview] codepage tables failed to load; legacy .xls text may be garbled', error)
    return false
  }
}
