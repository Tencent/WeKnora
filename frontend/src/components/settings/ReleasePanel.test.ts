import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import ts from 'typescript'

const filename = fileURLToPath(new URL('./ReleasePanel.vue', import.meta.url))
const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
const panelScript = compileScript(descriptor, { id: 'release-panel-test' }).content

function evaluate(source: string, dependencies: Record<string, unknown>) {
  const exports: any = {}
  runInNewContext(ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText, {
    exports, console,
    require(name: string) {
      if (name in dependencies) return dependencies[name]
      throw new Error(`Unexpected dependency: ${name}`)
    },
  })
  return exports
}

const flush = async () => { await new Promise(r => setImmediate(r)); await vue.nextTick() }

function fixture(api: Record<string, (...args: any[]) => Promise<any>> = {}) {
  const dialogs: any[] = []
  const triggers: string[] = []
  const messages: string[] = []
  const comp = evaluate(panelScript, {
    vue,
    'vue-i18n': { useI18n: () => ({ locale: vue.ref('zh-CN') }) },
    'tdesign-vue-next': {
      MessagePlugin: {
        success: (m: string) => messages.push(`ok:${m}`),
        error: (m: string) => messages.push(`err:${m}`),
      },
      DialogPlugin: { confirm: (options: any) => { dialogs.push(options); return { destroy() {} } } },
    },
    '@/api/system': {
      getReleaseStatus: api.getReleaseStatus || (async () => ({
        env: 'production', busy: false, stage: '',
        current: { sha7: 'aaaaaaa', app_digest: '', ui_digest: '' },
        previous: null, containers: [], repo_dir: '', at: '',
      })),
      getReleaseCandidates: api.getReleaseCandidates || (async () => ({
        success: true,
        data: { candidates: [{ sha7: 'bbbbbbb', sha: 'bbbbbbb0', title: 'new', at: '', url: '' }] },
      })),
      triggerRelease: api.triggerRelease || (async (sha: string) => { triggers.push(sha); return { started: true } }),
      rollbackRelease: api.rollbackRelease || (async () => ({ started: true })),
    },
  }).default
  const exposed: any = {}
  const instance = comp.setup({ visible: true, deployEnv: 'production' }, { expose: (o: any) => Object.assign(exposed, o), emit: () => {} })
  return { instance: { ...exposed, ...instance }, dialogs, triggers, messages }
}

test('publish opens a confirmation dialog instead of triggering immediately', async () => {
  const { instance, dialogs, triggers } = fixture()
  await instance.refresh()
  await flush()
  assert.equal(triggers.length, 0, 'refresh must not deploy anything')
  instance.onPublish()
  assert.equal(triggers.length, 0, 'clicking publish must NOT deploy before confirmation')
  assert.equal(dialogs.length, 1, 'publish must open a confirmation dialog')
  assert.ok(String(dialogs[0].body).includes('bbbbbbb'), 'dialog must name the target sha')
})

test('confirming the dialog deploys exactly the selected sha', async () => {
  const { instance, dialogs, triggers } = fixture()
  await instance.refresh()
  await flush()
  instance.onPublish()
  await dialogs[0].onConfirm()
  assert.deepEqual(triggers, ['bbbbbbb'])
})

test('cancel / close never deploys', async () => {
  const { instance, dialogs, triggers } = fixture()
  await instance.refresh()
  await flush()
  instance.onPublish()
  dialogs[0].onClose()
  await flush()
  assert.equal(triggers.length, 0)
})

test('stale confirmation does not deploy when state turned busy meanwhile', async () => {
  let busy = false
  const { instance, dialogs, triggers } = fixture({
    getReleaseStatus: async () => ({
      env: 'production', busy, stage: busy ? 'pull' : '',
      current: { sha7: 'aaaaaaa', app_digest: '', ui_digest: '' },
      previous: null, containers: [], repo_dir: '', at: '',
    }),
  })
  await instance.refresh()
  await flush()
  instance.onPublish()
  busy = true
  await instance.refresh() // poll discovers a deploy already running
  await flush()
  await dialogs[0].onConfirm()
  assert.equal(triggers.length, 0, 'must re-check canPublish at confirm time')
})
