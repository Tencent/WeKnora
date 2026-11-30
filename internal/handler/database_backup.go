package handler

import (
	"net/http"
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
