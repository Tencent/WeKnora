package repository

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"gorm.io/gorm"
)

// WikiKnownResultEvidence is an immutable metadata-only review receipt. It
// never asserts that an old response was persisted or that an HTTP call failed.
type WikiKnownResultEvidence struct {
	PhysicalCallID string `json:"physical_call_id"`
	EvidenceSHA256 string `json:"evidence_sha256"`
	InputTokens    int64  `json:"input_tokens"`
	OutputTokens   int64  `json:"output_tokens"`
}

func knownResultFingerprintsComplete(m physicalcall.Metadata, responseHash string) bool {
	for _, hash := range []string{
		responseHash, m.ReplayKey, m.SourceContentHash, m.ContextHash,
		m.PromptHash, m.ModelConfigFingerprint, m.PromptVersion,
	} {
		if len(hash) != 64 {
			return false
		}
		decoded, err := hex.DecodeString(hash)
		if err != nil || len(decoded) != 32 {
			return false
		}
	}
	return true
}

// CanonicalWikiKnownResultCalls validates a bounded, explicit physical-call list.
func CanonicalWikiKnownResultCalls(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > 16 {
		return nil, errors.New("known-result rebuild is bounded to sixteen prior physical calls")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		decoded, err := hex.DecodeString(id)
		if err != nil || len(decoded) != 16 || len(id) != 32 {
			return nil, errors.New("exact prior physical call IDs are required")
		}
		id = hex.EncodeToString(decoded)
		if seen[id] {
			return nil, errors.New("duplicate known-result physical call ID")
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

// ReviewWikiKnownResultRebuild checks only complete, known-paid, single-source
// Map responses belonging to this exact existing plan and source version.
// Missing/incomplete/unknown outcomes, page generations and other sources fail
// closed. Actual request identity is checked again at dispatch, not inferred here.
func ReviewWikiKnownResultRebuild(tx *gorm.DB, tenant uint64, kb string,
	plan WikiSourceRecoveryPlan,
) ([]WikiKnownResultEvidence, error) {
	ids, err := CanonicalWikiKnownResultCalls(plan.RebuildKnownResults)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var calls []struct {
		PhysicalCallID, ModelID, Outcome, ResponseHash, PersistenceStatus, MetadataJSON string
		HTTPStatus                                                                      *int
		BodyComplete                                                                    bool
		InputTokens, OutputTokens                                                       *int64
		RequestStartedAt                                                                time.Time
		ResponseReceivedAt                                                              *time.Time
	}
	if err := tx.Raw(`SELECT physical_call_id,model_id,outcome,response_hash,persistence_status,
 metadata::text AS metadata_json,http_status,body_complete,input_tokens,output_tokens,
 request_started_at,response_received_at FROM physical_model_calls
 WHERE tenant_id=? AND metadata->>'knowledge_base_id'=? AND physical_call_id IN ? ORDER BY physical_call_id`,
		tenant, kb, ids).Scan(&calls).Error; err != nil {
		return nil, err
	}
	if len(calls) != len(ids) {
		return nil, errors.New("known-result rebuild physical evidence is incomplete")
	}
	evidence := make([]WikiKnownResultEvidence, 0, len(calls))
	for _, call := range calls {
		var m physicalcall.Metadata
		if len(call.MetadataJSON) > 128<<10 || json.Unmarshal([]byte(call.MetadataJSON), &m) != nil ||
			call.Outcome != "http_success" || !call.BodyComplete || call.HTTPStatus == nil ||
			*call.HTTPStatus < 200 || *call.HTTPStatus >= 300 || call.ResponseReceivedAt == nil ||
			!knownResultFingerprintsComplete(m, call.ResponseHash) ||
			call.InputTokens == nil || call.OutputTokens == nil ||
			*call.InputTokens < 0 || *call.OutputTokens < 0 || call.PersistenceStatus != "not_observed" ||
			m.TenantID != tenant || m.ModelID != call.ModelID || m.KnowledgeBaseID != kb ||
			m.RecoveryPlanID != plan.PlanID || m.RecoveryKnowledgeID != plan.KnowledgeID ||
			m.RecoverySourceVersion != plan.SourceVersion || m.GenerationID != "" || m.GenerationOwner != "" ||
			m.WikiPageSlug != "" || m.WikiPageID != "" ||
			len(m.DocumentIDs) != 1 || m.DocumentIDs[0] != plan.KnowledgeID || len(m.ReplayKey) != 64 {
			return nil, errors.New("prior call is not a resolved single-source Map result " +
				"eligible for explicit rebuild")
		}
		evidence = append(evidence, WikiKnownResultEvidence{
			PhysicalCallID: call.PhysicalCallID, EvidenceSHA256: wikiDigest(call),
			InputTokens: *call.InputTokens, OutputTokens: *call.OutputTokens,
		})
	}
	return evidence, nil
}

func allowKnownWikiResultRebuild(tx *gorm.DB, m physicalcall.Metadata, priorID string) (bool, error) {
	if m.RecoveryPlanID == "" || m.GenerationID != "" || m.GenerationOwner != "" ||
		m.WikiPageSlug != "" || m.WikiPageID != "" ||
		len(m.DocumentIDs) != 1 || m.DocumentIDs[0] != m.RecoveryKnowledgeID {
		return false, nil
	}
	key, err := hex.DecodeString(m.MapStageReceiptKey)
	if err != nil || len(key) != 32 || len(m.MapStageReceiptKey) != 64 {
		return false, nil
	}
	plan, err := readWikiSourceRecoveryPlan(tx, m.TenantID, m.KnowledgeBaseID, m.RecoveryPlanID, false)
	if err != nil {
		return false, err
	}
	if plan.SourceVersion != m.RecoverySourceVersion || plan.KnowledgeID != m.RecoveryKnowledgeID {
		return false, ErrWikiMCPInputsChanged
	}
	for _, id := range plan.RebuildKnownResults {
		if id == priorID {
			selected := *plan
			selected.RebuildKnownResults = []string{id}
			_, err := ReviewWikiKnownResultRebuild(tx, m.TenantID, m.KnowledgeBaseID, selected)
			return err == nil, err
		}
	}
	return false, nil
}
