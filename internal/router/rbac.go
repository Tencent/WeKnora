package router

import (
	"net/http"
	"path"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// CHOOSING THE RIGHT GUARD (read this before adding a new route)
// ==============================================================
//
// The four role-only guards (Viewer / Contributor / Admin / Owner) ask
// "what is the caller's role in this tenant?". The two ownership
// guards (OwnedKBOrAdmin / OwnedAgentOrAdmin and the per-sub-resource
// variants) ask "is the caller the creator of THIS resource OR at
// least Admin+?".
//
// Picking the wrong one is the single most common source of RBAC
// bugs in this repo (we caught FAQ/Tag, agent share, KB share, and
// shared-agents/disabled all wired against the wrong axis). Two
// questions decide it:
//
// Q1. Does the resource have a creator?
//
//	YES — KB, Agent, Knowledge document, Chunk, WikiPage, FAQ entry,
//	      KB tag, anything stamped with creator_id / created_by.
//	      => Mutating routes use OwnedXxxOrAdmin.
//	      The creator passes as a Contributor or above (a demoted
//	      Viewer creator does not); everyone else needs Admin+. This
//	      is what makes "Contributor in my own KB acts like Owner;
//	      Contributor in someone else's KB acts like Viewer" hold
//	      uniformly.
//
//	NO  — Tenant-wide infrastructure: Model, VectorStore, IM channel,
//	      WebSearchProvider, DataSource, MCPService, WeKnoraCloud
//	      credentials.
//	      => Mutating routes use Admin().
//	      There is no "creator-of-the-vector-store" concept; configuring
//	      it affects everyone, so only Admin+ may touch it.
//
//	ENTRY POINT — Routes that CREATE a new owned resource (POST
//	      /knowledge-bases, POST /agents).
//	      => Use Contributor() (or whatever the floor is).
//	      No resource exists yet, so we can only gate on role. Once
//	      created, future mutations on /:id flip to OwnedXxxOrAdmin.
//
// Q2. Is the side effect "private to me" or "visible to others"?
//
//	PRIVATE — Action only affects the caller's own state (e.g.
//	      POST /agents/:id/copy creates a copy that belongs to the
//	      caller; the source agent is untouched).
//	      => Contributor() is fine.
//
//	PUBLIC — Action exposes a resource beyond its current scope or
//	      changes state visible to other tenants/users (sharing a KB
//	      to an org, disabling an agent for the whole tenant,
//	      transferring ownership).
//	      => OwnedXxxOrAdmin (when the action targets a specific
//	      owned resource) or Admin (when it's tenant-wide).
//	      Contributor is wrong here even though the role floor passes:
//	      "I am a Contributor in this tenant" does not mean "I may
//	      expose my colleague's KB to the world".
//
// User experience this matrix produces
// ------------------------------------
// The user never sees the guard names. They see this:
//
//   - As Owner / Admin: I can manage everything in my tenant.
//   - As Contributor: I can manage what I created. Other people's
//     resources behave like read-only, regardless of which UI tab.
//   - As Viewer: read everything, mutate nothing.
//   - Creating new resources (KB, agent, chat session) requires being
//     at least Contributor.
//   - Configuring tenant infrastructure (models, vector stores, IM,
//     etc.) requires Admin+.
//
// If a route makes a Contributor surprised that they CAN'T do
// something they own, the gate is too tight (probably Admin where it
// should be OwnedXxxOrAdmin). If a route makes a Contributor surprised
// they CAN do something to someone else's resource, the gate is too
// loose (Contributor where it should be OwnedXxxOrAdmin). Both
// surprises are bugs.
//
// Sub-resources must align with their parent
// ------------------------------------------
// Chunks/wiki pages/FAQ entries/tags inherit their parent KB's gate.
// The KBCreatorLookupFromKnowledgeID / KBCreatorLookupFromKBPath /
// etc. lookups walk the URL param up to the KB and reuse its
// creator_id. Don't add a new sub-resource with a freshly-invented
// gate (a recurring source of "Contributor everywhere" drift).
//
// Content writes vs settings (PR-C, design §2.2)
// -----------------------------------------------
// KB *content* mutations (documents, chunks, FAQ, tags, wiki pages,
// images, rebuild-index, knowledge folders) use the state-aware
// KBContentWrite family: tenant-visibility KBs keep the OwnedKBOrAdmin
// matrix, members-only KBs additionally allow a KB editor+ member with a
// Contributor+ workspace role. KB *settings* (update/patch/profile,
// initialization config, vector/parser/storage/index policy), KB
// deletion, sharing, activity and copy/move keep OwnedKBOrAdmin (or the
// stricter Admin) — a KB editor member may write content but must not
// change or expose the KB itself (design §6.1 rows 5-7). See the guard
// comments further down before picking either family.
//
// rbacGuards is the centralised role-matrix bundle for tenant-level RBAC
// (issue #1303 PR 2). NewRouter constructs it once and threads it into
// each Register* function that registers gated routes.
//
// Each method returns a fresh gin.HandlerFunc; routes call the method
// and inline the guard, so a glance at a route line tells you what
// authority it requires:
//
//	kb.PUT("/:id", g.OwnedKBOrAdmin(), handler.UpdateKnowledgeBase)
//
// All guards honour cfg.Tenant.EnableRBAC: when the flag is off they log
// the would-be rejection and let the request through, preserving today's
// "anyone in the tenant can edit anything" behaviour during the rollout
// window. When the flag flips to true, the same code paths start
// rejecting unauthorised callers.
type rbacGuards struct {
	cfg *config.Config

	// Lookup closures resolve a request's :id into the resource's creator
	// user ID. Captured up front so the handler-level methods don't have
	// to be exported into every Register* function as well.
	kbCreator    middleware.CreatorLookup
	agentCreator middleware.CreatorLookup
	// kbCreatorFromKbIDParam reads :kbId (not :id) for the
	// /initialization/* routes whose KB is addressed by :kbId.
	kbCreatorFromKbIDParam middleware.CreatorLookup
	// Per-KB-ownership lookups for knowledge / chunk / wiki page routes
	// (PR 5, #1303). They walk the URL param back to KB.CreatorID so a
	// Contributor who owns the KB can edit/delete its sub-resources
	// (documents, chunks, wiki pages); a Contributor who merely belongs
	// to the tenant gets 403 unless they're also Admin+.
	knowledgeKBCreator   middleware.CreatorLookup
	chunkKBCreator       middleware.CreatorLookup
	chunkKBCreatorFromID middleware.CreatorLookup // chunk routes that address chunks by :id (no knowledge id in URL)
	wikiKBCreator        middleware.CreatorLookup

	// Services for the KB-access guard (own / org-shared / via shared
	// agent). Captured here so route lines can reference g.KBAccess()
	// without having to plumb the services through every Register*
	// function.
	kbService         middleware.KBLookup
	knowledgeService  middleware.KnowledgeLookup
	chunkService      middleware.ChunkLookup
	kbShareService    interfaces.KBShareService
	agentShareService interfaces.AgentShareService
	// kbMemberService resolves members-only KB visibility for the KB-access
	// guards. The container provides it; a nil value would let the resolver
	// fall back to pre-ACL behaviour, so newRBACGuards fails closed instead.
	kbMemberService access.KBMemberLookup

	// apiKeyAuthorizer is the single source of truth for which routes an
	// X-API-Key principal may call. Routes opt in via the apiKeyGroup
	// helpers below; anything not declared is denied by the gate. See
	// middleware.APIKeyRouteAuthorizer.
	apiKeyAuthorizer *middleware.APIKeyRouteAuthorizer
}

// newRBACGuards wires the guards from the live configuration and the
// already-built handlers. Called once from NewRouter.
func newRBACGuards(
	cfg *config.Config,
	kbHandler *handler.KnowledgeBaseHandler,
	agentHandler *handler.CustomAgentHandler,
	knowledgeHandler *handler.KnowledgeHandler,
	chunkHandler *handler.ChunkHandler,
	wikiHandler *handler.WikiPageHandler,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	chunkService interfaces.ChunkService,
	kbShareService interfaces.KBShareService,
	agentShareService interfaces.AgentShareService,
	kbMemberService access.KBMemberLookup,
) *rbacGuards {
	g := &rbacGuards{cfg: cfg, apiKeyAuthorizer: middleware.NewAPIKeyRouteAuthorizer()}
	if kbHandler != nil {
		g.kbCreator = kbHandler.KBCreatorLookup
		g.kbCreatorFromKbIDParam = kbHandler.KBCreatorLookupFromKbIDParam
	}
	if agentHandler != nil {
		g.agentCreator = agentHandler.AgentCreatorLookup
	}
	if knowledgeHandler != nil {
		g.knowledgeKBCreator = knowledgeHandler.KBCreatorLookupFromKnowledgeID
	}
	if chunkHandler != nil {
		g.chunkKBCreator = chunkHandler.KBCreatorLookupFromKnowledgeIDParam
		g.chunkKBCreatorFromID = chunkHandler.KBCreatorLookupFromChunkIDParam
	}
	if wikiHandler != nil {
		g.wikiKBCreator = wikiHandler.KBCreatorLookupFromKBPath
	}
	g.kbService = kbService
	g.knowledgeService = knowledgeService
	g.chunkService = chunkService
	g.kbShareService = kbShareService
	g.agentShareService = agentShareService
	g.kbMemberService = kbMemberService
	return g
}

// Role-only guards — pure RequireRole convenience wrappers, named after
// the matrix entries so route lines stay readable.

func (g *rbacGuards) Viewer() gin.HandlerFunc {
	return middleware.RequireRole(types.TenantRoleViewer, g.cfg)
}

func (g *rbacGuards) Contributor() gin.HandlerFunc {
	return middleware.RequireRole(types.TenantRoleContributor, g.cfg)
}

func (g *rbacGuards) Admin() gin.HandlerFunc {
	return middleware.RequireRole(types.TenantRoleAdmin, g.cfg)
}

func (g *rbacGuards) AdminOrSystemAdmin() gin.HandlerFunc {
	return middleware.RequireRoleOrSystemAdmin(types.TenantRoleAdmin, g.cfg)
}

func (g *rbacGuards) Owner() gin.HandlerFunc {
	return middleware.RequireRole(types.TenantRoleOwner, g.cfg)
}

// API-key authorization — a SEPARATE authority from the JWT role/ownership
// guards above. Instead of stacking a per-route guard that also had to know
// the caller's ownership, every API-key-accessible route declares one
// APIKeyRoutePolicy via the apiKeyGroup helpers; the gate on /api/v1 enforces
// it and denies any undeclared route by default. JWT sessions ignore all of
// this (they short-circuit the gate).
//
// Policy constructors. API keys do not reuse tenant-member roles: a key is
// either full-access, or it carries explicit capabilities. KB allow-lists are
// pure data filters applied downstream by KBAccess guards and handlers.

func apiKeyAny() middleware.APIKeyRoutePolicy {
	return middleware.APIKeyRoutePolicy{}
}

func apiKeyFullAccess() middleware.APIKeyRoutePolicy {
	return middleware.APIKeyRoutePolicy{RequireFullAccess: true}
}

func apiKeyPlatform(capabilities ...types.APIKeyCapability) middleware.APIKeyRoutePolicy {
	policy := middleware.APIKeyRoutePolicy{PlatformOnly: true}
	for _, capability := range capabilities {
		policy = policy.WithCapability(capability)
	}
	return policy
}

// apiKeyRetrieve grants read/search access to knowledge-base data.
func apiKeyRetrieve(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityRetrieve)
}

