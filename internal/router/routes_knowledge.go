package router

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/handler"
)

// RegisterChunkerDebugRoutes wires the read-only chunker preview endpoint
// used by the KB editor's debug panel. Stateless — uses no service deps.
//
// Viewer+ floor: the endpoint surfaces inside the tenant UI, so any
// authenticated tenant member can call it; revoked accounts whose JWT
// has not yet expired are kept out by the role check, matching the
// rest of the RBAC matrix in this file.
func RegisterChunkerDebugRoutes(r *gin.RouterGroup, g *rbacGuards) {
	g.apiKeyRoute(r, http.MethodPost, "/chunker/preview", apiKeyRetrieve(apiKeyIngest(apiKeyFullAccess())), g.Viewer(), handler.PreviewChunking)
}

// RegisterChunkRoutes 注册分块相关的路由
//
// Mutating routes addressed via :knowledge_id inherit per-KB ownership
// from the owning knowledge entry's KB (PR 5, #1303); the chain hop is
// shared with RegisterKnowledgeRoutes via OwnedChunkKBOrAdmin so the
// same "creator-of-the-KB OR Admin+" rule applies to chunk edits.
func RegisterChunkRoutes(r *gin.RouterGroup, handler *handler.ChunkHandler, g *rbacGuards) {
	// 分块路由组。Scoped API key 需要 ingest 能力写内容，retrieve 能力读内容；
	// 两者仍受 KB 白名单约束。
	chunks := g.apiKeyGroup(r.Group("/chunks"), apiKeyIngest(apiKeyFullAccess()))
	chunkRead := chunks.With(apiKeyRetrieve(apiKeyFullAccess()))
	{
		// 获取分块列表 — Viewer+ 且对父 KB 有 read 权限（own / shared / via shared agent）
		chunkRead.GET(
			"/:knowledge_id",
			g.Viewer(),
			g.KBAccessReadFromKnowledgeIDParam("knowledge_id"),
			g.ACLKnowledge("knowledge_id"),
			handler.ListKnowledgeChunks,
		)
		// 通过chunk_id获取单个chunk（不需要knowledge_id） — Viewer+ 且对父 KB 有 read 权限
		chunkRead.GET(
			"/by-id/:id",
			g.Viewer(),
			g.KBAccessReadFromChunkIDParam("id"),
			g.ACLChunk("id"),
			handler.GetChunkByIDOnly,
		)
		chunkRead.GET(
			"/:knowledge_id/:id/revisions",
			g.Viewer(),
			g.KBAccessReadFromKnowledgeIDParam("knowledge_id"),
			g.ACLChunkUnderKnowledge("id", "knowledge_id"),
			handler.ListChunkRevisions,
		)
		// 删除分块 — KB owner OR Admin+，且对父 KB 有 write 权限
		chunks.DELETE(
			"/:knowledge_id/:id",
			g.OwnedChunkKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("knowledge_id"),
			g.ACLChunkUnderKnowledge("id", "knowledge_id"),
			handler.DeleteChunk,
		)
		// 删除知识下的所有分块 — KB owner OR Admin+，且对父 KB 有 write 权限
		chunks.DELETE(
			"/:knowledge_id",
			g.OwnedChunkKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("knowledge_id"),
			g.ACLKnowledge("knowledge_id"),
			handler.DeleteChunksByKnowledgeID,
		)
		// 更新分块信息 — KB owner OR Admin+，且对父 KB 有 write 权限
		chunks.PUT(
			"/:knowledge_id/:id",
			g.OwnedChunkKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("knowledge_id"),
			g.ACLChunkUnderKnowledge("id", "knowledge_id"),
			handler.UpdateChunk,
		)
		chunks.POST(
			"/:knowledge_id/:id/revert",
			g.OwnedChunkKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("knowledge_id"),
			g.ACLChunkUnderKnowledge("id", "knowledge_id"),
			handler.RevertChunk,
		)
		// 删除单个生成的问题（通过分块 id） — 与其它 chunk mutation 一致：
		// KB owner OR Admin+。早期这里因为链路 (chunk_id -> knowledge_id ->
		// kb -> creator_id) 还没接通，被临时降级成 Contributor，导致一个
		// 「能编辑所有 chunk 的同样规则在这条路由上反而更宽松」的不一致。
		// 现在通过 KBCreatorLookupFromChunkIDParam 把那一跳补上，统一矩阵。
		chunks.DELETE(
			"/by-id/:id/questions",
			g.OwnedChunkKBOrAdminFromChunkID(),
			g.KBAccessWriteFromChunkIDParam("id"),
			g.ACLChunk("id"),
			handler.DeleteGeneratedQuestion,
		)
		chunks.PUT(
			"/by-id/:id/questions",
			g.OwnedChunkKBOrAdminFromChunkID(),
			g.KBAccessWriteFromChunkIDParam("id"),
			g.ACLChunk("id"),
			handler.UpsertGeneratedQuestion,
		)
		chunks.POST(
			"/by-id/:id/questions/regenerate",
			g.OwnedChunkKBOrAdminFromChunkID(),
			g.KBAccessWriteFromChunkIDParam("id"),
			g.ACLChunk("id"),
			handler.RegenerateGeneratedQuestions,
		)
	}
}

