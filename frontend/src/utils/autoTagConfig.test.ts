import assert from 'node:assert/strict'
import test from 'node:test'
import { autoTagFromAPI, autoTagToAPI } from './autoTagConfig'

test('legacy auto-tag settings keep their historical confidence behavior', () => {
  const loaded = autoTagFromAPI({ enabled: true, model_id: 'tenant-model', max_tags: 2 })
  assert.equal(loaded.minConfidence, 0.75)
  assert.equal(loaded.requireConfidence, false)
  assert.equal(loaded.modelId, 'tenant-model')
  assert.equal(loaded.skipIfTagged, true)
})

test('editing and saving preserves zero, false and per-library model configuration', () => {
  const settings = {
    enabled: true, model_id: 'tenant-model', max_tags: 2, skip_if_tagged: false,
    min_confidence: 0, require_confidence: false,
  }
  assert.deepEqual(autoTagToAPI(autoTagFromAPI(settings)), settings)
  assert.equal(autoTagToAPI(autoTagFromAPI({ ...settings, require_confidence: true })).require_confidence, true)
})