// apiKeyChat layers the "chat" capability on top of a base policy: keys that
// carry the chat capability can use the conversation flow (sessions, agent
// listing) without full tenant access.
func apiKeyChat(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityChat)
}

// apiKeyReadAgents layers the "read_agents" capability on top of a base
// policy so scoped integrations can inspect available agents without chat or
// authoring permissions.
func apiKeyReadAgents(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityReadAgents)
}

// apiKeyIngest layers the "ingest" capability on top of a base policy so a
// scoped key can write content into its allowed knowledge bases (documents,
// chunks, FAQ, tags, wiki).
func apiKeyIngest(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityIngest)
}

// apiKeyManageKnowledgeBases layers the "manage_kbs" capability on top of a
// base policy so a scoped key can manage the KB lifecycle (create/copy/
// duplicate/update/delete + config). Existing-KB operations stay bounded by
// the key's allow-list downstream; create has no source to bound.
func apiKeyManageKnowledgeBases(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageKnowledgeBases)
}

// apiKeyManageAgents layers the "manage_agents" capability on top of a base policy.
func apiKeyManageAgents(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageAgents)
}

// apiKeyMessageHistory layers the "message_history" capability on top of a
// base policy so an explicitly granted key can search or inspect tenant chat
// history without being promoted to full Owner.
func apiKeyMessageHistory(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityMessageHistory)
}