// RegisterKnowledgeRoutes 注册知识相关的路由
//
// Per-KB ownership applies on the per-:id mutating routes (PR 5,
// #1303): the URL :id is a knowledge id, OwnedKnowledgeKBOrAdmin
// walks it back to KB.CreatorID so a Contributor who owns the KB can
// edit/delete any of its documents while a non-owner Contributor gets
// 403. KB-scoped upload routes (`/knowledge-bases/:id/knowledge/...`)
// reuse OwnedKBOrAdmin because the URL :id is the KB id directly.
// Body-scoped batch operations have a Contributor route gate and resolve
// their KB ownership plus Editor operation grant inside the handler.
func RegisterKnowledgeRoutes(r *gin.RouterGroup, handler *handler.KnowledgeHandler, g *rbacGuards) {
	// 知识库下的知识路由组（URL :id is the KB id）。Scoped API key 需要
	// ingest 能力才能写内容，且仍受 KB 范围限制；清空 KB 只允许 full-access key。
	kb := g.apiKeyGroup(r.Group("/knowledge-bases/:id/knowledge"), apiKeyIngest(apiKeyFullAccess()))
	kbRead := kb.With(apiKeyRetrieve(apiKeyFullAccess()))
	{
		kb.POST("/file", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), g.ACLBatch(), handler.CreateKnowledgeFromFile)
		kb.POST("/url", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), g.ACLBatch(), handler.CreateKnowledgeFromURL)
		kb.POST("/manual", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.CreateManualKnowledge)
		// KB-scoped aliases use :id for the KB and :knowledge_id for the document.
		// The handlers also verify that all requested documents belong to this KB.
		kb.POST(
			"/:knowledge_id/reparse",
			g.OwnedKBOrAdmin(),
			g.KBAccessWrite("id"),
			g.ACLKnowledge("knowledge_id"),
			handler.ReparseKnowledge,
		)
		kb.POST(
			"/batch-reparse",
			g.OwnedKBOrAdmin(),
			g.KBAccessWrite("id"),
			g.ACLBatch(),
			handler.BatchReparseKnowledge,
		)
		kbRead.GET("", g.Viewer(), g.KBAccessRead("id"), g.ACLList("id"), handler.ListKnowledge)
		// 原始文件下载沿用单文件下载的 Contributor + Editor 权限边界。
		kbRead.POST(
			"/batch-download",
			g.Contributor(),
			g.KBAccessWrite("id"),
			g.ACLBatch(),
			handler.BatchDownloadKnowledge,
		)
		kbRead.GET("/folders", g.Viewer(), g.KBAccessRead("id"), g.ACLList("id"), handler.ListKnowledgeFolders)
		kb.PUT("/folders", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), g.ACLBatch(), handler.RenameKnowledgeFolder)
		// Clearing all contents under a KB is a destructive op; gate
		// behind Admin instead of Contributor.
		kb.With(apiKeyFullAccess()).DELETE("", g.Admin(), g.KBAccessWrite("id"), handler.ClearKnowledgeBaseContents)
	}

	// Image gallery: list every image asset of a KB (read-only, Viewer+).
	// Lives directly under /knowledge-bases/:id so it parallels /knowledge,
	// /faq and /tags rather than nesting under /knowledge (documents).
	kbImages := g.apiKeyGroup(r.Group("/knowledge-bases/:id"), apiKeyRetrieve(apiKeyFullAccess()))
	kbImagesRead := kbImages.With(apiKeyRetrieve(apiKeyFullAccess()))
	{
		kbImagesRead.GET("/images", g.Viewer(), g.KBAccessRead("id"), handler.ListImages)
		// Same listing with the filter as a JSON body: knowledge_ids escapes
		// the URL-length cap, so the source picker's select-all can name
		// every document of a large KB.
		kbImagesRead.POST("/images", g.Viewer(), g.KBAccessRead("id"), handler.ListImagesPost)
		// Self-describing gallery contract: live attribute sources, the
		// resolved attribute list (definitions + merged usage) and the
		// caller's search activation state. Per-KB because KB-defined
		// attribute sources resolve against :id.
		kbImagesRead.GET("/gallery-config", g.Viewer(), g.KBAccessRead("id"), handler.GetGalleryConfig)
	}

	// Whole-KB index rebuild after an indexing-strategy change (called by the
	// KB settings modal via POST /api/v1/knowledge-bases/:id/rebuild-index).
	// Content write like /knowledge/batch-reparse: ingest-capable API keys
	// may call it; JWT callers need Contributor+ with KB write access, and
	// the handler re-validates ownership before enqueueing.
	kbRebuild := g.apiKeyGroup(r.Group("/knowledge-bases/:id"), apiKeyIngest(apiKeyFullAccess()))
	kbRebuild.POST("/rebuild-index", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.RebuildKnowledgeBaseIndex)

	// 知识路由组（URL :id is a knowledge id; the guard walks it to the parent KB）
	kgrp := r.Group("/knowledge")
	k := g.apiKeyGroup(kgrp, apiKeyIngest(apiKeyFullAccess()))
	kRead := k.With(apiKeyRetrieve(apiKeyFullAccess()))
	{
		// Cross-knowledge endpoints (no :id) can't be gated on a single
		// KB via the URL — they accept a kb_id (or source/target KB) in the
		// body and the handler fans out the access check itself. /batch and
		// /search are read routes (retrieve). /move, /batch-delete,
		// /batch-reparse and /tags are content writes that each bound
		// themselves to a single (or source+target) KB and enforce the API
		// key's KB allow-list downstream — MoveKnowledge via
		// requireTenantAPIKeyKnowledgeBases(source,target); the batch ops via
		// validateKnowledgeBaseAccessWithKBID (requireTenantAPIKeyKnowledgeBase)
		// plus a per-item "belongs to the authorized KB" check in the handler
		// and service. They are therefore declared for API keys under the
		// ingest capability, matching their single-document siblings
		// (k.DELETE("/:id"), k.POST("/:id/reparse"), k.PUT("/:id")).
		kRead.GET("/batch", g.Viewer(), g.ACLBatch(), handler.GetKnowledgeBatch)
		kRead.GET(
			"/:id",
			g.Viewer(),
			g.KBAccessReadFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.GetKnowledge,
		)
		kRead.GET(
			"/:id/stages",
			g.Viewer(),
			g.KBAccessReadFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.GetKnowledgeSpans,
		)
		kRead.GET(
			"/:id/spans",
			g.Viewer(),
			g.KBAccessReadFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.GetKnowledgeSpans,
		)
		k.DELETE(
			"/:id",
			g.OwnedKnowledgeKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.DeleteKnowledge,
		)
		k.PUT(
			"/:id",
			g.OwnedKnowledgeKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.UpdateKnowledge,
		)
		k.POST(
			"/:id/regenerate-summary",
			g.OwnedKnowledgeKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.RegenerateKnowledgeSummary,
		)
		k.PUT(
			"/manual/:id",
			g.OwnedKnowledgeKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.UpdateManualKnowledge,
		)
		k.POST(
			"/:id/reparse",
			g.OwnedKnowledgeKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.ReparseKnowledge,
		)
		k.POST(
			"/:id/cancel-parse",
			g.OwnedKnowledgeKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.CancelKnowledgeParse,
		)
		// Downloading exposes the original source file, so it has a stricter
		// boundary than viewing parsed content or previewing it: tenant Viewers
		// cannot download from their own workspace, and org-shared Viewer access
		// cannot download from the source workspace. API keys still follow the
		// retrieve capability declared by kRead; role guards intentionally defer
		// machine-principal authorization to the API-key gate.
		kRead.GET(
			"/:id/download",
			g.Contributor(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.DownloadKnowledgeFile,
		)
		kRead.GET(
			"/:id/preview",
			g.Viewer(),
			g.KBAccessReadFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.PreviewKnowledgeFile,
		)
		k.PUT(
			"/image/:id/:chunk_id",
			g.OwnedKnowledgeKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
			g.ACLKnowledge("id"),
			handler.UpdateImageInfo,
		)
		kRead.GET("/search", g.Viewer(), handler.SearchKnowledge)
		kRead.GET("/move/progress/:task_id", g.Viewer(), handler.GetKnowledgeMoveProgress)
		// Batch / cross-KB content writes: JWT Contributor+, or an API key
		// with the ingest capability (or full access). Each handler binds the
		// operation to a single (move: source+target) KB and rejects any KB
		// or knowledge id outside the key's allow-list, so a scoped ingest key
		// can only touch KBs it is already permitted to write.
		k.PUT("/tags", g.Contributor(), g.ACLBatch(), handler.UpdateKnowledgeTagBatch)
		k.POST("/batch-reparse", g.Contributor(), g.ACLBatch(), handler.BatchReparseKnowledge)
		k.POST("/batch-delete", g.Contributor(), g.ACLBatch(), handler.BatchDeleteKnowledge)
		k.POST("/folder", g.Contributor(), g.ACLBatch(), handler.MoveKnowledgeToFolder)
		k.POST("/move", g.Contributor(), g.ACLBatch(), handler.MoveKnowledge)
	}
}

