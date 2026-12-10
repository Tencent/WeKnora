package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type MasteryHandler struct {
	masteryService       interfaces.MasteryService
	messageService       interfaces.MessageService
	wikiService          interfaces.WikiPageService
	knowledgeBaseService interfaces.KnowledgeBaseService
}

// NewMasteryHandler creates the knowledge-guidance handler.
func NewMasteryHandler(
	masteryService interfaces.MasteryService,
	messageService interfaces.MessageService,
	wikiService interfaces.WikiPageService,
	knowledgeBaseService interfaces.KnowledgeBaseService,
) *MasteryHandler {
	return &MasteryHandler{
		masteryService:       masteryService,
		messageService:       messageService,
		wikiService:          wikiService,
		knowledgeBaseService: knowledgeBaseService,
	}
}

type recordPageViewRequest struct {
	Slug string `json:"slug"`
	// Duration is the effective viewing time in seconds (front-end cleaned).
	Duration int64 `json:"duration"`
}

// RecordPageView godoc
// @Summary      记录一次有效页面浏览
// @Tags         知识引导
// @Accept       json
// @Produce      json
// @Param        request  body  recordPageViewRequest  true  "浏览记录"
// @Success      200  {object}  map[string]interface{}
// @Router       /memory/page-view [post]
func (h *MasteryHandler) RecordPageView(c *gin.Context) {
	var req recordPageViewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	kbID := c.Param("kb_id")
	if kbID == "" || req.Slug == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kb_id and slug are required"})
		return
	}
	if req.Duration <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "duration must be positive"})
		return
	}
	// 钳制单次时长，防止客户端提交任意秒数刷高水位。
	if req.Duration > types.MasteryMaxPageViewSeconds {
		req.Duration = types.MasteryMaxPageViewSeconds
	}
	var sourceKnowledgeIDs []string
	var neighbors []string
	if h.wikiService != nil {
		page, err := h.wikiService.GetPageBySlug(c.Request.Context(), kbID, req.Slug)
		if err != nil || page == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "page not found in knowledge base"})
			return
		}
		sourceKnowledgeIDs = page.SourceKnowledgeIDs()
		// 一跳邻居（出链 ∪ 入链）：读一个页面会稍微带动与它相邻的页面。
		// 链接关系只存在于 Wiki 页面，因此在这里取好再传入——mastery 服务
		// 本身不依赖图谱，避免两个服务互相依赖。
		neighbors = append(neighbors, page.OutLinks...)
		neighbors = append(neighbors, page.InLinks...)
	}
	h.masteryService.RecordPageView(c.Request.Context(), kbID, req.Slug, req.Duration, neighbors)
	resp := gin.H{"success": true}
	// 回传该节点的最新状态，前端就地更新水位球，无需重拉整张图。
	if st, err := h.masteryService.NodeStateForSlug(c.Request.Context(), kbID, req.Slug, sourceKnowledgeIDs); err == nil {
		resp["mastery"] = st.Level
		resp["recently_active"] = st.RecentlyActive
		resp["last_active"] = st.LastActive
	}
	c.JSON(http.StatusOK, resp)
}


func (h *MasteryHandler) DeleteMastery(c *gin.Context) {
	if err := h.masteryService.DeleteAll(c.Request.Context()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}


func (h *MasteryHandler) knowledgeBaseName(c *gin.Context, kbID string) string {
	if h.knowledgeBaseService == nil {
		return kbID
	}
	kb, err := h.knowledgeBaseService.GetKnowledgeBaseByID(c.Request.Context(), kbID)
	if err != nil || kb == nil || kb.Name == "" {
		return kbID
	}
	return kb.Name
}

