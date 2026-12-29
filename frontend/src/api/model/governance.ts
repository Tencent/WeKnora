import { get, put } from '@/utils/request'

export interface Budget {
  scope: string
  target: string
  period: 'day' | 'month'
  metric: 'tokens' | 'calls' | 'USD' | 'CNY'
  limit: number
  warn_percent: number
  block: boolean
}

export interface Price {
  currency: 'USD' | 'CNY'
  input: number
  output: number
  cache_read: number
  cache_write: number
  per_call: number
}

export interface Policy {
  tenant_id: number
  revision: number
  budgets: Budget[]
  prices: Record<string, Price>
  routes: { primary: string; backups: string[]; threshold: number; cooldown: number; timeout: number }[]
}

export interface Totals {
  key: string
  currency: string
  calls: number
  failed: number
  blocked: number
  pending: number
  fallbacks: number
  estimated: number
  unknown: number
  input_tokens: number
  output_tokens: number
  total_tokens: number
  cache_read: number
  cache_write: number
  audio_ms: number
  cost_micros: number
}

interface Attempt {
  id: string
  call_id: string
  started_ms: number
  duration_ms: number
  model_id: string
  primary_id: string
  model_name: string
  kind: string
  attempt: number
  trigger_reason: string
  status: string
  reason: string
  source: string
  purpose: string
  quality: string
  total_tokens: number
  cost_micros: number
  currency: string
  reserved_tokens: number
  reserved_micros: number
}

export interface UsageReport {
  tenant_id: number
  daily: Totals[] | null
  groups: Totals[] | null
  recent: Attempt[] | null
  balances: (Budget & { used: number; alert: boolean })[] | null
  circuits: { model_id: string; until_ms: number }[] | null
}

const root = '/api/v1/model-governance'
type Response<T> = { success: true; data: T }

export async function readPolicy() {
  const { data } = await get<Response<Policy>>(root + '/policy')
  return data
}

export async function updatePolicy(policy: Policy) {
  const { data } = await put<Response<Policy>>(root + '/policy', policy)
  return data
}

export async function usageReport(platform: boolean, days: number, group: string, model: string) {
  const from = new Date(Date.now() - (days - 1) * 86400000).toISOString().slice(0, 10)
  const params = platform ? { from } : { from, group, model }
  const url = platform ? '/api/v1/system/admin/model-usage' : root + '/usage'
  return (await get<Response<UsageReport>>(url, { params })).data
}
