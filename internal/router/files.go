package router

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/filetransport"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// files.go hosts every file-proxy surface the router exposes:
//
//   - /files                              tenant-scoped raw storage proxy
//   - /api/v1/knowledge-bases/:id/files   KB-scoped proxy (shared-KB images)
//   - /api/v1/sessions/:id/messages/:message_id/files
//                                          message-scoped proxy (shared-agent output)
//   - /api/v1/files/presigned             HMAC-signed anonymous access (IM)
//   - /api/v1/files/presigned-preview     Admin-only URL diagnostics
//   - /r/:token                           short-lived capability URLs
//
// The handlers differ in how they authenticate and which tenant owns the
// object, but share the same storage plumbing — the helpers directly below
// are that shared plumbing.

// getRouteRegistrar is the minimal registration surface serveFiles* needs;
// both *gin.Engine and *gin.RouterGroup satisfy it, which keeps the file
// routes testable without building a full engine.
type getRouteRegistrar interface {
	GET(string, ...gin.HandlerFunc) gin.IRoutes
}

type (
	messageFileLookup        = access.MessageFileLookup
	sharedAgentFileLookup    = access.SharedAgentFileLookup
	messageKBShareAuthorizer = access.MessageKBShareAuthorizer
)

// localStorageBaseDir resolves LOCAL_STORAGE_BASE_DIR with the container
// default.
func localStorageBaseDir() string {
	return secutils.LocalStorageBaseDir()
}

// localStorageAbsDir is localStorageBaseDir made absolute — the form the
// storage resolvers expect.
func localStorageAbsDir() string {
	absDir, _ := filepath.Abs(localStorageBaseDir())
	return absDir
}

// parseStorageTarget splits a stored file path into its optional storage
// backend ID and provider scheme (e.g. "backend://3/local://7/x.png" ->
// ("3", "local"); "cos://7/x.png" -> ("", "cos")).
func parseStorageTarget(filePath string) (backendID, provider string) {
	backendID, providerPath, scoped := types.ParseStorageBackendPath(filePath)
	if !scoped {
		providerPath = filePath
	}
	return backendID, types.ParseProviderScheme(providerPath)
}

// requireFilePathQuery validates the file_path query parameter every proxy
// route accepts. On failure the 400 response has been written and ok=false.
func requireFilePathQuery(c *gin.Context) (string, bool) {
	filePath := strings.TrimSpace(c.Query("file_path"))
	if filePath == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing required parameter: file_path"})
		return "", false
	}
	if strings.Contains(filePath, "..") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid file path"})
		return "", false
	}
	return filePath, true
}

// resolveCatalogResource maps a logical resource path onto its physical path
// when the catalog knows it, enforcing that the resource belongs to
// ownerTenantID. isResource reports whether the path resolved to a registered
// resource (whose tenant is then authoritative). On !ok the response has been
// written.
func resolveCatalogResource(
	c *gin.Context,
	catalog interfaces.ResourceCatalog,
	filePath string,
	ownerTenantID uint64,
) (resolved string, isResource, ok bool) {
	if catalog == nil {
		return filePath, false, true
	}
	resolvedPath, resource, err := catalog.ResolvePath(c.Request.Context(), filePath)
	if err != nil {
		c.Status(http.StatusNotFound)
		return "", false, false
	}
	if resource == nil {
		return filePath, false, true
	}
	if resource.TenantID != ownerTenantID {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden: resource not accessible"})
		return "", false, false
	}
	return resolvedPath, true, true
}

// resolveFileService picks the file service for (tenant, backendID, provider)
// — via the storage resolver when wired, else directly from the tenant's
// storage config. No fallback; used by the presigned surfaces where a
// missing tenant config must surface as an error.
func resolveFileService(
	ctx context.Context,
	tenant *types.Tenant,
	backendID, provider, absDir string,
	storageResolver interfaces.StorageBackendResolver,
) (interfaces.FileService, string, error) {
	if storageResolver != nil {
		return storageResolver.ResolveFileService(ctx, tenant, backendID, provider, absDir)
	}
	return filesvc.NewFileServiceFromStorageConfig(provider, tenant.StorageEngineConfig, absDir)
}

// resolveProxyStorage pins an explicitly scoped file to that instance. An
// unavailable instance cannot fall back to a different local root.
func resolveProxyStorage(ctx context.Context, tag string, tenant *types.Tenant, backendID, provider, baseDir string,
	resolver interfaces.StorageBackendResolver, global interfaces.FileService,
) (interfaces.FileService, string, bool) {
	if backendID != "" && resolver != nil {
		svc, resolved, err := resolveFileService(ctx, tenant, backendID, provider, baseDir, resolver)
		return svc, resolved, err == nil && svc != nil
	}
	return filesvc.ResolveTenantFileServiceWithFallback(ctx, tag, tenant, backendID, provider, baseDir, resolver, global)
}

