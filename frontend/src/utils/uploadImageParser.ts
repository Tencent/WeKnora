interface ParserRule {
  file_types: string[]
  engine: string
}

// Match ChunkingConfig.ResolveParserEngineRule: first rule wins, file types
// are trimmed/lowercased with one leading dot removed; engine names are exact.
function normalizeFileType(value: string): string {
  return value.trim().toLowerCase().replace(/^\./, '')
}

export function selectedImagesUseStandaloneOCR(imageTypes: string[], rules?: ParserRule[]): boolean {
  return imageTypes.length > 0 && imageTypes.every(value => {
    const type = normalizeFileType(value)
    if (!['png', 'jpg', 'jpeg'].includes(type)) return false
    const rule = rules?.find(candidate => candidate.file_types.some(fileType => normalizeFileType(fileType) === type))
    return rule?.engine === 'unlimited_ocr'
  })
}
