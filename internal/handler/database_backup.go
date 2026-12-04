package handler

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// Database backup / restore endpoints (SystemAdmin only, JWT).
//
// Execution is delegated to the host release-agent (see
// service.DatabaseBackupService); this layer only validates input and maps
// service errors onto HTTP status codes.

func (h *SystemHandler) databaseBackupUnavailable(c *gin.Context) bool {
	if h.databaseBackupSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "数据库备份服务未初始化"})
		return true
	}
	return false
}

// ListDatabaseBackups returns the agent's dump files, the run history and the
// last backup/restore results. GET /system/admin/database/backups
func (h *SystemHandler) ListDatabaseBackups(c *gin.Context) {
	if h.databaseBackupUnavailable(c) {
		return
	}
	ctx := logger.CloneContext(c.Request.Context())
	c.JSON(http.StatusOK, h.databaseBackupSvc.Overview(ctx))
}

type databaseBackupCreateRequest struct {
	Trigger string `json:"trigger"`
}

// CreateDatabaseBackup starts an asynchronous backup. POST 202 +
// {"started":true, "run":{...}}; the UI polls ListDatabaseBackups.
func (h *SystemHandler) CreateDatabaseBackup(c *gin.Context) {
	if h.databaseBackupUnavailable(c) {
		return
	}
	ctx := logger.CloneContext(c.Request.Context())
	var req databaseBackupCreateRequest
	_ = c.ShouldBindJSON(&req)
	trigger := strings.TrimSpace(req.Trigger)
	if trigger == "" {
		trigger = types.BackupTriggerManual
	}
	actor, _ := types.UserIDFromContext(ctx)
	run, err := h.databaseBackupSvc.StartBackup(ctx, trigger, actor)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"started": true, "run": run})
}

// DeleteDatabaseBackup deletes one dump file and its history row.
// DELETE /system/admin/database/backups?name=xxx.dump
func (h *SystemHandler) DeleteDatabaseBackup(c *gin.Context) {
	if h.databaseBackupUnavailable(c) {
		return
	}
	ctx := logger.CloneContext(c.Request.Context())
	name := strings.TrimSpace(c.Query("name"))
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 name 参数"})
		return
	}
	if err := h.databaseBackupSvc.DeleteBackup(ctx, name); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "name": name})
}

type databaseBackupRestoreRequest struct {
	Name string `json:"name"`
	// Confirm must be the literal "RESTORE". The restore drops the live
	// database name and restarts the app container; a bare filename is too
	// easy to send by accident.
	Confirm string `json:"confirm"`
}

// RestoreDatabaseBackup rolls the database back to one dump. The agent stops
// this container, swaps the database and starts it again, so the client will
// usually lose the connection — the UI treats that as "in progress".
// POST /system/admin/database/backups/restore
func (h *SystemHandler) RestoreDatabaseBackup(c *gin.Context) {
	if h.databaseBackupUnavailable(c) {
		return
	}
	ctx := logger.CloneContext(c.Request.Context())
	var req databaseBackupRestoreRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体非法: " + err.Error()})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少备份文件名"})
		return
	}
	if req.Confirm != "RESTORE" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "二次确认不匹配（需传入 confirm=RESTORE）"})
		return
	}
	actor, _ := types.UserIDFromContext(ctx)
	run, err := h.databaseBackupSvc.RestoreBackup(ctx, req.Name, actor)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"started": true, "run": run})
}

// checkReleaseAgentToken authenticates a callback from the host release-agent
// using the shared RELEASE_AGENT_TOKEN instead of a user JWT.
func (h *SystemHandler) checkReleaseAgentToken(c *gin.Context) bool {
	token := strings.TrimSpace(os.Getenv("RELEASE_AGENT_TOKEN"))
	if token == "" {
		c.JSON(http.StatusServiceUnavailable,
			gin.H{"error": "未配置 RELEASE_AGENT_TOKEN，无法接受 release-agent 回调"})
		return false
	}
	got := strings.TrimSpace(c.GetHeader("X-Release-Token"))
	if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return false
	}
	return true
}

// AdoptDatabaseBackup archives a dump that the release-agent created outside
// the platform (the pre-release dump taken before swapping images).
// This route is registered before the global Auth middleware and is
// authenticated with the shared RELEASE_AGENT_TOKEN: the caller is the host
// agent, not a user.
// POST /api/v1/system/admin/database/backups/adopt?name=weknora-pre-xxx.dump
func (h *SystemHandler) AdoptDatabaseBackup(c *gin.Context) {
	if !h.checkReleaseAgentToken(c) {
		return
	}
	h.archiveDatabaseBackup(c)
}

// AgentPreReleaseSettings lets the host release-agent read whether the
// pre-deploy dump is enabled before it starts pg_dump. Authenticated with the
// same shared token; registered before the global Auth middleware.
// GET /api/v1/system/admin/database/backups/pre-release-settings
func (h *SystemHandler) AgentPreReleaseSettings(c *gin.Context) {
	if !h.checkReleaseAgentToken(c) {
		return
	}
	if h.databaseBackupUnavailable(c) {
		return
	}
	ctx := logger.CloneContext(c.Request.Context())
	cfg := h.databaseBackupSvc.LoadPreReleaseConfig(ctx)
	c.JSON(http.StatusOK, gin.H{
		"enabled":  cfg.Enabled,
		"target":   cfg.Target,
		"max_keep": cfg.MaxKeep,
	})
}

// ArchiveDatabaseBackup archives a host-side dump on behalf of a system admin,
// e.g. a pre-release dump left behind when the agent could not reach the app
// during a deploy.
// POST /system/admin/database/backups/archive?name=xxx.dump
func (h *SystemHandler) ArchiveDatabaseBackup(c *gin.Context) {
	h.archiveDatabaseBackup(c)
}

func (h *SystemHandler) archiveDatabaseBackup(c *gin.Context) {
	if h.databaseBackupUnavailable(c) {
		return
	}
	name := strings.TrimSpace(c.Query("name"))
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 name 参数"})
		return
	}
	ctx := logger.CloneContext(c.Request.Context())
	res, err := h.databaseBackupSvc.AdoptHostBackup(ctx, name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}
