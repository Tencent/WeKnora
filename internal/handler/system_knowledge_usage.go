package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// ListSystemKnowledgeUsage godoc
// @Summary      Platform-wide knowledge usage report
// @Description  SystemAdmin view of per-knowledge-base document usage over a date window: retrieval hits, answer citations, active and zero-usage document counts, with workspace filter, search, sorting and pagination.
// @Tags         System Admin
// @Produce      json
// @Param        from query string false "Start date YYYY-MM-DD in the deployment timezone (default 30 days before to)"
// @Param        to query string false "End date YYYY-MM-DD in the deployment timezone (default today)"
// @Param        tenant_id query int false "Workspace ID filter"
// @Param        workspace_id query int false "Alias of tenant_id"
// @Param        search query string false "Knowledge base or workspace name substring, at most 200 characters"
// @Param        sort query string false "Sort column: retrieve_requests (default), cited_answers, zero_usage_total, document_total"
// @Param        page query int false "Page number, starting at 1" default(1)
// @Param        page_size query int false "Page size, 1-100" default(20)
// @Success      200 {object} handler.DataResponse{data=types.SystemKnowledgeUsageOverviewResponse}
// @Failure      400 {object} map[string]string
// @Failure      503 {object} map[string]string
// @Security     Bearer
// @Router       /system/admin/knowledge-usage [get]
func (h *SystemHandler) ListSystemKnowledgeUsage(c *gin.Context) {
	if h.usageService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Knowledge usage statistics are unavailable"})
		return
	}
	q, err := parseSystemKnowledgeUsageQuery(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	data, err := h.usageService.Overview(c.Request.Context(), q)
	if err != nil {
		logger.Errorf(c.Request.Context(), "list system knowledge usage: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Unable to read knowledge usage statistics"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

// GetSystemKnowledgeUsageDetail godoc
// @Summary      Platform-wide knowledge usage detail for one knowledge base
// @Description  SystemAdmin drilldown: same per-knowledge-base report as the member endpoint, loaded without requiring workspace membership in the owning tenant.
// @Tags         System Admin
// @Produce      json
// @Param        kb_id path string true "Knowledge base ID"
// @Param        from query string false "Start date YYYY-MM-DD in the deployment timezone"
// @Param        to query string false "End date YYYY-MM-DD in the deployment timezone"
// @Param        top_limit query int false "Top list size (default 50, max 500)"
// @Param        top query int false "Alias of top_limit"
// @Success      200 {object} handler.DataResponse{data=types.SystemKnowledgeUsageDetailResponse}
// @Failure      400 {object} map[string]string
// @Failure      404 {object} map[string]string
// @Failure      503 {object} map[string]string
// @Security     Bearer
// @Router       /system/admin/knowledge-usage/{kb_id} [get]
func (h *SystemHandler) GetSystemKnowledgeUsageDetail(c *gin.Context) {
	kbID := c.Param("kb_id")
	if kbID == "" || len(kbID) > 64 || strings.TrimSpace(kbID) != kbID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid knowledge base ID"})
		return
	}
	if h.kbService == nil || h.usageService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Knowledge usage statistics are unavailable"})
		return
	}
	kb, err := h.kbService.GetKnowledgeBaseByIDOnly(c.Request.Context(), kbID)
	if errors.Is(err, apprepo.ErrKnowledgeBaseNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Knowledge base not found"})
		return
	}
	if err != nil || kb == nil {
		logger.Errorf(c.Request.Context(), "resolve knowledge base for usage detail: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Unable to read knowledge base"})
		return
	}
	q, err := parseUsageStatsQuery(c, kb.TenantID, kb.ID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	stats, err := h.usageService.Stats(c.Request.Context(), q)
	if err != nil {
		logger.Errorf(c.Request.Context(), "read system knowledge usage detail: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Unable to read knowledge usage statistics"})
		return
	}
	tenantName := ""
	if h.tenantSvc != nil {
		if tenant, tenantErr := h.tenantSvc.GetTenantByID(c.Request.Context(), kb.TenantID); tenantErr == nil && tenant != nil {
			tenantName = tenant.Name
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": types.SystemKnowledgeUsageDetailResponse{
		KnowledgeUsageStatsResponse: *stats,
		TenantID:                    kb.TenantID,
		TenantName:                  tenantName,
		KnowledgeBaseName:           kb.Name,
	}})
}

func parseSystemKnowledgeUsageQuery(c *gin.Context) (types.SystemKnowledgeUsageQuery, error) {
	loc := types.UsageLocation()
	today := types.UsageStatDay(time.Now(), loc)
	q := types.SystemKnowledgeUsageQuery{
		To:       today,
		Location: loc,
		Sort:     "retrieve_requests",
		Page:     1,
		PageSize: 20,
	}

	if raw := strings.TrimSpace(c.Query("to")); raw != "" {
		parsed, err := time.ParseInLocation(types.UsageStatDateLayout, raw, loc)
		if err != nil {
			return q, errors.New("to must be YYYY-MM-DD")
		}
		q.To = parsed
	}
	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		parsed, err := time.ParseInLocation(types.UsageStatDateLayout, raw, loc)
		if err != nil {
			return q, errors.New("from must be YYYY-MM-DD")
		}
		q.From = parsed
	} else {
		q.From = q.To.AddDate(0, 0, -(usageStatsDefaultDays - 1))
	}
	if q.From.After(q.To) {
		return q, errors.New("from must not be after to")
	}
	if q.To.Sub(q.From) > maxUsageStatsWindow {
		return q, errors.New("date range must not exceed one year")
	}

	if raw := strings.TrimSpace(firstNonEmpty(c.Query("tenant_id"), c.Query("workspace_id"))); raw != "" {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 {
			return q, errors.New("tenant_id must be a positive integer")
		}
		q.TenantID = id
	}

	q.Search = strings.TrimSpace(c.Query("search"))
	if utf8.RuneCountInString(q.Search) > 200 {
		return q, errors.New("search must be at most 200 characters")
	}

	if raw := strings.TrimSpace(c.Query("sort")); raw != "" {
		switch raw {
		case "retrieve_requests", "cited_answers", "zero_usage_total", "document_total":
			q.Sort = raw
		default:
			return q, errors.New("sort must be retrieve_requests, cited_answers, zero_usage_total, or document_total")
		}
	}
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		page, err := strconv.Atoi(raw)
		if err != nil || page < 1 {
			return q, errors.New("page must be a positive integer")
		}
		q.Page = page
	}
	if raw := strings.TrimSpace(c.Query("page_size")); raw != "" {
		size, err := strconv.Atoi(raw)
		if err != nil || size < 1 || size > 100 {
			return q, errors.New("page_size must be between 1 and 100")
		}
		q.PageSize = size
	}
	return q, nil
}
