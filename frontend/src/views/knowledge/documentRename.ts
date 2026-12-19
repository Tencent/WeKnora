// Helpers for renaming a document from the knowledge base document list.
//
// The list shows each document by its file name with the extension stripped
// (see useKnowledgeBase). Renaming sends the new title; the backend keeps the
// original extension and updates file_name too, so the list follows it.

/** Same limit as the VARCHAR(255) title and file_name columns. */
export const MAX_DOCUMENT_NAME_LENGTH = 255;

export interface RenameableKnowledge {
  id: string;
  type?: string;
  title?: string;
  file_name?: string;
  original_file_name?: string;
  display_name?: string;
}

export type RenameValidationError = 'empty' | 'separator' | 'tooLong' | 'unchanged';

/** Types whose name is a file name, used for downloads. */
const hasFileName = (item: RenameableKnowledge) =>
  item.type === 'manual' || Boolean(item.original_file_name);

/** The name shown in the list, which is also the value the dialog starts with. */
export const renameInitialValue = (item: RenameableKnowledge): string =>
  item.display_name || item.file_name || item.title || '';

/** Checks the new name the way the backend does, so mistakes show in the dialog. */
export const validateRenameInput = (
  item: RenameableKnowledge,
  value: string,
): RenameValidationError | null => {
  const name = value.trim();
  if (!name) return 'empty';
  if (hasFileName(item) && /[\\/]/.test(name)) return 'separator';
  if ([...name].length > MAX_DOCUMENT_NAME_LENGTH) return 'tooLong';
  if (name === renameInitialValue(item).trim()) return 'unchanged';
  return null;
};

/** Display fields for a document, as useKnowledgeBase derives them from the API row. */
export const renamedDisplayFields = (
  updated: { file_name?: string; title?: string; source?: string },
  fallbackName: string,
) => {
  const rawName = updated.file_name || updated.title || updated.source || fallbackName;
  const dotIndex = rawName.lastIndexOf('.');
  const displayName = dotIndex > 0 ? rawName.substring(0, dotIndex) : rawName;
  return {
    title: updated.title,
    original_file_name: updated.file_name,
    display_name: displayName,
    file_name: displayName,
  };
};
