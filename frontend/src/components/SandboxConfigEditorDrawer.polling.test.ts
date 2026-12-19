import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const source = readFileSync(new URL('./SandboxConfigEditorDrawer.vue', import.meta.url), 'utf8')

test('template status polls never carry ensure_standard', () => {
  // A poll that rebuilt over a terminally failed template submitted a fresh
  // build task on the provider every polling cycle (upstream issue #7028).
  // Polls are observational; only explicit loads — wizard entry and the
  // create/replace buttons — may provision.
  assert.match(
    source,
    /ensure_standard: opts\.ensureStandard \|\| \(!opts\.silent && ensureFirstParty && !opts\.replaceStandard && !opts\.replaceDesktop && !opts\.ensureDesktop\)/,
  )
})

test('the poll timer is the only silent loadTemplates caller', () => {
  assert.equal(source.match(/loadTemplates\(\{ silent: true \}\)/g)?.length, 1)
  assert.match(source, /scheduleTemplatePolling\(\) \{\s*\n\s*stopTemplatePolling\(\)/)
})

test('a failed first-party card keeps its rebuild entry', () => {
  // The backend stamps remembered failed attempts as ours (early failures
  // leave the card unclassified) precisely so this entry exists: rebuild
  // must stay gated only on pending/frozen, never on the card being usable.
  assert.match(
    source,
    /function canRebuildTemplate\(item: SandboxTemplate\): boolean \{\s*\n\s*return Boolean\(\(item\.standard \|\| item\.desktop\) && item\.id\) && !isTemplatePending\(item\) && !retargetFrozen\.value\s*\n\}/,
  )
})

test('create routes to replace while a failed attempt is showing', () => {
  // A failed attempt keeps ensure suppressed on the backend, so a create
  // click that sent ensure_standard again would silently do nothing.
  assert.match(source, /kind === 'standard' \? item\.standard : item\.desktop/)
  assert.match(source, /if \(failedTemplateOf\('standard'\)\) return loadTemplates\(\{ replaceStandard: true \}\)/)
  assert.match(source, /if \(failedTemplateOf\('desktop'\)\) return loadTemplates\(\{ replaceDesktop: true \}\)/)
})
