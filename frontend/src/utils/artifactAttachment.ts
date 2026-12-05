import type { ArtifactLibraryItem } from '../api/artifacts'

export function createArtifactAttachmentLoader(options: {
  scope: () => string
  count: () => number
  maxFiles: number
  maxBytes: number
  download: (item: ArtifactLibraryItem) => Promise<Blob>
  attach: (file: File) => Promise<void>
  loading: (value: boolean) => void
}) {
  let generation = 0
  let busy = false
  return {
    cancel() {
      generation++
      busy = false
      options.loading(false)
    },
    async add(item: ArtifactLibraryItem): Promise<boolean> {
      if (busy) return false
      if (options.count() >= options.maxFiles) throw new Error('too_many')
      if (item.file_size > options.maxBytes) throw new Error('too_large')
      const scope = options.scope()
      const request = ++generation
      busy = true
      options.loading(true)
      try {
        // The existing download endpoint authorizes ownership of this session.
        const blob = await options.download(item)
        if (request !== generation || scope !== options.scope()) return false
        if (options.count() >= options.maxFiles) throw new Error('too_many')
        if (blob.size > options.maxBytes) throw new Error('too_large')
        const count = options.count()
        await options.attach(new File([blob], item.file_name, {
          type: blob.type || 'application/octet-stream',
        }))
        return options.count() > count
      } catch (error) {
        if (request === generation && scope === options.scope()) throw error
        return false
      } finally {
        if (request === generation) {
          busy = false
          options.loading(false)
        }
      }
    },
  }
}
