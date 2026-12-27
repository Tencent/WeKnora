import { computed, onScopeDispose, ref } from 'vue'
import type { WikiPage, WikiPageIssue } from '@/api/wiki'

interface ReaderSource {
  fetchPage(slug: string): Promise<WikiPage>
  fetchIssues(slug: string): Promise<WikiPageIssue[]>
  ensureIndex(): Promise<void>
}

// A navigation owns its page and history entry. Background refreshes can
// replace the current detail, but never take precedence over a user action.
export function useWikiReaderNavigation({ fetchPage, fetchIssues, ensureIndex }: ReaderSource) {
  const selectedPage = ref<WikiPage | null>(null)
  const activeSystemView = ref<'' | 'index'>('')
  const navHistory = ref<WikiPage[]>([])
  const navFromSystemView = ref<'' | 'index'>('')
  const pageIssues = ref<WikiPageIssue[]>([])
  const showIssuesBox = ref(false)
  const pendingSlug = ref('')
  const navigating = computed(() => !!pendingSlug.value)
  let pageRequest = 0
  let issueRequest = 0

  function invalidate() {
    ++pageRequest
    ++issueRequest
    pendingSlug.value = ''
  }
  onScopeDispose(invalidate)

  async function loadPageIssues(slug: string) {
    const id = ++issueRequest
    try {
      const issues = await fetchIssues(slug)
      if (id !== issueRequest) return
      pageIssues.value = issues
    } catch (error) {
      if (id !== issueRequest) return
      console.error('Failed to load wiki issues:', error)
      pageIssues.value = []
    }
    showIssuesBox.value = false
  }

  function display(page: WikiPage | null) {
    selectedPage.value = page
    pageIssues.value = []
    showIssuesBox.value = false
    activeSystemView.value = ''
  }

  async function navigateToSlug(slug: string) {
    const id = ++pageRequest
    pendingSlug.value = slug
    try {
      const page = await fetchPage(slug)
      if (id !== pageRequest) return false

      // Commit the history only after a successful lookup. A missing or
      // superseded page should not change what the Back button restores.
      const previous = selectedPage.value
      if (previous && previous.slug !== page.slug) navHistory.value.push(previous)
      if (activeSystemView.value) navFromSystemView.value = activeSystemView.value
      display(page)
      await loadPageIssues(slug)
      return id === pageRequest
    } catch (error) {
      if (id === pageRequest) console.error(`Failed to navigate to ${slug}:`, error)
      return false
    } finally {
      if (id === pageRequest) pendingSlug.value = ''
    }
  }

  async function refreshSelectedPage() {
    const current = selectedPage.value
    if (!current || navigating.value) return false
    const id = ++pageRequest
    try {
      const page = await fetchPage(current.slug)
      if (id !== pageRequest || selectedPage.value !== current) return false
      selectedPage.value = page
      await loadPageIssues(page.slug)
      return id === pageRequest
    } catch (error) {
      if (id === pageRequest) console.error(`Failed to refresh wiki page ${current.slug}:`, error)
      return false
    }
  }

  // DELETE may finish on either side of a newer navigation. Remove the
  // deleted entry in both cases, but let a different destination finish.
  function removePage(slug: string) {
    navHistory.value = navHistory.value.filter(page => page.slug !== slug)
    if (pendingSlug.value === slug) {
      ++pageRequest
      pendingSlug.value = ''
    }
    if (selectedPage.value?.slug !== slug) return
    ++issueRequest
    display(null)
  }

  async function openIndexView() {
    invalidate()
    display(null)
    navHistory.value = []
    navFromSystemView.value = ''
    activeSystemView.value = 'index'
    await ensureIndex()
  }

  function goBack() {
    const previous = navHistory.value.pop()
    if (previous) {
      invalidate()
      display(previous)
      void loadPageIssues(previous.slug)
    } else if (navFromSystemView.value) {
      void openIndexView()
    }
  }

  return {
    selectedPage, activeSystemView, navHistory, navFromSystemView, navigating,
    pageIssues, showIssuesBox, loadPageIssues, navigateToSlug, refreshSelectedPage,
    removePage, openIndexView, goBack,
  }
}