// streamStoredFile writes the shared success response of every file proxy:
// safe content type, nosniff, disposition for non-inline types, the route's
// cache policy, then the body (skipped for HEAD). Closes reader.
func streamStoredFile(c *gin.Context, reader io.ReadCloser, contentType string, inline bool, cacheControl, logTag string, fileNames ...string) {
	name := ""
	if len(fileNames) > 0 {
		name = fileNames[0]
	}
	if err := filetransport.Serve(c.Writer, c.Request, reader, filetransport.Options{
		Filename: name, Download: !inline, ContentType: contentType, CacheControl: cacheControl,
	}); err != nil {
		logger.Warnf(c.Request.Context(), "[Router] %s write response failed: %v", logTag, err)
	}
}

type memberFilePolicy struct {
	lookup   access.KBMemberPolicyLookup
	bindings interfaces.MessageFileBindingLookup
}

func firstMemberFilePolicy(policies []memberFilePolicy) memberFilePolicy {
	if len(policies) != 0 {
		return policies[0]
	}
	return memberFilePolicy{}
}

// memberFileReferences covers provider aliases the storage driver can open.
// The catalog keys physical bindings by the exact registered locator.
func memberFileReferences(reference, localBaseDir string, tenant *types.Tenant) []string {
	references := []string{reference}
	if _, logical := types.ParseResourcePath(reference); logical {
		return references
	}
	add := func(value string) {
		if value != "" && !slices.Contains(references, value) {
			references = append(references, value)
		}
	}
	defaultBackend := ""
	if tenant.DefaultStorageBackendID != nil {
		defaultBackend = strings.TrimSpace(*tenant.DefaultStorageBackendID)
	}
	backend, providerPath, scoped := types.ParseStorageBackendPath(reference)
	if !scoped {
		providerPath, backend = reference, defaultBackend
	}
	if !scoped || backend == defaultBackend {
		add(providerPath)
		if backend != "" {
			add(types.BuildStorageBackendPath(backend, providerPath))
		}
	}

	var localRelative string
	switch {
	case strings.HasPrefix(providerPath, "local:"):
		localRelative = strings.TrimLeft(strings.TrimPrefix(providerPath, "local:"), "/")
	case filepath.IsAbs(providerPath):
		relative, err := filepath.Rel(localBaseDir, providerPath)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, "../") {
			localRelative = relative
		}
	}
	if localRelative != "" {
		clean := filepath.Clean(filepath.FromSlash(localRelative))
		canonical := "local://" + filepath.ToSlash(clean)
		add(canonical)
		if backend != "" {
			add(types.BuildStorageBackendPath(backend, canonical))
		}
		add(filepath.Join(localBaseDir, clean))
	}
	return references
}

// authorize checks KB origins before a raw path or an anonymous bearer
// capability can reach the backing object.
func (p memberFilePolicy) authorize(c *gin.Context, tenant *types.Tenant, reference, localBaseDir string,
	allowMember bool,
) (string, bool) {
	if p.lookup == nil {
		return "public, max-age=86400", true
	}
	deny := func() (string, bool) {
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden: file path not accessible"})
		return "", false
	}
	ctx := access.WithKBMemberPolicyLookup(c.Request.Context(), p.lookup)
	if _, logical := types.ParseResourcePath(reference); logical {
		resolver, ok := p.bindings.(access.FileCatalog)
		if !ok {
			return deny()
		}
		_, resource, err := resolver.ResolvePath(ctx, reference)
		if err != nil || resource == nil || resource.TenantID != tenant.ID {
			return deny()
		}
	}
	bound, scoped, allowed := false, false, false
	_, _, explicitBackend := types.ParseStorageBackendPath(reference)
	for _, candidate := range memberFileReferences(reference, localBaseDir, tenant) {
		origins, err := access.CheckMemberFileOrigins(ctx, nil, p.bindings, tenant.ID, candidate, "")
		if err != nil || (origins.MemberScoped && !allowMember) {
			return deny()
		}
		bound = bound || origins.KBBound
		scoped = scoped || origins.MemberScoped
		_, _, candidateBackend := types.ParseStorageBackendPath(candidate)
		if candidate == reference || (!explicitBackend && !candidateBackend) {
			allowed = allowed || origins.Allowed
		}
		// Old signed physical paths may carry a tenant nominated at signing
		// time. A different owner in the path still gets checked for a live
		// member binding, without treating the path itself as authorization.
		if !allowMember {
			pathTenant, _ := secutils.LocalKnowledgeOriginalAliases(candidate)
			if pathTenant == 0 {
				pathTenant = secutils.ParseTenantIDFromStoragePath(candidate)
			}
			if pathTenant != 0 && pathTenant != tenant.ID {
				other, err := access.CheckMemberFileOrigins(ctx, nil, p.bindings, pathTenant, candidate, "")
				if err != nil || other.MemberScoped {
					return deny()
				}
			}
		}
	}
	if scoped && !allowed {
		return deny()
	}
	if bound {
		// An active organization/tenant library may later enter member mode.
		return "private, no-store", true
	}
	return "public, max-age=86400", true
}