func apiKeyManageModels(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageModels)
}

func apiKeyManageMCPServices(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageMCPServices)
}

func apiKeyManageDataSources(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageDataSources)
}

func apiKeyManageChannels(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageChannels)
}

func apiKeyManageVectorStores(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageVectorStores)
}

// apiKeyManageStorageBackends layers the "manage_storage_backends" capability
// on top of a base policy so a scoped key can manage object/file storage
// backend instances without carrying vector-store or full tenant access.
func apiKeyManageStorageBackends(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageStorageBackends)
}

func apiKeyManageWebSearch(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageWebSearch)
}

func apiKeyRunEvaluations(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityRunEvaluations)
}

func apiKeyManageMembers(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageMembers)
}

func apiKeyManageSpaces(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageSpaces)
}

func apiKeyManageTenantSettings(base middleware.APIKeyRoutePolicy) middleware.APIKeyRoutePolicy {
	return base.WithCapability(types.APIKeyCapabilityManageTenantSettings)
}

// apiKeyRouteGroup wraps a *gin.RouterGroup so route registration also records
// the route's API-key policy into the authorizer. Use g.apiKeyGroup(grp,
// policy) then register the API-key-accessible routes through it; register
// API-key-denied routes on the raw *gin.RouterGroup so they stay undeclared
// (default-deny). Per-route overrides use With().
type apiKeyRouteGroup struct {
	g      *rbacGuards
	grp    *gin.RouterGroup
	policy middleware.APIKeyRoutePolicy
}

