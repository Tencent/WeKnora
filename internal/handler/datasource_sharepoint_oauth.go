package handler

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/sharepoint"
	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type sharePointAuthorizationRequest struct {
	KnowledgeBase string `json:"knowledge_base_id" binding:"required"`
	Source        string `json:"data_source_id"`
	Site          string `json:"site_url"`
	Name          string `json:"name"`
	Origin        string `json:"origin"`
	ScopeMode     string `json:"scope_mode"`
	State         string `json:"state"`
	Ticket        string `json:"ticket"`
	Code          string `json:"code"`
}

func (h *DataSourceHandler) sharePointAuthorizationRequest(
	c *gin.Context,
) (sharePointAuthorizationRequest, uint64, string, bool) {
	var req sharePointAuthorizationRequest
	ctx := c.Request.Context()
	tenant := h.getTenantID(c)
	user, ok := types.UserIDFromContext(ctx)
	_, apiKey := types.TenantAPIKeyScopeFromContext(ctx)
	if !ok || user == "" || tenant == 0 || apiKey {
		c.Status(http.StatusForbidden)
		return req, 0, "", false
	}
	if c.ShouldBindJSON(&req) != nil {
		c.Status(http.StatusBadRequest)
		return req, 0, "", false
	}
	if _, status, msg := h.getOwnedKnowledgeBase(ctx, tenant, req.KnowledgeBase); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return req, 0, "", false
	}
	if req.Source != "" {
		source, status, msg := h.getOwnedDataSource(ctx, tenant, req.Source)
		if status != http.StatusOK {
			c.JSON(status, gin.H{"error": msg})
			return req, 0, "", false
		}
		cfg, err := source.ParseConfig()
		if source.KnowledgeBaseID != req.KnowledgeBase || source.Type != types.ConnectorTypeSharePoint ||
			err != nil || cfg == nil || cfg.Credentials["auth_mode"] != datasource.SharePointDelegatedMode {
			c.JSON(400, gin.H{"error": "SharePoint delegated connection required"})
			return req, 0, "", false
		}
		req.Site, _ = cfg.Credentials["site_url"].(string)
		if req.ScopeMode == "" {
			if scope, ok := cfg.Credentials["scope"].(string); ok {
				req.ScopeMode = datasource.SharePointScopeModeForScope(scope)
			}
		}
	}
	c.Header("Cache-Control", "no-store")
	return req, tenant, user, true
}

// BeginSharePointAuthorization binds a PKCE flow to the current editor.
// @Summary Start SharePoint OAuth
// @Tags DataSource
// @Accept json
// @Produce json
// @Param request body sharePointAuthorizationRequest true "Site, scope mode, origin and knowledge base"
// @Success 200 {object} sharepoint.Authorization
// @Failure 400 {object} map[string]string
// @Router /datasource/sharepoint-oauth/begin [post]
func (h *DataSourceHandler) BeginSharePointAuthorization(c *gin.Context) {
	req, tenant, user, ok := h.sharePointAuthorizationRequest(c)
	if !ok {
		return
	}
	flow, err := sharepoint.BeginAuthorization(
		tenant, user, req.KnowledgeBase, req.Source, req.Site, req.Origin, req.ScopeMode)
	if err != nil {
		dataSourceRequestError(c, err, "Microsoft authorization is unavailable or the site URL is invalid")
		return
	}
	c.JSON(http.StatusOK, flow)
}

// FinishSharePointAuthorization creates a draft or renews a delegated source.
// @Summary Finish SharePoint OAuth
// @Tags DataSource
// @Accept json
// @Produce json
// @Param request body sharePointAuthorizationRequest true "Bound state, ticket and authorization code"
// @Success 200 {object} dto.DataSourceResponse
// @Failure 400 {object} map[string]string
// @Router /datasource/sharepoint-oauth/finish [post]
func (h *DataSourceHandler) FinishSharePointAuthorization(c *gin.Context) {
	req, tenant, user, ok := h.sharePointAuthorizationRequest(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	credentials, err := sharepoint.FinishAuthorization(ctx, tenant, user, req.KnowledgeBase, req.Source,
		req.State, req.Ticket, req.Code)
	if err != nil {
		dataSourceRequestError(c, err, "Microsoft authorization failed. Start the authorization again.")
		return
	}
	var source *types.DataSource
	if req.Source != "" {
		source, err = h.service.UpdateDataSourceCredentials(ctx, req.Source, credentials)
	} else {
		raw, marshalErr := json.Marshal(types.DataSourceConfig{
			Type:        types.ConnectorTypeSharePoint,
			Credentials: credentials,
		})
		if marshalErr != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		source, err = h.service.CreateDataSource(ctx, &types.DataSource{
			Type: types.ConnectorTypeSharePoint, TenantID: tenant, KnowledgeBaseID: req.KnowledgeBase, Name: req.Name,
			Status: types.DataSourceStatusPaused, SyncMode: types.SyncModeIncremental,
			ConflictStrategy: types.ConflictStrategyOverwrite, Config: raw,
		})
	}
	if err != nil {
		logger.Warnf(ctx, "[sharepoint-oauth] finish authorization failed: %v", err)
		dataSourceRequestError(c, err, "Could not authorize the SharePoint data source. Check site access.")
		return
	}
	c.JSON(http.StatusOK, dto.NewDataSourceResponse(source))
}

// SharePointAuthorizationCallback relays the fragment to the same-origin editor.
// @Summary Complete the Microsoft authorization popup
// @Tags DataSource
// @Produce html
// @Success 200 {string} string
// @Router /datasource/sharepoint-oauth/callback [get]
func (h *DataSourceHandler) SharePointAuthorizationCallback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	hash := sha256.Sum256([]byte(sharePointCallbackScript))
	c.Header("Content-Security-Policy", "default-src 'none'; script-src 'sha256-"+
		base64.StdEncoding.EncodeToString(hash[:])+"'; frame-ancestors 'none'; base-uri 'none'")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(sharePointCallbackHTML))
}

// No provider input is embedded in the script or rendered as HTML.
const sharePointCallbackHTML = `<!doctype html><html><head>
<meta charset="utf-8"><title>SharePoint authorization</title></head>
<body><p>Return to WeKnora to finish authorization.</p><script>` + sharePointCallbackScript + `</script></body></html>`

const sharePointCallbackScript = `
const query = new URLSearchParams(location.hash.slice(1))
history.replaceState(null, "", location.pathname)
const message = {
    type: "weknora-sharepoint-oauth",
    state: query.get("state"),
    code: query.get("code"),
    error: query.has("error")
}
if (message.state && typeof BroadcastChannel !== "undefined") {
  const channel = new BroadcastChannel("weknora-sharepoint-" + message.state)
  channel.postMessage(message)
  channel.close()
}
if (window.opener) window.opener.postMessage(message, location.origin)
`
