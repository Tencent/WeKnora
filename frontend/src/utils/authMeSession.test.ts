import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import axios, { AxiosError, type AxiosResponse } from 'axios'
import { fixture } from '../test-utils/vueFixture'
import { AuthSessionChangedError } from './authRefresh'

for (const status of [200, 401]) {
  test(`a late /auth/me ${status} from the previous login cannot restore it or retry as the new user`, async t => {
    const data = new Map([['weknora_token', 'alice-token']])
    const f = fixture(t, {
      getItem: key => data.get(key) ?? null,
      setItem: (key, value) => { data.set(key, value) },
      removeItem: key => { data.delete(key) },
    })
    let finish!: () => void
    let started!: () => void
    const requestSent = new Promise<void>(resolve => { started = resolve })
    const release = new Promise<void>(resolve => { finish = resolve })
    const client = axios.create({ adapter: async config => {
      assert.equal(config.headers.get('Authorization'), 'Bearer alice-token')
      started()
      await release
      const response: AxiosResponse = { config, status, statusText: '', headers: {}, data: { success: true } }
      if (status === 401) throw new AxiosError('expired', undefined, config, undefined, response)
      return response
    } })
    const refresh = t.mock.fn()
    const { get } = f.evaluate(readFileSync(new URL('./request.ts', import.meta.url), 'utf8'), {
      axios: { create: () => client },
      './index': { generateRandomString: () => 'request-id' },
      '@/i18n': { global: { locale: { value: 'en-US' } } },
      './api-base': { getApiBaseUrl: () => '' },
      './uploadLimit': {}, './requestTimeouts': {},
      './authRefresh': { AuthSessionChangedError, refreshAccessTokenShared: refresh },
    })
    const profile = get('/api/v1/auth/me')
    await requestSent
    data.set('weknora_token', 'bob-token')
    finish()
    await assert.rejects(profile, AuthSessionChangedError)
    assert.equal(refresh.mock.callCount(), 0)
  })
}