// RegisterFAQRoutes 注册 FAQ 相关路由
//
// FAQ entries are KB content: reads are Viewer+, all mutations
// (create / update / upsert / delete / batch field+tag updates,
// import display flag) are Contributor+. Search is read-only.
func RegisterFAQRoutes(r *gin.RouterGroup, handler *handler.FAQHandler, g *rbacGuards) {
	if handler == nil {
		return
	}
	// FAQ entries 是 KB 的子资源（FAQ-type KB 的内容主体）。修改 FAQ
	// 等价于修改 KB 内容，必须遵循 KB 的"creator OR Admin+"矩阵 ——
	// 跟 chunks / wiki pages 保持一致。Viewer+ 可以读，Contributor 不能
	// 改不属于自己的 KB 的 FAQ。
	faq := g.apiKeyGroup(r.Group("/knowledge-bases/:id/faq"), apiKeyIngest(apiKeyFullAccess()))
	faqRead := faq.With(apiKeyRetrieve(apiKeyFullAccess()))
	{
		// KBAccessRead/Write resolve own/shared/agent-visible access and
		// rewrite the request's tenant context — handler no longer
		// carries an effectiveCtxForKB helper.
		faqRead.GET("/entries", g.Viewer(), g.KBAccessRead("id"), handler.ListEntries)
		faqRead.GET("/entries/export", g.Viewer(), g.KBAccessRead("id"), handler.ExportEntries)
		faqRead.GET("/entries/:entry_id", g.Viewer(), g.KBAccessRead("id"), handler.GetEntry)
		faq.POST("/entries", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.UpsertEntries)
		faq.PATCH("/entries", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.PatchEntriesBatch)
		faq.POST("/entry", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.CreateEntry)
		faq.PUT("/entries/:entry_id", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.UpdateEntry)
		faq.POST("/entries/:entry_id/similar-questions", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.AddSimilarQuestions)
		// Unified batch update API - supports is_enabled, is_recommended, tag_id
		faq.PUT("/entries/fields", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.UpdateEntryFieldsBatch)
		faq.PUT("/entries/tags", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.UpdateEntryTagBatch)
		faq.DELETE("/entries", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.DeleteEntries)
		// Search is a read route: scoped API keys may call it with retrieve
		// even though POST is otherwise an unsafe method.
		faqRead.POST("/search", g.Viewer(), g.KBAccessRead("id"), handler.SearchFAQ)
		// FAQ import result display status
		faq.PUT("/import/last-result/display", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.UpdateLastImportResultDisplayStatus)
	}
	// FAQ import progress route (outside of knowledge-base scope) — Viewer+.
	// Scoped API keys that can ingest (they start the import) or retrieve may
	// poll their own import/dry-run progress. The task is tenant-scoped by
	// requireTaskProgressTenant, so a key only ever sees its own tenant's
	// tasks. Declared through apiKeyRoute so the APIKeyGate doesn't fail-closed
	// and 403 the poller with "scope does not allow this operation".
	g.apiKeyRoute(r, http.MethodGet, "/faq/import/progress/:task_id",
		apiKeyRetrieve(apiKeyIngest(apiKeyFullAccess())), g.Viewer(), handler.GetImportProgress)
}

