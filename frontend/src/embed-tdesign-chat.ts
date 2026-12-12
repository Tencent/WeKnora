import type { App } from 'vue'
import 'highlight.js/styles/github.css'
import '@/components/css/chat-hljs-theme.less'
import Checkbox from 'tdesign-vue-next/es/checkbox'
import ImageViewer from 'tdesign-vue-next/es/image-viewer'
import Input from 'tdesign-vue-next/es/input'
import InputNumber from 'tdesign-vue-next/es/input-number'
import Link from 'tdesign-vue-next/es/link'
import Loading from 'tdesign-vue-next/es/loading'
import Popup from 'tdesign-vue-next/es/popup'
import { Radio, RadioButton, RadioGroup } from 'tdesign-vue-next/es/radio'
import { Option, Select } from 'tdesign-vue-next/es/select'
import Tag from 'tdesign-vue-next/es/tag'
import Textarea from 'tdesign-vue-next/es/textarea'
import Tooltip from 'tdesign-vue-next/es/tooltip'
import ArrowRightUpIcon from 'tdesign-icons-vue-next/esm/components/arrow-right-up'
import AttachIcon from 'tdesign-icons-vue-next/esm/components/attach'
import BookOpenIcon from 'tdesign-icons-vue-next/esm/components/book-open'
import BrowseIcon from 'tdesign-icons-vue-next/esm/components/browse'
import ChartBubbleIcon from 'tdesign-icons-vue-next/esm/components/chart-bubble'
import CheckIcon from 'tdesign-icons-vue-next/esm/components/check'
import ChevronDownIcon from 'tdesign-icons-vue-next/esm/components/chevron-down'
import ChevronLeftIcon from 'tdesign-icons-vue-next/esm/components/chevron-left'
import ChevronRightIcon from 'tdesign-icons-vue-next/esm/components/chevron-right'
import ChevronUpIcon from 'tdesign-icons-vue-next/esm/components/chevron-up'
import CloseCircleIcon from 'tdesign-icons-vue-next/esm/components/close-circle'
import CodeIcon from 'tdesign-icons-vue-next/esm/components/code'
import CopyIcon from 'tdesign-icons-vue-next/esm/components/copy'
import DeleteIcon from 'tdesign-icons-vue-next/esm/components/delete'
import DownloadIcon from 'tdesign-icons-vue-next/esm/components/download'
import EditIcon from 'tdesign-icons-vue-next/esm/components/edit'
import Edit1Icon from 'tdesign-icons-vue-next/esm/components/edit-1'
import EllipsisIcon from 'tdesign-icons-vue-next/esm/components/ellipsis'
import FileIcon from 'tdesign-icons-vue-next/esm/components/file'
import FileExcelIcon from 'tdesign-icons-vue-next/esm/components/file-excel'
import FilePdfIcon from 'tdesign-icons-vue-next/esm/components/file-pdf'
import FilePowerpointIcon from 'tdesign-icons-vue-next/esm/components/file-powerpoint'
import FileSearchIcon from 'tdesign-icons-vue-next/esm/components/file-search'
import FileUnknownIcon from 'tdesign-icons-vue-next/esm/components/file-unknown'
import FileWordIcon from 'tdesign-icons-vue-next/esm/components/file-word'
import FolderIcon from 'tdesign-icons-vue-next/esm/components/folder'
import FolderOpenIcon from 'tdesign-icons-vue-next/esm/components/folder-open'
import FullscreenIcon from 'tdesign-icons-vue-next/esm/components/fullscreen'
import FullscreenExitIcon from 'tdesign-icons-vue-next/esm/components/fullscreen-exit'
import HelpCircleIcon from 'tdesign-icons-vue-next/esm/components/help-circle'
import ImageIcon from 'tdesign-icons-vue-next/esm/components/image'
import InternetIcon from 'tdesign-icons-vue-next/esm/components/internet'
import JumpIcon from 'tdesign-icons-vue-next/esm/components/jump'
import LightbulbIcon from 'tdesign-icons-vue-next/esm/components/lightbulb'
import LinkIcon from 'tdesign-icons-vue-next/esm/components/link'
import LocationIcon from 'tdesign-icons-vue-next/esm/components/location'
import LockOnIcon from 'tdesign-icons-vue-next/esm/components/lock-on'
import RefreshIcon from 'tdesign-icons-vue-next/esm/components/refresh'
import RemoveIcon from 'tdesign-icons-vue-next/esm/components/remove'
import RobotIcon from 'tdesign-icons-vue-next/esm/components/robot'
import RollbackIcon from 'tdesign-icons-vue-next/esm/components/rollback'
import SearchIcon from 'tdesign-icons-vue-next/esm/components/search'
import SecuredIcon from 'tdesign-icons-vue-next/esm/components/secured'
import Setting1Icon from 'tdesign-icons-vue-next/esm/components/setting-1'
import SoundIcon from 'tdesign-icons-vue-next/esm/components/sound'
import TimeIcon from 'tdesign-icons-vue-next/esm/components/time'
import ToolsIcon from 'tdesign-icons-vue-next/esm/components/tools'
import UsergroupIcon from 'tdesign-icons-vue-next/esm/components/usergroup'
import VideoIcon from 'tdesign-icons-vue-next/esm/components/video'
import ZoomInIcon from 'tdesign-icons-vue-next/esm/components/zoom-in'
import ZoomOutIcon from 'tdesign-icons-vue-next/esm/components/zoom-out'
import { registerEmbedIcons } from '@/components/EmbedTIcon'

