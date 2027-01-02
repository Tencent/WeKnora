// Imported before the router. Remove the one-time parameters before navigation,
// analytics, or error handling can observe them. Only the result code survives.
export function takeCallback(location: Location, history: History) {
  if (location.pathname !== '/auth/callback') return
  const query = location.search.slice(1)
  history.replaceState(null, '', '/auth/callback')
  return query
}

export const modelOAuthCallback = takeCallback(window.location, window.history)