// ensureAPIKeyAuthorizer lazily allocates the authorizer so route
// registration is safe even when rbacGuards is built directly in tests
// (bypassing newRBACGuards). In production it is always pre-allocated.
func (g *rbacGuards) ensureAPIKeyAuthorizer() *middleware.APIKeyRouteAuthorizer {
	if g.apiKeyAuthorizer == nil {
		g.apiKeyAuthorizer = middleware.NewAPIKeyRouteAuthorizer()
	}
	return g.apiKeyAuthorizer
}

// apiKeyGroup returns a wrapper that declares `policy` for every route
// registered through it (unless overridden via With).
func (g *rbacGuards) apiKeyGroup(grp *gin.RouterGroup, policy middleware.APIKeyRoutePolicy) *apiKeyRouteGroup {
	g.ensureAPIKeyAuthorizer()
	return &apiKeyRouteGroup{g: g, grp: grp, policy: policy}
}

// With returns a sibling wrapper on the same gin group but with a different
// policy, for the odd route that differs from its group default (e.g. a read
// search inside an otherwise contributor-gated group).
func (a *apiKeyRouteGroup) With(policy middleware.APIKeyRoutePolicy) *apiKeyRouteGroup {
	return &apiKeyRouteGroup{g: a.g, grp: a.grp, policy: policy}
}

func (a *apiKeyRouteGroup) handle(method, rel string, handlers ...gin.HandlerFunc) gin.IRoutes {
	full := path.Join(a.grp.BasePath(), rel)
	a.g.ensureAPIKeyAuthorizer().Register(method, full, a.policy)
	return a.grp.Handle(method, rel, handlers...)
}

