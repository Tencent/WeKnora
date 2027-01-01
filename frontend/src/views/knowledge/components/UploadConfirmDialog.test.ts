import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'

const dialog = readFileSync(new URL('./UploadConfirmDialog.vue', import.meta.url), 'utf8')
const editor = readFileSync(new URL('../KnowledgeBaseEditorModal.vue', import.meta.url), 'utf8')
const host = readFileSync(new URL('../../../components/UploadConfirmHost.vue', import.meta.url), 'utf8')
const knowledgeBase = readFileSync(new URL('../KnowledgeBase.vue', import.meta.url), 'utf8')
const platform = readFileSync(new URL('../../platform/index.vue', import.meta.url), 'utf8')

test('selects multiple document tags and returns them with the confirmation result', () => {
  assert.match(host, /:tag-ids="uploadConfirmStore\.tagIds"/)
  assert.match(dialog, /v-model="selectedTagIds"/)
  assert.match(dialog, /multiple/)
  assert.match(dialog, /listKnowledgeTags\(kbId, \{ page: 1, page_size: 1000 \}\)/)
  assert.match(dialog, /tagIds: \[\.\.\.selectedTagIds\.value\]/)
})

test('uses confirmed tags for file and URL imports instead of reading the list filter at upload time', () => {
  assert.match(knowledgeBase, /const tagIds = result\.tagIds \|\| \[\]/)
  assert.match(knowledgeBase, /enqueueUploads\(files, \{[\s\S]*?\btagIds,[\s\S]*?\}\)/)
  assert.match(knowledgeBase, /executeUrlImport\(targetKbId, url, processConfig, tagIds\)/)
  assert.doesNotMatch(
    knowledgeBase,
    /const tagIdsToUpload = selectedTagIds\.value\.length > 0 \? \[\.\.\.selectedTagIds\.value\] : undefined/,
  )
})

test('imports pasted links in bulk: YouTube links as one batch, other links one by one', () => {
  const dropdown = readFileSync(new URL('./KbUploadSourceDropdown.vue', import.meta.url), 'utf8')
  assert.match(dropdown, /<t-textarea[\s\S]*?v-model="urlInputValue"/)
  assert.match(dropdown, /parseImportUrls\(urlInputValue\.value\)/)
  assert.match(dropdown, /emit\('urls', urls\)/)
  assert.match(dialog, /@urls="appendUrls"/)
  assert.match(knowledgeBase, /@urls="handleUploadSourceUrls"/)
  assert.match(knowledgeBase, /const youTubeUrls = urls\.filter\(isYouTubeUrl\)/)
  assert.match(
    knowledgeBase,
    /executeYouTubeImport\(targetKbId, youTubeUrls, processConfig, tagIds, result\.targetFolder \|\| ROOT_FOLDER_PATH\)/,
  )
  assert.match(knowledgeBase, /folder_path: targetFolder \|\| undefined/)
  assert.match(knowledgeBase, /urls\.filter\(\(candidate\) => !isYouTubeUrl\(candidate\)\)/)
})

test('imports YouTube links from the URL dialog with a live link preview instead of a separate entry', () => {
  const dropdown = readFileSync(new URL('./KbUploadSourceDropdown.vue', import.meta.url), 'utf8')
  assert.doesNotMatch(dropdown, /importYouTube/)
  assert.match(dropdown, /summarizeImportUrls\(urlInputValue\.value\)/)
  assert.match(dropdown, /v-for="part in urlPreviewParts"/)
  assert.match(dropdown, /knowledgeBase\.urlPreviewYouTubePlaylists/)
})

