import assert from 'node:assert/strict'
import test from 'node:test'
import { createReadAloudPlayer, readAloudText, readAloudChunks, browserReadAloudPlayer } from './readAloud.ts'
import { speechSynthesisFixture } from '../test-utils/speechSynthesisFixture.ts'

test('answer prose keeps headings/list/link labels/inline code without Markdown URLs or fenced code', () => {
  const text = readAloudText('# Heading\n\nRead **this** [guide](https://example.com/path).\n\n- First\n- Second\n\n`go test`\n\n```go\nfmt.Println("code block")\n```')
  assert.ok(text.includes('Heading') && text.includes('Read this guide.') && text.includes('go test'))
  assert.ok(text.includes('First') && text.includes('Second'))
  assert.doesNotMatch(text, /https:|fmt\.Println|\*\*|```/)
})

test('tables, visible HTML and encoded characters produce readable text', () => {
  const text = readAloudText('| Name | Value |\n| --- | --- |\n| Test | 42 |\n\n<p>Visible &amp; readable &#x1F600;</p>')
  assert.ok(text.includes('Name, Value') && text.includes('Test, 42'))
  assert.ok(text.includes('Visible & readable 😀'))
  assert.doesNotMatch(text, /<p>/)
})

test('final-answer wrappers follow the existing answer normalization', () => {
  assert.equal(readAloudText('<answer>A short **answer**.</answer>'), 'A short answer.')
  assert.equal(readAloudText('```answer\nThe reply.\n```'), 'The reply.')
})

test('long text is retained in bounded chunks without broken surrogate pairs', () => {
  const text = 'a'.repeat(1199) + '😀' + '长文本。'.repeat(1800)
  const chunks = readAloudChunks(text)
  assert.ok(chunks.length > 2)
  assert.equal(chunks.join(''), text)
  for (const chunk of chunks) {
    assert.ok(chunk.length > 0 && chunk.length <= 1200)
    assert.doesNotMatch(chunk, /[\uD800-\uDBFF]$/)
    assert.doesNotMatch(chunk, /^[\uDC00-\uDFFF]/)
  }
})

test('pause/resume/stop apply only to the reply that owns playback', () => {
  const f = speechSynthesisFixture(); const player = createReadAloudPlayer(f.engine, f.utterance)
  const owner = Symbol(), other = Symbol()
  player.play(owner, 'A reply.', 'en-US', 1.5, 0.4)
  assert.equal(player.state.status, 'speaking')
  assert.equal(f.spoken[0]!.rate, 1.5); assert.equal(f.spoken[0]!.volume, 0.4)
  assert.equal(f.spoken[0]!.voice, f.voice)
  player.pause(other); assert.equal(player.state.status, 'speaking')
  player.pause(owner); assert.equal(player.state.status, 'paused')
  player.resume(owner); assert.equal(player.state.status, 'speaking')
  player.stop(other); assert.equal(player.state.owner, owner)
  player.stop(owner); assert.equal(player.state.status, 'idle')
  assert.deepEqual(f.calls, ['cancel', 'pause', 'resume', 'cancel'])
})

test('a new reply replaces the old queue and stale end/error callbacks cannot affect it', () => {
  const f = speechSynthesisFixture(); const player = createReadAloudPlayer(f.engine, f.utterance)
  const first = Symbol(), second = Symbol()
  player.play(first, 'First reply.', 'en-US')
  player.play(second, 'Second reply.', 'en-US')
  f.end(0); f.error(0)
  assert.equal(player.state.owner, second); assert.equal(player.state.status, 'speaking')
  assert.equal(player.state.error, false)
  f.end(1); assert.equal(player.state.status, 'idle'); assert.equal(player.state.owner, null)
})

test('long playback ends only after the last queued chunk', () => {
  const f = speechSynthesisFixture(); const player = createReadAloudPlayer(f.engine, f.utterance)
  const text = 'x'.repeat(3000)
  player.play(Symbol(), text, 'en-US')
  assert.equal(f.spoken.map(item => item.text).join(''), text)
  f.end(0); assert.equal(player.state.status, 'speaking')
  f.end(1); assert.equal(player.state.status, 'speaking')
  f.end(2); assert.equal(player.state.status, 'idle')
})

test('starting another reply or restarting after stop clears a retained native paused flag', () => {
  const f = speechSynthesisFixture(); const player = createReadAloudPlayer(f.engine, f.utterance)
  const first = Symbol(), second = Symbol()
  player.play(first, 'First reply.', 'en-US'); player.pause(first)
  assert.equal(f.engine.paused, true)
  player.play(second, 'Second reply.', 'en-US')
  assert.equal(f.engine.paused, false); assert.equal(player.state.owner, second)
  player.pause(second); player.stop(second)
  assert.equal(f.engine.paused, true, 'fixture mimics browsers whose cancel does not resume')
  player.play(first, 'Restart.', 'en-US')
  assert.equal(f.engine.paused, false); assert.equal(player.state.status, 'speaking')
})

test('stop invalidates pending callbacks and synthesis errors leave a retryable idle state', () => {
  const f = speechSynthesisFixture(); const player = createReadAloudPlayer(f.engine, f.utterance)
  const owner = Symbol()
  player.play(owner, 'A reply.', 'en-US'); player.stop(owner); f.error(0)
  assert.equal(player.state.error, false)
  player.play(owner, 'Retry.', 'en-US'); f.error(1)
  assert.equal(player.state.status, 'idle'); assert.equal(player.state.error, true)
  player.play(owner, 'Retry again.', 'en-US'); assert.equal(player.state.error, false)
})

test('controls clamp speed/volume and an empty reply does not interrupt another reply', () => {
  const f = speechSynthesisFixture(); const player = createReadAloudPlayer(f.engine, f.utterance)
  const owner = Symbol()
  player.play(owner, 'A reply.', 'en-US', 99, -1)
  assert.equal(f.spoken[0]!.rate, 2); assert.equal(f.spoken[0]!.volume, 0)
  player.play(Symbol(), '  ', 'en-US')
  assert.equal(player.state.owner, owner); assert.equal(f.spoken.length, 1)
})

test('unsupported non-browser runtimes do not construct a speech player', () => {
  assert.equal(browserReadAloudPlayer(), undefined)
})