func (a *apiKeyRouteGroup) GET(rel string, h ...gin.HandlerFunc) gin.IRoutes {
	return a.handle(http.MethodGet, rel, h...)
}

func (a *apiKeyRouteGroup) POST(rel string, h ...gin.HandlerFunc) gin.IRoutes {
	return a.handle(http.MethodPost, rel, h...)
}

func (a *apiKeyRouteGroup) PUT(rel string, h ...gin.HandlerFunc) gin.IRoutes {
	return a.handle(http.MethodPut, rel, h...)
}

func (a *apiKeyRouteGroup) PATCH(rel string, h ...gin.HandlerFunc) gin.IRoutes {
	return a.handle(http.MethodPatch, rel, h...)
}

func (a *apiKeyRouteGroup) DELETE(rel string, h ...gin.HandlerFunc) gin.IRoutes {
	return a.handle(http.MethodDelete, rel, h...)
}

// apiKeyRoute declares a single API-key-accessible route directly on a gin
// group (for routes registered outside an apiKeyGroup, e.g. top-level r.POST).
func (g *rbacGuards) apiKeyRoute(
	grp *gin.RouterGroup, method, rel string, policy middleware.APIKeyRoutePolicy, handlers ...gin.HandlerFunc,
) gin.IRoutes {
	full := path.Join(grp.BasePath(), rel)
	g.ensureAPIKeyAuthorizer().Register(method, full, policy)
	return grp.Handle(method, rel, handlers...)
}

// assertAPIKeyPoliciesMatchRoutes verifies every declared API-key policy
// resolves to a real registered route. gin's c.FullPath() must match the
// authorizer key verbatim or the gate silently 403s the route for API keys;
// panicking here turns that latent misconfiguration into a startup failure.
func (g *rbacGuards) assertAPIKeyPoliciesMatchRoutes(engine *gin.Engine) {
	registered := map[string]struct{}{}
	for _, ri := range engine.Routes() {
		// Authorizer keys are stored normalized (trailing slash trimmed), so
		// normalize gin's reported path the same way. Otherwise a route
		// registered with a "/" rel (gin path ".../evaluation/") would look
		// missing against the normalized key (".../evaluation") even though
		// the gate — which also normalizes c.FullPath() — matches it fine.
		p := ri.Path
		if len(p) > 1 {
			p = strings.TrimRight(p, "/")
		}
		registered[ri.Method+" "+p] = struct{}{}
	}
	var missing []string
	for method, paths := range g.apiKeyAuthorizer.RegisteredRoutes() {
		for _, p := range paths {
			if _, ok := registered[method+" "+p]; !ok {
				missing = append(missing, method+" "+p)
			}
		}
	}
	if len(missing) > 0 {
		panic("api-key policy declared for non-existent route(s): " + strings.Join(missing, ", "))
	}
}

func (g *rbacGuards) SystemAdmin() gin.HandlerFunc {
	return middleware.RequireSystemAdmin(g.cfg)
}

// Ownership-or-role guards. Required role here is the privilege level
// that bypasses the ownership check; Contributors ALWAYS pass when they
// own the resource.

// OwnedKBOrAdmin: KB mutations (update/delete/pin/copy). The original
// creator may proceed; otherwise Admin+ is required. Contributors who
// did not create the KB get 403 (when enforcement is on).
func (g *rbacGuards) OwnedKBOrAdmin() gin.HandlerFunc {
	return middleware.RequireOwnershipOrRole(types.TenantRoleAdmin, g.kbCreator, g.cfg)
}

// OwnedKBOrAdminFromKbIDParam is the same matrix as OwnedKBOrAdmin but
// addresses the KB via :kbId (used by /initialization/* routes). KB
// configuration changes — picking the embedding/parser/storage
// engine, materialising indexes — are at least as sensitive as
// updating the KB itself, so they share the "creator OR Admin+" rule.
func (g *rbacGuards) OwnedKBOrAdminFromKbIDParam() gin.HandlerFunc {
	return middleware.RequireOwnershipOrRole(types.TenantRoleAdmin, g.kbCreatorFromKbIDParam, g.cfg)
}

