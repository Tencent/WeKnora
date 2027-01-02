import { Marked, type Renderer } from 'marked'
import markedKatex from 'marked-katex-extension'
import { preprocessMathDelimiters } from './mathDelimiters'
import { literalSingleTildeExtension } from './markedLiteralTilde'

// Wiki content has the same math needs as chat and document preview: KaTeX
// for $...$ / $$...$$ plus conversion of the \(...\) and \[...\] delimiters
// that generated pages commonly use. A dedicated instance keeps the Wiki
// reader independent of the global `marked` state configured by other views.
export const wikiMarked = new Marked(
  { breaks: true, gfm: true },
  literalSingleTildeExtension,
  markedKatex({ throwOnError: false, nonStandard: true }),
)

export function renderWikiMarkdown(content: string, renderer?: Renderer): string {
  return wikiMarked.parse(preprocessMathDelimiters(content), {
    async: false,
    renderer,
  }) as string
}