// newFileServeHandler builds the file-proxy handler. It reads the tenant from
// the request context (set by whichever auth middleware precedes it), so the
// same handler backs both the authenticated /files route and the embed route
// (where EmbedAuth injects the channel's tenant). Tenant ownership of the
// requested path is enforced via ValidateStoragePathTenant either way.
func newFileServeHandler(
	globalFileService interfaces.FileService,
	storageResolver interfaces.StorageBackendResolver,
	resourceCatalog interfaces.ResourceCatalog,
	memberPolicy memberFilePolicy,
	allowMember bool,
) gin.HandlerFunc {
	absDir := localStorageAbsDir()
	if info, err := os.Stat(absDir); err != nil || !info.IsDir() {
		if err := os.MkdirAll(absDir, 0o755); err != nil {
			logger.Warnf(context.Background(), "[Router] Cannot create local storage dir %s: %v", absDir, err)
		}
	}

	return func(c *gin.Context) {
		filePath, ok := requireFilePathQuery(c)
		if !ok {
			return
		}

		tenant, _ := c.Request.Context().Value(types.TenantInfoContextKey).(*types.Tenant)
		if tenant == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: workspace context missing"})
			return
		}
		reference := filePath
		filePath, resourceResolved, ok := resolveCatalogResource(c, resourceCatalog, filePath, tenant.ID)
		if !ok {
			return
		}

		// A registered resource's tenant is authoritative. Physical provider
		// paths remain an internal locator and are not required to encode access
		// control metadata (some cloud layouts contain other numeric segments).
		if !resourceResolved {
			if err := secutils.ValidateStoragePathTenant(filePath, tenant.ID); err != nil {
				logger.Warnf(c.Request.Context(),
					"[Router] /files denied cross-tenant or invalid path: tenant_id=%d file_path=%q err=%v",
					tenant.ID, filePath, err)
				c.Header("Cache-Control", "private, no-store")
				c.JSON(http.StatusForbidden, gin.H{"error": "forbidden: file path not accessible"})
				return
			}
		}

		cacheControl, ok := memberPolicy.authorize(c, tenant, reference, absDir, allowMember)
		if !ok {
			return
		}

		backendID, provider := parseStorageTarget(filePath)
		fileSvc, resolvedProvider, ok := resolveProxyStorage(
			c.Request.Context(), "/files", tenant, backendID, provider, absDir, storageResolver, globalFileService)
		if !ok {
			c.Status(http.StatusBadRequest)
			return
		}

		reader, err := fileSvc.GetFile(c.Request.Context(), filePath)
		if err != nil {
			logger.Warnf(c.Request.Context(), "[Router] /files get file failed: tenant_id=%d provider=%s path=%q err=%v",
				tenant.ID, resolvedProvider, filePath, err)
			c.Status(http.StatusNotFound)
			return
		}

		contentType, inline := secutils.SafeContentTypeByFilename(filePath)
		streamStoredFile(c, reader, contentType, inline, cacheControl, "/files", filePath)
	}
}