const registeredApps = new WeakSet<App>()

export function registerEmbedChatTDesign(app: App): void {
  if (registeredApps.has(app)) return
  registeredApps.add(app)

  app.use(Checkbox)
  app.use(ImageViewer)
  app.use(Input)
  app.use(InputNumber)
  app.use(Link)
  app.use(Loading)
  app.use(Popup)
  app.use(Radio)
  app.use(RadioButton)
  app.use(RadioGroup)
  app.use(Select)
  app.use(Option)
  app.use(Tag)
  app.use(Textarea)
  app.use(Tooltip)

  registerEmbedIcons({
    'arrow-right-up': ArrowRightUpIcon,
    'arrow-up-right': ArrowRightUpIcon,
    attach: AttachIcon,
    'book-open': BookOpenIcon,
    browse: BrowseIcon,
    'chart-bubble': ChartBubbleIcon,
    check: CheckIcon,
    'chevron-down': ChevronDownIcon,
    'chevron-left': ChevronLeftIcon,
    'chevron-right': ChevronRightIcon,
    'chevron-up': ChevronUpIcon,
    'close-circle': CloseCircleIcon,
    code: CodeIcon,
    copy: CopyIcon,
    delete: DeleteIcon,
    download: DownloadIcon,
    edit: EditIcon,
    'edit-1': Edit1Icon,
    ellipsis: EllipsisIcon,
    file: FileIcon,
    'file-excel': FileExcelIcon,
    'file-pdf': FilePdfIcon,
    'file-powerpoint': FilePowerpointIcon,
    'file-search': FileSearchIcon,
    'file-unknown': FileUnknownIcon,
    'file-word': FileWordIcon,
    folder: FolderIcon,
    'folder-open': FolderOpenIcon,
    fullscreen: FullscreenIcon,
    'fullscreen-exit': FullscreenExitIcon,
    'help-circle': HelpCircleIcon,
    image: ImageIcon,
    internet: InternetIcon,
    jump: JumpIcon,
    lightbulb: LightbulbIcon,
    link: LinkIcon,
    location: LocationIcon,
    'lock-on': LockOnIcon,
    refresh: RefreshIcon,
    remove: RemoveIcon,
    robot: RobotIcon,
    rollback: RollbackIcon,
    search: SearchIcon,
    secured: SecuredIcon,
    'setting-1': Setting1Icon,
    sound: SoundIcon,
    time: TimeIcon,
    tools: ToolsIcon,
    usergroup: UsergroupIcon,
    video: VideoIcon,
    'zoom-in': ZoomInIcon,
    'zoom-out': ZoomOutIcon,
  })
}
