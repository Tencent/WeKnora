const { getSettings } = require("../../utils/config");
const {
  createSession,
  streamKnowledgeChat,
  loadMessages,
  listSessions,
  deleteSession,
  renameSession,
  pinSession,
  unpinSession,
  clearSessionMessages,
  batchDeleteSessions,
  stopSession,
  fetchMessageImage,
  transcribeVoice
} = require("../../utils/request");
const {
  collectAnswerFromSSE,
  createSSEParser,
  extractStreamEvent
} = require("../../utils/sse");
const { renderMarkdown } = require("../../utils/markdown");
const { applyNavTitle, applyTabBar, getMessages, t } = require("../../utils/i18n");

// 会话历史分页：首屏只展示最新 3 轮，向上滚动再按批懒加载更早的消息。
const INITIAL_VISIBLE_ROUNDS = 3;
const INITIAL_FETCH_LIMIT = 8;
const OLDER_FETCH_LIMIT = 6;
const LAZY_LOAD_TOP_THRESHOLD = 60;
// 流式回答的渲染节流间隔：answer 增量只积累文本，定时统一渲染一次，避免每帧全量重绘拖死主线程。
const STREAM_RENDER_INTERVAL = 120;
// 录音界面的声波柱索引（动画延迟按索引递增）。
const VOICE_WAVE_BARS = Array.from({ length: 32 }, (_, i) => i);

// 计算“最近 rounds 轮”的起始下标（每轮以一条 user 消息开头）。
function latestRoundsStartIndex(rawMessages, rounds) {
  let remaining = rounds;
  for (let i = rawMessages.length - 1; i >= 0; i -= 1) {
    const msg = rawMessages[i] || {};
    const role = msg.role || msg.type || "assistant";
    if (role === "user" || role === "human") {
      remaining -= 1;
      if (remaining === 0) {
        return i;
      }
    }
  }
  return 0;
}

function buildViewModel() {
  const messages = getMessages();
  return {
    chatTitle: messages.chatTitle,
    chatSubtitle: messages.chatSubtitle,
    questionLabel: messages.question,
    questionPlaceholder: messages.questionPlaceholder,
    questionPlaceholderActive: messages.questionPlaceholderActive,
    askText: messages.askWeKnora,
    answerLabel: messages.answer,
    historyText: messages.historyText,
    historyEntry: messages.historyEntry,
    newChatText: messages.newChatText,
    newChatEntry: messages.newChatEntry,
    rename: messages.rename,
    delete: messages.delete,
    generatingText: messages.generatingText,
    stopText: messages.stopText,
    noMessages: messages.noMessages,
    pin: messages.pin,
    unpin: messages.unpin,
    renameSession: messages.renameSession,
    clearMessages: messages.clearMessages,
    batchManage: messages.batchManage,
    deleteRecord: messages.deleteRecord,
    batchSelectAll: messages.batchSelectAll,
    batchCancel: messages.batchCancel,
    batchDelete: messages.batchDelete,
    voiceInputLabel: messages.voiceInput,
    voiceKeyboardLabel: messages.voiceKeyboardLabel,
    voiceHoldToTalk: messages.voiceHoldToTalk,
    voiceReleaseToEnd: messages.voiceReleaseToEnd,
    voiceRecordingHint: messages.voiceRecordingHint,
    voicePrompt: messages.voicePrompt,
    voiceReleaseToSend: messages.voiceReleaseToSend,
    voiceReleaseToCancel: messages.voiceReleaseToCancel,
    voiceReleaseToEdit: messages.voiceReleaseToEdit,
    voiceCancelAction: messages.voiceCancelAction,
    voiceEditAction: messages.voiceEditAction,
    voiceRemainPrefix: messages.voiceRemainPrefix,
    voiceRemainSuffix: messages.voiceRemainSuffix,
    voiceTranscribing: messages.voiceTranscribing,
    voiceRecordingLabel: messages.voiceRecordingLabel,
    voiceStatusRecording: messages.voiceRecording,
    voiceStatusTranscribing: messages.voiceTranscribing
  };
}

function stripHtml(html) {
  return String(html || "")
    .replace(/<br\s*\/?>/gi, "\n")
    .replace(/<\/(p|div|li|h[1-6]|blockquote|tr|th|td)>/gi, "\n")
    .replace(/<[^>]+>/g, "")
    .replace(/&nbsp;/g, " ")
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

function normalizeMessageList(response) {
  const payload = response && response.data !== undefined ? response.data : response;
  if (Array.isArray(payload)) {
    return payload;
  }
  if (payload && Array.isArray(payload.messages)) {
    return payload.messages;
  }
  if (payload && Array.isArray(payload.list)) {
    return payload.list;
  }
  if (payload && Array.isArray(payload.items)) {
    return payload.items;
  }
  return [];
}

function normalizeSessions(response) {
  const payload = response && response.data !== undefined ? response.data : response;
  if (Array.isArray(payload)) {
    return payload;
  }
  if (payload && Array.isArray(payload.list)) {
    return payload.list;
  }
  if (payload && Array.isArray(payload.items)) {
    return payload.items;
  }
  return [];
}

const GROUP_LABEL_KEY = {
  pinned: "pinned",
  today: "groupToday",
  yesterday: "groupYesterday",
  last7Days: "groupLast7Days",
  last30Days: "groupLast30Days",
  lastYear: "groupLastYear",
  earlier: "groupEarlier"
};
const GROUP_ORDER = Object.keys(GROUP_LABEL_KEY);

function classifyDateBucket(dateStr) {
  if (!dateStr) return "earlier";
  const date = new Date(dateStr);
  if (Number.isNaN(date.getTime())) return "earlier";
  const now = new Date();
  const y = now.getFullYear();
  const m = now.getMonth();
  const d = now.getDate();
  const today = new Date(y, m, d);
  const yesterday = new Date(y, m, d - 1);
  const sevenDaysAgo = new Date(y, m, d - 7);
  const thirtyDaysAgo = new Date(y, m, d - 30);
  const oneYearAgo = new Date(y, m, d - 365);
  const sessionDate = new Date(date.getFullYear(), date.getMonth(), date.getDate());
  if (sessionDate.getTime() >= today.getTime()) return "today";
  if (sessionDate.getTime() >= yesterday.getTime()) return "yesterday";
  if (date.getTime() >= sevenDaysAgo.getTime()) return "last7Days";
  if (date.getTime() >= thirtyDaysAgo.getTime()) return "last30Days";
  if (date.getTime() >= oneYearAgo.getTime()) return "lastYear";
  return "earlier";
}

function buildSessionGroups(sessions) {
  const buckets = new Map();
  GROUP_ORDER.forEach((key) => buckets.set(key, []));
  sessions.forEach((session) => {
    const bucket = session.isPinned ? "pinned" : classifyDateBucket(session.updatedAt || session.createdAt);
    buckets.get(bucket).push(session);
  });
  return GROUP_ORDER
    .filter((key) => buckets.get(key).length > 0)
    .map((key) => ({
      key,
      label: t(GROUP_LABEL_KEY[key]),
      items: buckets.get(key)
    }));
}

// 消息时间展示格式：12月22日 23:59:30
function formatMessageTime(value) {
  if (!value) {
    return "";
  }
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return "";
  }
  const month = date.getMonth() + 1;
  const day = date.getDate();
  const hour = String(date.getHours()).padStart(2, "0");
  const minute = String(date.getMinutes()).padStart(2, "0");
  const second = String(date.getSeconds()).padStart(2, "0");
  return `${month}月${day}日 ${hour}:${minute}:${second}`;
}

function toViewMessage(message, index) {
  const role = message.role || message.type || "assistant";
  const isUser = role === "user" || role === "human";
  const content =
    message.content ||
    message.answer_content ||
    message.query_content ||
    "";
  const rawImages = Array.isArray(message.images) ? message.images : [];
  const imageList = rawImages
    .map((img) => ({
      handle: (img && img.url) || "",
      caption: (img && img.caption) || "",
      localPath: "",
      failed: false
    }))
    .filter((img) => img.handle);
  // 发送用 created_at；回答用 updated_at（后端 completeAssistantMessage 落库时写入的完成时间），
  // 未完成的回答不显示时间，避免把提问时刻误当成回答时间。
  const timeText = isUser
    ? formatMessageTime(message.created_at || "")
    : message.is_completed === false
      ? ""
      : formatMessageTime(message.updated_at || message.created_at || "");
  return {
    id: message.id || `history-${index}`,
    role,
    isUser,
    content,
    html: isUser ? "" : renderMarkdown(content),
    sessionId: message.session_id || "",
    messageId: message.id || "",
    createdAt: message.created_at || "",
    timeText,
    imageList,
    error: false,
    pending: false,
    // 生成中的占位回答：is_completed=false，用于切回正在生成的会话时认领占位气泡。
    completed: message.is_completed !== false
  };
}