// newEmbedFileServeHandler backs the anonymous embed file proxy
// (/api/v1/embed/:channel_id/files). EmbedAuth only proves the request carries
// the channel's publish token, so the object itself is authorized separately:
// it must be a registered resource of the channel's workspace bound into a
// live knowledge document the channel's agent can retrieve from. Responses are
// never publicly cacheable — they are scoped to one publish token and one KB
// selection, both of which can be revoked.
func newEmbedFileServeHandler(
	embedService interfaces.EmbedChannelService,
	globalFileService interfaces.FileService,
	storageResolver interfaces.StorageBackendResolver,
	resourceCatalogs ...interfaces.ResourceCatalog,
) gin.HandlerFunc {
	resourceCatalog := firstResourceCatalog(resourceCatalogs)
	bindings, _ := resourceCatalog.(interfaces.KBResourceLookup)
	tenantBindings, _ := resourceCatalog.(interfaces.TenantKBResourceLookup)
	absDir := localStorageAbsDir()

	return func(c *gin.Context) {
		ctx := c.Request.Context()
		rawPath := strings.TrimSpace(c.Query("file_path"))
		if rawPath == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing required parameter: file_path"})
			return
		}
		if strings.Contains(rawPath, "..") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid file path"})
			return
		}

		channel, ok := middleware.EmbedChannelFromContext(ctx)
		if !ok || channel == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: embed channel context missing"})
			return
		}
		// Re-resolve the scope on every request: the channel's agent, its KB
		// selection, and the KB bindings can all change while a page is open.
		scope := embedService.EmbedFileScope(ctx, channel)
		file, err := access.ResolveEmbedFile(
			ctx, channel.TenantID, scope, rawPath, resourceCatalog, bindings, tenantBindings)
		if err != nil {
			logger.Warnf(ctx, "[Router] embed files denied: channel_id=%s file_path=%q err=%v",
				channel.ID, rawPath, err)
			switch {
			case errors.Is(err, access.ErrForbidden):
				c.JSON(http.StatusForbidden, gin.H{"error": "forbidden: file not accessible from this channel"})
			case errors.Is(err, access.ErrNotFound):
				c.Status(http.StatusNotFound)
			default:
				c.Status(http.StatusServiceUnavailable)
			}
			return
		}

		// EmbedAuth installed the channel's workspace; storage always runs as
		// the resource-owning tenant, which ResolveEmbedFile already pinned to
		// that same workspace.
		tenant, _ := ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
		if tenant == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: workspace context missing"})
			return
		}
		backendID, provider := parseStorageTarget(file.Path)
		if file.StorageBackendID != "" {
			backendID = file.StorageBackendID
		}
		fileSvc, resolvedProvider, ok := filesvc.ResolveTenantFileServiceWithFallback(
			ctx, "embed files", tenant, backendID, provider, absDir, storageResolver, globalFileService)
		if !ok {
			c.Status(http.StatusBadRequest)
			return
		}
		reader, err := fileSvc.GetFile(ctx, file.Path)
		if err != nil {
			logger.Warnf(ctx,
				"[Router] embed files get file failed: channel_id=%s tenant_id=%d provider=%s path=%q err=%v",
				channel.ID, tenant.ID, resolvedProvider, file.Path, err)
			c.Status(http.StatusNotFound)
			return
		}
		contentType, inline := secutils.SafeContentTypeByFilename(file.Filename)
		streamStoredFile(c, reader, contentType, inline, "private, no-store", "embed files", file.Filename)
	}
}

func serveFiles(r getRouteRegistrar, globalFileService interfaces.FileService, resolvers ...interfaces.StorageBackendResolver) {
	var storageResolver interfaces.StorageBackendResolver
	if len(resolvers) > 0 {
		storageResolver = resolvers[0]
	}
	serveFilesWithResources(r, globalFileService, storageResolver, nil)
}

// serveFilesWithResources registers the tenant-scoped storage proxy.
// It is registered after auth middleware, so tenant context comes from
// authentication.
//
// Route:
//   - GET /files?file_path=<provider://...>
func serveFilesWithResources(
	r getRouteRegistrar,
	globalFileService interfaces.FileService,
	storageResolver interfaces.StorageBackendResolver,
	resourceCatalog interfaces.ResourceCatalog,
	memberPolicies ...memberFilePolicy,
) {
	logger.Infof(context.Background(), "[Router] Serving files from /files")
	// /files sits outside the /api/v1 APIKeyGate, so it carries its own
	// API-key guard. A KB-restricted key is denied (a raw storage path cannot
	// be bounded to its allow-list); full-access keys and tenant-wide retrieve
	// keys pass, since the handler still enforces same-tenant paths
	// (ValidateStoragePathTenant). Embed routes use their own
	// /embed/.../files handler.
	r.GET(
		"/files",
		middleware.AllowFileServeAPIKey(),
		newFileServeHandler(globalFileService, storageResolver, resourceCatalog, firstMemberFilePolicy(memberPolicies), true),
	)
}