// OwnedAgentOrAdmin: same shape as OwnedKBOrAdmin but for CustomAgent.
// Built-in agents (IsBuiltin=true) are tenant-owned; their creator
// lookup returns "" and only Admin+ may mutate them.
func (g *rbacGuards) OwnedAgentOrAdmin() gin.HandlerFunc {
	return middleware.RequireOwnershipOrRole(types.TenantRoleAdmin, g.agentCreator, g.cfg)
}

// OwnedKnowledgeKBOrAdmin: per-knowledge mutations (update / delete /
// reparse / image edit) — the URL :id is a knowledge id, the lookup
// walks it back to the owning KB's CreatorID. Same "creator OR Admin+"
// rule as OwnedKBOrAdmin, just one chain hop deeper. PR 5 (#1303).
func (g *rbacGuards) OwnedKnowledgeKBOrAdmin() gin.HandlerFunc {
	return middleware.RequireOwnershipOrRole(types.TenantRoleAdmin, g.knowledgeKBCreator, g.cfg)
}

// OwnedChunkKBOrAdmin: chunk mutations addressed via :knowledge_id.
// Reuses the same chain helper as OwnedKnowledgeKBOrAdmin so a
// Contributor with KB ownership can manage all chunks under any of
// their documents. For chunk routes addressed via :id (no knowledge
// id in the URL — only chunks.DELETE("/by-id/:id/questions") today),
// see OwnedChunkKBOrAdminFromChunkID below: same matrix, walks one
// extra hop (chunk_id -> knowledge_id) before reusing this chain.
func (g *rbacGuards) OwnedChunkKBOrAdmin() gin.HandlerFunc {
	return middleware.RequireOwnershipOrRole(types.TenantRoleAdmin, g.chunkKBCreator, g.cfg)
}

// OwnedChunkKBOrAdminFromChunkID: chunk mutations addressed via :id
// (the chunk's own id, no knowledge id in the URL). Used by
// chunks.DELETE("/by-id/:id/questions"). Same OwnedKBOrAdmin matrix
// as the rest of the chunk routes — earlier this endpoint stayed at
// flat Contributor because the chunk-id -> knowledge-id -> kb chain
// wasn't wired; that's now plumbed through KBCreatorLookupFromChunkIDParam.
func (g *rbacGuards) OwnedChunkKBOrAdminFromChunkID() gin.HandlerFunc {
	return middleware.RequireOwnershipOrRole(types.TenantRoleAdmin, g.chunkKBCreatorFromID, g.cfg)
}

// OwnedWikiKBOrAdmin: wiki page CRUD and maintenance ops. Wiki routes
// use :kb_id directly so the lookup is a single hop into the KB
// service — no knowledge chain. Same matrix as OwnedKBOrAdmin.
func (g *rbacGuards) OwnedWikiKBOrAdmin() gin.HandlerFunc {
	return middleware.RequireOwnershipOrRole(types.TenantRoleAdmin, g.wikiKBCreator, g.cfg)
}

// KB content-write guards (PR-C, design §2.2 / review P0-2).
//
// Use these ONLY for routes that mutate a KB's *content*: documents
// (create/update/delete/reparse/cancel/summary/image), chunks, FAQ
// entries, KB tags, wiki pages/folders/maintenance, rebuild-index and
// knowledge folders. They are state-aware:
//
//   - tenant-visibility KB: the same matrix as OwnedKBOrAdmin (creator
//     with CreatorRoleFloor, or workspace Admin+). It is NOT a licence
//     for "any Contributor in the tenant": ResolveKB reports Admin for a
//     same-tenant tenant KB, so a permission==Admin check alone would
//     widen the old protection.
//   - members-only KB: creator / workspace Admin+ / cross-tenant
//     superuser, OR a KB editor+ member whose effective KB role (stored
//     role capped by the workspace role) is editor+ and whose workspace
//     role is at least Contributor. A KB admin member therefore writes
//     as editor; a workspace Viewer writes nothing, and the rollout
//     switch does not reopen a restricted KB.
//
// Do NOT switch settings / delete-KB / share / activity / initialization
// routes to these guards: they keep g.OwnedKBOrAdmin (or the stricter
// g.Admin) because a KB editor member must not be able to change a KB's
// configuration or expose it (design §6.1 rows 5-7).
//
// Always keep the matching g.KBAccessWrite* guard on the route: it mints
// the Editor grant consumed by RequireKBWrite/HasKBGrant and enforces the
// API-key KB allow-list plus cross-tenant resolution.
func (g *rbacGuards) kbContentWrite(
	resolveKBID middleware.KBIDResolver, creatorLookup middleware.CreatorLookup,
) gin.HandlerFunc {
	return middleware.RequireKBContentWrite(
		resolveKBID, g.kbService, g.kbMemberService, creatorLookup, g.cfg,
	)
}

