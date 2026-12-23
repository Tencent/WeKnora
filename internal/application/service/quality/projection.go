package quality

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"gorm.io/gorm"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// SharePreview summarizes the diagnostic coverage available for explicit consent.
// Only this descriptor goes to the user. Neither the trace ID nor a candidate
// can be supplied by the client.
type SharePreview struct {
	KB        string `json:"target_kb_id,omitempty"`
	ScopeHash string `json:"scope_hash,omitempty"`
	Coverage  string `json:"coverage"`
	Available bool   `json:"available"`
	traces    []string
}

// PreviewShare checks the caller's answer and what may be shared.
func (s *Service) PreviewShare(ctx context.Context, a Actor, session, message string) (SharePreview, error) {
	if !FeaturesFor(a.Tenant).Feedback || a.Channel != "" {
		return SharePreview{}, ErrMissing
	}
	db := s.deps.Store.DB(ctx)
	if err := checkAnswers(db, a, session, []string{message}); err != nil {
		return SharePreview{}, err
	}
	p, _, err := previewFor(db, a, session, message)
	return p, err
}

func previewFor(tx *gorm.DB, a Actor, session, message string) (SharePreview, types.JSON, error) {
	hidden := SharePreview{Coverage: "redacted"}
	var rows []repo.Trace
	now := time.Now().UTC()
	if err := repo.Scoped(tx, a.Tenant).
		Where("session_id=? AND message_id=? AND actor_key=? AND expires_at>?", session, message, a.key(), now).
		Order("created_at, id").
		Limit(9).
		Find(&rows).
		Error; err != nil {
		return hidden, nil, err
	}
	if len(rows) == 0 {
		return SharePreview{Coverage: "manual_no_trace"}, nil, nil
	}
	kb := rows[0].KBID
	if rows[len(rows)-1].Status == "suspended" || len(rows) > 8 ||
		rows[0].ParentTraceID != "" || !owned(tx, a.Tenant, kb) {
		return hidden, nil, nil
	}
	p := SharePreview{KB: kb, Available: true, Coverage: "detail"}
	var scopes []string
	var snapshots []trace.Snapshot
	for i, row := range rows {
		if row.KBID != kb || i > 0 && row.ParentTraceID != rows[i-1].ID || row.Source != "web" {
			return hidden, nil, nil
		}
		var details []repo.TraceDetail
		if err := repo.Scoped(tx, a.Tenant).
			Where("trace_id=? AND expires_at>?", row.ID, now).
			Order("invocation_id").
			Find(&details).
			Error; err != nil {
			return hidden, nil, err
		}
		var snap trace.Snapshot
		if json.Unmarshal(row.Summary, &snap) != nil {
			return hidden, nil, nil
		}
		if len(details) > 0 {
			snap.Calls = nil
			snap.Coverage = "detail"
			for _, detail := range details {
				var call trace.Invocation
				if detail.SchemaVersion != trace.SchemaVersion || json.Unmarshal(detail.Payload, &call) != nil {
					return hidden, nil, nil
				}
				snap.Calls = append(snap.Calls, call)
			}
		} else {
			p.Coverage = "summary"
		}
		if snap.Schema != trace.SchemaVersion || snap.SingleKB != kb || snap.Personalized || len(snap.Calls) == 0 {
			return hidden, nil, nil
		}
		for j := range snap.Calls {
			call := &snap.Calls[j]
			if call.ScopeHash == "" || snap.Truncated && len(call.Stages) == 0 {
				return hidden, nil, nil
			}
			scopes = append(scopes, call.ScopeHash)
			call.QueryHash = ""
			call.ScopeHash = ""
		}
		p.traces = append(p.traces, row.ID)
		snapshots = append(snapshots, snap)
	}
	// Consent is for one disclosure level across the entire resumed answer.
	if p.Coverage == "summary" {
		for i := range snapshots {
			snapshots[i] = snapshots[i].Summary()
		}
	}
	p.ScopeHash = Fingerprint([]any{scopes, p.Coverage})
	projected := data(snapshots)
	if len(projected) > trace.OnlineBytes || !visibleProjection(tx, a.Tenant, kb, snapshots) {
		return hidden, nil, nil
	}
	return p, projected, nil
}

// Re-check candidate references in bulk, including suppressed ranks. Returning
// the remaining nodes of a partially visible graph could reveal a hidden hit.
func visibleProjection(tx *gorm.DB, t uint64, kb string, snaps []trace.Snapshot) bool {
	docs := map[string]bool{}
	chunks := map[string]trace.Evidence{}
	for _, snap := range snaps {
		if snap.SingleKB != kb || snap.Personalized {
			return false
		}
		for _, call := range snap.Calls {
			for _, stage := range call.Stages {
				for _, n := range stage.Nodes {
					if n.KB != "" && n.KB != kb {
						return false
					}
					if n.Document != "" {
						docs[n.Document] = true
					}
					if n.Chunk != "" {
						old := chunks[n.Chunk]
						if old.Document != "" && n.Document != "" && n.Document != old.Document {
							return false
						}
						if old.Revision != nil && n.Revision != nil && *old.Revision != *n.Revision {
							return false
						}
						raw := allowed(stage.Kind, "vector", "keyword",
							"vector_refill", "keyword_refill", "store", "fusion", "faq") ||
							stage.Kind == "materialize" && n.Out == 0
						if n.Revision == nil && !raw {
							// Before revision zero was explicit a first edit could silently change a hit.
							return false
						}
						if old.Revision == nil {
							chunks[n.Chunk] = n.Evidence
						}
					}
				}
			}
		}
	}
	if len(chunks) > 500 {
		return false
	}
	if len(chunks) > 0 {
		var rows []types.Chunk
		if err := repo.Scoped(tx.Model(&types.Chunk{}), t).
			Select("id, knowledge_id, content_revision").
			Where("id IN ? AND knowledge_base_id=? AND is_enabled", slices.Collect(maps.Keys(chunks)), kb).
			Find(&rows).
			Error; err != nil ||
			len(rows) != len(chunks) {
			return false
		}
		for _, r := range rows {
			e := chunks[r.ID]
			if e.Document != "" && e.Document != r.KnowledgeID ||
				e.Revision != nil && *e.Revision != r.ContentRevision {
				return false
			}
			docs[r.KnowledgeID] = true
		}
	}
	if len(docs) == 0 {
		return true
	}
	var count int64
	return len(docs) <= 500 &&
		repo.Scoped(tx.Model(&types.Knowledge{}), t).
			Where("id IN ? AND knowledge_base_id=?", slices.Collect(maps.Keys(docs)), kb).
			Count(&count).
			Error == nil &&
		count == int64(len(docs))
}
