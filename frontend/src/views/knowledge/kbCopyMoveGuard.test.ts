import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

// KB ACL v2 (frontend PR-F3 / design v2 §2.11 + §4.2 M4/M5/M6): copy/move
// entry-point guards. The pure decisions (`canCopyMove`) and the runtime wiring
// (`canMoveDocumentOut`, move-target filtering, 403 mapping) are exercised by
// kbMemberRole.test.ts / KnowledgeBase.test.ts / KnowledgeBaseListRecentsCount
// .test.ts; the single-file components cannot be mounted with their template
// rendered by the fixture, so this file pins the template plumbing that a
// refactor could silently drop.

const actionMenuSource = readFileSync(
  new URL('./components/DocumentActionMenu.vue', import.meta.url),
  'utf8',
)
const cardViewSource = readFileSync(
  new URL('./components/DocumentCardView.vue', import.meta.url),
  'utf8',
)
const listViewSource = readFileSync(
  new URL('./components/DocumentListView.vue', import.meta.url),
  'utf8',
)
const detailSource = readFileSync(new URL('./KnowledgeBase.vue', import.meta.url), 'utf8')
const listSource = readFileSync(new URL('./KnowledgeBaseList.vue', import.meta.url), 'utf8')

test('DocumentActionMenu hides move-to-KB behind canMutateKnowledge && canMoveDocument', () => {
  assert.match(actionMenuSource, /canMoveDocument\?: boolean;/)
  assert.match(actionMenuSource, /canMoveDocument: true,/)
  assert.match(
    actionMenuSource,
    /v-if="canMutateKnowledge && canMoveDocument"[\s\S]{0,160}emit\('move'\)/,
  )
})

test('DocumentCardView and DocumentListView forward canMoveDocument to the action menu', () => {
  for (const source of [cardViewSource, listViewSource]) {
    assert.match(source, /canMoveDocument\?: boolean;/)
    assert.match(source, /canMoveDocument: true,/)
    assert.match(source, /:can-move-document="canMoveDocument"/)
  }
})

test('the detail page passes canMoveDocumentOut to both document views', () => {
  const occurrences = detailSource.match(/:can-move-document="canMoveDocumentOut"/g) ?? []
  assert.equal(occurrences.length, 2, 'grid + list views')
})

test('canMoveDocumentOut keeps tenant KBs unchanged and gates members-only KBs', () => {
  assert.match(detailSource, /const canMoveDocumentOut = computed\(\(\) => \{/)
  assert.match(detailSource, /if \(kb\?\.visibility !== 'members'\) return true;/)
  assert.match(
    detailSource,
    /return canCopyMove\(kbTenantRole\.value, 'members', kb\.my_kb_role, isOwner\.value\)/,
  )
})

test('members-only move targets are filtered and a 403 is mapped to the member copy', () => {
  assert.match(detailSource, /filterMoveTargets = \(targets: any\[\]\): any\[\] => \{/)
  assert.match(detailSource, /target\?\.visibility !== 'tenant'/)
  assert.match(detailSource, /knowledgeEditor\.members\.moveVisibilityMismatch/)
  assert.match(detailSource, /kbMemberErrorReason\(e\) === 'transferVisibilityMismatch'/)
})

test('the list card duplicate entry is gated by canCopyMove for members-only KBs', () => {
  assert.match(listSource, /import \{ canCopyMove, type TenantRoleLike \} from '@\/utils\/kbMemberRole'/)
  assert.match(
    listSource,
    /const roleAllowed = canCopyMove\([\s\S]{0,200}?\)/,
  )
  assert.match(listSource, /if \(kb\?\.visibility === 'members'\) return roleAllowed/)
})
