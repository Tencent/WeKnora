const { getSettings, saveSettings } = require("./config");

const MESSAGES = {
  zh: {
    tabKnowledge: "知识库",
    tabChat: "问答",
    tabSettings: "设置",
    navKnowledge: "知识库",
    navChat: "问答",
    navSettings: "设置",
    knowledgeTitle: "WeKnora 知识库",
    knowledgeSubtitle: "在微信中选择知识库，导入网页或提问。",
    needsSettings: "请先配置 WeKnora API 地址和 API Key，再加载知识库。",
    openSettings: "打开设置",
    knowledgeBase: "知识库",
    tapToSelect: "点击选择",
    refreshKnowledgeBases: "刷新知识库列表",
    urlLabel: "网页链接",
    urlPlaceholder: "https://github.com/Tencent/WeKnora",
    importUrl: "导入链接",
    loadedKnowledgeBases: "已加载 {count} 个知识库。",
    noKnowledgeBases: "未找到知识库。",
    loadFailed: "加载失败",
    imported: "导入成功",
    importFailed: "导入失败",
    chatTitle: "知识问答",
    chatSubtitle: "向当前选中的 WeKnora 知识库提问。",
    question: "问题",
    questionPlaceholder: "发消息或按住说话...",
    askWeKnora: "向 WeKnora 提问",
    answer: "回答",
    chatFailed: "问答失败",
    sessionIdMissing: "会话接口未返回 session id。",
    questionPlaceholderActive: "发消息...",
    voiceInput: "语音输入",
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
    voiceCountdownTip: "还可说 {count} 秒",
    voiceRemainPrefix: "剩余 ",
    voiceRemainSuffix: " 秒",
    voiceRecordingLabel: "结束录音",
    voiceRecording: "正在录音，点击喇叭结束",
    voiceTranscribing: "正在识别语音…",
    voiceTooShort: "说话时间太短",
    voiceEmpty: "没听清，请再说一次",
    voiceFailed: "语音识别失败",
    voicePermissionTitle: "需要麦克风权限",
    voicePermissionContent: "请在设置中允许使用麦克风，以使用语音输入",
    voiceGoSettings: "去设置",
    settingsTitle: "连接 WeKnora",
    settingsSubtitle: "填写 WeKnora API 地址与租户 API Key。",
    apiBaseUrl: "API 地址",
    apiBaseUrlPlaceholder: "https://your-weknora.example.com",
    apiKey: "API Key",
    apiKeyPlaceholder: "sk-...",
    language: "界面语言",
    languageZh: "中文",
    languageEn: "English",
    saveSettings: "保存设置",
    saved: "已保存",
    missingBaseUrl: "请先配置 WeKnora API 地址。",
    missingApiKey: "请先配置 WeKnora API Key。",
    historyText: "历史会话",
    historyEntry: "对话记录",
    newChatText: "新会话",
    newChatEntry: "新建会话",
    rename: "改名",
    delete: "删除",
    renameTitle: "重命名会话",
    renamePlaceholder: "请输入会话名称",
    renameFailed: "改名失败",
    deleteFailed: "删除失败",
    sessionRenamed: "已改名",
    sendingText: "发送中…",
    generatingText: "正在思考…",
    stopText: "停止",
    copied: "已复制",
    answerFailed: "回答失败，请稍后重试。",
    noMessages: "还没有对话记录，输入问题开始提问。",
    loadHistoryFailed: "历史消息加载失败",
    sessionsTitle: "历史会话",
    sessionsEmpty: "暂无历史会话",
    loadSessionsFailed: "会话列表加载失败",
    deleteSessionText: "删除",
    deleteSessionConfirm: "确定删除这个会话吗？删除后不可恢复。",
    sessionDeleted: "会话已删除",
    pinned: "已置顶",
    groupToday: "今天",
    groupYesterday: "昨天",
    groupLast7Days: "近7天",
    groupLast30Days: "近30天",
    groupLastYear: "近1年",
    groupEarlier: "更早",
    pin: "置顶",
    unpin: "取消置顶",
    pinFailed: "置顶操作失败",
    renameSession: "修改标题",
    clearMessages: "清空消息",
    clearMessagesConfirm: "确定清空这个会话的全部消息吗？",
    clearMessagesSuccess: "消息已清空",
    clearMessagesFailed: "清空消息失败",
    batchManage: "批量管理",
    batchSelectAll: "全选",
    batchCancel: "取消",
    batchDelete: "删除",
    batchDeleteConfirm: "确定删除选中的 {count} 条对话吗？删除后无法恢复。",
    batchDeleteSuccess: "已删除",
    batchDeleteFailed: "删除失败",
    deleteRecord: "删除记录",
    appName: "WeKnora"
  },
  en: {
    tabKnowledge: "Knowledge",
    tabChat: "Chat",
    tabSettings: "Settings",
    navKnowledge: "Knowledge",
    navChat: "Chat",
    navSettings: "Settings",
    knowledgeTitle: "WeKnora Knowledge",
    knowledgeSubtitle: "Import a web page into a selected knowledge base from WeChat.",
    needsSettings: "Configure the WeKnora API base URL and API key before loading knowledge bases.",
    openSettings: "Open Settings",
    knowledgeBase: "Knowledge Base",
    tapToSelect: "Tap to select",
    refreshKnowledgeBases: "Refresh knowledge bases",
    urlLabel: "URL",
    urlPlaceholder: "https://github.com/Tencent/WeKnora",
    importUrl: "Import URL",
    loadedKnowledgeBases: "Loaded {count} knowledge bases.",
    noKnowledgeBases: "No knowledge bases found.",
    loadFailed: "Load failed",
    imported: "Imported",
    importFailed: "Import failed",
    chatTitle: "Knowledge Chat",
    chatSubtitle: "Ask the selected WeKnora knowledge base.",
    question: "Question",
    questionPlaceholder: "Message or hold to talk...",
    askWeKnora: "Ask WeKnora",
    answer: "Answer",
    chatFailed: "Chat failed",
    sessionIdMissing: "The session API did not return a session id.",
    questionPlaceholderActive: "Message...",
    voiceInput: "Voice input",
    voiceKeyboardLabel: "Switch to keyboard",
    voiceHoldToTalk: "Hold to talk",
    voiceReleaseToEnd: "Release to send",
    voiceRecordingHint: "Recording, release to finish",
    voicePrompt: "Speak now...",
    voiceReleaseToSend: "Release to send",
    voiceReleaseToCancel: "Release to cancel",
    voiceReleaseToEdit: "Release to edit",
    voiceCancelAction: "Cancel",
    voiceEditAction: "Edit",
    voiceCountdownTip: "{count}s left",
    voiceRemainPrefix: "",
    voiceRemainSuffix: "s left",
    voiceRecordingLabel: "Stop recording",
    voiceRecording: "Recording, tap the speaker to finish",
    voiceTranscribing: "Transcribing…",
    voiceTooShort: "Recording is too short",
    voiceEmpty: "Didn't catch that, please try again",
    voiceFailed: "Voice transcription failed",
    voicePermissionTitle: "Microphone permission required",
    voicePermissionContent: "Please allow microphone access in Settings to use voice input",
    voiceGoSettings: "Settings",
    settingsTitle: "Connect WeKnora",
    settingsSubtitle: "Use your WeKnora API endpoint and tenant API key.",
    apiBaseUrl: "API Base URL",
    apiBaseUrlPlaceholder: "https://your-weknora.example.com",
    apiKey: "API Key",
    apiKeyPlaceholder: "sk-...",
    language: "Language",
    languageZh: "中文",
    languageEn: "English",
    saveSettings: "Save settings",
    saved: "Saved",
    missingBaseUrl: "Please configure the WeKnora API base URL first.",
    missingApiKey: "Please configure the WeKnora API key first.",
    historyText: "History",
    historyEntry: "Chat history",
    newChatText: "New chat",
    newChatEntry: "New chat",
    rename: "Rename",
    delete: "Delete",
    renameTitle: "Rename session",
    renamePlaceholder: "Enter session name",
    renameFailed: "Rename failed",
    deleteFailed: "Delete failed",
    sessionRenamed: "Renamed",
    sendingText: "Sending…",
    generatingText: "Thinking…",
    stopText: "Stop",
    copied: "Copied",
    answerFailed: "The answer failed. Please try again.",
    noMessages: "No messages yet. Ask a question to start.",
    loadHistoryFailed: "Failed to load message history",
    sessionsTitle: "Chat history",
    sessionsEmpty: "No sessions yet",
    loadSessionsFailed: "Failed to load sessions",
    deleteSessionText: "Delete",
    deleteSessionConfirm: "Delete this session? This cannot be undone.",
    sessionDeleted: "Session deleted",
    pinned: "Pinned",
    groupToday: "Today",
    groupYesterday: "Yesterday",
    groupLast7Days: "Last 7 days",
    groupLast30Days: "Last 30 days",
    groupLastYear: "Last year",
    groupEarlier: "Earlier",
    pin: "Pin",
    unpin: "Unpin",
    pinFailed: "Pin action failed",
    renameSession: "Rename title",
    clearMessages: "Clear messages",
    clearMessagesConfirm: "Clear all messages in this session?",
    clearMessagesSuccess: "Messages cleared",
    clearMessagesFailed: "Failed to clear messages",
    batchManage: "Manage",
    batchSelectAll: "Select all",
    batchCancel: "Cancel",
    batchDelete: "Delete",
    batchDeleteConfirm: "Delete the selected {count} conversations? This cannot be undone.",
    batchDeleteSuccess: "Deleted",
    batchDeleteFailed: "Delete failed",
    deleteRecord: "Delete record",
    appName: "WeKnora"
  }
};