// KBContentWrite gates content-write routes whose URL carries the KB id
// in `param` (typically "id" for /knowledge-bases/:id/...).
func (g *rbacGuards) KBContentWrite(param string) gin.HandlerFunc {
	return g.kbContentWrite(middleware.KBIDFromParam(param), g.kbCreator)
}

// KBContentWriteFromKnowledgeIDParam is the content-write counterpart of
// KBAccessWriteFromKnowledgeIDParam: the URL addresses a knowledge
// document via `param`, the guard walks it back to the parent KB.
func (g *rbacGuards) KBContentWriteFromKnowledgeIDParam(param string) gin.HandlerFunc {
	return g.kbContentWrite(
		middleware.KBIDFromKnowledgeIDParam(param, g.knowledgeService), g.knowledgeKBCreator,
	)
}

// KBContentWriteFromChunkIDParam is the content-write counterpart of
// KBAccessWriteFromChunkIDParam for chunk routes addressed via :id.
func (g *rbacGuards) KBContentWriteFromChunkIDParam(param string) gin.HandlerFunc {
	return g.kbContentWrite(
		middleware.KBIDFromChunkIDParam(param, g.chunkService), g.chunkKBCreatorFromID,
	)
}

// KBContentWriteFromWikiKBIDParam: wiki routes address the KB via :kb_id,
// so the creator lookup is the wiki one (a single hop into the KB
// service) while the KB id resolver reads the same parameter.
func (g *rbacGuards) KBContentWriteFromWikiKBIDParam(param string) gin.HandlerFunc {
	return g.kbContentWrite(middleware.KBIDFromParam(param), g.wikiKBCreator)
}

// Tenant-access guards. Distinct from the role guards above: these
// answer the orthogonal question "may this caller touch this tenant
// at all", before role membership inside the tenant is even
// considered. Both delegate to middleware/access.go which centralises
// the cross-tenant rules so the router stays declarative.

// CrossTenant gates a route on the caller being an org-level
// superuser (CanAccessAllTenants AND EnableCrossTenantAccess). Used by
// /tenants/all, /tenants/search, POST /tenants, GET /tenants — the
// endpoints that operate across tenants. Replaces the if-blocks that
// used to live inside ListAllTenants/SearchTenants/CreateTenant.
func (g *rbacGuards) CrossTenant() gin.HandlerFunc {
	return middleware.RequireCrossTenantAccess(g.cfg)
}

// PathTenantMatch enforces that the URL :id matches the caller's
// active tenant context (cross-tenant superusers bypass). Routes apply
// it at the /tenants/:id group level so every per-tenant endpoint —
// GetTenant / UpdateTenant / DeleteTenant / member
// management / leave — shares the same check. Replaces the
// authorizeTenantAccess helper that used to live inside the tenant
// handler.
func (g *rbacGuards) PathTenantMatch() gin.HandlerFunc {
	return middleware.RequirePathTenantMatch(g.cfg)
}

// KB-access guards — orthogonal to the role-and-ownership matrix
// above. They answer "can the caller's tenant operate on THIS KB?"
// taking into account three paths:
//
//   1. Own KB                         — full access (Admin)
//   2. Org-shared KB (Plan 3)         — capped permission
//   3. Visible via shared agent       — read-only
//
// On success the resolved (KB + effective tenant id + permission)
// tuple is stashed on c.Keys under middleware.KBAccessContextKey AND
// the request context's tenant ID is rewritten to the effective tenant
// — so handlers downstream just read tenant the way they always did
// (types.MustTenantIDFromContext) without knowing whether the KB is
// owned or shared.
//
// These guards replace the per-handler effectiveCtxForKB /
// validateAndGetKnowledgeBase helpers that used to be re-implemented
// in chunk.go, faq.go, tag.go, knowledge.go and knowledgebase.go;
// the share-fallback logic now lives in exactly one place
// (application/access/knowledgebase.go).