// RegisterKnowledgeBaseRoutes 注册知识库相关的路由
func RegisterKnowledgeBaseRoutes(r *gin.RouterGroup, handler *handler.KnowledgeBaseHandler, g *rbacGuards) {
	// 知识库路由组。API-key 可达性按能力分两档，全部通过 apiKeyGroup 声明，
	// 不要再用裸 kbgrp.Handle 注册（那会绕过网关、对所有 key 静默默认拒绝）：
	//
	//   1. 读取（list/detail/search/progress/move-targets）—— retrieve OR full-access（kb）
	//   2. KB 生命周期管理（create/copy/duplicate/update/delete）
	//      —— manage_kbs OR full-access（kbManagement）
	//
	// 第 2 档整条 KB 生命周期共用同一策略：manage_kbs 是「管理知识库」capability，
	// 建/拷/改/删都是它的分内事。KB 的 allow-list 仍在下游生效——copy/duplicate/
	// update/delete 的目标 KB 会被 allow-list 兜住；create 无源可约束，限定 allow-list
	// 的 key 建出的新 KB 落在其 allow-list 之外（同租户、无越权，只是建完自己管不到），
	// 空 allow-list 的 key 则是全租户 KB 管理、新建天然在范围内。KB 内容写入（文档/
	// 分块/FAQ/Tag/Wiki）由对应子路由的 ingest 能力控制，不在本组。
	kbgrp := r.Group("/knowledge-bases")
	kb := g.apiKeyGroup(kbgrp, apiKeyRetrieve(apiKeyFullAccess()))
	kbManagement := kb.With(apiKeyManageKnowledgeBases(apiKeyFullAccess()))
	{
		// 创建知识库 — JWT Contributor+；API key 需 manage_kbs 或 full-access。
		kbManagement.POST("", g.Contributor(), handler.CreateKnowledgeBase)
		// 获取知识库列表 — Viewer+ for JWT callers; retrieve-capable API keys pass via the gate.
		kb.GET("", g.Viewer(), handler.ListKnowledgeBases)
		// 获取知识库详情 — Viewer+ 且对 KB 有 read 权限
		kb.GET("/:id", g.Viewer(), g.KBAccessRead("id"), handler.GetKnowledgeBase)
		// 更新/删除知识库 — 两层正交鉴权，缺一不可：
		//   OwnedKBOrAdmin  管「租户内」归属：非创建者的 Contributor 改不了
		//                   同事的 KB（跨租户 KB 在此走 lookup=NotFound → 交给
		//                   下游处理，不在此拦）。
		//   KBAccessWrite   管「跨租户」访问级：自有 KB 或被组织共享(editor)。
		// handler 内再按 permission/所有者租户做最终判定 —— 尤其 DeleteKnowledgeBase
		// 以调用者「自身」租户(c.Keys，未被 KBAccess 改写)校验 kb.TenantID，
		// 把删除锁死为「所有者租户 + Admin」，共享 editor 无法删除源 KB。
		kbManagement.PUT("/:id", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.UpdateKnowledgeBase)
		kbManagement.PATCH("/:id", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.PatchKnowledgeBase)
		// 立即重新生成知识库 AI 描述 — 与更新知识库同档鉴权；同步执行一次小模型调用。
		kbManagement.POST("/:id/profile/generate", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"),
			handler.GenerateKnowledgeBaseProfile)
		kbManagement.DELETE("/:id", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.DeleteKnowledgeBase)
		// 置顶/取消置顶知识库 — 创建者本人 OR Admin+ 且对 KB 有 write 权限
		// Pin state is now per-(user, kb) (migration 000050). Anyone with
		// at least Viewer-level read access to the KB — including users
		// who reached it via a shared agent — may pin it for themselves;
		// no edit permission is required. The OwnedKBOrAdmin guard was
		// removed accordingly. The route still requires KB read access
		// so callers can't poke at KBs they can't see.
		kb.PUT("/:id/pin", g.Viewer(), g.KBAccessRead("id"), handler.TogglePinKnowledgeBase)
		// 混合搜索 — Viewer+ 且对 KB 有 read 权限 (read-only)
		// POST is preferred; GET with JSON body is kept for backward compatibility (#1727).
		kb.POST("/:id/hybrid-search", g.Viewer(), g.KBAccessRead("id"), handler.HybridSearch)
		kb.GET("/:id/hybrid-search", g.Viewer(), g.KBAccessRead("id"), handler.HybridSearch)
		// 拷贝知识库 — 产出新 KB，与 create 同档：JWT Contributor+，API key 需 manage_kbs 或 full-access。
		// 源 KB 通过 body 里的 source_id 传入（非 :id 路径参数），无法套用基于路径参数
		// 的 KBAccessRead，故源/目标 KB 的租户归属与 allow-list 校验在 handler 内完成
		// （requireTenantAPIKeyKnowledgeBases 会把 source_id/target_id 兜进 allow-list）。
		// 副本归调用者所有，不需要原 KB 的所有权。
		kbManagement.POST("/copy", g.Contributor(), g.ACLBatch(), handler.CopyKnowledgeBase)
		// 创建知识库副本 — 产出新 KB，与 create 同档：JWT Contributor+，API key 需 manage_kbs 或 full-access；
		// 且对源 KB 有 read 权限（KBAccessRead 会对限定 key 兜住源 KB）。只创建新的 KB 设置记录，不复制内容/索引/分享。
		kbManagement.POST("/:id/duplicate", g.Contributor(), g.KBAccessRead("id"), handler.DuplicateKnowledgeBase)
		// 获取知识库复制进度 — Viewer+；只读。manage_kbs（发起 copy 的 key）或
		// retrieve 均可轮询；任务按租户隔离（requireTaskProgressTenant），key 只能
		// 查本租户任务。
		kb.With(apiKeyRetrieve(apiKeyManageKnowledgeBases(apiKeyFullAccess()))).
			GET("/copy/progress/:task_id", g.Viewer(), handler.GetKBCloneProgress)
		// 获取可移动目标知识库列表 — Viewer+ 且对 KB 有 read 权限
		kb.GET("/:id/move-targets", g.Viewer(), g.KBAccessRead("id"), handler.ListMoveTargets)
	}
}

