package quality

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval"
)

// Manifest fingerprints the visible corpus and model configuration for drift detection.
// The live search stores have no common snapshot API. A matching revision
// manifest detects drift but never grants automatic publication permission.
type Manifest struct {
	Revision    string            `json:"revision_hash,omitempty"`
	Files       map[string]string `json:"files,omitempty"`
	Hash        string            `json:"hash"`
	Documents   int               `json:"documents"`
	Chunks      int               `json:"chunks"`
	Consistency string            `json:"consistency"`
	Scope       map[string]string `json:"scope"`
	Models      map[string]string `json:"models"`
	Engine      bool              `json:"engine"`
	Ready       bool              `json:"ready"`
	Suite       string            `json:"suite_hash"`
}

type documentVersion struct {
	ID, FileHash, ParseStatus, EnableStatus, EmbeddingModelID string
	UpdatedAt                                                 time.Time
}
type chunkVersion struct {
	ID, KnowledgeID, TagID, Content, IndexStatus string
	ContentRevision                              int
	IsEnabled                                    bool
	UpdatedAt                                    time.Time
}

func (s *Service) corpus(ctx context.Context, a Actor, id, profile string, models []string) (Manifest, error) {
	return s.scanCorpus(ctx, a, id, profile, models, true)
}

// Per-item preflight reads only identifiers, revisions, readiness and settings.
// Hash the actual text at admission, finalization, retry and every closing check.
func (s *Service) scanCorpus(
	ctx context.Context, a Actor, id, profile string, models []string, full bool,
) (Manifest, error) {
	m := Manifest{
		Consistency: "best_effort",
		Ready:       true,
		Models:      map[string]string{},
		Scope:       map[string]string{},
		Engine:      retrieval.Enabled(ctx, profile),
	}
	kb, err := s.OwnKB(ctx, a.Tenant, id)
	if err != nil {
		return m, err
	}
	if kb.EmbeddingModelID != "" {
		models = append(slices.Clone(models), kb.EmbeddingModelID)
	}
	for _, modelID := range models {
		if modelID == "" || m.Models[modelID] != "" {
			continue
		}
		model, err := s.deps.Models.GetModelByID(ctx, modelID)
		if err != nil || model == nil || model.ID != modelID {
			return m, ErrMissing
		}
		m.Models[modelID] = Fingerprint(
			[]any{model.ID, model.Type, model.Status, model.Name, model.Source, model.UpdatedAt},
		)
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	defaults, _, err := s.ResolvePolicy(ctx, a.Tenant, Probe{Profile: profile}, false)
	if err != nil {
		return m, err
	}
	if enc.Encode([]any{
		kb.ID, kb.Type, kb.EmbeddingModelID, kb.UpdatedAt, kb.VectorStoreID,
		kb.ChunkingConfig, kb.FAQConfig, kb.IndexingStrategy, m.Models, m.Engine, defaults,
	}) != nil {
		return m, ErrConflict
	}
	db := s.deps.Store.DB(ctx)
	var docs []documentVersion
	if err := repo.Scoped(db.Table("knowledges"), a.Tenant).
		Select("id, file_hash, parse_status, enable_status, embedding_model_id, updated_at").
		Where("knowledge_base_id=? AND deleted_at IS NULL", id).
		Order("id").
		Limit(501).
		Find(&docs).
		Error; err != nil {
		return m, err
	}
	if len(docs) > 500 {
		return m, ErrBusy
	}
	m.Documents = len(docs)
	var tags []struct{ KnowledgeID, TagID string }
	if err := db.Table("knowledge_tag_relations AS rel").Select("rel.knowledge_id, rel.tag_id").
		Joins("JOIN knowledges AS k ON k.id=rel.knowledge_id").
		Where("k.tenant_id=? AND k.knowledge_base_id=? AND k.deleted_at IS NULL", a.Tenant, id).
		Order("rel.knowledge_id, rel.tag_id").Limit(20001).Find(&tags).Error; err != nil {
		return m, err
	}
	if len(tags) > 20000 {
		return m, ErrBusy
	}
	if err := enc.Encode(tags); err != nil {
		return m, err
	}
	for _, doc := range docs {
		if doc.EnableStatus == "enabled" && doc.ParseStatus != "completed" {
			m.Ready = false
		}
		if err := enc.Encode(doc); err != nil {
			return m, err
		}
	}
	revision := sha256.New()
	revision.Write(h.Sum(nil))
	meta := json.NewEncoder(revision)
	columns := "id, knowledge_id, tag_id, content_revision, index_status, is_enabled, updated_at"
	if full {
		columns += ", content"
	}
	query := repo.Scoped(db.Table("chunks"), a.Tenant).
		Select(columns).
		Where("knowledge_base_id=? AND deleted_at IS NULL", id).Order("id").Limit(20001)
	rows, err := query.Rows()
	if err != nil {
		return m, err
	}
	defer func() { _ = rows.Close() }()
	size := 0
	for rows.Next() {
		var row chunkVersion
		if err := query.ScanRows(rows, &row); err != nil {
			return m, err
		}
		size += len(row.Content)
		m.Chunks++
		if m.Chunks > 20000 || size > 32<<20 {
			return m, ErrBusy
		}
		if row.IndexStatus != "ready" && row.IsEnabled {
			m.Ready = false
		}
		if full {
			if err := enc.Encode(row); err != nil {
				return m, err
			}
		}
		row.Content = ""
		if err := meta.Encode(row); err != nil {
			return m, err
		}
	}
	if err := rows.Err(); err != nil {
		return m, err
	}
	m.Revision = hex.EncodeToString(revision.Sum(nil))
	if full {
		m.Hash = hex.EncodeToString(h.Sum(nil))
	}
	return m, nil
}

func (s *Service) current(ctx context.Context, a Actor, r repo.Run) (bool, error) {
	return s.checkManifest(ctx, a, r, true)
}

func (s *Service) checkManifest(ctx context.Context, a Actor, r repo.Run, full bool) (bool, error) {
	var frozen Manifest
	if json.Unmarshal(r.Manifest, &frozen) != nil {
		return false, ErrUnavailable
	}
	var models []string
	for id := range frozen.Models {
		models = append(models, id)
	}
	full = full || frozen.Revision == ""
	live, err := s.scanCorpus(ctx, a, r.KBID, r.Profile, models, full)
	if err != nil {
		return false, err
	}
	if r.Mode == "quick_answer" {
		var f Frozen
		if json.Unmarshal(r.Baseline, &f) != nil || f.Generation == "" ||
			f.Generation != answerFingerprint(s.deps.Runner) {
			return false, nil
		}
		if r.Purpose == "verify" {
			active, err := s.defaultAnswerModel(ctx, r.KBID)
			if err != nil || active != f.Model {
				return false, err
			}
		}
	}
	if !full {
		return live.Revision == frozen.Revision && live.Ready == frozen.Ready, nil
	}
	return live.Hash == frozen.Hash && live.Ready == frozen.Ready, nil
}
