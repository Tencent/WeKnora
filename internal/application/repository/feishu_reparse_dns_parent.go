package repository

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// Recognize only the old server-owned base-URL DNS preflight diagnostic for
// official Feishu/Lark endpoints. The audit and failed request stay immutable.
// All ordinary binding fences and fresh source/content verification still apply.
func sourceReparseLegacyDNSAudit(
	tx *gorm.DB, ds *types.DataSource, previous *types.FeishuDocumentReparse,
) (bool, error) {
	if previous.ID == "" || previous.ExecutionID == "" || previous.Generation <= 0 {
		return false, nil
	}
	var row types.TaskPendingOp
	err := tx.Where("task_type=? AND scope=? AND scope_id=? AND tenant_id=? AND dedup_key=? AND op=?",
		"feishu:reparse_failure_audit", sourceReparseFailureScope, previous.ID, ds.TenantID,
		"attempt:"+strconv.Itoa(previous.Attempts), "recorded").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var audit struct {
		RequestID    string                    `json:"request_id"`
		DataSourceID string                    `json:"data_source_id"`
		KnowledgeID  string                    `json:"knowledge_id"`
		Attempt      int                       `json:"attempt"`
		ExecutionID  string                    `json:"execution_id"`
		Generation   int64                     `json:"execution_generation"`
		FailureCode  string                    `json:"failure_code"`
		Facts        sourceReparseFailureFacts `json:"facts"`
	}
	if json.Unmarshal(row.Payload, &audit) != nil || audit.RequestID != previous.ID ||
		audit.DataSourceID != ds.ID || audit.DataSourceID != previous.DataSourceID ||
		audit.KnowledgeID != previous.KnowledgeID || audit.Attempt != previous.Attempts ||
		audit.ExecutionID != previous.ExecutionID || audit.Generation != previous.Generation ||
		audit.FailureCode != "source_address_blocked" || audit.Facts.FingerprintTruncated ||
		audit.Facts.ErrorType != "*fmt.wrapError" {
		return false, nil
	}
	for _, host := range []string{"open.feishu.cn", "open.larksuite.com"} {
		message := "base_url SSRF validation failed: outbound target requires SSRF verification: " +
			"SSRF validation failed: DNS resolution failed for hostname " + host +
			": cannot verify if it resolves to safe IP"
		digest := sha256.Sum256([]byte(message))
		if audit.Facts.Fingerprint == hex.EncodeToString(digest[:]) {
			return true, nil
		}
	}
	return false, nil
}