// serveResourceGrants exposes short, revocable capability URLs for clients
// such as IM platforms that cannot attach a WeKnora bearer/embed token.
func serveResourceGrants(
	r *gin.Engine,
	resourceCatalog interfaces.ResourceCatalog,
	tenantService interfaces.TenantService,
	globalFileService interfaces.FileService,
	storageResolver interfaces.StorageBackendResolver,
) {
	if resourceCatalog == nil || tenantService == nil {
		return
	}
	handler := func(c *gin.Context) {
		ctx := c.Request.Context()
		resource, err := resourceCatalog.ResolveAccessGrant(ctx, c.Param("token"))
		if err != nil || resource == nil {
			c.Status(http.StatusNotFound)
			return
		}
		tenant, err := tenantService.GetTenantByID(ctx, resource.TenantID)
		if err != nil || tenant == nil {
			c.Status(http.StatusNotFound)
			return
		}

		// The grant row carries its own backend ID; only the provider scheme
		// comes from the physical path.
		_, provider := parseStorageTarget(resource.PhysicalPath)
		var fileSvc interfaces.FileService
		if storageResolver != nil {
			fileSvc, _, err = storageResolver.ResolveFileService(
				ctx, tenant, resource.StorageBackendID, provider, localStorageBaseDir())
		} else {
			fileSvc = globalFileService
		}
		if err != nil || fileSvc == nil {
			logger.Warnf(ctx, "[Router] resource grant storage resolution failed: resource_id=%s err=%v", resource.ID, err)
			c.Status(http.StatusNotFound)
			return
		}
		reader, err := fileSvc.GetFile(ctx, resource.PhysicalPath)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}

		fileName := resource.OriginalName
		if fileName == "" {
			fileName = resource.PhysicalPath
		}
		contentType, inline := secutils.SafeContentTypeByFilename(fileName)
		streamStoredFile(c, reader, contentType, inline, "private, no-store",
			"resource grant (resource_id="+resource.ID+")", fileName)
	}
	r.GET("/r/:token", handler)
	r.HEAD("/r/:token", handler)
}

// serveKBScopedFiles registers the KB-scoped file proxy used to render images
// embedded in a knowledge base's content (chunks / wiki pages). Unlike the
// tenant-scoped /files route, this route consumes RequireKBAccess's exact KB
// grant. The file must be owned by that KB's tenant and have a live document
// binding or a verifiable original in a live document. Only then does
// storage execute under the owner tenant.
//
// Route:
//   - GET /api/v1/knowledge-bases/:id/files?file_path=<provider://...>
func serveKBScopedFiles(
	r *gin.RouterGroup,
	g *rbacGuards,
	tenantService interfaces.TenantService,
	globalFileService interfaces.FileService,
	storageResolver interfaces.StorageBackendResolver,
	resourceCatalogs ...interfaces.ResourceCatalog,
) {
	logger.Infof(context.Background(), "[Router] Serving KB-scoped files from /knowledge-bases/:id/files")
	// Preserve the existing file-route API-key policy: KB-restricted keys are
	// denied; full-access and tenant-wide retrieve keys still need KBAccessRead.
	g.apiKeyRoute(r, http.MethodGet, "/knowledge-bases/:id/files",
		apiKeyRetrieve(apiKeyFullAccess()),
		middleware.AllowFileServeAPIKey(),
		g.Viewer(),
		g.KBAccessRead("id"),
		newKBScopedFileServeHandlerWithResources(
			tenantService,
			globalFileService,
			storageResolver,
			firstResourceCatalog(resourceCatalogs),
		),
	)
}

func firstResourceCatalog(catalogs []interfaces.ResourceCatalog) interfaces.ResourceCatalog {
	if len(catalogs) == 0 {
		return nil
	}
	return catalogs[0]
}

func newKBScopedFileServeHandlerWithResources(
	tenantService interfaces.TenantService,
	globalFileService interfaces.FileService,
	storageResolver interfaces.StorageBackendResolver,
	resourceCatalog interfaces.ResourceCatalog,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		reference, ok := requireFilePathQuery(c)
		if !ok {
			return
		}
		grant, _ := middleware.KBAccessFromContext(c)
		bindings, _ := resourceCatalog.(interfaces.KBResourceLookup)
		file, err := access.ResolveKBFile(
			c.Request.Context(),
			grant,
			c.Param("id"),
			reference,
			resourceCatalog,
			bindings,
		)
		if fileAccessError(c, err) {
			return
		}
		serveAuthorizedFile(c, file, tenantService, globalFileService, storageResolver, "KB files")
	}
}

