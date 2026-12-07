// Real HTTP to the isolated Go test server; no mocked endpoint responses.
let token = ''
let tenantId = ''

export function setFixtureSession(nextToken: string, nextTenantId?: number | null) {
  token = nextToken
  if (nextTenantId !== undefined) {
    tenantId = nextTenantId ? String(nextTenantId) : ''
  }
}

async function send(method: string, url: string, body?: unknown) {
  const response = await fetch(url, {
    method,
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(tenantId ? { 'X-Tenant-ID': tenantId } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const result = await response.json()
  if (!response.ok) {
    throw new Error(result?.error?.message || result?.message || result?.error || `HTTP ${response.status}`)
  }
  return result
}

export const get = (url: string) => send('GET', url)
export const post = (url: string, body?: unknown) => send('POST', url, body)
export const put = (url: string, body?: unknown) => send('PUT', url, body)
export const patch = (url: string, body?: unknown) => send('PATCH', url, body)
export const del = (url: string) => send('DELETE', url)
export const postUpload = post
