// Builder for the file-type filter dropdown in KnowledgeBase.vue.
//
// The static base list mirrors the fallback upload whitelist
// (DEFAULT_VALID_TYPES in utils/fileTypeVerification.ts), but once parser
// engines load, the real upload whitelist becomes supportedFileTypes — which
// can be broader (the built-in and simple engines also accept
// md/gif/bmp/tiff/webp/json). A type users can upload but cannot filter is
// effectively unmanageable in a large document list, so engine-backed
// extensions are merged in as uppercase-labelled options. url / manual are
// document origins, not uploadable extensions. Guarded by
// KnowledgeBaseFileTypeOptions.test.ts.

export interface FileTypeOption {
  label: string
  value: string
}

export function buildFileTypeOptions(
  t: (key: string) => string,
  supportedFileTypes: Iterable<string> = [],
): FileTypeOption[] {
  const options: FileTypeOption[] = [
    { label: t('knowledgeBase.allFileTypes'), value: '' },
    { label: 'PDF', value: 'pdf' },
    { label: 'DOCX', value: 'docx' },
    { label: 'DOC', value: 'doc' },
    { label: 'WPS', value: 'wps' },
    { label: 'XLSX', value: 'xlsx' },
    { label: 'XLS', value: 'xls' },
    { label: 'ET', value: 'et' },
    { label: 'CSV', value: 'csv' },
    { label: 'PPTX', value: 'pptx' },
    { label: 'PPT', value: 'ppt' },
    { label: 'DPS', value: 'dps' },
    { label: 'EPUB', value: 'epub' },
    { label: 'MHTML', value: 'mhtml' },
    { label: 'HTML', value: 'html' },
    { label: 'HTM', value: 'htm' },
    { label: 'TXT', value: 'txt' },
    { label: 'MD', value: 'md' },
    { label: 'XMIND', value: 'xmind' },
    { label: 'JPG', value: 'jpg' },
    { label: 'JPEG', value: 'jpeg' },
    { label: 'PNG', value: 'png' },
    { label: 'URL', value: 'url' },
    { label: t('knowledgeBase.typeManual'), value: 'manual' },
    { label: 'MP3', value: 'mp3' },
    { label: 'WAV', value: 'wav' },
    { label: 'M4A', value: 'm4a' },
    { label: 'FLAC', value: 'flac' },
    { label: 'OGG', value: 'ogg' },
  ]
  const known = new Set(options.map(option => option.value))
  const extras = [...new Set(supportedFileTypes)]
    .filter(value => value && !known.has(value))
    .sort()
  return options.concat(
    extras.map(value => ({ label: value.toUpperCase(), value })),
  )
}
