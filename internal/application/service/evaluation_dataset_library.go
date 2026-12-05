package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm/clause"
)

func validEvaluationDatasetName(id string) bool {
	return evaldata.ValidName(id)
}

func evaluationDatasetTenant(ctx context.Context) (uint64, error) {
	tenant, ok := types.TenantIDFromContext(ctx)
	if !ok || tenant == 0 {
		return 0, errors.New("evaluation dataset requires a workspace")
	}
	return tenant, nil
}

// ImportDatasetVersion stores validated material once per workspace and digest.
func (d *DatasetService) ImportDatasetVersion(
	ctx context.Context, id string, bundle *evaldata.Bundle,
) (*types.EvaluationDatasetVersion, error) {
	ctx = logger.WithPrivatePayload(ctx)
	if !validEvaluationDatasetName(id) {
		return nil, errors.New("invalid evaluation dataset name")
	}
	tenant, err := evaluationDatasetTenant(ctx)
	if err != nil {
		return nil, err
	}
	if d.db == nil {
		return nil, errors.New("evaluation dataset storage unavailable")
	}
	version, err := bundle.Version()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	row := &types.EvaluationDatasetVersion{
		TenantID: tenant, DatasetID: id, Version: version,
		QuestionCount: len(bundle.Questions), PassageCount: len(bundle.Corpus), Payload: types.JSON(raw),
	}
	if err := d.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(row).Error; err != nil {
		return nil, err
	}
	// Read the first stored timestamp on idempotent re-import. Never update the
	// immutable payload, counts or creation time through an upsert.
	if err := d.db.WithContext(ctx).Select("tenant_id,dataset_id,version,question_count,passage_count,created_at").
		Where("tenant_id=? AND dataset_id=? AND version=?", tenant, id, version).First(row).Error; err != nil {
		return nil, err
	}
	row.Payload = nil
	return row, nil
}

// ListDatasetVersions returns at most 100 workspace-scoped metadata rows.
func (d *DatasetService) ListDatasetVersions(ctx context.Context, id string) ([]types.EvaluationDatasetVersion, error) {
	tenant, err := evaluationDatasetTenant(ctx)
	if err != nil {
		return nil, err
	}
	if id != "" && !validEvaluationDatasetName(id) {
		return nil, errors.New("invalid evaluation dataset name")
	}
	if d.db == nil {
		return nil, errors.New("evaluation dataset storage unavailable")
	}
	q := d.db.WithContext(ctx).Select("dataset_id,version,question_count,passage_count,created_at").
		Where("tenant_id=?", tenant)
	if id != "" {
		q = q.Where("dataset_id=?", id)
	}
	rows := []types.EvaluationDatasetVersion{}
	err = q.Order("created_at DESC,dataset_id ASC,version ASC").Limit(100).Find(&rows).Error
	return rows, err
}

// GetDatasetVersion loads only the caller's immutable, integrity-checked material.
func (d *DatasetService) GetDatasetVersion(ctx context.Context, id, version string) (*evaldata.Bundle, error) {
	ctx = logger.WithPrivatePayload(ctx)
	tenant, err := evaluationDatasetTenant(ctx)
	if err != nil {
		return nil, err
	}
	if !validEvaluationDatasetName(id) || !evaldata.ValidVersion(version) {
		return nil, errors.New("invalid evaluation dataset version")
	}
	if d.db == nil {
		return nil, errors.New("evaluation dataset storage unavailable")
	}
	var row types.EvaluationDatasetVersion
	if err := d.db.WithContext(ctx).
		Where("tenant_id=? AND dataset_id=? AND version=?", tenant, id, version).First(&row).Error; err != nil {
		return nil, err
	}
	var bundle evaldata.Bundle
	if err := json.Unmarshal(row.Payload, &bundle); err != nil {
		return nil, errors.New("stored evaluation dataset is invalid")
	}
	digest, err := bundle.Version()
	if err != nil || digest != version {
		return nil, errors.New("stored evaluation dataset integrity check failed")
	}
	return &bundle, nil
}

