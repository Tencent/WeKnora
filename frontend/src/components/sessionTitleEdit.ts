export const SESSION_TITLE_MAX_LENGTH = 80

export function normalizeSessionTitleDraft(value: string): string {
  return value.trim().replace(/\s+/g, ' ').slice(0, SESSION_TITLE_MAX_LENGTH)
}

// Older title generators occasionally saved the JSON envelope as the title.
// Display the contained title without altering stored or editable text.
export function displayStoredSessionTitle(value: string): string {
  const candidate = value.trim()
  if (!candidate.startsWith('{')) return value
  try {
    const parsed = JSON.parse(candidate) as { title?: unknown }
    if (Object.keys(parsed).length === 1 && typeof parsed.title === 'string' && parsed.title.trim()) {
      return parsed.title.trim()
    }
  } catch {
    // A malformed envelope could also be an intentionally literal title.
  }
  return value
}
