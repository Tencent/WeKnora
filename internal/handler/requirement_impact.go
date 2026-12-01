package handler

import (
	"net/http"
	"strconv"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/requirementimpact"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// RequirementImpactHandler exposes the persisted regression-scope reports and
// the explicit incremental / full-rebuild ingest entry points. Regular file
// upload keeps its own pipeline; this handler only adds the impact analysis on
// top of already-stored knowledge files.
type RequirementImpactHandler struct {
	store     *requirementimpact.Store
	knowledge *KnowledgeHandler
}

func NewRequirementImpactHandler(store *requirementimpact.Store, knowledge *KnowledgeHandler) *RequirementImpactHandler {
	return &RequirementImpactHandler{store: store, knowledge: knowledge}
}

// ListReports godoc
// @Summary      回归清单列表
// @Description  列出本知识库已持久化的回归影响报告（增量或全量），最新在前。
// @Tags         知识管理
// @Produce      json
// @Param        id    path   string true  "知识库ID"
// @Param        limit query  int    false "返回条数（默认 20，最大 100）"
// @Success      200 {object} handler.DataResponse
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/impact-reports [get]
func (h *RequirementImpactHandler) ListReports(c *gin.Context) {
	_, kbID, tenantID, _, err := h.knowledge.validateKnowledgeBaseAccess(c)
	if err != nil {
		c.Error(err)
		return
	}
	limit := 20
	if v := c.Query("limit"); v != "" {
		if n, e := strconv.Atoi(v); e == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	rows, err := h.store.ListReports(c.Request.Context(), tenantID, kbID, limit)
	if err != nil {
		logger.ErrorWithFields(c.Request.Context(), err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}
	views := make([]*requirementimpact.ReportView, 0, len(rows))
	for i := range rows {
		view, e := requirementimpact.DecodeReportView(&rows[i])
		if e != nil {
			logger.ErrorWithFields(c.Request.Context(), e, nil)
			c.Error(errors.NewInternalServerError(e.Error()))
			return
		}
		views = append(views, view)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

// GetReport godoc
// @Summary      回归清单详情
// @Description  按报告 ID 读取一份回归影响报告，含差异、命中规则、功能点、测试点与证据位置。
// @Tags         知识管理
// @Produce      json
// @Param        id        path string true "知识库ID"
// @Param        report_id path int    true "报告ID"
// @Success      200 {object} handler.DataResponse
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/impact-reports/{report_id} [get]
func (h *RequirementImpactHandler) GetReport(c *gin.Context) {
	_, kbID, tenantID, _, err := h.knowledge.validateKnowledgeBaseAccess(c)
	if err != nil {
		c.Error(err)
		return
	}
	id, err := strconv.ParseUint(c.Param("report_id"), 10, 64)
	if err != nil {
		c.Error(errors.NewBadRequestError("报告 ID 非法"))
		return
	}
	row, err := h.store.GetReport(c.Request.Context(), tenantID, kbID, id)
	if err != nil {
		logger.ErrorWithFields(c.Request.Context(), err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}
	if row == nil {
		c.Error(errors.NewNotFoundError("报告不存在"))
		return
	}
	view, err := requirementimpact.DecodeReportView(row)
	if err != nil {
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
}

// AnalyzeKnowledge godoc
// @Summary      对已上传文档执行回归影响分析
// @Description  读取知识库中一份已上传的 Excel（PRD 含「回归引用」页签则更新规则；配置表则按业务 ID 增量比较并只写差异行），
// @Description  生成绑定版本对的持久化回归清单。mode=full 时以空基线全量重建，用于与增量路径对照。
// @Tags         知识管理
// @Produce      json
// @Param        id           path string true "知识库ID"
// @Param        knowledge_id path string true "文档ID"
// @Param        mode         query string false "incremental（默认）或 full"
// @Param        sheet        query string false "只分析指定配置页签"
// @Param        last_column  query string false "参与比较的最后一列（A 起）；缺省按表头宽度"
// @Success      200 {object} handler.DataResponse
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/knowledge/{knowledge_id}/impact-analysis [post]
func (h *RequirementImpactHandler) AnalyzeKnowledge(c *gin.Context) {
	_, kbID, tenantID, permission, err := h.knowledge.validateKnowledgeBaseAccess(c)
	if err != nil {
		c.Error(err)
		return
	}
	if permission != types.OrgRoleAdmin && permission != types.OrgRoleEditor {
		c.Error(errors.NewForbiddenError("No permission to analyze knowledge"))
		return
	}
	knowledgeID := c.Param("knowledge_id")
	knowledge, effCtx, err := h.knowledge.resolveKnowledgeAndValidateKBAccess(c, knowledgeID, types.OrgRoleEditor)
	if err != nil {
		c.Error(err)
		return
	}
	if knowledge.KnowledgeBaseID != kbID {
		c.Error(errors.NewBadRequestError("文档不属于该知识库"))
		return
	}
	if knowledge.FileType != "xlsx" && knowledge.FileType != "xls" {
		c.Error(errors.NewBadRequestError("回归影响分析只支持 Excel 文档"))
		return
	}
	file, _, err := h.knowledge.kgService.GetKnowledgeFile(effCtx, knowledgeID)
	if err != nil {
		logger.ErrorWithFields(c.Request.Context(), err, nil)
		c.Error(errors.NewInternalServerError("读取文档文件失败").WithDetails(err.Error()))
		return
	}
	defer file.Close()

	table := c.Query("sheet")
	lastColumn := c.Query("last_column")
	var result *requirementimpact.IngestResult
	if c.DefaultQuery("mode", "incremental") == "full" {
		result, err = requirementimpact.RebuildFull(effCtx, h.store, tenantID, kbID, knowledgeID, knowledge.FileName, file, table, lastColumn)
	} else {
		result, err = requirementimpact.IngestWorkbook(effCtx, h.store, tenantID, kbID, knowledgeID, knowledge.FileName, file, table, lastColumn)
	}
	if err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}
