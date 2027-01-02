import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  MONO_STACKS,
  SANS_STACKS,
  resolveMonoStack,
  resolveSansStack,
  syncFontLocale,
  useFont,
  type FontKey,
  type MonoFontKey,
} from './useFont.ts'

const EXPECTED_JA_SANS_STACK =
  '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", "Hiragino Sans", "Hiragino Kaku Gothic ProN", "Yu Gothic UI", "Yu Gothic", Meiryo, "Noto Sans JP", "Noto Sans CJK JP", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif'

const EXPECTED_JA_MONO_STACK =
  'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", "Osaka-Mono", "MS Gothic", "Noto Sans Mono CJK JP", monospace'

const NON_JA_LOCALES = ['zh-CN', 'zh-TW', 'en-US', 'ko-KR', 'ru-RU', '', undefined, null] as const

const EXPLICIT_SANS_KEYS = Object.keys(SANS_STACKS).filter((k) => k !== 'system') as FontKey[]
const EXPLICIT_MONO_KEYS = Object.keys(MONO_STACKS).filter((k) => k !== 'system') as MonoFontKey[]

test('resolveSansStack prefers Japanese faces before SC fallbacks under ja* + system', () => {
  for (const locale of ['ja-JP', 'ja', 'JA-jp', ' ja-JP ']) {
    const stack = resolveSansStack('system', locale)
    assert.equal(stack, EXPECTED_JA_SANS_STACK, `unexpected sans stack for locale ${locale}`)

    const latinFaces = ['-apple-system', 'BlinkMacSystemFont', '"Segoe UI"', 'Roboto', '"Helvetica Neue"']
    const jpFaces = [
      '"Hiragino Sans"',
      '"Hiragino Kaku Gothic ProN"',
      '"Yu Gothic UI"',
      '"Yu Gothic"',
      'Meiryo',
      '"Noto Sans JP"',
      '"Noto Sans CJK JP"',
    ]
    const scFaces = ['"PingFang SC"', '"Hiragino Sans GB"', '"Microsoft YaHei"']

    const firstJpIndex = Math.min(...jpFaces.map((f) => stack.indexOf(f)))
    const lastJpIndex = Math.max(...jpFaces.map((f) => stack.indexOf(f)))
    const firstScIndex = Math.min(...scFaces.map((f) => stack.indexOf(f)))

    for (const latin of latinFaces) {
      const idx = stack.indexOf(latin)
      assert.ok(idx >= 0, `missing Latin face ${latin}`)
      assert.ok(idx < firstJpIndex, `Latin face ${latin} must precede JP faces`)
    }
    for (const jp of jpFaces) {
      assert.ok(stack.indexOf(jp) >= 0, `missing JP face ${jp}`)
    }
    for (const sc of scFaces) {
      const idx = stack.indexOf(sc)
      assert.ok(idx >= 0, `missing SC fallback ${sc}`)
      assert.ok(idx > lastJpIndex, `SC fallback ${sc} must follow all JP faces`)
    }
    assert.ok(firstJpIndex < firstScIndex)
    assert.ok(stack.endsWith(', sans-serif'))
  }
})

test('resolveMonoStack inserts Japanese mono faces before generic monospace under ja* + system', () => {
  for (const locale of ['ja-JP', 'ja']) {
    const stack = resolveMonoStack('system', locale)
    assert.equal(stack, EXPECTED_JA_MONO_STACK, `unexpected mono stack for locale ${locale}`)

    const latinMonoFaces = [
      'ui-monospace',
      'SFMono-Regular',
      '"SF Mono"',
      'Menlo',
      'Monaco',
      'Consolas',
      '"Liberation Mono"',
      '"Courier New"',
    ]
    const jpMonoFaces = ['"Osaka-Mono"', '"MS Gothic"', '"Noto Sans Mono CJK JP"']
    const genericIndex = stack.lastIndexOf('monospace')
    const firstJpIndex = Math.min(...jpMonoFaces.map((f) => stack.indexOf(f)))

    for (const latin of latinMonoFaces) {
      const idx = stack.indexOf(latin)
      assert.ok(idx >= 0, `missing Latin mono face ${latin}`)
      assert.ok(idx < firstJpIndex, `Latin mono face ${latin} must precede JP mono faces`)
    }
    for (const jp of jpMonoFaces) {
      const idx = stack.indexOf(jp)
      assert.ok(idx >= 0, `missing JP mono face ${jp}`)
      assert.ok(idx < genericIndex, `JP mono face ${jp} must precede generic monospace`)
    }
    assert.ok(stack.endsWith(', monospace'))
  }
})

test('resolveSansStack and resolveMonoStack keep system stacks byte-for-byte unchanged for non-ja locales', () => {
  for (const locale of NON_JA_LOCALES) {
    assert.equal(resolveSansStack('system', locale), SANS_STACKS.system, `sans changed for ${String(locale)}`)
    assert.equal(resolveMonoStack('system', locale), MONO_STACKS.system, `mono changed for ${String(locale)}`)
  }
})

test('resolveSansStack and resolveMonoStack leave explicit non-system choices unchanged under ja-JP', () => {
  for (const key of EXPLICIT_SANS_KEYS) {
    assert.equal(resolveSansStack(key, 'ja-JP'), SANS_STACKS[key], `explicit sans ${key} changed`)
  }
  for (const key of EXPLICIT_MONO_KEYS) {
    assert.equal(resolveMonoStack(key, 'ja-JP'), MONO_STACKS[key], `explicit mono ${key} changed`)
  }
})

test('syncFontLocale is Node-safe and updates CSS variables on DOM changes', () => {
  // Safe when document is undefined (Node environment).
  assert.doesNotThrow(() => syncFontLocale('ja-JP'))
  assert.doesNotThrow(() => syncFontLocale(''))

  const applied = new Map<string, string>()
  const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      documentElement: {
        style: {
          setProperty(name: string, value: string) {
            applied.set(name, value)
          },
        },
      },
    },
  })

  const { setSansFont, setMonoFont } = useFont()
  try {
    setSansFont('system')
    setMonoFont('system')
    syncFontLocale('ja-JP')
    assert.equal(applied.get('--app-font-family'), EXPECTED_JA_SANS_STACK)
    assert.equal(applied.get('--app-font-family-mono'), EXPECTED_JA_MONO_STACK)

    syncFontLocale('zh-CN')
    assert.equal(applied.get('--app-font-family'), SANS_STACKS.system)
    assert.equal(applied.get('--app-font-family-mono'), MONO_STACKS.system)

    syncFontLocale('ja-JP')
    setSansFont('pingfang')
    setMonoFont('menlo')
    assert.equal(applied.get('--app-font-family'), SANS_STACKS.pingfang)
    assert.equal(applied.get('--app-font-family-mono'), MONO_STACKS.menlo)
  } finally {
    setSansFont('system')
    setMonoFont('system')
    syncFontLocale('')
    if (originalDocument) {
      Object.defineProperty(globalThis, 'document', originalDocument)
    } else {
      delete (globalThis as { document?: unknown }).document
    }
  }
})
