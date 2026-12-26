import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

for (const fails of [false, true]) {
  test(`legacy copy restores editor focus and removes temporary text, failure=${fails}`, async () => {
    const original = { focus() { document.activeElement = original } }
    const nodes: any[] = []
    const document: any = {
      activeElement: original,
      createElement: () => ({ value: '', style: {}, focus() { document.activeElement = this }, select() {} }),
      body: { appendChild: (node: any) => nodes.push(node), removeChild: (node: any) => nodes.splice(nodes.indexOf(node), 1) },
      execCommand: () => { if (fails) throw new Error('clipboard denied'); return true },
    }
    const exports: any = {}
    runInNewContext(ts.transpileModule(readFileSync(new URL('./clipboard.ts', import.meta.url), 'utf8'), {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText, { exports, document, navigator: {}, require: () => ({}) })
    assert.equal(await exports.copyToClipboard('private draft'), !fails)
    assert.equal(nodes.length, 0, 'temporary copied text must always be removed')
    assert.equal(document.activeElement, original, 'keyboard focus returns to the existing editor')
  })
}
