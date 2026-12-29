import { marked, type MarkedExtension, type TokenizerThis } from 'marked'
import markedKatex from 'marked-katex-extension'

const inlineBracketMath = /^\\\[([^\n]+?)\\\]/
const inlineParenthesisMath = /^\\\(([^\n]+?)\\\)/
const blockBracketMath = /^\\\[\n([\s\S]+?)\n\\\](?:\n|$)/
const blockParenthesisMath = /^\\\(\n([\s\S]+?)\n\\\)(?:\n|$)/

// Reuse the dollar-math renderers and their KaTeX options. Native tokens keep
// code, link destinations, and HTML attributes out of delimiter conversion.
export function createMarkdownMathExtension(): MarkedExtension {
  const math = markedKatex({ throwOnError: false, nonStandard: true })
  const escaped = (math.extensions ?? []).flatMap(extension => {
    if (!('level' in extension)) return []
    const block = extension.level === 'block'
    const name = block ? 'escapedBlockKatex' : 'escapedInlineKatex'
    return [{
      ...extension,
      name,
      // Backslashes already delimit native inline text. A start hint can split
      // a code span or URL before its own tokenizer has consumed it.
      start: undefined,
      tokenizer(this: TokenizerThis, src: string) {
        if (this.lexer.state.inRawBlock) return
        const match = block
          ? blockBracketMath.exec(src) ?? blockParenthesisMath.exec(src)
          : inlineBracketMath.exec(src) ?? inlineParenthesisMath.exec(src)
        if (!match) return
        return {
          type: name,
          raw: match[0],
          text: match[1]!.trim(),
          displayMode: src.startsWith('\\['),
        }
      },
    }]
  })
  return { ...math, extensions: [...(math.extensions ?? []), ...escaped] }
}

let registeredOnGlobalMarked = false

// Chunk drawers and chat share global marked; repeated mounts must not stack
// the same tokenizer/renderer wrappers or depend on which view opened first.
export function ensureMarkdownMathOnGlobalMarked(): void {
  if (registeredOnGlobalMarked) return
  marked.use(createMarkdownMathExtension())
  registeredOnGlobalMarked = true
}