// KBAccessRead gates a KB-scoped read route on the caller having at
// least Viewer-level access. The agent-share fallback only activates
// at this level — Editor/Admin reads never go through "I just see it
// because someone shared an agent". The kbID is read from the gin
// param named in `param` (typically "id" for /knowledge-bases/:id/...).
func (g *rbacGuards) KBAccessRead(param string) gin.HandlerFunc {
	return middleware.RequireKBAccess(
		middleware.KBIDFromParam(param),
		types.OrgRoleViewer,
		g.kbService,
		g.kbShareService,
		g.agentShareService,
		g.kbMemberService,
		g.cfg,
	)
}

// KBAccessWrite gates a KB-scoped mutating route on the caller having
// at least Editor-level access (own KB or org-shared with editor).
// Used by FAQ upsert, tag CRUD, chunk update/delete, etc.
func (g *rbacGuards) KBAccessWrite(param string) gin.HandlerFunc {
	return middleware.RequireKBAccess(
		middleware.KBIDFromParam(param),
		types.OrgRoleEditor,
		g.kbService,
		g.kbShareService,
		g.agentShareService,
		g.kbMemberService,
		g.cfg,
	)
}

// KBAccessReadFromKnowledgeIDParam is like KBAccessRead but resolves
// the kb_id by walking a knowledge document (URL `:knowledge_id`)
// back to its parent KB. Used by the chunk routes whose URL addresses
// the chunk via /chunks/:knowledge_id rather than /knowledge-bases/:id.
func (g *rbacGuards) KBAccessReadFromKnowledgeIDParam(param string) gin.HandlerFunc {
	return middleware.RequireKBAccess(
		middleware.KBIDFromKnowledgeIDParam(param, g.knowledgeService),
		types.OrgRoleViewer,
		g.kbService,
		g.kbShareService,
		g.agentShareService,
		g.kbMemberService,
		g.cfg,
	)
}

// KBAccessWriteFromKnowledgeIDParam mirrors KBAccessReadFromKnowledgeIDParam
// for mutating routes (Editor minimum).
func (g *rbacGuards) KBAccessWriteFromKnowledgeIDParam(param string) gin.HandlerFunc {
	return middleware.RequireKBAccess(
		middleware.KBIDFromKnowledgeIDParam(param, g.knowledgeService),
		types.OrgRoleEditor,
		g.kbService,
		g.kbShareService,
		g.agentShareService,
		g.kbMemberService,
		g.cfg,
	)
}

// KBAccessReadFromChunkIDParam walks chunk_id -> kb_id (using the
// chunk's denormalised KnowledgeBaseID column). Used by
// /chunks/by-id/:id read routes.
func (g *rbacGuards) KBAccessReadFromChunkIDParam(param string) gin.HandlerFunc {
	return middleware.RequireKBAccess(
		middleware.KBIDFromChunkIDParam(param, g.chunkService),
		types.OrgRoleViewer,
		g.kbService,
		g.kbShareService,
		g.agentShareService,
		g.kbMemberService,
		g.cfg,
	)
}

// KBAccessWriteFromChunkIDParam — same as KBAccessReadFromChunkIDParam
// but requires Editor minimum. Used by chunk write routes that
// address the chunk via /chunks/by-id/:id.
func (g *rbacGuards) KBAccessWriteFromChunkIDParam(param string) gin.HandlerFunc {
	return middleware.RequireKBAccess(
		middleware.KBIDFromChunkIDParam(param, g.chunkService),
		types.OrgRoleEditor,
		g.kbService,
		g.kbShareService,
		g.agentShareService,
		g.kbMemberService,
		g.cfg,
	)
}
