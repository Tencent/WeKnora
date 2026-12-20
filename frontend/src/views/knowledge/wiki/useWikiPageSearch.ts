import { onScopeDispose, ref } from 'vue'
import type { WikiPage } from '@/api/wiki'

type PageSearchResponse = { data?: { pages?: WikiPage[] }; pages?: WikiPage[] }

// Both the sidebar and graph select can submit immediately or debounce.
// Invalidate the previous lookup as soon as the input changes, including clear.
export function useWikiPageSearch(
  lookup: (query: string) => Promise<PageSearchResponse>,
  delay: number,
) {
  const results = ref<WikiPage[] | null>(null)
  const loading = ref(false)
  let timer: ReturnType<typeof setTimeout> | undefined
  let request = 0

  function reset() {
    ++request
    clearTimeout(timer)
    results.value = null
    loading.value = false
  }

  function search(input: string, immediate = false) {
    const query = input.trim()
    if (!query) return reset()
    clearTimeout(timer)
    const id = ++request
    loading.value = true
    async function run() {
      try {
        const response = await lookup(query)
        if (id === request) results.value = response.data?.pages ?? response.pages ?? []
      } catch (error) {
        if (id !== request) return
        console.error('Wiki search failed:', error)
        results.value = null
      } finally {
        if (id === request) loading.value = false
      }
    }
    if (immediate) void run()
    else timer = setTimeout(run, delay)
  }

  onScopeDispose(reset)
  return { results, loading, search, reset }
}