Page({
  data: {
    chatTitle: "知识问答",
    chatSubtitle: "向当前选中的 WeKnora 知识库提问。",
    questionLabel: "问题",
    questionPlaceholder: "发消息或按住说话...",
    questionPlaceholderActive: "发消息...",
    askText: "向 WeKnora 提问",
    answerLabel: "回答",
    historyText: "历史会话",
    newChatText: "新会话",
    generatingText: "正在思考…",
    stopText: "停止",
    noMessages: "还没有对话记录，输入问题开始提问。",
    messages: [],
    query: "",
    loading: false,
    loadingHistory: false,
    streaming: false,
    sessionId: "",
    selectedKnowledgeBaseId: "",
    scrollToId: "",
    scrollTop: 0,
    stickToBottom: true,
    scrollViewHeight: 0,
    hasMoreHistory: false,
    loadingOlder: false,
    lastQuery: "",
    canSend: false,
    historyOpen: false,
    historyScrollIntoView: "",
    sessions: [],
    sessionGroups: [],
    activeMenuId: "",
    menuUp: false,
    menuStyle: "",
    batchMode: false,
    batchSelected: [],
    currentTitle: "",
    images: [],
    recording: false,
    transcribing: false,
    voiceMode: false,
    inputActive: false,
    inputFocus: false,
    keyboardOpen: false,
    voiceInputLabel: "语音输入",
    voiceKeyboardLabel: "切换为键盘输入",
    voiceHoldToTalk: "按住说话",
    voiceReleaseToEnd: "松开 结束",
    voiceRecordingHint: "正在录音，松开结束",
    voicePrompt: "请说话...",
    voiceReleaseToSend: "松开发送",
    voiceReleaseToCancel: "松开取消",
    voiceReleaseToEdit: "松开编辑",
    voiceCancelAction: "取消",
    voiceEditAction: "编辑",
    voiceAction: "",
    // “请说话...”下方展示的剩余秒数（60 秒上限），10 秒内数字标红
    voiceRemainSeconds: 60,
    voiceRemainPrefix: "剩余 ",
    voiceRemainSuffix: " 秒",
    waveBars: VOICE_WAVE_BARS,
    voiceTranscribing: "正在识别语音…",
    voiceRecordingLabel: "结束录音",
    voiceStatusRecording: "正在录音，点击喇叭结束",
    voiceStatusTranscribing: "正在识别语音…"
  },

  pendingSessionId: "",
  // 每个会话各自独立的流式生成任务（key = sessionId）：切换会话不中止，后台继续累积答案。
  jobs: {},
  // 已生成完成但用户尚未点开查看的会话，列表上显示未读圆点。
  unreadSessions: {},

  applyI18n() {
    this.setData(buildViewModel());
  },

  onLoad(options = {}) {
    this.jobs = {};
    this.unreadSessions = {};
    this._keyboardHeight = 0;
    this._inputFocused = false;
    this._kbSeenOpen = false;
    this.applyI18n();
    this.pendingSessionId = options.sessionId || "";
    this.initRecorder();
  },

  onShow() {
    try {
      if (!this.data.recording && !this.data.transcribing) {
        this.showVoiceTabBar();
      }
      applyTabBar();
      applyNavTitle("navChat");
      this.applyI18n();

      const settings = getSettings();
      this.setData({ selectedKnowledgeBaseId: settings.selectedKnowledgeBaseId || "" });

      const pendingFromStorage = wx.getStorageSync("pending_chat_session_id");
      const pendingSessionId =
        this.pendingSessionId || pendingFromStorage || "";
      if (pendingSessionId) {
        this.pendingSessionId = "";
        wx.removeStorageSync("pending_chat_session_id");
        this.openSession(pendingSessionId);
      }
      this.loadSessions();
    } catch (error) {
      // keep fallback Chinese copy
    }
  },

  onHide() {
    this.cancelInputBlurTimer();
    if (this.data.recording) {
      this.cancelVoiceRecording();
    }
  },

  onUnload() {
    this.cancelInputBlurTimer();
    this.showVoiceTabBar();
    this.disposeRecorder();
    this.abortAllStreams();
  },

  cancelInputBlurTimer() {
    if (this._inputBlurTimer) {
      clearTimeout(this._inputBlurTimer);
      this._inputBlurTimer = null;
    }
  },

  // 录音全屏界面覆盖期间隐藏底部 tabBar，使绿色弧形面板铺到屏幕底部（与设计图一致）。
  hideVoiceTabBar() {
    if (this._voiceTabBarHidden) {
      return;
    }
    this._voiceTabBarHidden = true;
    if (typeof wx.hideTabBar === "function") {
      try {
        wx.hideTabBar({ animation: false, fail: () => {} });
      } catch (error) {
        // ignore: tabBar already hidden
      }
    }
  },

  showVoiceTabBar() {
    if (!this._voiceTabBarHidden) {
      return;
    }
    this._voiceTabBarHidden = false;
    if (typeof wx.showTabBar === "function") {
      try {
        wx.showTabBar({ animation: false, fail: () => {} });
      } catch (error) {
        // ignore: tabBar already shown
      }
    }
  },

  onInputFocus() {
    this._inputFocused = true;
    this.cancelInputBlurTimer();
    this._inputFocusAt = Date.now();
  },

  onKeyboardHeightChange(event) {
    const height = Number(event && event.detail && event.detail.height) || 0;
    this._keyboardHeight = height;
    const open = height > 0;
    if (open) {
      // 记录键盘确实弹出过，用于忽略聚焦初期误报的 0 高度事件。
      this._kbSeenOpen = true;
      this.cancelInputBlurTimer();
    }
    if (open !== this.data.keyboardOpen) {
      this.setData({ keyboardOpen: open });
    }
    if (open) {
      return;
    }
    // 键盘尚未真正弹出过：聚焦过程中的 0 高度事件直接忽略，避免刚展开就被收回。
    if (!this._kbSeenOpen) {
      return;
    }
    if (Date.now() - (this._inputFocusAt || 0) < 500) {
      return;
    }
    this._kbSeenOpen = false;
    // 键盘完全收起后，输入框为空则收回初始胶囊态。
    this._inputFocusAt = 0;
    this.collapseComposerIfIdle();
  },

  onInputTap() {
    if (this.data.recording || this.data.transcribing || this.data.streaming) {
      return;
    }
    this.focusInput();
  },

  onInputBlur() {
    this._inputFocused = false;
    this.cancelInputBlurTimer();
    this._inputBlurTimer = setTimeout(() => {
      this._inputBlurTimer = null;
      // 期间又重新聚焦（例如键盘弹起过程中的瞬时 blur）：不收回。
      if (this._inputFocused) {
        return;
      }
      // 聚焦后键盘弹起过程中可能出现瞬时 blur，避免刚展开就被收回。
      if (Date.now() - (this._inputFocusAt || 0) < 500) {
        return;
      }
      // 键盘仍处于弹起状态时不收回。
      if (this._keyboardHeight > 0) {
        return;
      }
      if (this.data.voiceMode || this.data.recording || this.data.transcribing) {
        return;
      }
      if (this.data.query.trim() || this.data.images.length || this.data.streaming) {
        return;
      }
      if (!this.data.inputActive) {
        return;
      }
      this.setData({ inputActive: false, inputFocus: false });
    }, 220);
  },

  // 生成结束/停止后，输入框为空且未聚焦时自动收回初始胶囊态。
  collapseComposerIfIdle() {
    if (this.data.voiceMode || this.data.recording || this.data.transcribing) {
      return;
    }
    if (
      this.data.query.trim() ||
      this.data.images.length ||
      this.data.streaming ||
      (this._inputFocused && this.data.inputActive)
    ) {
      return;
    }
    if (this._keyboardHeight > 0) {
      return;
    }
    if (!this.data.inputActive) {
      return;
    }
    this.setData({ inputActive: false, inputFocus: false });
  },

  // 回答生成结束/停止后还原输入区：原来语音输入就回到“按住说话”，原来文字输入回到初始单行胶囊。
  restoreComposerAfterStreaming(job) {
    if (this.data.streaming || this.data.recording || this.data.transcribing) {
      return;
    }
    // 有未发送的文字/图片：保留文字编辑卡片，避免丢失内容。
    if (this.data.query.trim() || this.data.images.length) {
      if (this.data.voiceMode) {
        this.setData({ voiceMode: false });
      }
      this.collapseComposerIfIdle();
      return;
    }
    const resumeVoice = Boolean(job && job.resumeVoiceMode);
    this.cancelInputBlurTimer();
    this._inputFocused = false;
    this._kbSeenOpen = false;
    this.setData({
      voiceMode: resumeVoice,
      inputActive: false,
      inputFocus: false
    });
  },

  onQueryInput(event) {
    const query = event.detail.value || "";
    // 手动清空输入内容后，不再视为语音来源。
    if (!query.trim()) {
      this._queryFromVoice = false;
    }
    this.setData({ query, canSend: Boolean(query.trim() || this.data.images.length) });
  },

  onChooseImage() {
    // 回答生成中底部只保留停止按钮，禁止选择图片。
    if (this.data.streaming) {
      return;
    }
    if (this.data.images.length >= 3) {
      wx.showToast({ title: "最多选择 3 张图片", icon: "none" });
      return;
    }
    this.pickMedia();
  },

  async ensureMediaPermission() {
    return Promise.resolve();
  },

  callChooseMedia() {
    wx.chooseMedia({
      count: 3 - this.data.images.length,
      mediaType: ["image"],
      sourceType: ["album", "camera"],
      success: (res) => {
        const files = res.tempFiles || [];
        const pending = files.map((file) =>
          new Promise((resolve) => {
            const parts = (file.tempFilePath || "").split(".");
            const ext = (parts.pop() || "jpg").toLowerCase();
            const mime =
              ext === "png" ? "image/png" :
              ext === "gif" ? "image/gif" :
              ext === "webp" ? "image/webp" : "image/jpeg";
            wx.getFileSystemManager().readFile({
              filePath: file.tempFilePath,
              encoding: "base64",
              success: (r) => resolve({ data: `data:${mime};base64,${r.data}` }),
              fail: () => resolve(null)
            });
          })
        );
        Promise.all(pending).then((uploaded) => {
          const valid = uploaded.filter(Boolean);
          if (!valid.length) return;
          const images = [...this.data.images, ...valid].slice(0, 3);
          this.setData({
            images,
            inputActive: true,
            voiceMode: false,
            canSend: Boolean(this.data.query.trim() || images.length)
          });
        });
      },
      fail: (err) => {
        const msg = (err && err.errMsg) || "";
        // 用户主动取消相册/相机属于正常操作，不弹错误提示
        if (/cancel/i.test(msg)) return;
        console.warn("[chooseMedia] failed", msg);
        wx.showModal({
          title: "选择图片失败",
          content: msg || "无法打开相册/相机",
          showCancel: false
        });
      }
    });
  },

  async pickMedia() {
    try {
      await this.ensureMediaPermission();
      this.callChooseMedia();
    } catch (err) {
      const msg = (err && err.errMsg) || "授权失败";
      // 用户取消选图，不弹错误提示
      if (/cancel/i.test(msg)) return;
      console.warn("[chooseMedia] authorize", msg);
      if (/deny|reject|permission/i.test(msg)) {
        wx.showModal({
          title: "权限不足",
          content: "请在设置中允许访问相册和相机",
          confirmText: "去设置",
          success: (res) => {
            if (res.confirm) wx.openSetting();
          }
        });
      } else {
        wx.showModal({ title: "选择图片失败", content: msg, showCancel: false });
      }
    }
  },

  removeImage(event) {
    const idx = Number(event.currentTarget.dataset.index);
    const images = this.data.images.filter((_, i) => i !== idx);
    this.setData({ images, canSend: Boolean(this.data.query.trim() || images.length) });
  },

  initRecorder() {
    if (typeof wx.getRecorderManager !== "function") {
      return;
    }
    const recorder = wx.getRecorderManager();
    this.recorder = recorder;
    this._voiceDisposed = false;
    this._voiceCanceled = false;
    this._voiceStopping = false;
    this._onRecorderStart = () => {
      this.setData({ recording: true, transcribing: false, voiceAction: "" });
      this.startVoiceCountdown();
    };
    this._onRecorderStop = (res) => {
      this.handleVoiceStop(res || {});
    };
    this._onRecorderError = (err) => {
      this.handleVoiceError(err || {});
    };
    recorder.onStart(this._onRecorderStart);
    recorder.onStop(this._onRecorderStop);
    recorder.onError(this._onRecorderError);
  },

  disposeRecorder() {
    this.stopVoiceCountdown();
    const recorder = this.recorder;
    if (!recorder) {
      return;
    }
    this._voiceDisposed = true;
    if (this.data.recording) {
      this._voiceCanceled = true;
      try {
        recorder.stop();
      } catch (error) {
        // ignore: page is unloading
      }
    }
    if (typeof recorder.offStart === "function" && this._onRecorderStart) {
      recorder.offStart(this._onRecorderStart);
    }
    if (typeof recorder.offStop === "function" && this._onRecorderStop) {
      recorder.offStop(this._onRecorderStop);
    }
    if (typeof recorder.offError === "function" && this._onRecorderError) {
      recorder.offError(this._onRecorderError);
    }
    this.recorder = null;
  },

  async ensureRecordPermission() {
    if (typeof wx.authorize !== "function") {
      return;
    }
    await new Promise((resolve, reject) => {
      wx.authorize({
        scope: "scope.record",
        success: resolve,
        fail: reject
      });
    });
  },

  promptVoicePermission() {
    wx.showModal({
      title: t("voicePermissionTitle"),
      content: t("voicePermissionContent"),
      confirmText: t("voiceGoSettings"),
      success: (res) => {
        if (res.confirm && typeof wx.openSetting === "function") {
          wx.openSetting();
        }
      }
    });
  },

  // 点击初始态/编辑态左侧声波：切到“按住说话”模式（回答生成中不可切换）
  onVoiceTap() {
    if (this.data.transcribing || this.data.recording || this.data.streaming) {
      return;
    }
    this._inputFocused = false;
    this._kbSeenOpen = false;
    this.cancelInputBlurTimer();
    this.setData({ voiceMode: true, inputActive: false, inputFocus: false });
  },

  // 点击语音模式左侧键盘图标：切回文字编辑态并聚焦输入框
  onSwitchToKeyboard() {
    if (this.data.recording || this.data.transcribing || this.data.streaming) {
      return;
    }
    this.focusInput();
  },

  focusInput() {
    if (this.data.streaming) {
      return;
    }
    this.cancelInputBlurTimer();
    this._inputFocusAt = Date.now();
    this._inputFocused = false;
    this._kbSeenOpen = false;
    // 一次 setData 同时展开卡片并聚焦，避免二次渲染导致输入框高度来回闪动。
    this.setData({ voiceMode: false, inputActive: true, inputFocus: true });
  },

  // 按住“按住说话”开始录音
  async onVoicePressStart(event) {
    if (this.data.recording || this.data.transcribing || this.data.streaming) {
      return;
    }
    if (!this.recorder) {
      wx.showToast({ title: t("voiceFailed"), icon: "none" });
      return;
    }
    // 记录按下起点，滑动方向（左上取消 / 右上编辑）相对该点计算。
    const startTouch =
      event &&
      ((event.touches && event.touches[0]) ||
        (event.changedTouches && event.changedTouches[0]));
    this._voiceStartX = startTouch ? Number(startTouch.clientX) || 0 : 0;
    this._voiceStartY = startTouch ? Number(startTouch.clientY) || 0 : 0;
    this._voicePressing = true;
    try {
      await this.ensureRecordPermission();
    } catch (err) {
      this._voicePressing = false;
      const msg = (err && err.errMsg) || "";
      if (/cancel/i.test(msg)) {
        return;
      }
      this.promptVoicePermission();
      return;
    }
    // 权限弹窗期间手指已松开或已进入回答生成：不再开始录音
    if (!this._voicePressing || this.data.transcribing || this.data.streaming) {
      return;
    }
    try {
      this._voiceCanceled = false;
      this._voiceStopping = false;
      this._voicePendingAction = "";
      this.recorder.start({
        duration: 60000,
        sampleRate: 16000,
        numberOfChannels: 1,
        encodeBitRate: 48000,
        format: "mp3"
      });
      this.setData({ recording: true, transcribing: false, voiceAction: "" });
      this.hideVoiceTabBar();
    } catch (error) {
      this._voicePressing = false;
      this.setData({ recording: false, transcribing: false, voiceAction: "" });
      wx.showToast({ title: t("voiceFailed"), icon: "none" });
    }
  },

  // 60 秒录音上限：最后 10 秒显示倒计时并震动提醒，到点自动结束
  startVoiceCountdown() {
    this.stopVoiceCountdown();
    this._voiceStartedAt = Date.now();
    this._voiceTenWarned = false;
    const MAX_MS = 60000;
    const tick = () => {
      if (!this.data.recording) {
        return;
      }
      const elapsed = Date.now() - this._voiceStartedAt;
      if (elapsed >= MAX_MS) {
        this.handleVoiceAutoStop();
        return;
      }
      const remain = Math.ceil((MAX_MS - elapsed) / 1000);
      if (remain === 10 && !this._voiceTenWarned) {
        this._voiceTenWarned = true;
        if (typeof wx.vibrateShort === "function") {
          wx.vibrateShort({ type: "light", fail: () => {} });
        }
      }
      if (remain !== this.data.voiceRemainSeconds) {
        this.setData({ voiceRemainSeconds: remain });
      }
    };
    tick();
    this._voiceCountdownTimer = setInterval(tick, 250);
  },

  stopVoiceCountdown() {
    if (this._voiceCountdownTimer) {
      clearInterval(this._voiceCountdownTimer);
      this._voiceCountdownTimer = null;
    }
    if (this.data && this.data.voiceRemainSeconds !== 60) {
      this.setData({ voiceRemainSeconds: 60 });
    }
  },

  // 到达 60 秒自动结束录音：沿用当前滑动选择（取消/编辑/发送）
  handleVoiceAutoStop() {
    if (this._voiceStopping || !this.data.recording) {
      return;
    }
    const action = this.data.voiceAction || "";
    if (action === "cancel") {
      this._voiceCanceled = true;
      this._voiceStopping = false;
      this._voicePendingAction = "";
      this.stopVoiceCountdown();
      this.setData({ recording: false, transcribing: false, voiceAction: "" });
      this.showVoiceTabBar();
      try {
        if (this.recorder) {
          this.recorder.stop();
        }
      } catch (error) {
        // ignore: recording already stopped
      }
      return;
    }
    this._voicePendingAction = action === "edit" ? "edit" : "send";
    this.stopVoiceCountdown();
    this.stopVoiceRecording();
  },

  // 按住说话过程中手指滑动：左上滑 = 取消，右上滑 = 编辑，其余保持松开发送。
  onVoicePressMove(event) {
    if (!this.data.recording) {
      return;
    }
    const touch =
      (event.touches && event.touches[0]) ||
      (event.changedTouches && event.changedTouches[0]);
    if (!touch) {
      return;
    }
    const x = Number(touch.clientX) || 0;
    const y = Number(touch.clientY) || 0;
    const dx = x - (this._voiceStartX || 0);
    const dy = y - (this._voiceStartY || 0);
    let action = "";
    // 必须同时向上滑动且有明显横向位移：左上方 → 取消，右上方 → 编辑。
    if (dy <= -10 && dy < -Math.abs(dx) * 0.35) {
      if (dx <= -20) {
        action = "cancel";
      } else if (dx >= 20) {
        action = "edit";
      }
    }
    if (action !== this.data.voiceAction) {
      this.setData({ voiceAction: action });
    }
  },

  // 松开“按住说话”：原地松手直接发送，滑到取消/编辑按钮松手走对应分支
  onVoicePressEnd() {
    this._voicePressing = false;
    if (!this.data.recording) {
      return;
    }
    const action = this.data.voiceAction || "";
    if (action === "cancel") {
      // 取消：丢弃本次录音，不调用转写
      this._voiceCanceled = true;
      this._voiceStopping = false;
      this._voicePendingAction = "";
      this.stopVoiceCountdown();
      this.setData({ recording: false, transcribing: false, voiceAction: "" });
      this.showVoiceTabBar();
      try {
        if (this.recorder) {
          this.recorder.stop();
        }
      } catch (error) {
        // ignore: recording already stopped
      }
      return;
    }
    this._voicePendingAction = action === "edit" ? "edit" : "send";
    this.stopVoiceRecording();
  },

  // 录音被系统手势打断：取消本次录音
  onVoicePressCancel() {
    this._voicePressing = false;
    if (this.data.recording) {
      this._voiceCanceled = true;
      this._voiceStopping = false;
      this._voicePendingAction = "";
      this.stopVoiceCountdown();
      this.setData({ recording: false, transcribing: false, voiceAction: "" });
      this.showVoiceTabBar();
      try {
        this.recorder.stop();
      } catch (error) {
        // ignore: recording already stopped
      }
    }
  },

  stopVoiceRecording() {
    if (!this.recorder || this._voiceStopping) {
      return;
    }
    this._voiceStopping = true;
    this.stopVoiceCountdown();
    this.setData({ recording: false, transcribing: true, voiceAction: "" });
    try {
      this.recorder.stop();
    } catch (error) {
      this._voiceStopping = false;
      this._voicePendingAction = "";
      this.stopVoiceCountdown();
      this.setData({ recording: false, transcribing: false, voiceAction: "" });
      this.showVoiceTabBar();
      wx.showToast({ title: t("voiceFailed"), icon: "none" });
    }
  },

  cancelVoiceRecording() {
    if (!this.recorder) {
      return;
    }
    this._voiceCanceled = true;
    this._voiceStopping = false;
    this._voicePendingAction = "";
    this.stopVoiceCountdown();
    this.setData({ recording: false, transcribing: false, voiceAction: "" });
    this.showVoiceTabBar();
    try {
      this.recorder.stop();
    } catch (error) {
      // ignore: recording already stopped
    }
  },

  handleVoiceStop(res) {
    if (this._voiceDisposed) {
      return;
    }
    this.stopVoiceCountdown();
    // 录音到 60 秒被系统自动结束时手指还按着：按当前滑动选择（取消/编辑/发送）处理。
    if (!this._voicePendingAction && this.data.recording) {
      const action = this.data.voiceAction || "";
      if (action === "cancel") {
        this._voiceCanceled = true;
      } else {
        this._voicePendingAction = action === "edit" ? "edit" : "send";
      }
    }
    const canceled = this._voiceCanceled;
    this._voiceCanceled = false;
    this._voiceStopping = false;
    const tempFilePath = res.tempFilePath || "";
    const duration = Number(res.duration) || 0;
    if (canceled || !tempFilePath) {
      this._voicePendingAction = "";
      this.setData({ recording: false, transcribing: false, voiceAction: "" });
      this.showVoiceTabBar();
      return;
    }
    if (duration > 0 && duration < 400) {
      this._voicePendingAction = "";
      this.setData({ recording: false, transcribing: false, voiceAction: "" });
      this.showVoiceTabBar();
      wx.showToast({ title: t("voiceTooShort"), icon: "none" });
      return;
    }
    this.setData({ recording: false, transcribing: true, voiceAction: "" });
    this.transcribeRecordedVoice(tempFilePath);
  },

  handleVoiceError(err) {
    if (this._voiceDisposed) {
      return;
    }
    this._voiceStopping = false;
    this._voiceCanceled = false;
    this._voicePendingAction = "";
    this.stopVoiceCountdown();
    this.setData({ recording: false, transcribing: false, voiceAction: "" });
    this.showVoiceTabBar();
    const msg = (err && err.errMsg) || "";
    if (/auth|permission|deny/i.test(msg)) {
      this.promptVoicePermission();
      return;
    }
    wx.showToast({ title: t("voiceFailed"), icon: "none" });
  },

  async transcribeRecordedVoice(filePath) {
    // 未显式选择“编辑”时，松手默认走直接发送分支。
    const pendingAction = this._voicePendingAction || "send";
    this._voicePendingAction = "";
    try {
      const settings = getSettings();
      const locale = settings.locale === "en" ? "en-US" : "zh-CN";
      const data = await transcribeVoice(filePath, locale);
      const text = String((data && data.text) || "").trim();
      if (!text) {
        this.setData({ recording: false, transcribing: false, voiceAction: "" });
        this.showVoiceTabBar();
        wx.showToast({ title: t("voiceEmpty"), icon: "none" });
        return;
      }
      // 记住输入框里这段文字源自语音转写：发送后结束后仍还原回语音输入态。
      this._queryFromVoice = true;
      if (pendingAction === "edit" || this.data.streaming) {
        // 进入编辑（或回答生成中无法直接发送）：转写结果整体替换输入框原文字，供用户继续修改。
        this.cancelInputBlurTimer();
        this._inputFocusAt = Date.now();
        this._inputFocused = false;
        this._kbSeenOpen = false;
        this.setData({
          recording: false,
          transcribing: false,
          voiceAction: "",
          query: text,
          canSend: Boolean(text || this.data.images.length),
          voiceMode: false,
          inputActive: true,
          inputFocus: true
        });
        this.showVoiceTabBar();
        return;
      }
      // 原地松手直接发送：转写结果替换输入框原文字后直接作为问题发出。
      this.setData({
        recording: false,
        transcribing: false,
        voiceAction: "",
        voiceMode: false,
        inputActive: false,
        inputFocus: false,
        query: text,
        canSend: true
      });
      this.showVoiceTabBar();
      if (!this.data.loading && !this.data.loadingHistory) {
        // 标记本次由语音模式发起：回答结束/停止后要还原回语音输入界面。
        this.sendMessage(text, { fromVoice: true });
      }
    } catch (error) {
      this.setData({ recording: false, transcribing: false, voiceAction: "" });
      this.showVoiceTabBar();
      wx.showModal({
        title: t("voiceFailed"),
        content: (error && error.message) || "",
        showCancel: false
      });
    }
  },

  toggleHistory() {
    const open = !this.data.historyOpen;
    this.setData({ historyOpen: open, historyScrollIntoView: "" });
    if (open) {
      this.loadSessions();
      this.scrollToActiveHistory();
    }
  },

  closeHistory() {
    this.setData({ historyOpen: false, historyScrollIntoView: "", activeMenuId: "", menuUp: false, menuStyle: "" });
  },

  // 当前会话在长列表中定位：等抽屉展开/列表渲染后再滚动到对应项。
  scrollToActiveHistory() {
    const id = this.data.sessionId;
    if (!id) {
      return;
    }
    setTimeout(() => {
      if (!this.data.historyOpen) {
        return;
      }
      this.setData({ historyScrollIntoView: "" }, () => {
        this.setData({ historyScrollIntoView: `hist-${id}` });
      });
    }, 80);
  },

  noop() {},

  async loadSessions() {
    try {
      const response = await listSessions(1, 50);
      const prevSelected = this.data.sessions.reduce((map, item) => {
        map[item.id] = Boolean(item.selected);
        return map;
      }, {});
      const sessions = normalizeSessions(response).map((item) => ({
        id: item.id,
        title: item.title || item.name || t("sessionsEmpty"),
        isPinned: Boolean(item.is_pinned),
        selected: Boolean(prevSelected[item.id]),
        updatedAt: item.updated_at || "",
        createdAt: item.created_at || "",
        running: Boolean(this.jobs && this.jobs[item.id]),
        unread: Boolean(this.unreadSessions && this.unreadSessions[item.id])
      }));
      this.setData({ sessions, sessionGroups: buildSessionGroups(sessions) });
      if (this.data.historyOpen) {
        this.scrollToActiveHistory();
      }
    } catch (error) {
      // 列表加载失败不阻塞问答页
    }
  },

  // 生成任务开始/结束、会话被查看后，同步列表上的 loading 与未读圆点。
  syncSessionBadges() {
    const sessions = (this.data.sessions || []).map((item) => ({
      ...item,
      running: Boolean(this.jobs && this.jobs[item.id]),
      unread: Boolean(this.unreadSessions && this.unreadSessions[item.id])
    }));
    this.setData({ sessions, sessionGroups: buildSessionGroups(sessions) });
  },

  openHistorySession(event) {
    const id = event.currentTarget.dataset.id;
    if (!id) {
      return;
    }
    this.closeHistory();
    this.openSession(id);
  },

  onHistoryItemTap(event) {
    const id = event.currentTarget.dataset.id;
    if (this.data.batchMode) {
      this.toggleBatchSelect(event);
      return;
    }
    this.openHistorySession(event);
  },

  onToggleMenu(event) {
    const id = event.currentTarget.dataset.id;
    if (this.data.activeMenuId === id) {
      this.closeMenu();
      return;
    }
    const flat = [];
    this.data.sessionGroups.forEach((g) => g.items.forEach((s) => flat.push(s)));
    const idx = flat.findIndex((item) => item.id === id);
    const query = wx.createSelectorQuery().in(this);
    query.selectAll(".history-more").boundingClientRect();
    query.exec((res) => {
      const more = res[0] || [];
      const rect = more[idx];
      const sys = wx.getWindowInfo ? wx.getWindowInfo() : wx.getSystemInfoSync();
      const winW = sys.windowWidth;
      const winH = sys.windowHeight;
      const rpx = winW / 750;
      const menuH = 320 * rpx;
      let style = "";
      let menuUp = false;
      if (rect) {
        const right = winW - rect.right;
        const below = winH - rect.bottom;
        const above = rect.top;
        if (below >= menuH) {
          style = `right:${right}px;top:${rect.bottom}px;`;
        } else if (above >= menuH) {
          menuUp = true;
          style = `right:${right}px;bottom:${winH - rect.top}px;`;
        } else {
          style = `right:${right}px;top:${Math.max(8, winH - menuH - 8)}px;`;
        }
      }
      this.setData({ activeMenuId: id, menuUp, menuStyle: style });
    });
  },

  closeMenu() {
    this.setData({ activeMenuId: "", menuUp: false, menuStyle: "" });
  },

  onMenuAction(event) {
    const { id, action } = event.currentTarget.dataset;
    this.closeMenu();
    const target = this.data.sessions.find((item) => item.id === id);
    if (!target) return;
    if (action === "pin" || action === "unpin") {
      this.togglePinSession(target, action === "pin");
    } else if (action === "rename") {
      this.renameSessionById(target);
    } else if (action === "clearMessages") {
      this.clearMessagesById(target);
    } else if (action === "batchManage") {
      this.enterBatchMode();
    } else if (action === "delete") {
      this.deleteSessionById(target);
    }
  },

  async togglePinSession(target, pin) {
    try {
      if (pin) {
        await pinSession(target.id);
      } else {
        await unpinSession(target.id);
      }
      const sessions = this.data.sessions.map((item) =>
        item.id === target.id ? { ...item, isPinned: pin } : item
      );
      this.setData({ sessions, sessionGroups: buildSessionGroups(sessions) });
    } catch (error) {
      wx.showToast({ title: t("pinFailed"), icon: "none" });
    }
  },

  renameSessionById(target) {
    wx.showModal({
      title: t("renameTitle"),
      editable: true,
      placeholderText: t("renamePlaceholder"),
      content: target.title,
      success: async (res) => {
        if (!res.confirm) {
          return;
        }
        const title = (res.content || "").trim();
        if (!title) {
          return;
        }
        try {
          await renameSession(target.id, title);
          const sessions = this.data.sessions.map((item) =>
            item.id === target.id ? { ...item, title } : item
          );
          this.setData({ sessions, sessionGroups: buildSessionGroups(sessions) });
          if (this.data.sessionId === target.id) {
            this.setData({ chatTitle: title, currentTitle: title });
          }
        } catch (error) {
          wx.showToast({ title: t("renameFailed"), icon: "none" });
        }
      }
    });
  },

  clearMessagesById(target) {
    wx.showModal({
      title: t("clearMessages"),
      content: t("clearMessagesConfirm"),
      success: async (res) => {
        if (!res.confirm) return;
        try {
          await clearSessionMessages(target.id);
          this.abortJob(target.id);
          if (this.data.sessionId === target.id) {
            this.setData({ messages: [], lastQuery: "" });
          }
          wx.showToast({ title: t("clearMessagesSuccess"), icon: "success" });
        } catch (error) {
          wx.showToast({ title: t("clearMessagesFailed"), icon: "none" });
        }
      }
    });
  },

  deleteSessionById(target) {
    wx.showModal({
      title: t("deleteSessionText"),
      content: t("deleteSessionConfirm"),
      confirmColor: "#d92d20",
      success: async (res) => {
        if (!res.confirm) {
          return;
        }
        try {
          await deleteSession(target.id);
          // 删掉的会话若仍在后台生成，一并停掉，避免任务继续写已删除的数据。
          this.abortJob(target.id);
          const sessions = this.data.sessions.filter((item) => item.id !== target.id);
          this.setData({ sessions, sessionGroups: buildSessionGroups(sessions) });
          if (this.data.sessionId === target.id) {
            this.newChat();
          }
          wx.showToast({ title: t("sessionDeleted"), icon: "success" });
        } catch (error) {
          wx.showToast({ title: t("deleteFailed"), icon: "none" });
        }
      }
    });
  },

  enterBatchMode() {
    const sessions = this.data.sessions.map((item) => ({ ...item, selected: false }));
    this.setData({ batchMode: true, batchSelected: [], sessions, activeMenuId: "", menuUp: false, menuStyle: "" });
  },

  exitBatchMode() {
    // 退出多选时同步清掉列表项的 selected，否则 history-item 的选中底色会残留。
    const sessions = this.data.sessions.map((item) => ({ ...item, selected: false }));
    this.setData({
      batchMode: false,
      batchSelected: [],
      sessions,
      sessionGroups: buildSessionGroups(sessions)
    });
  },

  toggleBatchSelect(event) {
    const id = event.currentTarget.dataset.id;
    const selected = [...this.data.batchSelected];
    const idx = selected.indexOf(id);
    if (idx >= 0) {
      selected.splice(idx, 1);
    } else {
      selected.push(id);
    }
    const sessions = this.data.sessions.map((item) => ({
      ...item,
      selected: selected.includes(item.id)
    }));
    this.setData({
      batchSelected: selected,
      sessions,
      sessionGroups: buildSessionGroups(sessions)
    });
  },

  toggleSelectAll() {
    const sessions = this.data.sessions;
    const allIds = sessions.map((item) => item.id);
    const validSelected = this.data.batchSelected.filter((id) => allIds.includes(id));
    const allSelected = allIds.length > 0 && validSelected.length === allIds.length;
    const next = allSelected ? [] : allIds.slice();
    const nextSessions = sessions.map((item) => ({
      ...item,
      selected: next.includes(item.id)
    }));
    this.setData({
      batchSelected: next,
      sessions: nextSessions,
      sessionGroups: buildSessionGroups(nextSessions)
    });
  },

  async batchDelete() {
    const ids = this.data.batchSelected;
    if (!ids.length) return;
    wx.showModal({
      title: t("batchDelete"),
      content: t("batchDeleteConfirm", { count: ids.length }),
      confirmColor: "#d92d20",
      success: async (res) => {
        if (!res.confirm) return;
        try {
          await batchDeleteSessions(ids);
          ids.forEach((id) => this.abortJob(id));
          const sessions = this.data.sessions
            .filter((item) => !ids.includes(item.id))
            .map((item) => ({ ...item, selected: false }));
          this.setData({
            sessions,
            sessionGroups: buildSessionGroups(sessions),
            batchSelected: [],
            batchMode: false
          });
          if (ids.includes(this.data.sessionId)) {
            this.newChat();
          }
          wx.showToast({ title: t("batchDeleteSuccess"), icon: "success" });
        } catch (error) {
          wx.showToast({ title: t("batchDeleteFailed"), icon: "none" });
        }
      }
    });
  },

  newChat() {
    this.setData({
      sessionId: "",
      messages: [],
      query: "",
      loading: false,
      loadingHistory: false,
      streaming: false,
      scrollToId: "",
      stickToBottom: true,
      hasMoreHistory: false,
      loadingOlder: false,
      lastQuery: "",
      currentTitle: "",
      images: [],
      historyOpen: false,
      activeMenuId: "",
      menuUp: false,
      menuStyle: "",
      voiceMode: false,
      inputActive: false,
      inputFocus: false,
      keyboardOpen: false,
      recording: false,
      transcribing: false
    });
    this._keyboardHeight = 0;
    this._inputFocused = false;
    this._kbSeenOpen = false;
    this.cancelInputBlurTimer();
    this._oldestCursor = "";
    this._loadingOlder = false;
    this._olderLoadArmedAt = 0;
    this._queryFromVoice = false;
  },

  // 切回一个仍在生成（或刚生成了答案）的会话时，把后台任务的答案挂到对应的助手气泡上。
  attachJobToMessages(job, messages) {
    const content = job.answer || "";
    const html = content.trim() ? renderMarkdown(content) : "";
    const pending = !job.finished && !content.trim();
    let index = -1;
    // 1) 优先按后端 assistant message id 匹配
    if (job.assistantMessageId) {
      index = messages.findIndex(
        (m) => !m.isUser && m.messageId && m.messageId === job.assistantMessageId
      );
    }
    // 2) 其次认领最后一条尚未完成的占位回答（is_completed=false 或内容为空）
    if (index < 0) {
      for (let i = messages.length - 1; i >= 0; i -= 1) {
        const m = messages[i];
        if (m.isUser) {
          break;
        }
        if (m.completed === false || !String(m.content || "").trim()) {
          index = i;
        }
        break;
      }
    }
    if (index >= 0) {
      const target = messages[index];
      // 接管后沿用该气泡的 id，后台 chunk 继续回写时按当前 messages 就能定位。
      job.localAssistantId = target.id;
      messages[index] = {
        ...target,
        content,
        html,
        pending,
        error: Boolean(job.error),
        timeText: job.finished ? formatMessageTime(new Date()) : ""
      };
      return;
    }
    // 3) 历史里还没落库本轮消息：按后台任务补上用户问题和助手气泡
    const last = messages[messages.length - 1];
    const queryText = String(job.query || "").trim();
    if (!last || !last.isUser || String(last.content || "").trim() !== queryText) {
      const userMsg = this.buildLocalMessage({
        role: "user",
        isUser: true,
        content: job.query || "",
        error: false,
        pending: false,
        sessionId: job.sessionId,
        imageList: []
      });
      job.localUserId = userMsg.id;
      messages.push(userMsg);
    }
    const assistantMsg = this.buildLocalMessage({
      role: "assistant",
      isUser: false,
      content,
      error: Boolean(job.error),
      pending,
      timeText: job.finished ? formatMessageTime(new Date()) : "",
      sessionId: job.sessionId,
      messageId: job.assistantMessageId || ""
    });
    job.localAssistantId = assistantMsg.id;
    messages.push(assistantMsg);
  },

  scrollToBottom() {
    this.setData({ scrollTop: 999999 });
  },

  async openSession(sessionId) {
    if (!sessionId) {
      return;
    }
    // 切换会话不中止任何正在生成的回答：后台任务按 sessionId 独立运行。
    const target = this.data.sessions.find((item) => item.id === sessionId);
    const job = this.jobs ? this.jobs[sessionId] : null;
    // 用户点开会话即视为已查看，清掉未读圆点。
    if (this.unreadSessions && this.unreadSessions[sessionId]) {
      delete this.unreadSessions[sessionId];
      this.syncSessionBadges();
    }
    this._oldestCursor = "";
    this._loadingOlder = false;
    this.setData({
      sessionId,
      loadingHistory: true,
      loading: false,
      streaming: Boolean(job && !job.finished),
      hasMoreHistory: false,
      loadingOlder: false,
      currentTitle: (target && target.title) || ""
    });
    try {
      // 首屏只取最新 3 轮（多取一点用于确定轮次边界和是否还有更早消息）。
      const response = await loadMessages(sessionId, INITIAL_FETCH_LIMIT);
      // 打开会话期间用户可能已切走，丢弃过期响应，避免串会话。
      if (this.data.sessionId !== sessionId) {
        return;
      }
      const raw = normalizeMessageList(response);
      const visibleStart = latestRoundsStartIndex(raw, INITIAL_VISIBLE_ROUNDS);
      const visibleRaw = raw.slice(visibleStart);
      const messages = visibleRaw.map(toViewMessage);
      // 该会话仍有后台生成任务：把已生成的答案挂回占位气泡，后续 chunk 继续写入。
      if (job) {
        this.attachJobToMessages(job, messages);
      }
      const hasMoreHistory = visibleStart > 0 || raw.length >= INITIAL_FETCH_LIMIT;
      this._oldestCursor = visibleRaw.length ? visibleRaw[0].created_at || "" : "";
      // 打开后短时间内禁止顶部懒加载，避免首屏滚动到底部的过程误触发。
      this._olderLoadArmedAt = Date.now() + 600;
      this._fillLoop = 0;
      this.setData({
        messages,
        streaming: Boolean(this.jobs && this.jobs[sessionId]),
        hasMoreHistory: hasMoreHistory && Boolean(this._oldestCursor),
        scrollToId: "",
        scrollTop: 0,
        stickToBottom: true
      }, () => {
        setTimeout(() => this.scrollToBottom(), 200);
        setTimeout(() => this.scrollToBottom(), 450);
        setTimeout(() => this.fillViewportIfNeeded(sessionId), 500);
      });
      this.resolveMessageImages(messages);
    } catch (error) {
      wx.showModal({
        title: t("loadHistoryFailed"),
        content: (error && error.message) || "",
        showCancel: false
      });
    } finally {
      this.setData({ loadingHistory: false });
    }
  },

  // 向上滚动触发懒加载：按游标（当前最早一条消息的 created_at）向前取一批更早消息，
  // 前置到列表并补偿 scrollTop，用户视觉位置不跳动。
  async loadOlderMessages() {
    const sessionId = this.data.sessionId;
    const cursor = this._oldestCursor;
    if (!sessionId || !cursor || !this.data.hasMoreHistory) {
      return;
    }
    if (this._loadingOlder || this.data.loadingOlder) {
      return;
    }
    this._loadingOlder = true;
    this.setData({ loadingOlder: true });
    const prevMetrics = this._scrollMetrics || { scrollTop: 0, scrollHeight: 0 };
    try {
      const response = await loadMessages(sessionId, OLDER_FETCH_LIMIT, cursor);
      if (this.data.sessionId !== sessionId) {
        return;
      }
      const raw = normalizeMessageList(response);
      if (!raw.length) {
        this._oldestCursor = "";
        this.setData({ hasMoreHistory: false });
        return;
      }
      const olderMessages = raw.map(toViewMessage);
      const current = Array.isArray(this.data.messages) ? this.data.messages : [];
      const merged = [...olderMessages, ...current];
      const earliest = raw[0];
      this._oldestCursor = (earliest && earliest.created_at) || "";
      const hasMoreHistory = raw.length >= OLDER_FETCH_LIMIT && Boolean(this._oldestCursor);
      // 插入并补偿滚动位置期间不重复触发，防止连续拉取。
      this._olderLoadArmedAt = Date.now() + 400;
      this.setData({
        messages: merged,
        hasMoreHistory,
        scrollTop: prevMetrics.scrollTop
      }, () => {
        // 渲染完成后按新增内容高度补偿 scrollTop，保持当前阅读位置。
        wx.createSelectorQuery().in(this)
          .select(".message-scroll")
          .fields({ scrollOffset: true })
          .exec((res) => {
            const info = res && res[0];
            if (!info || this.data.sessionId !== sessionId) {
              return;
            }
            const delta = info.scrollHeight - prevMetrics.scrollHeight;
            if (delta > 0) {
              this.setData({ scrollTop: prevMetrics.scrollTop + delta });
            }
            this.fillViewportIfNeeded(sessionId);
          });
      });
      this.resolveMessageImages(olderMessages);
    } catch (error) {
      // 懒加载失败保留当前位置，下次滚动到顶部可重试。
    } finally {
      this._loadingOlder = false;
      this.setData({ loadingOlder: false });
    }
  },

  // 若首批消息不足以撑满屏幕（无法滚动），自动再取一批更早消息，直到可滚动或没有更早记录。
  fillViewportIfNeeded(sessionId) {
    if (!sessionId || this.data.sessionId !== sessionId || !this.data.hasMoreHistory) {
      return;
    }
    if ((this._fillLoop || 0) >= 8) {
      return;
    }
    wx.createSelectorQuery().in(this)
      .select(".message-scroll")
      .fields({ size: true, scrollOffset: true })
      .exec((res) => {
        const info = res && res[0];
        if (!info || this.data.sessionId !== sessionId || !this.data.hasMoreHistory) {
          return;
        }
        if (info.scrollHeight <= info.height + 2) {
          this._fillLoop = (this._fillLoop || 0) + 1;
          this.loadOlderMessages();
        }
      });
  },

  // 不可变更新某条消息里的某张图片状态，整体写回 messages。
  // 避免使用 messages.x.imageList.y.xxx 深层数字路径 setData——
  // 该写法在部分基础库会把 messages 数组退化成普通对象，导致列表整体不渲染。
  patchMessageImage(messageId, imgIndex, patch) {
    const col = Number(imgIndex);
    if (!messageId || !Number.isInteger(col) || col < 0) return;
    const current = Array.isArray(this.data.messages) ? this.data.messages : [];
    const row = current.findIndex((item) => item && item.id === messageId);
    if (row < 0) return;
    const msg = current[row];
    if (!msg || !Array.isArray(msg.imageList) || !msg.imageList[col]) return;
    const messages = current.slice();
    const imageList = msg.imageList.slice();
    imageList[col] = { ...imageList[col], ...patch };
    messages[row] = { ...msg, imageList };
    this.setData({ messages });
  },

  // 异步把历史消息里的图片句柄下载为本地临时路径并回填气泡；失败标记失败占位。
  // 全部按消息 id 定位回写，异步回调回来时即使已切换会话也不会写错消息。
  resolveMessageImages(messages) {
    messages.forEach((msg) => {
      if (!msg.imageList || !msg.imageList.length) return;
      const sessionId = msg.sessionId || this.data.sessionId;
      const messageId = msg.messageId;
      if (!sessionId || !messageId) return;
      msg.imageList.forEach((img, idx) => {
        fetchMessageImage(sessionId, messageId, img.handle).then((localPath) => {
          if (localPath) {
            this.patchMessageImage(msg.id, idx, { localPath, failed: false });
          } else {
            this.patchMessageImage(msg.id, idx, { failed: true });
          }
        }).catch(() => {
          this.patchMessageImage(msg.id, idx, { failed: true });
        });
      });
    });
  },

  // 点击气泡图片全屏预览，支持当前消息内多图左右切换。
  onPreviewImage(event) {
    const { url, list } = event.currentTarget.dataset;
    const urls = (list || []).map((img) => img && img.localPath).filter(Boolean);
    if (!urls.length) return;
    wx.previewImage({ current: url, urls });
  },

  onImageError(event) {
    const { id, idx, url } = event.currentTarget.dataset;
    console.warn("[msg-img] image load failed", url);
    if (!id || idx === undefined || idx === null) return;
    this.patchMessageImage(id, idx, { failed: true });
  },

  async ensureSession() {
    if (this.data.sessionId) {
      return this.data.sessionId;
    }

    const settings = getSettings();
    const response = await createSession(settings.selectedKnowledgeBaseId);
    const sessionId = response && response.data ? response.data.id : response.id;
    if (!sessionId) {
      throw new Error(t("sessionIdMissing"));
    }
    // 创建期间用户可能已切到别的会话，此时不再覆盖当前会话。
    if (!this.data.sessionId) {
      this.setData({ sessionId });
    }
    return sessionId;
  },

  buildLocalMessage(message) {
    const id = `local-${Date.now()}-${Math.random().toString(16).slice(2)}`;
    const createdAt = message.createdAt || new Date().toISOString();
    const isUser = Boolean(message.isUser);
    // 回答进行中不显示时间，等流结束/中断拿到完成时刻再补 timeText。
    const timeText =
      message.timeText !== undefined
        ? message.timeText
        : isUser
          ? formatMessageTime(createdAt)
          : "";
    const withHtml = {
      ...message,
      id,
      createdAt,
      timeText
    };
    if (typeof withHtml.content === "string" && !withHtml.isUser) {
      withHtml.html = withHtml.content.trim()
        ? renderMarkdown(withHtml.content)
        : "";
    }
    return withHtml;
  },

  appendMessage(message) {
    const withHtml = this.buildLocalMessage(message);
    const current = Array.isArray(this.data.messages) ? this.data.messages : [];
    const next = [...current, withHtml];
    const patch = { messages: next };
    if (this.data.stickToBottom) {
      patch.scrollTop = 999999;
    }
    this.setData(patch);
    return withHtml.id;
  },

  updateMessage(id, patch) {
    const nextPatch = { ...patch };
    const current = Array.isArray(this.data.messages) ? this.data.messages : [];
    if (typeof patch.content === "string") {
      const target = current.find((item) => item.id === id);
      if (target && !target.isUser) {
        nextPatch.html = patch.content.trim()
          ? renderMarkdown(patch.content)
          : "";
      }
    }
    const messages = current.map((item) =>
      item.id === id ? { ...item, ...nextPatch } : item
    );
    const next = { messages };
    if (this.data.stickToBottom) {
      next.scrollTop = 999999;
    }
    this.setData(next);
  },

  // ---- 会话级流式任务管理 ----
  // 每个会话的生成任务相互独立：切换到其他会话不终止它，后台继续累积答案并写回自己的会话。

  clearJobTimer(job) {
    if (job && job.renderTimer) {
      clearTimeout(job.renderTimer);
      job.renderTimer = null;
    }
  },

  createStreamJob(sessionId, query, localAssistantId) {
    return {
      sessionId,
      query: query || "",
      localUserId: "",
      localAssistantId: localAssistantId || "",
      assistantMessageId: "",
      answer: "",
      streamError: "",
      streamTask: null,
      parser: null,
      renderTimer: null,
      finished: false,
      aborted: false,
      error: false
    };
  },

  // 节流：答案增量只累加，按固定间隔统一更新一次当前会话的气泡显示。
  scheduleJobRender(job) {
    if (!job || job.renderTimer) {
      return;
    }
    if (this.jobs[job.sessionId] !== job) {
      return;
    }
    job.renderTimer = setTimeout(() => {
      job.renderTimer = null;
      this.renderJob(job);
    }, STREAM_RENDER_INTERVAL);
  },

  // 把后台任务当前累积的答案写到当前正在查看的会话气泡上；若用户看着别的会话则只累积不渲染。
  renderJob(job) {
    if (!job || this.data.sessionId !== job.sessionId) {
      return;
    }
    const current = Array.isArray(this.data.messages) ? this.data.messages : [];
    const index = current.findIndex((item) => item && item.id === job.localAssistantId);
    if (index < 0) {
      return;
    }
    const answer = job.answer || "";
    const html = answer.trim() ? renderMarkdown(answer) : "";
    const messages = current.slice();
    messages[index] = {
      ...current[index],
      content: answer,
      html,
      pending: !answer.trim(),
      error: false
    };
    const patch = { messages };
    if (this.data.stickToBottom) {
      patch.scrollTop = 999999;
    }
    this.setData(patch);
  },

  // 任务完成（正常/失败）：用户正在查看则写回气泡；不在该会话则标记未读圆点。
  finishJob(job, errorMessage) {
    if (!job || this.jobs[job.sessionId] !== job) {
      return;
    }
    this.clearJobTimer(job);
    const answer = job.answer || "";
    const errText = (errorMessage || job.streamError || "").trim();
    let content = answer;
    let isError = false;
    if (errText) {
      content = answer.trim() ? `${answer}\n\n${errText}` : errText;
      isError = true;
    }
    if (!content.trim()) {
      content = t("answerFailed");
      isError = true;
    }
    job.finished = true;
    job.error = isError;
    delete this.jobs[job.sessionId];

    if (this.data.sessionId === job.sessionId) {
      const current = Array.isArray(this.data.messages) ? this.data.messages : [];
      const index = current.findIndex((item) => item && item.id === job.localAssistantId);
      if (index >= 0) {
        const html = content.trim() ? renderMarkdown(content) : "";
        const messages = current.slice();
        messages[index] = {
          ...current[index],
          content,
          html,
          pending: false,
          error: isError,
          timeText: formatMessageTime(new Date())
        };
        const patch = { messages };
        if (this.data.stickToBottom) {
          patch.scrollTop = 999999;
        }
        this.setData(patch);
      }
      this.setData({ loading: false, streaming: false }, () => {
        this.restoreComposerAfterStreaming(job);
      });
    } else {
      // 用户已离开该会话：回答已完成但未查看，列表显示未读圆点。
      this.unreadSessions[job.sessionId] = true;
    }
    this.syncSessionBadges();
  },

  // 用户主动停止某个会话的生成（只作用于指定会话，不影响其他会话的后台任务）。
  abortJob(sessionId) {
    const job = sessionId && this.jobs ? this.jobs[sessionId] : null;
    if (!job) {
      return;
    }
    job.aborted = true;
    this.clearJobTimer(job);
    if (sessionId && job.assistantMessageId) {
      stopSession(sessionId, job.assistantMessageId).catch((err) => {
        console.error("[stop] notify backend failed", err);
      });
    }
    if (job.streamTask && typeof job.streamTask.abort === "function") {
      job.streamTask.abort();
    }
    delete this.jobs[sessionId];
    if (this.data.sessionId === sessionId) {
      const current = Array.isArray(this.data.messages) ? this.data.messages : [];
      const answer = job.answer || "";
      const messages = current.map((item) => {
        if (item.id === job.localAssistantId) {
          return {
            ...item,
            content: answer || item.content,
            html: answer.trim() ? renderMarkdown(answer) : item.html,
            pending: false,
            timeText: item.timeText || formatMessageTime(new Date())
          };
        }
        return item.pending ? { ...item, pending: false } : item;
      });
      this.setData({ messages, loading: false, streaming: false }, () => {
        this.restoreComposerAfterStreaming(job);
      });
    }
    this.syncSessionBadges();
  },

  abortStream() {
    this.abortJob(this.data.sessionId);
  },

  abortAllStreams() {
    Object.keys(this.jobs || {}).forEach((sid) => this.abortJob(sid));
  },

  onMessageScroll(e) {
    const { scrollTop, scrollHeight } = e.detail;
    this._scrollMetrics = { scrollTop: scrollTop || 0, scrollHeight: scrollHeight || 0 };
    if (
      typeof scrollTop === "number" &&
      scrollTop <= LAZY_LOAD_TOP_THRESHOLD &&
      this.data.hasMoreHistory &&
      Date.now() >= (this._olderLoadArmedAt || 0)
    ) {
      this.loadOlderMessages();
    }
    const ensureHeight = () => {
      if (this.data.scrollViewHeight > 0) {
        return Promise.resolve(this.data.scrollViewHeight);
      }
      return new Promise((resolve) => {
        wx.createSelectorQuery().in(this)
          .select(".message-scroll")
          .boundingClientRect((rect) => {
            const h = rect ? rect.height : 0;
            this.setData({ scrollViewHeight: h });
            resolve(h);
          })
          .exec();
      });
    };
    ensureHeight().then((height) => {
      const nearBottom = height > 0 && scrollHeight - scrollTop - height <= 100;
      if (nearBottom !== this.data.stickToBottom) {
        this.setData({ stickToBottom: nearBottom });
      }
    });
  },

  onSendOrStop() {
    if (this.data.transcribing) {
      return;
    }
    if (this.data.recording) {
      this.stopVoiceRecording();
      return;
    }
    if (this.data.streaming) {
      this.abortStream();
      return;
    }
    this.ask();
  },

  async copyMessage(event) {
    const id = event.currentTarget.dataset.id;
    const current = Array.isArray(this.data.messages) ? this.data.messages : [];
    const msg = current.find((item) => item.id === id);
    if (!msg) {
      return;
    }
    let text = String(msg.content || "");
    if (!text.trim() && msg.html) {
      text = stripHtml(msg.html);
    }
    if (!text.trim()) {
      wx.showToast({ title: "暂无内容可复制", icon: "none" });
      return;
    }
    wx.setClipboardData({
      data: String(text),
      fail: (err) => {
        const reason = (err && err.errMsg) || "unknown";
        console.warn("[copy] clipboard failed", reason, "len=", text.length);
        wx.showModal({ title: "复制失败", content: reason, showCancel: false });
      }
    });
  },

  async ask() {
    const query = this.data.query.trim();
    if ((!query && this.data.images.length === 0) || this.data.loading || this.data.loadingHistory) {
      return;
    }
    await this.sendMessage(query);
  },

  // 复制按钮旁的刷新图标：把该回答对应的原始问题重新发送一遍（追加新一轮问答）。
  async resendMessage(event) {
    if (this.data.loading || this.data.streaming || this.data.loadingHistory) {
      return;
    }
    const id = event.currentTarget.dataset.id;
    const current = Array.isArray(this.data.messages) ? this.data.messages : [];
    const index = current.findIndex((item) => item.id === id);
    if (index < 0) {
      return;
    }
    let query = "";
    for (let i = index - 1; i >= 0; i -= 1) {
      if (current[i] && current[i].isUser) {
        query = String(current[i].content || "").trim();
        break;
      }
    }
    if (!query) {
      return;
    }
    await this.sendMessage(query, { resend: true });
  },

  async sendMessage(query, options = {}) {
    const startSessionId = this.data.sessionId;
    // 当前会话已有正在生成的回答时不重复发起（发送按钮此时是停止按钮，这里兜底）。
    if (startSessionId && this.jobs[startSessionId]) {
      return;
    }

    const settings = getSettings();
    // 重新发送时不使用、也不清空输入框里尚未发送的图片。
    const pendingImages = options.resend ? [] : this.data.images;
    // 记住本轮内容的最初来源：语音转写填入的文字（或语音直发）结束后要还原回语音输入态。
    const fromVoiceSource = !options.resend && Boolean(options.fromVoice || this._queryFromVoice);
    if (!options.resend) {
      this._queryFromVoice = false;
    }

    if (!options.resend && typeof wx.hideKeyboard === "function") {
      wx.hideKeyboard({ fail: () => {} });
      this._keyboardHeight = 0;
    }
    if (!options.resend) {
      this._inputFocused = false;
      this._kbSeenOpen = false;
      this.cancelInputBlurTimer();
    }

    this.setData({
      query: options.resend ? this.data.query : "",
      canSend: false,
      loading: true,
      streaming: true,
      stickToBottom: true,
      lastQuery: query,
      images: options.resend ? this.data.images : [],
      inputActive: options.resend ? this.data.inputActive : false,
      inputFocus: false,
      keyboardOpen: options.resend ? this.data.keyboardOpen : false
    });

    // 无论普通发送还是重新发送，都先显示用户问题，保证与后面的回答配对。
    const userMessageId = this.appendMessage({
      role: "user",
      isUser: true,
      content: query,
      error: false,
      pending: false,
      imageList: pendingImages.map((img) => ({
        handle: "",
        localPath: (img && img.data) || ""
      }))
    });

    const assistantMessageId = this.appendMessage({
      role: "assistant",
      isUser: false,
      content: "",
      error: false,
      pending: true
    });

    // 新建会话：先创建会话再绑定任务；创建失败则撤回本轮气泡。
    let sessionId = startSessionId;
    if (!sessionId) {
      try {
        sessionId = await this.ensureSession();
      } catch (error) {
        const current = Array.isArray(this.data.messages) ? this.data.messages : [];
        const messages = current.filter(
          (item) => item.id !== userMessageId && item.id !== assistantMessageId
        );
        this.setData({ messages });
        if (this.data.sessionId === startSessionId) {
          this.setData({ loading: false, streaming: false });
        }
        wx.showToast({
          title: (error && error.message) || t("answerFailed"),
          icon: "none"
        });
        return;
      }
      // 创建期间用户已切到别的会话：撤回本轮气泡，放弃本轮发送。
      if (this.data.sessionId !== sessionId) {
        const current = Array.isArray(this.data.messages) ? this.data.messages : [];
        const messages = current.filter(
          (item) => item.id !== userMessageId && item.id !== assistantMessageId
        );
        this.setData({ messages });
        return;
      }
    }

    // 每个会话一个独立任务：切换会话后任务继续跑，完成后写回自己的会话。
    const job = this.createStreamJob(sessionId, query, assistantMessageId);
    job.localUserId = userMessageId;
    // 记录发起时的输入方式：语音来源（语音直发/语音转写填入后发送）结束后还原语音输入态。
    job.resumeVoiceMode = fromVoiceSource;
    this.jobs[sessionId] = job;
    this.syncSessionBadges();

    try {
      job.parser = createSSEParser((event) => {
        if (job.aborted || this.jobs[job.sessionId] !== job) {
          return;
        }
        const extracted = extractStreamEvent(event);
        if (!extracted) {
          return;
        }
        if (extracted.assistantId) {
          job.assistantMessageId = extracted.assistantId;
        }
        if (extracted.kind === "error") {
          // 不在流回调里抛异常（同步回调抛出的错误传不回 sendMessage 的 catch），
          // 先记下后端返回的错误信息，流结束后展示给用户。
          job.streamError = String(extracted.content || "").trim();
          return;
        }
        // 仅累积最终答案；思考过程与工具步骤不在小程序展示。
        if (extracted.kind === "answer" && extracted.content) {
          job.answer += extracted.content;
          this.scheduleJobRender(job);
        }
      });

      const stream = streamKnowledgeChat(
        sessionId,
        query,
        settings.selectedKnowledgeBaseId,
        {
          onChunk: (chunk) => {
            if (job.aborted || this.jobs[job.sessionId] !== job || !job.parser) {
              return;
            }
            job.parser.feed(chunk);
          }
        },
        pendingImages
      );
      job.streamTask = stream;

      const rawResponse = await stream.promise;
      // 任务已被用户停止/替换：不再收尾。
      if (job.aborted || this.jobs[job.sessionId] !== job) {
        return;
      }
      job.parser.flush();
      if (!job.answer && typeof rawResponse === "string") {
        job.answer = collectAnswerFromSSE(rawResponse);
      }
      if (!job.answer) {
        job.answer = typeof rawResponse === "string" ? rawResponse : "";
      }
      this.finishJob(job, "");
    } catch (error) {
      if (job.aborted || this.jobs[job.sessionId] !== job) {
        return;
      }
      const message = (error && error.message) || t("answerFailed");
      this.finishJob(job, message);
    }
  }
});
