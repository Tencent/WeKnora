import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import { routeLocationKey } from 'vue-router'
import { fixture, flush } from '../test-utils/vueFixture.ts'
import * as readAloud from '../utils/readAloud.ts'
import { speechSynthesisFixture } from '../test-utils/speechSynthesisFixture.ts'

const { descriptor } = parse(readFileSync(new URL('./ReadAloudControls.vue', import.meta.url), 'utf8'))
const script = compileScript(descriptor, { id: 'read-aloud-test' }).content
  .replace('__expose();', '').replace('return __returned__', '__expose(__returned__); return __returned__')

for (const withRouter of [true, false]) {
test(`content changes and unmount stop playback ${withRouter ? 'with navigation' : 'without a router provider'}`, async t => {
  const f = fixture(t)
  const speech = speechSynthesisFixture()
  const player = readAloud.createReadAloudPlayer(speech.engine, speech.utterance)
  const route = vue.reactive({ fullPath: '/chat/first' })
  const props = vue.reactive({ content: '**First answer**' })
  const component = f.evaluate(script, {
    vue,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: vue.ref('en-US') }) },
    'vue-router': { routeLocationKey },
    '@/utils/readAloud': { ...readAloud, browserReadAloudPlayer: () => player },
    './ChatActionIcon.vue': { default: {} },
  }).default
  component.render = () => null
  const instance = vue.ref<any>()
  const { close } = f.mount(vue.defineComponent({ setup() {
    if (withRouter) vue.provide(routeLocationKey, route as any)
    return () => vue.h(component, { content: props.content, ref: instance })
  } }))
  instance.value.togglePlayback(); assert.equal(speech.spoken[0]!.text, 'First answer')
  props.content = 'Edited answer'; await flush(); assert.equal(player.state.status, 'idle')
  instance.value.togglePlayback()
  if (withRouter) { route.fullPath = '/chat/second'; await flush() }
  else { assert.equal(player.state.status, 'speaking'); player.stop() }
  assert.equal(player.state.status, 'idle')
  instance.value.togglePlayback(); close(); assert.equal(player.state.status, 'idle')
})
}
