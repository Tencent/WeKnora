import common from './zh-CN/common.ts'
import auth from './zh-CN/auth.ts'
import chat from './zh-CN/chat.ts'
import agent from './zh-CN/agent.ts'
import knowledge from './zh-CN/knowledge.ts'
import datasource from './zh-CN/datasource.ts'
import model from './zh-CN/model.ts'
import settings from './zh-CN/settings.ts'
import system from './zh-CN/system.ts'

export default {
  wikiRecovery: {
    partial: "部分完成",
    pages: "已完成 {done}/{total} 页",
    progress: "文档重试 {retries} 次 · 页面重试 {pageRetries} 次",
    usage: "模型调用 {calls} 次，{reported} 次上报 Token，共 {tokens}",
    accounting: "共享请求会在各参与文档中显示。用量不含知识库索引刷新，不能直接相加计费。",
    "failureDetails": "失败详情",
    "selectPage": "选择本页失败文档",
    "documents": "文档 Wiki 构建结果",
    "description": "原文入库与 Wiki 构建分别展示。重试 Wiki 会复用现有分块、索引和页面。",
    "refresh": "刷新",
    "retrySelected": "重试选中文档（{count}）",
    "sourceStatus": "原文入库",
    "relatedPages": "关联 Wiki 页面",
    "retry": "重试 Wiki",
    "empty": "当前筛选下暂无文档",
    "noPages": "暂无关联 Wiki 页面",
    "failed": "Wiki 构建失败",
    "all": "全部文档",
    "pending": "等待构建",
    "running": "构建中",
    "completed": "构建完成",
    "skipped": "已跳过",
    "not_started": "待开始",
    "loadFailed": "加载 Wiki 构建结果失败",
    "retryFailed": "重试 Wiki 失败",
    "queued": "已将 {count} 份文档加入 Wiki 构建队列"
  },
  ...common,
  ...auth,
  ...chat,
  ...agent,
  ...knowledge,
  ...datasource,
  ...model,
  ...settings,
  ...system,
}
