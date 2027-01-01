import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'

class ElementFixture extends EventTarget {
  children: ElementFixture[] = []
  parentElement: ElementFixture | null = null
  style: Record<string, string> = {}
  title = ''
  isConnected = true
  rect = { left: 0, top: 0, right: 100, bottom: 100, width: 100, height: 100 }
  onclick: ((event: unknown) => void) | null = null
  onmousedown: ((event: unknown) => void) | null = null
  onwheel: ((event: unknown) => void) | null = null
  private html = ''
  private svg: ElementFixture | null = null

  set innerHTML(value: string) {
    this.html = value
    this.svg = value.includes('<svg') ? new ElementFixture() : null
  }

  get innerHTML(): string {
    return this.html
  }

  append(...nodes: ElementFixture[]): void {
    for (const node of nodes) this.appendChild(node)
  }

  appendChild(node: ElementFixture): ElementFixture {
    node.parentElement = this
    this.children.push(node)
    return node
  }

  remove(): void {
    this.isConnected = false
    if (!this.parentElement) return
    const index = this.parentElement.children.indexOf(this)
    if (index >= 0) this.parentElement.children.splice(index, 1)
    this.parentElement = null
  }

  querySelector(selector: string): ElementFixture | null {
    return selector === 'svg' ? this.svg : null
  }

  closest(): null {
    return null
  }

  setAttribute(name: string, value: string): void {
    ;(this as unknown as Record<string, unknown>)[`attr_${name}`] = value
  }

  getBoundingClientRect(): DOMRect {
    return this.rect as DOMRect
  }

  get offsetWidth(): number {
    return this.rect.width
  }

  get offsetHeight(): number {
    return this.rect.height
  }
}

class DocumentFixture {
  body = new ElementFixture()
  private listeners = new Map<string, ((event: unknown) => void)[]>()

  createElement(): ElementFixture {
    return new ElementFixture()
  }

  addEventListener(type: string, listener: (event: unknown) => void): void {
    const list = this.listeners.get(type) || []
    list.push(listener)
    this.listeners.set(type, list)
  }

  removeEventListener(type: string, listener: (event: unknown) => void): void {
    const list = this.listeners.get(type) || []
    this.listeners.set(type, list.filter(item => item !== listener))
  }
}

class WindowFixture extends EventTarget {
  innerWidth = 1440
  innerHeight = 900
  location = { pathname: '/platform/dev/markdown' }
}

const documentFixture = new DocumentFixture()
const windowFixture = new WindowFixture()
const windowListeners = new Map<string, ((event: unknown) => void)[]>()
const saved = new Map<string, PropertyDescriptor | undefined>()
let openMermaidFullscreen: typeof import('./mermaidViewer').openMermaidFullscreen

before(async () => {
  const globals: Record<string, unknown> = {
    document: documentFixture,
    window: windowFixture,
    Element: ElementFixture,
    HTMLElement: ElementFixture,
  }
  for (const [key, value] of Object.entries(globals)) {
    saved.set(key, Object.getOwnPropertyDescriptor(globalThis, key))
    Object.defineProperty(globalThis, key, { configurable: true, value })
  }
  windowFixture.addEventListener = ((type: string, listener: (event: unknown) => void) => {
    const list = windowListeners.get(type) || []
    list.push(listener)
    windowListeners.set(type, list)
  }) as typeof windowFixture.addEventListener
  windowFixture.removeEventListener = ((type: string, listener: (event: unknown) => void) => {
    const list = windowListeners.get(type) || []
    windowListeners.set(type, list.filter(item => item !== listener))
  }) as typeof windowFixture.removeEventListener

  openMermaidFullscreen = (await import('./mermaidViewer')).openMermaidFullscreen
})

after(() => {
  for (const [key, descriptor] of saved) {
    if (descriptor) Object.defineProperty(globalThis, key, descriptor)
    else Reflect.deleteProperty(globalThis, key)
  }
})

const mountViewer = () => {
  documentFixture.body = new ElementFixture()
  windowListeners.clear()
  const close = openMermaidFullscreen('<svg><text>diagram</text></svg>')
  const overlay = documentFixture.body.children[0]
  const content = overlay.children[1]
  content.rect = { left: 500, top: 200, right: 900, bottom: 700, width: 400, height: 500 }
  return { close, overlay, content }
}

const mouseMove = (event: { clientX: number; clientY: number }) => {
  for (const listener of windowListeners.get('mousemove') || []) listener(event)
}

const mouseUp = () => {
  for (const listener of windowListeners.get('mouseup') || []) listener({})
}

test('a real drag pans the diagram and does not close on release', () => {
  const { overlay, content } = mountViewer()
  overlay.onmousedown?.({
    target: overlay,
    clientX: 80,
    clientY: 80,
    preventDefault() {},
  })
  mouseMove({ clientX: 180, clientY: 180 })
  mouseUp()

  assert.match(
    content.style.transform,
    /translate\(calc\(-50% \+ 100px\), calc\(-50% \+ 100px\)\)/,
  )

  overlay.onclick?.({ target: overlay, clientX: 180, clientY: 180 })
  assert.equal(overlay.isConnected, true, 'release after drag must not close the viewer')

  overlay.onclick?.({ target: overlay, clientX: 180, clientY: 180 })
  assert.equal(overlay.isConnected, false, 'a later plain overlay click still closes the viewer')
})

test('a plain overlay click still closes the viewer', () => {
  const { overlay } = mountViewer()
  overlay.onclick?.({ target: overlay, clientX: 80, clientY: 80 })
  assert.equal(overlay.isConnected, false)
})
