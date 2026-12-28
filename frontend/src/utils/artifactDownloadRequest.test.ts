import assert from 'node:assert/strict'
import test from 'node:test'
import { planArtifactDownload } from './artifactDownloadRequest.ts'

test('artifact downloads use the authenticated session endpoint by default', () => {
  assert.deepEqual(
    planArtifactDownload({ sessionId: 'sess-1', messageId: 'msg-1' }, 2),
    { mode: 'admin', sessionId: 'sess-1', messageId: 'msg-1', index: 2 },
  )
})

test('embed artifact downloads carry channel credentials and the signed session handle', () => {
  assert.deepEqual(
    planArtifactDownload({
      sessionId: 'sess-1',
      messageId: 'msg-1',
      embed: {
        channelId: 'ch-1',
        token: 'ems_tok',
        sessionSig: 'sig-1',
        visitorId: 'visitor-1',
      },
    }, 0),
    {
      mode: 'embed',
      channelId: 'ch-1',
      token: 'ems_tok',
      sessionId: 'sess-1',
      messageId: 'msg-1',
      index: 0,
      sessionSig: 'sig-1',
      visitorId: 'visitor-1',
    },
  )
})

test('embed access never falls back to the Bearer endpoint when credentials are incomplete', () => {
  assert.throws(
    () => planArtifactDownload({
      sessionId: 'sess-1',
      messageId: 'msg-1',
      embed: { channelId: 'ch-1', token: '  ' },
    }, 0),
    /Missing embed artifact credentials/,
  )
})

test('artifact download planning rejects incomplete targets', () => {
  assert.throws(
    () => planArtifactDownload({ sessionId: '', messageId: 'msg-1' }, 0),
    /Missing artifact session or message/,
  )
  assert.throws(
    () => planArtifactDownload({ sessionId: 'sess-1', messageId: 'msg-1' }, -1),
    /Invalid artifact index/,
  )
})
