// Real HTTP to the isolated Go test server; no mocked endpoint responses.
let token = ''
export function setFixtureToken(value: string) { token = value }
async function send(method: string, url: string, body?: unknown) {
  const response = await fetch(url, { method, headers: { 'Content-Type': 'application/json', ...(token ? { Authorization: `Bearer ${token}` } : {}) }, body: body === undefined ? undefined : JSON.stringify(body) })
  const result = await response.json()
  if (!response.ok) throw new Error(result.error || `HTTP ${response.status}`)
  return result
}
export const get = (url: string) => send('GET', url)
export const post = (url: string, body: unknown) => send('POST', url, body)
export const put = (url: string, body: unknown) => send('PUT', url, body)
export const patch = (url: string, body: unknown) => send('PATCH', url, body)
export const del = (url: string) => send('DELETE', url)
export const postUpload = post