test('flags speech recognition for YouTube links without blocking confirmation', () => {
  assert.match(dialog, /const hasYouTube = computed\(\(\) => localUrls\.value\.some\(isYouTubeUrl\)\)/)
  assert.match(dialog, /if \(hasAudio\.value \|\| hasYouTube\.value\) \{/)
  assert.match(dialog, /hasAudio \? 'uploadConfirm\.asrSetupHint' : 'uploadConfirm\.asrYouTubeHint'/)
  assert.doesNotMatch(dialog, /if \(hasYouTube\.value\) \{\s*if \(!uiState\.value\.asrConfig\.enabled[\s\S]{0,80}return false/)
})

// Browsing a folder pre-fills the upload destination, so the dialog must show it
// and the batch must use the folder the user confirmed there — never the sidebar
// selection as it stands when the uploads actually start.
test('takes the upload destination folder from the confirmation result', () => {
  assert.match(host, /:target-folder="uploadConfirmStore\.targetFolder"/)
  assert.match(host, /:folder-options="uploadConfirmStore\.folderOptions"/)
  assert.match(dialog, /class="destination-row"/)
  assert.match(dialog, /attach="body"/)
  assert.match(dialog, /overlay-class-name="upload-destination-popup"/)
  assert.match(dialog, /FolderPickerMenu/)
  assert.match(dialog, /onDestinationPicked/)
  assert.match(dialog, /targetFolder: localTargetFolder\.value/)
  assert.match(knowledgeBase, /targetFolder: result\.targetFolder \|\| ROOT_FOLDER_PATH/)
  assert.match(knowledgeBase, /targetFolder: selectedFolderPath\.value/)
  assert.match(knowledgeBase, /folderOptions: folderOptions\.value/)
})

test('creates sub-folders from per-row actions without changing the selected destination', () => {
  const picker = readFileSync(new URL('./FolderPickerMenu.vue', import.meta.url), 'utf8')
  assert.match(picker, /startCreatingUnder/)
  assert.match(picker, /folder-picker__add/)
  assert.match(picker, /folder-picker__item--create/)
  assert.match(picker, /@keydown\.enter\.stop="commitNewFolder"/)
  assert.doesNotMatch(picker, /newFolderHintText/)
  assert.doesNotMatch(picker, /folder-picker__create-actions/)
  assert.doesNotMatch(picker, /newFolderParent/)
  assert.match(dialog, /pendingFolderPaths/)
  assert.match(dialog, /pickerFolderOptions/)
  assert.match(dialog, /@create="onDestinationCreated"/)
})

test('calls out directory uploads via relative paths in the file list', () => {
  assert.match(dialog, /fileRelativeDir/)
  assert.doesNotMatch(dialog, /folder-upload-banner/)
})

test('routes global knowledge file drops through the upload confirmation flow', () => {
  assert.match(platform, /weknora:knowledge-file-drop/)
  assert.match(knowledgeBase, /handleKnowledgeFileDrop/)
  assert.match(knowledgeBase, /handleUploadSourceFiles\(files\)/)
})

test('uses section navigation with inline chunking controls and advanced options grouped', () => {
  assert.match(dialog, /v-model="uiState\.chunkingConfig\.strategy"/)
  assert.match(dialog, /v-model="uiState\.chunkingConfig\.chunkSize"/)
  assert.match(dialog, /v-model="uiState\.chunkingConfig\.chunkOverlap"/)
  assert.match(dialog, /chunkingMoreOpen/)
  assert.match(dialog, /activeSection === 'graph'/)
  assert.match(dialog, /class="files-panel"/)
  assert.match(dialog, /statusFull/)
  assert.match(dialog, /data-section="multimodal"/)
  assert.doesNotMatch(dialog, /<KBChunkingSettings/)
})

test('preserves an explicit zero chunk overlap when loading saved settings', () => {
  assert.match(dialog, /kb\.chunking_config\?\.chunk_overlap \?\? 80/)
  assert.match(editor, /chunkOverlap: kb\.chunking_config\?\.chunk_overlap \?\? 80/)
  assert.doesNotMatch(dialog, /chunk_overlap \|\| 80/)
  assert.doesNotMatch(editor, /chunk_overlap \|\| 80/)
})
