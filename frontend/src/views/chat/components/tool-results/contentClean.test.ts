import assert from 'node:assert/strict'
import test from 'node:test'

import { cleanContent, cleanSnippet } from './contentClean.ts'

test('footnote and citation markers are removed', () => {
  assert.equal(cleanSnippet('北京是首都[4]，人口众多^(\[5\])。'), '北京是首都，人口众多。')
  assert.equal(cleanSnippet('It grew[^6], after 1990.[4][5]'), 'It grew, after 1990.')
})

test('official document numbers keep their bracketed year', () => {
  for (const text of ['根据财税[2016]36号文件', '国发[2024]15号', '京政发[2020]第5号']) {
    assert.equal(cleanSnippet(text), text)
    assert.equal(cleanContent(text), text)
  }
  assert.equal(cleanSnippet('依据财税[2016]36号[3]执行'), '依据财税[2016]36号执行')
})

test('leading YAML front matter is removed', () => {
  assert.equal(cleanContent('---\ntitle: Doc\ntags:\n  - a\n  - b\n---\n\n# Heading\nBody'), '# Heading\nBody')
  assert.equal(cleanContent('﻿---\r\ntitle: Doc\r\n---\r\nBody'), 'Body')
  assert.equal(cleanSnippet('---\ntitle: Doc\n---\nBody text'), 'Body text')
})

test('a section between two horizontal rules is not front matter', () => {
  const chunk = '---\n\n## 第一节\n正文 A\n\n---\n\n## 第二节\n正文 B'
  assert.equal(cleanContent(chunk), chunk)
  assert.equal(cleanSnippet(chunk), '--- ## 第一节 正文 A --- ## 第二节 正文 B')
})