// newMessageScopedFileServeHandler serves resources rendered inside one
// assistant message. The message service first proves that the caller owns the
// containing session, and the persisted message must reference the exact file.
// For cross-workspace resources we then require either the
// message's agent to still be shared from the resource-owning workspace, or —
// when the reply was produced by the caller's own agent over an org-shared
// knowledge base — that the resource's KB is still shared to the caller.
//
// The owner tenant comes from the resource registry whenever possible. This
// also keeps old messages (written before agent_tenant_id was populated)
// readable without accepting a client-provided source workspace ID.
func newMessageScopedFileServeHandler(
	messageService messageFileLookup,
	agentShareService sharedAgentFileLookup,
	tenantService interfaces.TenantService,
	globalFileService interfaces.FileService,
	storageResolver interfaces.StorageBackendResolver,
	resourceCatalog interfaces.ResourceCatalog,
	kbShareAuth messageKBShareAuthorizer,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		reference, ok := requireFilePathQuery(c)
		if !ok {
			return
		}
		file, err := access.ResolveMessageFile(c.Request.Context(), c.Param("id"), c.Param("message_id"), reference,
			messageService, agentShareService, resourceCatalog, kbShareAuth)
		if fileAccessError(c, err) {
			return
		}
		serveAuthorizedFile(c, file, tenantService, globalFileService, storageResolver, "message files")
	}
}

// Storage consumes the authorized locator; it never infers permissions from
// a context tenant or attempts a different resource after an authorization error.
func serveAuthorizedFile(c *gin.Context, file access.FileAccess, tenants interfaces.TenantService,
	global interfaces.FileService, resolver interfaces.StorageBackendResolver, tag string,
) {
	ctx := types.WithExecutionTenant(c.Request.Context(), file.OwnerTenantID)
	tenant, err := tenants.GetTenantByID(ctx, file.OwnerTenantID)
	if err != nil || tenant == nil {
		c.Status(http.StatusNotFound)
		return
	}
	backendID, provider := parseStorageTarget(file.Path)
	if provider == "" && secutils.IsLocalKnowledgeOriginal(file.Path, file.OwnerTenantID) {
		provider = "local"
	}
	if file.StorageBackendID != "" {
		backendID = file.StorageBackendID
	}
	svc, _, ok := resolveProxyStorage(
		ctx,
		tag,
		tenant,
		backendID,
		provider,
		localStorageAbsDir(),
		resolver,
		global,
	)
	if !ok {
		c.Status(http.StatusBadRequest)
		return
	}
	reader, err := svc.GetFile(ctx, file.Path)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	if err := filetransport.Serve(c.Writer, c.Request, reader, filetransport.Options{
		Filename: file.Filename, CacheControl: "private, no-store",
	}); err != nil {
		logger.Warnf(ctx, "%s stream failed: %v", tag, err)
	}
}

func fileAccessError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, access.ErrNotFound):
		c.Status(http.StatusNotFound)
	case errors.Is(err, access.ErrUnauthorized):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: workspace context missing"})
	case errors.Is(err, access.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden: file not accessible from this resource"})
	default:
		if app, ok := apperrors.IsAppError(err); ok {
			c.JSON(app.HTTPCode, gin.H{"error": app.Message})
		} else {
			logger.Warnf(c.Request.Context(), "file authorization failed: %v", err)
			c.Status(http.StatusServiceUnavailable)
		}
	}
	return true
}

// serveMessageScopedFiles registers the authenticated proxy used by the chat
// renderer for assistant-message resources. The chat API-key capability is
// sufficient because GetMessage enforces ownership of the API key's session.
func serveMessageScopedFiles(
	r *gin.RouterGroup,
	g *rbacGuards,
	messageService interfaces.MessageService,
	agentShareService interfaces.AgentShareService,
	tenantService interfaces.TenantService,
	globalFileService interfaces.FileService,
	storageResolver interfaces.StorageBackendResolver,
	resourceCatalog interfaces.ResourceCatalog,
	kbShareService interfaces.KBShareService,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
) {
	g.apiKeyRoute(
		r,
		http.MethodGet,
		"/sessions/:id/messages/:message_id/files",
		apiKeyChat(apiKeyFullAccess()),
		g.Viewer(),
		newMessageScopedFileServeHandler(
			messageService,
			agentShareService,
			tenantService,
			globalFileService,
			storageResolver,
			resourceCatalog,
			messageKBShareAuthorizer{
				ShareGuard: kbShareService,
				KBs:        kbService,
				Knowledges: knowledgeService,
			},
		),
	)
}