// RegisterImageAttrRoutes wires the global, read-only image-attribute registry
// that drives the KB editor's attribute panel.
//
// The registry is a single source of truth, so adding an attribute is a
// backend-only change (one registry row) and the UI follows automatically. It
// carries no KB id and needs only the Viewer role, so — like the other
// read-only KB-editor helpers GET /chunker/preview and GET
// /system/parser-engines — it is mounted at the top level rather than under
// the /knowledge-bases collection.
func RegisterImageAttrRoutes(r *gin.RouterGroup, handler *handler.KnowledgeBaseHandler, g *rbacGuards) {
	g.apiKeyRoute(r, http.MethodGet, "/image-attrs/schema",
		apiKeyRetrieve(apiKeyFullAccess()), g.Viewer(), handler.GetImageAttrsSchema)
	// Same shape and the same audience as the schema above: a read-only list of
	// what the settings panel can offer, with no KB id, so the Viewer role is
	// enough. Mounted here rather than under /knowledge-bases because neither
	// the list nor a pipeline id is knowledge-base-specific.
	g.apiKeyRoute(r, http.MethodGet, "/image-pipelines",
		apiKeyRetrieve(apiKeyFullAccess()), g.Viewer(), handler.GetImagePipelines)
	// The settings panel asks this while the user edits, so that a combination
	// the pipeline cannot run is pointed out before the save rather than
	// rejected by it. Read-only, global, and answered from the pipeline's own
	// rules, so only the Viewer role is required.
	g.apiKeyRoute(r, http.MethodPost, "/image-pipelines/validate",
		apiKeyRetrieve(apiKeyFullAccess()), g.Viewer(), handler.ValidateImagePipelines)
}