func (d *DatasetService) versionedDataset(ctx context.Context, reference string) (*evaldata.Bundle, error) {
	parts := strings.Split(reference, ":")
	if len(parts) != 3 || parts[0] != "jsonl" {
		return nil, errors.New("use jsonl:<dataset_id>:<version> for an immutable dataset")
	}
	return d.GetDatasetVersion(ctx, parts[1], parts[2])
}

// legacyDatasetPairs makes unsupported negative modes an explicit error instead
// of dropping them or counting a generic answer as a permission evaluation.
func legacyDatasetPairs(bundle *evaldata.Bundle) ([]*types.QAPair, error) {
	return evaluationDatasetPairsForMode(bundle, "")
}

func evaluationDatasetPairsForMode(bundle *evaldata.Bundle, mode string) ([]*types.QAPair, error) {
	byID := make(map[string]int, len(bundle.Corpus))
	texts := map[string]int{}
	for i, p := range bundle.Corpus {
		texts[p.Text]++
		byID[p.ID] = i
	}
	pairs := make([]*types.QAPair, 0, len(bundle.Questions))
	for i, q := range bundle.Questions {
		if err := validateEvaluationQuestionMode(q, mode); err != nil {
			return nil, err
		}
		pair := &types.QAPair{QID: i, AID: i, Question: q.Question, Answer: q.ReferenceAnswer}
		for _, id := range q.RelevantPassageIDs {
			index, ok := byID[id]
			if !ok {
				return nil, errors.New("dataset passage reference is missing")
			}
			pair.PIDs = append(pair.PIDs, index)
			pair.Passages = append(pair.Passages, bundle.Corpus[index].Text)
		}
		pairs = append(pairs, pair)
	}
	if err := validateDuplicateEvaluationPassages(texts, pairs); err != nil {
		return nil, err
	}
	return pairs, nil
}

func validateEvaluationQuestionMode(q evaldata.Question, mode string) error {
	negativeAllowed := mode == "bm25" || mode == "vector" || mode == "hybrid" || mode == "rerank"
	supported := q.Kind == "answerable" || (negativeAllowed && q.Kind == "no-answer")
	if q.ExpectedAccess != "allow" || !supported {
		return errors.New("evaluation mode does not support this no-answer or permission-aware question")
	}
	if mode != "" {
		for _, declared := range q.Modes {
			if declared == mode || (declared == "keyword" && mode == "bm25") {
				return nil
			}
		}
		return errors.New("selected evaluation mode is not declared for every question")
	}
	return nil
}

// GetDatasetForEvaluation projects an immutable dataset under explicit mode admission.
func (d *DatasetService) GetDatasetForEvaluation(
	ctx context.Context, reference, mode string,
) ([]*types.QAPair, error) {
	bundle, err := d.versionedDataset(ctx, reference)
	if err != nil {
		return nil, err
	}
	return evaluationDatasetPairsForMode(bundle, mode)
}

// DatasetPassages supplies the complete JSONL corpus without inflating ground truth.
func (d *DatasetService) DatasetPassages(ctx context.Context, reference string) ([]string, error) {
	corpus, err := d.DatasetCorpus(ctx, reference)
	if err != nil || corpus == nil {
		return nil, err
	}
	passages := make([]string, 0, len(corpus))
	for _, p := range corpus {
		passages = append(passages, p.Text)
	}
	return passages, nil
}

// DatasetCorpus returns the same hash-checked immutable corpus with declared
// source metadata intact. Reading it never fetches a repository or document.
func (d *DatasetService) DatasetCorpus(ctx context.Context, reference string) ([]evaldata.Passage, error) {
	if !strings.HasPrefix(reference, "jsonl:") {
		return nil, nil
	}
	bundle, err := d.versionedDataset(ctx, reference)
	if err != nil {
		return nil, err
	}
	return append([]evaldata.Passage(nil), bundle.Corpus...), nil
}

// ValidateDatasetForEvaluation rejects unsupported runs before any model or KB work.
func (d *DatasetService) ValidateDatasetForEvaluation(ctx context.Context, reference string) error {
	if !strings.HasPrefix(reference, "jsonl:") {
		return nil
	}
	bundle, err := d.versionedDataset(ctx, reference)
	if err != nil {
		return err
	}
	_, err = legacyDatasetPairs(bundle)
	return err
}