function normalizeLocale(locale) {
  return locale === "en" ? "en" : "zh";
}

function getLocale() {
  return normalizeLocale(getSettings().locale);
}

function setLocale(locale) {
  const next = normalizeLocale(locale);
  saveSettings({ locale: next });
  return next;
}

function t(key, vars = {}, locale = getLocale()) {
  const table = MESSAGES[normalizeLocale(locale)] || MESSAGES.zh;
  let text = table[key] || MESSAGES.en[key] || key;
  Object.keys(vars).forEach((name) => {
    text = text.replace(new RegExp(`\\{${name}\\}`, "g"), String(vars[name]));
  });
  return text;
}

function getMessages(locale = getLocale()) {
  return MESSAGES[normalizeLocale(locale)] || MESSAGES.zh;
}

function applyTabBar(locale = getLocale()) {
  const lang = normalizeLocale(locale);
  const items = [
    {
      index: 0,
      text: t("tabKnowledge", {}, lang),
      iconPath: "assets/tab/knowledge.png",
      selectedIconPath: "assets/tab/knowledge-active.png"
    },
    {
      index: 1,
      text: t("tabChat", {}, lang),
      iconPath: "assets/tab/chat.png",
      selectedIconPath: "assets/tab/chat-active.png"
    },
    {
      index: 2,
      text: t("tabSettings", {}, lang),
      iconPath: "assets/tab/settings.png",
      selectedIconPath: "assets/tab/settings-active.png"
    }
  ];
  items.forEach((item) => {
    try {
      wx.setTabBarItem(item);
    } catch (error) {
      // ignore when called outside tab page context
    }
  });
}

function applyNavTitle(key, locale = getLocale()) {
  try {
    wx.setNavigationBarTitle({ title: t(key, {}, locale) });
  } catch (error) {
    // ignore in non-page contexts
  }
}

module.exports = {
  MESSAGES,
  applyNavTitle,
  applyTabBar,
  getLocale,
  getMessages,
  normalizeLocale,
  setLocale,
  t
};