// servePresignedFiles serves files via HMAC-signed URLs without requiring authentication.
// This is used by IM channels to serve images that are embedded in bot replies.
//
// Routes:
//   - GET  /api/v1/files/presigned?file_path=<provider://...>&tenant_id=<id>&expires=<unix>&sig=<hmac>
//   - HEAD /api/v1/files/presigned?...  (IM platforms issue HEAD first to validate
//     Content-Type / Content-Length before rendering image previews; HEAD must
//     succeed or the inline image renders as broken)
//
// Failure paths log client IP + User-Agent + (truncated) file_path so operators
// can correlate an IM platform's fetch against the upstream signing log line.
// Without this it is otherwise impossible to tell whether a "broken image" is
// caused by an expired signature, a stale URL cached by the platform, the
// platform's IP being blocked, or the URL simply never reaching us.
func servePresignedFiles(r *gin.Engine, tenantService interfaces.TenantService, storageResolver interfaces.StorageBackendResolver, memberPolicies ...memberFilePolicy) {
	handler := presignedFileHandlerWithPolicy(tenantService, localStorageAbsDir(), storageResolver, firstMemberFilePolicy(memberPolicies))
	r.GET("/api/v1/files/presigned", handler)
	r.HEAD("/api/v1/files/presigned", handler)
}

// presignedFileHandler returns the shared Gin handler used by both GET and HEAD.
// For HEAD requests it returns the same status + headers but does not stream
// the body — this is enough for IM platforms to validate the URL while saving
// us a full read of the backing object.
func presignedFileHandler(tenantService interfaces.TenantService, absDir string, resolvers ...interfaces.StorageBackendResolver) gin.HandlerFunc {
	var storageResolver interfaces.StorageBackendResolver
	if len(resolvers) > 0 {
		storageResolver = resolvers[0]
	}
	return presignedFileHandlerWithPolicy(tenantService, absDir, storageResolver, memberFilePolicy{})
}

func presignedFileHandlerWithPolicy(tenantService interfaces.TenantService, absDir string,
	storageResolver interfaces.StorageBackendResolver, memberPolicy memberFilePolicy,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		clientIP := c.ClientIP()
		userAgent := c.Request.UserAgent()

		filePath := strings.TrimSpace(c.Query("file_path"))
		tenantIDStr := strings.TrimSpace(c.Query("tenant_id"))
		expiresStr := strings.TrimSpace(c.Query("expires"))
		sig := strings.TrimSpace(c.Query("sig"))

		if filePath == "" || tenantIDStr == "" || expiresStr == "" || sig == "" {
			logger.Warnf(ctx, "[Router] /files/presigned missing params: client_ip=%s ua=%q file_path=%q tenant_id=%q expires=%q has_sig=%v",
				clientIP, userAgent, filePath, tenantIDStr, expiresStr, sig != "")
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing required parameters"})
			return
		}
		if strings.Contains(filePath, "..") {
			logger.Warnf(ctx, "[Router] /files/presigned rejected path traversal: client_ip=%s file_path=%q", clientIP, filePath)
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid file path"})
			return
		}

		tenantID, err := strconv.ParseUint(tenantIDStr, 10, 64)
		if err != nil {
			logger.Warnf(ctx, "[Router] /files/presigned invalid tenant_id: client_ip=%s tenant_id=%q err=%v", clientIP, tenantIDStr, err)
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid tenant_id"})
			return
		}

		// Verify HMAC signature and expiry. Logged at Warn because every 403
		// here is a signal worth investigating: either the URL was tampered
		// with, the IM platform cached an expired URL, or SYSTEM_AES_KEY was
		// rotated without invalidating in-flight links.
		if !secutils.VerifyFileURLSig(filePath, tenantID, expiresStr, sig) {
			logger.Warnf(ctx, "[Router] /files/presigned sig invalid or expired: client_ip=%s ua=%q tenant_id=%d file_path=%q expires=%s",
				clientIP, userAgent, tenantID, filePath, expiresStr)
			c.JSON(http.StatusForbidden, gin.H{"error": "invalid or expired signature"})
			return
		}

		tenant, err := tenantService.GetTenantByID(ctx, tenantID)
		if err != nil {
			logger.Warnf(ctx, "[Router] /files/presigned tenant lookup failed: client_ip=%s tenant_id=%d err=%v", clientIP, tenantID, err)
			c.Status(http.StatusNotFound)
			return
		}

		cacheControl, ok := memberPolicy.authorize(c, tenant, filePath, absDir, false)
		if !ok {
			return
		}

		backendID, provider := parseStorageTarget(filePath)
		fileSvc, resolvedProvider, err := resolveFileService(ctx, tenant, backendID, provider, absDir, storageResolver)
		if err != nil {
			logger.Warnf(ctx, "[Router] /files/presigned resolve file service failed: client_ip=%s tenant_id=%d provider=%s err=%v",
				clientIP, tenantID, provider, err)
			c.Status(http.StatusBadRequest)
			return
		}

		// HEAD short-circuits the body read inside streamStoredFile. We still
		// need to confirm the object exists via GetFile: skipping it entirely
		// for HEAD would risk reporting 200 for a signed URL that no longer
		// points at a real object, making subsequent GETs from the same client
		// mysteriously fail.
		reader, err := fileSvc.GetFile(ctx, filePath)
		if err != nil {
			logger.Warnf(ctx, "[Router] /files/presigned get file failed: client_ip=%s tenant_id=%d provider=%s path=%q err=%v",
				clientIP, tenantID, resolvedProvider, filePath, err)
			c.Status(http.StatusNotFound)
			return
		}

		contentType, inline := secutils.SafeContentTypeByFilename(filePath)
		streamStoredFile(c, reader, contentType, inline, cacheControl, "/files/presigned")
	}
}

