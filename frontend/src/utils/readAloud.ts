import { reactive } from 'vue'
import { lexer, type Token, type Tokens } from 'marked'
import { stripCitationTagsForMarkdown } from './citationMarkdown'
import { unwrapFinalAnswerWrappers } from './finalAnswer'

function tokenText(token: Token): string {
  if (token.type === 'code' || token.type === 'def') return ''
  if (token.type === 'space' || token.type === 'br' || token.type === 'hr') return '\n'
  if (token.type === 'html') return String(token.text || token.raw)
    .replace(/<(script|style)\b[^>]*>[\s\S]*?<\/\1>/gi, '')
    .replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]+>/g, ' ')
  if (token.type === 'list') return (token as Tokens.List).items.map(item => tokensText(item.tokens)).join('\n') + '\n'
  if (token.type === 'table') {
    const table = token as Tokens.Table
    return [table.header, ...table.rows].map(row => row.map(cell => tokensText(cell.tokens)).join(', ')).join('\n') + '\n'
  }
  const text = 'tokens' in token && Array.isArray(token.tokens)
    ? tokensText(token.tokens) : String('text' in token ? token.text || '' : '')
  return text + (/^(paragraph|heading|blockquote)$/.test(token.type) ? '\n' : '')
}

function tokensText(tokens: Token[]): string { return tokens.map(tokenText).join('') }

/** Read answer prose, link labels and inline code, without reading URLs or fenced code blocks. */
export function readAloudText(markdown: string): string {
  return tokensText(lexer(stripCitationTagsForMarkdown(unwrapFinalAnswerWrappers(markdown)).text))
    .replace(/&#(x[\da-f]+|\d+);/gi, (match, code: string) => {
      const value = code.toLowerCase().startsWith('x') ? parseInt(code.slice(1), 16) : Number(code)
      return value > 0 && value <= 0x10ffff && !(value >= 0xd800 && value <= 0xdfff) ? String.fromCodePoint(value) : match
    })
    .replace(/&(amp|lt|gt|quot|apos|nbsp);/g, (_, name: string) => ({
      amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: ' ',
    })[name] || '')
    .replace(/[ \t]+/g, ' ').replace(/\n{3,}/g, '\n\n').trim()
}

export function readAloudChunks(text: string): string[] {
  const chunks: string[] = []
  const limit = 1200
  let start = 0
  while (start < text.length) {
    let end = Math.min(start + limit, text.length)
    if (end < text.length) {
      const part = text.slice(start, end)
      const boundary = Math.max(part.lastIndexOf('\n'), part.lastIndexOf('. '), part.lastIndexOf('。'), part.lastIndexOf(' '))
      if (boundary > limit / 2) end = start + boundary + 1
      // Do not split a UTF-16 surrogate pair when there is no word boundary.
      if (/[\uD800-\uDBFF]/.test(text[end - 1]!) && /[\uDC00-\uDFFF]/.test(text[end]!)) end--
    }
    chunks.push(text.slice(start, end))
    start = end
  }
  return chunks
}

type SpeechEngine = Pick<SpeechSynthesis, 'speak' | 'cancel' | 'pause' | 'resume' | 'getVoices' | 'paused'>

export function createReadAloudPlayer(engine: SpeechEngine, utterance: (text: string) => SpeechSynthesisUtterance) {
  const state = reactive({ owner: null as symbol | null, status: 'idle' as 'idle' | 'speaking' | 'paused', error: false })
  let generation = 0
  let queued: SpeechSynthesisUtterance[] = []

  function stop(owner?: symbol) {
    if (owner !== undefined && state.owner !== owner) return
    generation++
    state.owner = null
    state.status = 'idle'
    state.error = false
    queued = []
    engine.cancel()
  }

  function fail(owner: symbol, request: number) {
    if (request !== generation) return
    stop(owner)
    state.owner = owner
    state.error = true
  }

  return {
    state,
    stop,
    play(owner: symbol, text: string, lang: string, rate = 1, volume = 1) {
      if (!text.trim()) return
      stop()
      const request = ++generation
      let completed = 0
      state.owner = owner
      state.status = 'speaking'
      try {
        // cancel() removes utterances, but does not necessarily clear the
        // native paused flag. A fresh reply must not remain silently paused.
        if (engine.paused) engine.resume()
        const voices = engine.getVoices()
        const voice = voices.find(item => item.localService && item.lang.toLowerCase() === lang.toLowerCase())
          || voices.find(item => item.localService && item.lang.split('-')[0] === lang.split('-')[0])
        queued = readAloudChunks(text).map(part => {
          const item = utterance(part)
          item.lang = lang
          item.rate = Number.isFinite(rate) ? Math.max(0.5, Math.min(2, rate)) : 1
          item.volume = Number.isFinite(volume) ? Math.max(0, Math.min(1, volume)) : 1
          if (voice) item.voice = voice
          item.onend = () => {
            if (request !== generation) return
            if (++completed === queued.length) {
              state.owner = null
              state.status = 'idle'
              queued = []
            }
          }
          item.onerror = () => fail(owner, request)
          return item
        })
        // Queue all chunks within the user's play gesture; keep utterances alive until completion.
        queued.forEach(item => engine.speak(item))
      } catch { fail(owner, request) }
    },
    pause(owner: symbol) {
      if (state.owner !== owner || state.status !== 'speaking') return
      engine.pause()
      state.status = 'paused'
    },
    resume(owner: symbol) {
      if (state.owner !== owner || state.status !== 'paused') return
      engine.resume()
      state.status = 'speaking'
    },
  }
}

let browserPlayer: ReturnType<typeof createReadAloudPlayer> | undefined
export function browserReadAloudPlayer() {
  if (typeof window === 'undefined' || !window.speechSynthesis || !window.SpeechSynthesisUtterance) return undefined
  browserPlayer ??= createReadAloudPlayer(window.speechSynthesis, text => new window.SpeechSynthesisUtterance(text))
  return browserPlayer
}
