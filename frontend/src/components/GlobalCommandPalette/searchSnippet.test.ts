import assert from 'node:assert/strict'
import test from 'node:test'
import { searchSnippet } from './searchSnippet'
import { highlightText } from './useHighlight'

test('table and Markdown fragments become readable without rendering untrusted HTML', () => {
  assert.equal(searchSnippet('<table><tr><td>SSL&nbsp;代理</td><td>配置<br>说明</td></tr></table>'), 'SSL 代理 配置 说明')
  assert.equal(searchSnippet('# 配置\n[原文](https://example.test)\nSSL Proxy'), '配置 原文 SSL Proxy')
  assert.equal(searchSnippet('std::vector<int>'), 'std::vector<int>')
  assert.doesNotMatch(highlightText(searchSnippet('<img src=x onerror=alert(1)>SSL'), 'SSL'), /onerror|<img/)
  assert.match(highlightText(searchSnippet('&lt;script&gt;SSL&lt;/script&gt;'), 'SSL'), /&lt;script&gt;/)
})
