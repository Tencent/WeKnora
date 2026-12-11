import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const source = readFileSync(new URL('./KnowledgeBaseEditorModal.vue', import.meta.url), 'utf8')

test('editing a knowledge base closes the editor after a successful save', () => {
  assert.match(source, /emit\('success', kbId\)\s*handleClose\(\)/)
})

test('the first successful create stays open for follow-up configuration', () => {
  const createBranch = source.match(
    /if \(editorMode\.value === 'create'\) \{([\s\S]*?)^\s{4}\} else \{/m
  )?.[1]

  assert.ok(createBranch, 'expected to find the create branch')
  assert.doesNotMatch(createBranch, /handleClose\(\)/)
  assert.match(createBranch, /savedKbId\.value = createdKbId/)
})

test('save button labels distinguish create from save-and-close', () => {
  assert.match(
    source,
    /const saveButtonLabel = computed\(\(\) =>\s*editorMode\.value === 'create'\s*\? t\('knowledgeEditor\.buttons\.create'\)\s*: t\('knowledgeEditor\.buttons\.saveAndClose'\)\s*\)/
  )
})

test('shows a post-create hint after the first successful save', () => {
  assert.match(source, /const isPostCreateSession = computed\(\(\) => !!savedKbId\.value\)/)
  assert.match(source, /settings-footer-note/)
  assert.match(source, /knowledgeEditor\.postCreateHint\.followUpDesc/)
})

test('create mode seeds the full default image actions table', () => {
  // Regression: an empty imageActions in initFormData made the attribute panel
  // read `undefined.ocr.on` the moment the attribute switch was turned on in the
  // create dialog, crashing the modal.
  const initBlock = source.match(/const initFormData[\s\S]*?imageActions: ([^,]+),/)?.[1]
  assert.ok(initBlock, 'expected to find imageActions in initFormData')
  assert.match(initBlock, /mergeImageActions\(\)/)
})

test('edit mode forwards image_processing_config in the update payload', () => {
  // Regression: the edit branch built data.image_processing_config but never
  // put it into updateConfig, so KB-editor changes to the image classification
  // settings were silently dropped (create worked, later edits did not).
  const editBranch = source.match(
    /(\/\/ 编辑模式：分别更新基本信息[\s\S]*?await updateKnowledgeBase\(kbId, \{)/
  )?.[1]
  assert.ok(editBranch, 'expected to find the edit-mode update block')
  assert.match(editBranch, /if \(data\.image_processing_config\) \{\s*updateConfig\.image_processing_config = data\.image_processing_config\s*\}/)
})

test('Wiki auto-generation setting defaults on, loads from the KB, and is submitted', () => {
  assert.match(source, /autoGenerate: true/)
  assert.match(source, /autoGenerate: kb\.wiki_config\?\.auto_generate \?\? true/)
  assert.match(source, /auto_generate: formData\.value\.wikiConfig\?\.autoGenerate \?\? true/)
  assert.match(source, /auto_generate: formData\.value\.wikiConfig\.autoGenerate \?\? true/)
  assert.match(source, /knowledgeEditor\.wiki\.autoGenerateLabel/)
  assert.match(source, /knowledgeEditor\.wiki\.autoGenerateTip/)
})

// --- KB ACL v2 (frontend PR-F2 / design v2 §4.2 M1) ------------------------
// The editor modal is a single-file component; the assertions below pin the
// wiring points that a future refactor could silently drop (the i18n wording
// itself is covered by localeKeyAudit + KBMemberSettings.test.ts).

test('members tab is wired before share, gated by visibility and manage authority', () => {
  // Refs parsed from GET /knowledge-bases/:id.
  assert.match(source, /const kbVisibility = ref<KBVisibility>\('tenant'\)/)
  assert.match(source, /const kbVisibilityKnown = ref\(false\)/)
  assert.match(source, /const kbMyKbRole = ref<KBMemberRole \| ''>\(''\)/)
  assert.match(source, /const kbMemberCount = ref<number \| undefined>\(undefined\)/)

  // Data gate: a payload without `visibility` (legacy backend / cross-tenant
  // shared KB) must never render the tab.
  assert.match(source, /kbVisibilityKnown\.value = rawVisibility === 'members' \|\| rawVisibility === 'tenant'/)
  assert.match(source, /kbVisibilityKnown\.value[\s\S]{0,200}canManageMembersInEditor\.value/)
  assert.match(source, /items\.push\(\{ key: 'members', icon: 'usergroup', label: t\('knowledgeEditor\.sidebar\.members'\) \}\)/)

  // Members tab precedes share inside the integration nav group.
  assert.match(source, /items: pickItems\(\['members', 'share'\]\)/)

  // Members-only KBs cannot be shared to spaces: hide the share tab.
  assert.match(source, /kbVisibility\.value !== 'members'/)
  assert.match(source, /key: 'share', icon: 'share'/)
})

test('members section is an instant section rendering KBMemberSettings', () => {
  assert.match(source, /INSTANT_SECTIONS = new Set\(\['datasource', 'share', 'activity', 'members'\]\)/)
  assert.match(
    source,
    /currentSection === 'members'" class="section">\s*<KBMemberSettings/,
  )
  assert.match(source, /<KBMemberSettings[\s\S]{0,600}:show-visibility="false"[\s\S]{0,200}\/>|:active="currentSection === 'members'"/)
  // The tab opens the shared panel with the KB payload and the parent refresh hooks.
  assert.match(source, /:visibility="kbVisibility"/)
  assert.match(source, /:tenant-role="editorTenantRole"/)
  assert.match(source, /:kb-creator-id="kbCreatorId"/)
  assert.match(source, /@update:visibility="handleKBVisibilityUpdated"/)
  assert.match(source, /@need-reload-kb="refreshKBDataAfterMemberChange"/)
})

test('loadKBData parses visibility / my_kb_role / member_count with tenant fallback', () => {
  assert.match(source, /rawVisibility === 'members' \? 'members' : 'tenant'/)
  assert.match(source, /rawMyKbRole === 'admin' \|\| rawMyKbRole === 'editor' \|\| rawMyKbRole === 'viewer'/)
  assert.match(source, /const rawMemberCount = \(kb as any\)\.member_count/)
  // resetState clears the ACL refs so the next KB never inherits them.
  assert.match(source, /kbVisibility\.value = 'tenant'\s*kbVisibilityKnown\.value = false\s*kbMyKbRole\.value = ''\s*kbMemberCount\.value = undefined/)
})
