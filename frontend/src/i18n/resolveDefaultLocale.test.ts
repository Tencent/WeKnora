import assert from 'node:assert/strict'
import { test } from 'node:test'

import { BUILT_IN_DEFAULT, SUPPORTED_LOCALES, resolveDefaultLocale } from './resolveDefaultLocale.ts'

test('only Simplified Chinese is supported', () => {
  assert.deepEqual([...SUPPORTED_LOCALES], ['zh-CN'])
  assert.equal(BUILT_IN_DEFAULT, 'zh-CN')
})

test('resolveDefaultLocale ignores runtime and build-time language settings', () => {
  assert.equal(resolveDefaultLocale('zh-CN', 'zh-CN'), 'zh-CN')
  assert.equal(resolveDefaultLocale('en-US', 'ru-RU'), 'zh-CN')
  assert.equal(resolveDefaultLocale('', 'ja-JP'), 'zh-CN')
  assert.equal(resolveDefaultLocale(undefined, undefined), 'zh-CN')
})

test('resolveDefaultLocale rejects unknown values', () => {
  assert.equal(resolveDefaultLocale('fr-FR'), BUILT_IN_DEFAULT)
  assert.equal(resolveDefaultLocale('en-US"};alert(1);//'), BUILT_IN_DEFAULT)
  assert.equal(resolveDefaultLocale('   '), BUILT_IN_DEFAULT)
})
