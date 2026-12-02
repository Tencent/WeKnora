import assert from 'node:assert/strict';
import test from 'node:test';
import { fixture, flush } from '../test-utils/vueFixture';

function setup(t: Parameters<typeof fixture>[0], create: (...args: any[]) => Promise<any>, documentEnabled = true) {
  const messages: { type: string; message: string }[] = [];
  const events: any[] = [];
  const f = fixture(t);
  const mounted = f.component(new URL('./CreateDocumentChunk.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: Object.fromEntries(['success', 'warning', 'error'].map(type => [type, (message: string) => messages.push({ type, message })])) },
    '@/api/knowledge-base/index': { createDocumentChunk: create },
  }, { knowledgeId: 'doc-1', documentEnabled, onCreated: (chunk: any) => events.push(chunk) });
  return { ...mounted, messages, events };
}

test('append sends trimmed text, closes after saving and emits the persisted chunk', async t => {
  const requests: any[] = [];
  const { vm, messages, events } = setup(t, async (...args) => {
    requests.push(args);
    return { data: { id: 'new-chunk', index_status: 'ready' } };
  });
  vm.open();
  assert.equal(vm.visible, true);
  assert.equal(vm.canSave, false);
  vm.content = '  supplementary note  ';
  assert.equal(vm.canSave, true);
  await vm.save();
  assert.deepEqual(JSON.parse(JSON.stringify(requests)), [['doc-1', { content: 'supplementary note', is_enabled: true }]]);
  assert.equal(vm.visible, false);
  assert.equal(messages[0].type, 'success');
  assert.equal(events[0].id, 'new-chunk');
});

test('a disabled document never sends an enabled chunk, even if draft state changes', async t => {
  let payload: any;
  const { vm } = setup(t, async (_id, data) => { payload = data; return { data: { id: 'new' } }; }, false);
  vm.open();
  assert.equal(vm.enabled, false);
  vm.enabled = true;
  vm.content = 'note';
  await vm.save();
  assert.equal(payload.is_enabled, false);
});

test('validation counts UTF-8 bytes and prevents blank, oversized or duplicate submits', async t => {
  let calls = 0;
  let resolve: (value: unknown) => void = () => {};
  const { vm } = setup(t, async () => { calls++; return new Promise(r => { resolve = r; }); });
  vm.open();
  vm.content = '   ';
  await vm.save();
  vm.content = '中'.repeat(66667);
  assert.equal(vm.contentBytes, 200001);
  await vm.save();
  assert.equal(calls, 0);
  vm.content = 'note';
  const pending = vm.save();
  await vm.save();
  assert.equal(calls, 1);
  resolve({ data: { id: 'new' } });
  await pending;
});

test('failed index is a saved chunk with a warning', async t => {
  const { vm, messages } = setup(t, async () => ({ data: { id: 'new', index_status: 'failed' } }));
  vm.open();
  vm.content = 'note';
  await vm.save();
  assert.deepEqual(messages, [{ type: 'warning', message: 'knowledgeBase.chunkSavedIndexFailed' }]);
  assert.equal(vm.visible, false);
});

test('API rejection preserves the draft', async t => {
  const rejected = setup(t, async () => { throw new Error('document changed'); });
  rejected.vm.open();
  rejected.vm.content = 'keep my draft';
  await rejected.vm.save();
  assert.equal(rejected.vm.visible, true);
  assert.equal(rejected.vm.content, 'keep my draft');
  assert.equal(rejected.messages[0].message, 'document changed');
});

test('an unmounted dialog ignores late responses', async t => {
  let resolve: (value: unknown) => void = () => {};
  const { vm, close, messages } = setup(t, async () => new Promise(r => { resolve = r; }));
  vm.open();
  vm.content = 'note';
  const pending = vm.save();
  close();
  resolve({ data: { id: 'new' } });
  await pending;
  await flush();
  assert.deepEqual(messages, []);
});
