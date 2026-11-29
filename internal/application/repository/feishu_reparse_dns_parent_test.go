package repository

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSourceDocumentReparseDNSCheckpointParentPostgres(t *testing.T) {
	db := syncdb.Open(t, "postgres")
	require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}))
	ds := &types.DataSource{ID: "source", TenantID: 1, KnowledgeBaseID: "kb"}
	for _, tc := range []struct {
		name, code, fingerprint, auditSource string
		attempts                             int
		eligible                             bool
	}{
		{"typed-third", "source_dns_verification_unavailable", "", "source", 3, true},
		{"typed-first", "source_dns_verification_unavailable", "", "source", 1, false},
		{"legacy-dns", "source_address_blocked", "dns", "source", 3, true},
		{"legacy-without-audit", "source_address_blocked", "", "source", 3, false},
		{"legacy-different-fingerprint", "source_address_blocked", "other", "source", 3, false},
		{"legacy-foreign-source-audit", "source_address_blocked", "dns", "foreign", 3, false},
		{"legacy-wrong-execution", "source_address_blocked", "wrong-execution", "source", 3, false},
		{"legacy-wrong-document", "source_address_blocked", "wrong-document", "source", 3, false},
		{"legacy-wrong-request", "source_address_blocked", "wrong-request", "source", 3, false},
		{"legacy-truncated", "source_address_blocked", "truncated", "source", 3, false},
		{"legacy-wrong-type", "source_address_blocked", "wrong-type", "source", 3, false},
		{"legacy-first", "source_address_blocked", "dns", "source", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := types.FeishuDocumentReparse{
				ID: tc.name, DataSourceID: ds.ID, TenantID: ds.TenantID,
				KnowledgeBaseID: ds.KnowledgeBaseID, KnowledgeID: tc.name,
				RootID: "root", ExternalID: "external", FileType: "xlsx",
				ConfigHash: strings.Repeat("1", 64), KBConfigHash: strings.Repeat("2", 64),
				ErrorCode: tc.code, Attempts: tc.attempts, Initiator: types.TaskInitiator{UserID: "owner"},
				ExecutionID: "synthetic-execution", Generation: 1,
			}
			payload, err := json.Marshal(previous)
			require.NoError(t, err)
			op := &types.TaskPendingOp{
				TaskType: sourceDocumentReparseTask, Scope: sourceDocumentReparseScope,
				TenantID: ds.TenantID, ScopeID: ds.ID, DedupKey: previous.KnowledgeID, Op: "failed",
				Payload: payload, EnqueuedAt: time.Now(),
			}
			require.NoError(t, db.Create(op).Error)
			if tc.fingerprint != "" {
				message := "base_url SSRF validation failed: outbound target requires SSRF verification: " +
					"SSRF validation failed: DNS resolution failed for hostname open.feishu.cn: " +
					"cannot verify if it resolves to safe IP"
				if tc.fingerprint == "other" {
					message = "synthetic deterministic policy refusal"
				}
				digest := sha256.Sum256([]byte(message))
				facts := map[string]any{"fingerprint": hex.EncodeToString(digest[:]), "error_type": "*fmt.wrapError"}
				value := map[string]any{
					"request_id": previous.ID, "data_source_id": tc.auditSource,
					"knowledge_id": previous.KnowledgeID, "attempt": tc.attempts,
					"failure_code": tc.code,
					"execution_id": previous.ExecutionID, "execution_generation": previous.Generation,
					"facts": facts,
				}
				switch tc.fingerprint {
				case "wrong-execution":
					value["execution_id"] = "other-execution"
				case "wrong-document":
					value["knowledge_id"] = "other-document"
				case "wrong-request":
					value["request_id"] = "other-request"
				case "truncated":
					facts["fingerprint_truncated"] = true
				case "wrong-type":
					facts["error_type"] = "*core.APIError"
				}
				audit, err := json.Marshal(value)
				require.NoError(t, err)
				require.NoError(t, db.Create(&types.TaskPendingOp{
					TaskType: "feishu:reparse_failure_audit", Scope: sourceReparseFailureScope,
					TenantID: ds.TenantID, ScopeID: previous.ID, DedupKey: "attempt:" + strconv.Itoa(tc.attempts),
					Op: "recorded", Payload: audit, EnqueuedAt: time.Now(),
				}).Error)
			}
			current := previous
			current.ID, current.ErrorCode, current.ReuseCheckpointID = "", "", "forged-parent"
			selected, err := sourceReparseCheckpointParent(db, ds, &current)
			require.NoError(t, err)
			if tc.eligible {
				require.Equal(t, previous.ID, selected)
			} else {
				require.Empty(t, selected)
			}
			var retained types.TaskPendingOp
			require.NoError(t, db.First(&retained, "id=?", op.ID).Error)
			require.JSONEq(t, string(payload), string(retained.Payload))
		})
	}
}