// RegisterKnowledgeBaseActivityRoutes exposes the read-only per-KB activity
// feed. It intentionally stays JWT-only: audit history is a sensitive owner
// surface and no existing workspace API-key capability grants audit access.
func RegisterKnowledgeBaseActivityRoutes(r *gin.RouterGroup, auditHandler *handler.AuditLogHandler, g *rbacGuards) {
	if auditHandler == nil {
		return
	}
	r.GET("/knowledge-bases/:id/activity",
		g.OwnedKBOrAdmin(), g.KBAccessRead("id"), auditHandler.ListKnowledgeBaseActivity)
}

// RegisterKnowledgeTagRoutes 注册知识库标签相关路由。
//
// Tags are KB metadata: Viewer reads, Contributor writes. Per-KB
// ownership granularity for tags is out of scope for PR 2; this is
// purely role-based.
func RegisterKnowledgeTagRoutes(r *gin.RouterGroup, tagHandler *handler.TagHandler, g *rbacGuards) {
	if tagHandler == nil {
		return
	}
	// Tags 是 KB 的子资源 — 创建/编辑/删除标签会改变 KB 内容的检索分类
	// 行为，应该与 KB 主体的"creator OR Admin+"矩阵一致，避免一个无
	// 关 Contributor 在他人 KB 里乱建/删标签影响 KB owner 的内容组织。
	kbTags := g.apiKeyGroup(r.Group("/knowledge-bases/:id/tags"), apiKeyIngest(apiKeyFullAccess()))
	kbTagsRead := kbTags.With(apiKeyRetrieve(apiKeyFullAccess()))
	{
		// KBAccessRead/Write resolve own/shared/agent-visible access and
		// rewrite the request's tenant context to the effective tenant
		// for the duration of the handler — so the handler no longer
		// needs its own effectiveCtxForKB helper.
		kbTagsRead.GET("", g.Viewer(), g.KBAccessRead("id"), g.ACLList("id"), tagHandler.ListTags)
		kbTags.POST("", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), tagHandler.CreateTag)
		kbTags.PUT("/:tag_id", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), tagHandler.UpdateTag)
		kbTags.DELETE("/:tag_id", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), tagHandler.DeleteTag)
	}
}

