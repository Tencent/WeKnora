import assert from 'node:assert/strict';
import test from 'node:test';

import {
  MAX_DOCUMENT_NAME_LENGTH,
  renameInitialValue,
  renamedDisplayFields,
  validateRenameInput,
} from './documentRename.ts';

const fileItem = {
  id: 'k1',
  type: 'file',
  title: 'report.pdf',
  original_file_name: 'report.pdf',
  display_name: 'report',
  file_name: 'report',
};

test('the dialog starts from the name shown in the list', () => {
  assert.equal(renameInitialValue(fileItem), 'report');
  assert.equal(renameInitialValue({ id: 'u1', type: 'url', title: 'Example Domain' }), 'Example Domain');
});

test('accepts a new name and ignores surrounding whitespace', () => {
  assert.equal(validateRenameInput(fileItem, '  Q3 财报  '), null);
  assert.equal(validateRenameInput(fileItem, 'v1.2 release notes'), null);
});

test('rejects empty, unchanged and over-long names', () => {
  assert.equal(validateRenameInput(fileItem, ''), 'empty');
  assert.equal(validateRenameInput(fileItem, '   '), 'empty');
  assert.equal(validateRenameInput(fileItem, ' report '), 'unchanged');
  assert.equal(validateRenameInput(fileItem, '文'.repeat(MAX_DOCUMENT_NAME_LENGTH + 1)), 'tooLong');
  assert.equal(validateRenameInput(fileItem, '文'.repeat(MAX_DOCUMENT_NAME_LENGTH - 10)), null);
});

test('rejects path separators only for documents with a file name', () => {
  assert.equal(validateRenameInput(fileItem, 'a/b'), 'separator');
  assert.equal(validateRenameInput(fileItem, 'a\\b'), 'separator');
  assert.equal(validateRenameInput({ id: 'm1', type: 'manual', title: 'draft' }, 'a/b'), 'separator');
  assert.equal(validateRenameInput({ id: 'u1', type: 'url', title: 'Example' }, 'Example / Docs'), null);
});

test('derives the list fields from the updated document like the list loader', () => {
  assert.deepEqual(renamedDisplayFields({ file_name: 'Q3 财报.pdf', title: 'Q3 财报' }, 'untitled'), {
    title: 'Q3 财报',
    original_file_name: 'Q3 财报.pdf',
    display_name: 'Q3 财报',
    file_name: 'Q3 财报',
  });
  assert.deepEqual(renamedDisplayFields({ file_name: '', title: 'Example / Docs' }, 'untitled'), {
    title: 'Example / Docs',
    original_file_name: '',
    display_name: 'Example / Docs',
    file_name: 'Example / Docs',
  });
});
