import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { createRenderer, h, nextTick, ref } from 'vue'
import type { InvitationCandidate } from '../../api/tenant/invitations'

const require = createRequire(import.meta.url)
const filename = fileURLToPath(new URL('./TenantMemberPicker.vue', import.meta.url))
const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
const script = compileScript(descriptor, { id: 'tenant-member-picker-test' })
  .content.replace('__expose({\n  reload: load\n});', '')
  .replace('__expose({ reload: load });', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

const settle = async () => {
  await nextTick()
  await nextTick()
  await Promise.resolve()
  await nextTick()
}

type Loader = (tenantId: number, params: { q?: string; page?: number; page_size?: number }) => Promise<any>

function mountPicker(loader: Loader, initialSelection: InvitationCandidate[] = [], debounceMs = 15) {
  const exports: any = {}
  const selected = ref<InvitationCandidate[]>(initialSelection)
  const calls: Array<{ tenantId: number; q?: string; page?: number; page_size?: number }> = []

  runInNewContext(compiled, {
    exports,
    console,
    setTimeout,
    clearTimeout,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (k: string) => k }) }
      if (name === '@/api/tenant/invitations') {
        return {
          listInvitationCandidates: async (tenantId: number, params: any) => {
            calls.push({ tenantId, ...params })
            return loader(tenantId, params)
          },
        }
      }
      throw new Error(`unexpected import: ${name}`)
    },
  })
  exports.default.render = () => null
  const renderer = createRenderer<any, any>({
    createElement: () => ({}),
    createText: () => ({}),
    createComment: () => ({}),
    insert() {},
    remove() {},
    setElementText() {},
    setText() {},
    patchProp() {},
    parentNode: () => null,
    nextSibling: () => null,
  })
  let vm: any
  const app = renderer.createApp({
    setup: () => () =>
      h(exports.default, {
        tenantId: 7,
        modelValue: selected.value,
        pageSize: 2,
        debounceMs,
        'onUpdate:modelValue': (next: InvitationCandidate[]) => {
          selected.value = next
        },
        ref: (v: any) => {
          vm = v
        },
      }),
  })
  app.mount({})
  return { vm, selected, calls, close: () => app.unmount() }
}

const page1: InvitationCandidate[] = [
  { user_id: 'u-1', name: '张伟', username: 'zhangwei', employee_no: '1001', email: 'zw@corp.test', status: 'available' },
  { user_id: 'u-2', name: '李敏', username: 'limin', email: 'lm@corp.test', status: 'pending' },
]
const page2: InvitationCandidate[] = [
  { user_id: 'u-3', name: '王芳', username: 'wangfang', employee_no: '1003', email: 'wf@corp.test', status: 'available' },
]

test('opens with empty keyword list, keeps selections across pages and search, and blocks pending rows', async () => {
  const f = mountPicker(async (_tid, params) => {
    if (params.q) {
      return { success: true, data: { candidates: page2, total: 1, page: 1, page_size: 2 } }
    }
    const items = params.page === 2 ? page2 : page1
    return { success: true, data: { candidates: items, total: 3, page: params.page ?? 1, page_size: 2 } }
  })

  try {
    await settle()
    // 1. Default load runs immediately with empty keyword (no typing required).
    assert.equal(f.calls.length, 1)
    assert.equal(f.calls[0].q, '')
    assert.equal(f.calls[0].page, 1)
    assert.equal(f.vm.candidates.length, 2)

    // 2. Pending row cannot be selected; available row selects cleanly.
    f.vm.toggle(page1[1])
    assert.equal(f.selected.value.length, 0)
    f.vm.toggle(page1[0])
    assert.deepEqual(Array.from(f.selected.value, (x) => x.user_id), ['u-1'])

    // 3. Cross-page selection preserves u-1 while adding u-3 on page 2.
    f.vm.onPageChange(2)
    await settle()
    assert.equal(f.calls[1].page, 2)
    f.vm.toggle(page2[0])
    assert.deepEqual(Array.from(f.selected.value, (x) => x.user_id), ['u-1', 'u-3'])

    // 4. Searching resets page to 1 without losing already selected items, and remove/clearAll work.
    f.vm.keyword = '王芳'
    await new Promise((r) => setTimeout(r, 40))
    await settle()
    assert.equal(f.calls[2].q, '王芳')
    assert.equal(f.calls[2].page, 1)
    assert.deepEqual(Array.from(f.selected.value, (x) => x.user_id), ['u-1', 'u-3'])

    f.vm.remove('u-1')
    assert.deepEqual(Array.from(f.selected.value, (x) => x.user_id), ['u-3'])
    f.vm.clearAll()
    assert.equal(f.selected.value.length, 0)
  } finally {
    f.close()
  }
})

test('ignores stale out-of-order search responses', async () => {
  let resolveSlow!: (v: any) => void
  let callIndex = 0
  const f = mountPicker(async () => {
    callIndex++
    if (callIndex === 1) {
      return new Promise((res) => {
        resolveSlow = res
      })
    }
    return { success: true, data: { candidates: page2, total: 1, page: 1, page_size: 2 } }
  })

  try {
    f.vm.keyword = '王芳'
    await new Promise((r) => setTimeout(r, 40))
    await settle()
    assert.deepEqual(Array.from(f.vm.candidates as InvitationCandidate[], (x) => x.user_id), ['u-3'])

    // Initial slow empty-keyword response arrives late and must NOT overwrite search results.
    resolveSlow({ success: true, data: { candidates: page1, total: 2, page: 1, page_size: 2 } })
    await settle()
    assert.deepEqual(Array.from(f.vm.candidates as InvitationCandidate[], (x) => x.user_id), ['u-3'])
  } finally {
    f.close()
  }
})
