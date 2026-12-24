import { defineComponent, h, ref, type Component } from 'vue'
import AddIcon from 'tdesign-icons-vue-next/esm/components/add'
import ChatIcon from 'tdesign-icons-vue-next/esm/components/chat'
import CheckCircleIcon from 'tdesign-icons-vue-next/esm/components/check-circle'
import CloseIcon from 'tdesign-icons-vue-next/esm/components/close'
import ControlPlatformIcon from 'tdesign-icons-vue-next/esm/components/control-platform'
import ErrorCircleIcon from 'tdesign-icons-vue-next/esm/components/error-circle'
import HistoryIcon from 'tdesign-icons-vue-next/esm/components/history'
import InfoCircleIcon from 'tdesign-icons-vue-next/esm/components/info-circle'
import LoadingIcon from 'tdesign-icons-vue-next/esm/components/loading'

const iconRegistry = new Map<string, Component>([
  ['add', AddIcon],
  ['chat', ChatIcon],
  ['check-circle', CheckCircleIcon],
  ['close', CloseIcon],
  ['control-platform', ControlPlatformIcon],
  ['error-circle', ErrorCircleIcon],
  ['history', HistoryIcon],
  ['info-circle', InfoCircleIcon],
  ['loading', LoadingIcon],
])

const registryVersion = ref(0)
let localSpriteLoaded = false

/** Register additional tree-shaken TDesign icon components for the embed surface. */
export function registerEmbedIcons(icons: Record<string, Component>): void {
  let added = false
  for (const [name, comp] of Object.entries(icons)) {
    if (!iconRegistry.has(name)) {
      iconRegistry.set(name, comp)
      added = true
    }
  }
  if (added) {
    registryVersion.value++
  }
}

/**
 * Last-resort offline fallback: if a future shared component renders an icon
 * name outside the curated Embed icon registry, lazily load the self-hosted
 * SVG sprite once (never tdesign.gtimg.com).
 */
function ensureLocalSpriteLoaded(): void {
  if (localSpriteLoaded || typeof document === 'undefined') return
  localSpriteLoaded = true
  const base = (import.meta.env?.BASE_URL || '/').replace(/\/?$/, '/')
  const src = `${base}tdesign-icons/0.4.1/fonts/index.js`
  if (document.querySelector(`script[data-weknora-embed-sprite="1"], script[src="${src}"]`)) {
    return
  }
  const script = document.createElement('script')
  script.async = true
  script.src = src
  script.setAttribute('data-weknora-embed-sprite', '1')
  script.onerror = () => {
    localSpriteLoaded = false
    script.remove()
  }
  document.body?.appendChild(script)
}

function sizePropsToStyle(size?: string): { className: string; style?: Record<string, string> } {
  if (!size) return { className: '' }
  if (size === 'small' || size === 'medium' || size === 'large') {
    return { className: `t-size-${size[0]}` }
  }
  return { className: '', style: { fontSize: size } }
}

/**
 * Lightweight drop-in replacement for `<t-icon name="..." />` on the embed
 * surface. Resolves curated icons from tree-shaken `tdesign-icons-vue-next`
 * components with zero 954 KB sync sprite parse and zero CDN requests.
 */
export const EmbedTIcon = defineComponent({
  name: 'TIcon',
  props: {
    name: {
      type: String,
      default: '',
    },
    size: {
      type: String,
      default: undefined,
    },
    fillColor: {
      type: [Array, String],
      default: undefined,
    },
    strokeColor: {
      type: [Array, String],
      default: undefined,
    },
    strokeWidth: {
      type: Number,
      default: undefined,
    },
    onClick: {
      type: Function,
      default: undefined,
    },
  },
  setup(props, { attrs }) {
    return () => {
      // Subscribe to lazy icon registrations.
      void registryVersion.value
      const name = (props.name || '').trim()
      if (!name) return null

      const IconComp = iconRegistry.get(name)
      if (IconComp) {
        return h(IconComp, {
          ...attrs,
          size: props.size,
          fillColor: props.fillColor,
          strokeColor: props.strokeColor,
          strokeWidth: props.strokeWidth,
          onClick: props.onClick,
        })
      }

      ensureLocalSpriteLoaded()
      const { className, style } = sizePropsToStyle(props.size)
      return h(
        'svg',
        {
          ...attrs,
          class: ['t-icon', `t-icon-${name}`, className, attrs.class],
          style: style ? [style, attrs.style] : attrs.style,
          onClick: props.onClick
            ? (e: MouseEvent) => (props.onClick as (ctx: { e: MouseEvent }) => void)({ e })
            : undefined,
        },
        [h('use', { href: `#t-icon-${name}` })],
      )
    }
  },
})

export default EmbedTIcon
