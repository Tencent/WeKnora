/**
 * Mermaid 图表全屏查看器
 * 支持：点击放大、滚轮缩放、鼠标拖拽、高清导出
 */
import i18n from '../i18n';

/**
 * 下载 SVG 为 PNG 图片（使用实际渲染尺寸）
 */
async function downloadDiagram(diagram: SVGElement | HTMLImageElement): Promise<void> {
  let image: HTMLImageElement
  if (diagram instanceof HTMLImageElement) {
    // For standalone files the serialized SVG already has its intrinsic width and height.
    image = diagram
  } else {
    const { width, height } = diagram.getBoundingClientRect()
    const clone = diagram.cloneNode(true) as SVGElement
    clone.setAttribute('width', String(Math.round(width)))
    clone.setAttribute('height', String(Math.round(height)))
    image = new Image()
    image.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(new XMLSerializer().serializeToString(clone))
  }
  await image.decode()
  const { naturalWidth: width, naturalHeight: height } = image
  if (!width || !height || (diagram instanceof HTMLImageElement && width * height > 16_000_000)) {
    throw new Error('Invalid PNG size')
  }
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas unavailable')
  ctx.fillStyle = '#fff'
  ctx.fillRect(0, 0, width, height)
  ctx.drawImage(image, 0, 0, width, height)
  const blob = await new Promise<Blob>((resolve, reject) =>
    canvas.toBlob(value => value ? resolve(value) : reject(new Error('PNG encoding failed')), 'image/png'))
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = 'mermaid-diagram.png'
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

const showBtnFeedback = (btn: HTMLElement, success: boolean, text?: string): void => {
  const origColor = btn.style.color
  const origTitle = btn.title
  btn.style.color = success ? '#374151' : '#ef4444'
  btn.title = text || (success ? i18n.global.t('common.success') : i18n.global.t('common.failed'))
  setTimeout(() => {
    btn.style.color = origColor
    btn.title = origTitle
  }, 1500)
}

/**
 * 打开 Mermaid 全屏查看器
 */
export const openMermaidFullscreen = (
  diagram: string | HTMLImageElement,
): (() => void) => {
  let scale = 1
  let translateX = 0
  let translateY = 0
  let isDragging = false
  let dragStartX = 0
  let dragStartY = 0
  let dragStartTX = 0
  let dragStartTY = 0
  let dragDistance = 0
  let suppressNextClick = false
  const STEP = 0.2
  const DRAG_CLICK_THRESHOLD = 4

  // 创建遮罩层
  const overlay = document.createElement('div')
  overlay.style.cssText = 'position:fixed;inset:0;z-index:9999;background:rgba(0,0,0,0.65);overflow:hidden;cursor:grab;'

  // 创建工具栏
  const toolbar = document.createElement('div')
  toolbar.style.cssText = 'position:fixed;top:20px;right:20px;display:flex;gap:6px;z-index:10001;'

  const createBtn = (title: string, icon: string): HTMLButtonElement => {
    const btn = document.createElement('button')
    btn.title = title
    btn.style.cssText = 'display:flex;align-items:center;justify-content:center;width:36px;height:36px;border:1px solid #e5e7eb;border-radius:6px;background:rgba(255,255,255,0.95);color:#6b7280;cursor:pointer;padding:0;box-shadow:0 2px 8px rgba(0,0,0,0.15);'
    btn.innerHTML = icon
    btn.onmouseenter = () => { btn.style.background = '#f3f4f6'; btn.style.color = '#374151' }
    btn.onmouseleave = () => { btn.style.background = 'rgba(255,255,255,0.95)'; btn.style.color = '#6b7280' }
    return btn
  }

  const t = (key: string) => i18n.global.t(key);
  const zoomInBtn = createBtn(t('mermaid.zoomIn'), '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/><line x1="11" y1="8" x2="11" y2="14"/><line x1="8" y1="11" x2="14" y2="11"/></svg>')
  const zoomOutBtn = createBtn(t('mermaid.zoomOut'), '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/><line x1="8" y1="11" x2="14" y2="11"/></svg>')
  const resetBtn = createBtn(t('mermaid.reset'), '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/></svg>')
  const downloadBtn = createBtn(t('mermaid.download'), '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"></path><polyline points="7 10 12 15 17 10"></polyline><line x1="12" y1="15" x2="12" y2="3"></line></svg>')
  const closeBtn = createBtn(t('mermaid.close'), '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>')
  toolbar.append(zoomInBtn, zoomOutBtn, resetBtn, downloadBtn, closeBtn)

  // 创建内容区域
  const content = document.createElement('div')
  content.style.cssText = 'position:absolute;left:50%;top:50%;background:#fff;border-radius:12px;padding:32px;box-shadow:0 8px 32px rgba(0,0,0,0.2);transform-origin:0 0;'
  if (typeof diagram === 'string') content.innerHTML = diagram
  else content.append(diagram.cloneNode())
  const svgEl = content.querySelector('svg')
  if (svgEl) {
    svgEl.style.display = 'block'
    svgEl.setAttribute('draggable', 'false')
  }

  overlay.appendChild(toolbar)
  overlay.appendChild(content)
  document.body.appendChild(overlay)

  // 自动适配大小
  const margin = 60
  const viewW = window.innerWidth - margin * 2
  const viewH = window.innerHeight - margin * 2
  if (content.offsetWidth > 0 && content.offsetHeight > 0) {
    const fitScale = Math.min(viewW / content.offsetWidth, viewH / content.offsetHeight)
    scale = Math.max(0.5, Math.min(fitScale, 10))
  }

  // 应用变换
  const applyTransform = () => {
    content.style.transform = `translate(calc(-50% + ${translateX}px), calc(-50% + ${translateY}px)) scale(${scale})`
  }
  applyTransform()

  // 缩放按钮事件
  zoomInBtn.onclick = (e) => { e.stopPropagation(); scale = Math.min(10, scale + STEP); applyTransform() }
  zoomOutBtn.onclick = (e) => { e.stopPropagation(); scale = Math.max(0.2, scale - STEP); applyTransform() }
  resetBtn.onclick = (e) => { e.stopPropagation(); scale = 1; translateX = 0; translateY = 0; applyTransform() }

  // 下载 - 使用实际渲染尺寸
  downloadBtn.onclick = (e) => {
    e.stopPropagation()
    const source = typeof diagram === 'string' ? svgEl : diagram
    if (!source) return
    void downloadDiagram(source).then(
      () => showBtnFeedback(downloadBtn, true, t('mermaid.downloading')),
      () => showBtnFeedback(downloadBtn, false),
    )
  }

  // 关闭函数
  let isClosed = false
  const close = () => {
    if (isClosed) return
    isClosed = true
    window.removeEventListener('mousemove', onMouseMove)
    window.removeEventListener('mouseup', onMouseUp)
    document.removeEventListener('keydown', onEsc)
    overlay.remove()
  }

  closeBtn.onclick = (e) => { e.stopPropagation(); close() }

  const onEsc = (e: KeyboardEvent) => {
    if (e.key === 'Escape') close()
  }
  document.addEventListener('keydown', onEsc)

  // 滚轮缩放
  overlay.onwheel = (e) => {
    e.preventDefault()
    const oldScale = scale
    scale = e.deltaY < 0 ? Math.min(10, scale + STEP) : Math.max(0.2, scale - STEP)
    const rect = overlay.getBoundingClientRect()
    const mx = e.clientX - rect.left - rect.width / 2
    const my = e.clientY - rect.top - rect.height / 2
    const ratio = 1 - scale / oldScale
    translateX += (mx - translateX) * ratio
    translateY += (my - translateY) * ratio
    applyTransform()
  }

  // 拖拽
  const onMouseMove = (e: MouseEvent) => {
    if (!isDragging) return
    dragDistance = Math.max(
      dragDistance,
      Math.hypot(e.clientX - dragStartX, e.clientY - dragStartY),
    )
    translateX = dragStartTX + (e.clientX - dragStartX)
    translateY = dragStartTY + (e.clientY - dragStartY)
    applyTransform()
  }

  const onMouseUp = () => {
    if (isDragging && dragDistance > DRAG_CLICK_THRESHOLD) {
      suppressNextClick = true
    }
    isDragging = false
    overlay.style.cursor = 'grab'
  }

  overlay.onmousedown = (e) => {
    const target = e.target as Element
    if (target.closest('button')) return
    isDragging = true
    dragDistance = 0
    suppressNextClick = false
    dragStartX = e.clientX
    dragStartY = e.clientY
    dragStartTX = translateX
    dragStartTY = translateY
    overlay.style.cursor = 'grabbing'
    e.preventDefault()
  }

  // 点击遮罩层关闭；拖拽结束后触发的 click 不关闭。
  overlay.onclick = (e) => {
    if (suppressNextClick) {
      suppressNextClick = false
      return
    }
    const target = e.target as Element
    const bounds = content.getBoundingClientRect()
    const inside = e.clientX >= bounds.left && e.clientX <= bounds.right &&
      e.clientY >= bounds.top && e.clientY <= bounds.bottom
    if (target === overlay && !inside) {
      close()
    }
  }

  window.addEventListener('mousemove', onMouseMove)
  window.addEventListener('mouseup', onMouseUp)
  return close
}

/**
 * 为 Mermaid 图表绑定点击全屏事件
 */
export const bindMermaidClickEvents = (container: HTMLElement): void => {
  if (!container) return
  const mermaidDivs = container.querySelectorAll('.mermaid')
  mermaidDivs.forEach((div) => {
    const divEl = div as HTMLElement
    divEl.style.cursor = 'pointer'
    const clickHandler = (e: Event) => {
      e.stopPropagation()
      e.preventDefault()
      const svg = divEl.querySelector('svg')
      if (svg) {
        openMermaidFullscreen(svg.outerHTML)
      }
    }
    divEl.removeEventListener('click', clickHandler)
    divEl.addEventListener('click', clickHandler)
  })
}