// RegisterWikiPageRoutes registers wiki page related routes.
//
// Wiki pages are KB content (wiki mode): reads are Viewer+ and gated by
// KBAccessRead (own / org-shared / via shared agent), matching FAQ /
// chunk / tag read routes. Content mutations (create/update/delete) and
// maintenance actions (rebuild-links, auto-fix, change issue status)
// honour per-KB ownership via OwnedWikiKBOrAdmin (PR 5, #1303): the URL
// :kb_id resolves directly to the owning KB so a Contributor who owns
// the KB can manage its wiki, while a non-owner Contributor gets 403.
func RegisterWikiPageRoutes(r *gin.RouterGroup, wikiHandler *handler.WikiPageHandler, g *rbacGuards) {
	wiki := g.apiKeyGroup(r.Group("/knowledgebase/:kb_id/wiki"), apiKeyIngest(apiKeyFullAccess()))
	wikiRead := wiki.With(apiKeyRetrieve(apiKeyFullAccess()))
	{
		// Page CRUD
		wikiRead.GET("/pages", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.ListPages)
		wiki.POST(
			"/pages",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.CreatePage,
		)
		wiki.PUT(
			"/move-page",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.MovePage,
		)
		wikiRead.GET("/pages/*slug", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.GetPage)
		wiki.PUT(
			"/pages/*slug",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.UpdatePage,
		)
		wiki.DELETE(
			"/pages/*slug",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.DeletePage,
		)

		// Revision history (slug is a catch-all like /pages; revert carries
		// the slug in the body for the same reason move-page does)
		wikiRead.GET(
			"/revisions/*slug",
			g.Viewer(),
			g.KBAccessRead("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.ListRevisions,
		)
		wiki.POST(
			"/revert",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.RevertPage,
		)

		// Folder tree (directory nodes)
		wikiRead.GET("/folders", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.ListFolders)
		wiki.POST(
			"/folders",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.CreateFolder,
		)
		wiki.PUT(
			"/folders/:folder_id",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.UpdateFolder,
		)
		wiki.DELETE(
			"/folders/:folder_id",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.DeleteFolder,
		)

		// Special pages
		wikiRead.GET("/index", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.GetIndex)

		// Source document results and recovery
		wikiRead.GET("/documents", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.ListDocuments)
		wiki.POST(
			"/retry",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.RetryDocuments,
		)

		// Graph and stats
		wikiRead.GET("/graph", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.GetGraph)
		wikiRead.GET("/stats", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.GetStats)

		// Search and maintenance
		wikiRead.GET("/search", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.SearchPages)
		wiki.POST(
			"/rebuild-links",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.RebuildLinks,
		)
		wikiRead.GET("/lint", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.Lint)
		wiki.POST(
			"/auto-fix",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.AutoFix,
		)

		// Issues
		wikiRead.GET("/issues", g.Viewer(), g.KBAccessRead("kb_id"), g.ACLKBSafe("kb_id"), wikiHandler.ListIssues)
		wiki.PUT(
			"/issues/:issue_id/status",
			g.OwnedWikiKBOrAdmin(),
			g.KBAccessWrite("kb_id"),
			g.ACLKBSafe("kb_id"),
			wikiHandler.UpdateIssueStatus,
		)
	}

	wikiSearch := g.apiKeyGroup(r.Group("/wiki-search", g.Viewer()), apiKeyRetrieve(apiKeyFullAccess()))
	{
		wikiSearch.POST("", g.ACLBatch(), wikiHandler.SearchPagesAcross)
	}
}