// servePresignedPreview registers an Admin-only diagnostic endpoint that
// returns the presigned HTTP URL that *would be* generated for a given
// storage path by the calling tenant's current storage config — exactly the
// URL an IM channel would embed in a reply. Operators can paste the result
// into a 4G/mobile browser to verify public reachability without having to
// send a real message through an IM bot.
//
// The path must belong to the calling tenant, exactly as on /files: signing
// is a read, and an unconfined signer would turn any known resource handle or
// tenant path into an anonymous URL.
//
// Route:
//   - GET /api/v1/files/presigned-preview?file_path=<provider://...>
func servePresignedPreview(
	r getRouteRegistrar,
	cfg *config.Config,
	storageResolver interfaces.StorageBackendResolver,
	resourceCatalog interfaces.ResourceCatalog,
	memberPolicies ...memberFilePolicy,
) {
	absDir := localStorageAbsDir()
	memberPolicy := firstMemberFilePolicy(memberPolicies)

	// This route is registered on the engine root, NOT the /api/v1 group,
	// so the APIKeyGate never runs for it. RequireRole short-circuits
	// API-key principals (deferring to that absent gate), which would let
	// any valid key past the Admin check. Deny API keys explicitly first.
	r.GET("/api/v1/files/presigned-preview",
		middleware.DenyAPIKeyPrincipal(),
		middleware.RequireRole(types.TenantRoleAdmin, cfg),
		func(c *gin.Context) {
			ctx := c.Request.Context()
			filePath, ok := requireFilePathQuery(c)
			if !ok {
				return
			}

			tenant, _ := ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
			if tenant == nil {
				c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: workspace context missing"})
				return
			}

			// Sign the original reference so a resource keeps its /r/ grant
			// form; the resolved physical path is only used for the check.
			_, resourceResolved, ok := resolveCatalogResource(c, resourceCatalog, filePath, tenant.ID)
			if !ok {
				return
			}
			if !resourceResolved {
				if err := secutils.ValidateStoragePathTenant(filePath, tenant.ID); err != nil {
					c.JSON(http.StatusForbidden, gin.H{"error": "forbidden: file path not accessible"})
					return
				}
			}

			if _, ok := memberPolicy.authorize(c, tenant, filePath, absDir, false); !ok {
				return
			}

			backendID, provider := parseStorageTarget(filePath)
			fileSvc, resolvedProvider, err := resolveFileService(ctx, tenant, backendID, provider, absDir, storageResolver)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"error":    err.Error(),
					"provider": provider,
					"hint":     "workspace storage config is missing or incomplete for this provider",
				})
				return
			}

			httpURL, err := fileSvc.GetFileURL(ctx, filePath)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error":    err.Error(),
					"provider": resolvedProvider,
					"hint":     "GetFileURL failed; for local storage this usually means APP_EXTERNAL_URL is unset",
				})
				return
			}

			// Detect the "no-op" case where local storage falls back to the
			// provider:// path because APP_EXTERNAL_URL is missing. Surfacing
			// this explicitly is the whole point of the endpoint.
			rewritten := httpURL != filePath
			hint := ""
			if !rewritten {
				hint = "URL unchanged; for local storage set APP_EXTERNAL_URL to enable presigned HTTP URLs"
			}

			c.JSON(http.StatusOK, gin.H{
				"file_path": filePath,
				"provider":  resolvedProvider,
				"url":       httpURL,
				"rewritten": rewritten,
				"hint":      hint,
			})
		})
}
