package types

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

type evaluationCorpusSchema struct {
	typed      bool
	history    bool
	softDelete bool
}

// EnableEvaluationCorpusGuards is mandatory on the migrated application DB.
// It is independent of the optional Feishu feature and rejects incomplete
// isolation metadata instead of silently installing an inert guard.
func EnableEvaluationCorpusGuards(db *gorm.DB) (*gorm.DB, error) {
	schema, err := probeEvaluationCorpusSchema(db)
	if err != nil {
		return nil, err
	}
	if !schema.typed || !schema.history {
		return nil, fmt.Errorf("evaluation isolation: application migrations are incomplete")
	}
	if existing, ok := db.Plugins[privateKBGuard].(privateKBPlugin); ok {
		if existing.evaluation != schema {
			return nil, fmt.Errorf("evaluation isolation: guard was installed before migrations")
		}
		return db, nil
	}
	if err := db.Use(privateKBPlugin{evaluation: schema}); err != nil {
		return nil, err
	}
	return db.Session(&gorm.Session{NewDB: true}), nil
}

// Probe errors must abort guard installation, never disable isolation.
func probeEvaluationCorpusSchema(db *gorm.DB) (evaluationCorpusSchema, error) {
	columns := func(table string) (map[string]bool, error) {
		var names []string
		var err error
		switch db.Name() {
		case "postgres":
			err = db.Raw(`SELECT attname FROM pg_attribute
 WHERE attrelid=to_regclass(?) AND attnum>0 AND NOT attisdropped`, table).Scan(&names).Error
		case "sqlite":
			err = db.Raw("SELECT name FROM pragma_table_info(?)", table).Scan(&names).Error
		default:
			return nil, fmt.Errorf("evaluation isolation: unsupported metadata dialect")
		}
		out := make(map[string]bool, len(names))
		for _, name := range names {
			out[name] = true
		}
		return out, err
	}
	kb, err := columns("knowledge_bases")
	if err != nil {
		return evaluationCorpusSchema{}, err
	}
	history, err := columns("evaluation_runs")
	if err != nil {
		return evaluationCorpusSchema{}, err
	}
	if (kb["type"] || len(history) > 0) && (!kb["id"] || !kb["tenant_id"]) {
		return evaluationCorpusSchema{}, fmt.Errorf("evaluation isolation: incomplete knowledge-base metadata")
	}
	if len(history) > 0 && (!history["tenant_id"] || !history["kb_id"]) {
		return evaluationCorpusSchema{}, fmt.Errorf("evaluation isolation: incomplete retained-run metadata")
	}
	return evaluationCorpusSchema{
		typed: kb["type"], history: len(history) > 0, softDelete: kb["deleted_at"],
	}, nil
}

func evaluationSchema(db *gorm.DB) evaluationCorpusSchema {
	if db == nil || db.Config == nil {
		return evaluationCorpusSchema{}
	}
	guard, _ := db.Plugins[privateKBGuard].(privateKBPlugin)
	return guard.evaluation
}

// EvaluationCorpusGuardsEnabled includes old run-associated document libraries.
func EvaluationCorpusGuardsEnabled(db *gorm.DB) bool {
	schema := evaluationSchema(db)
	return schema.typed || schema.history
}

func (s evaluationCorpusSchema) protected(alias string) string {
	var alternatives []string
	if s.typed {
		alternatives = append(alternatives, alias+".type='evaluation'")
	}
	if s.history {
		alternatives = append(alternatives, `EXISTS(SELECT 1 FROM evaluation_runs evaluation_run
 WHERE evaluation_run.tenant_id=`+alias+`.tenant_id AND evaluation_run.kb_id=`+alias+`.id)`)
	}
	return strings.Join(alternatives, " OR ")
}

// EvaluationCorpusSQL excludes isolated corpora before ranking/LIMIT. All
// arguments are SQL identifiers/placeholders produced by internal builders;
// the exact allowed KB and tenant remain bound values, not interpolated input.
func EvaluationCorpusSQL(db *gorm.DB, column, kbPlaceholder, tenantPlaceholder string) string {
	schema := evaluationSchema(db)
	if !schema.typed && !schema.history {
		return ""
	}
	return `NOT EXISTS(SELECT 1 FROM knowledge_bases evaluation_kb
 WHERE evaluation_kb.id=` + column + ` AND (` + schema.protected("evaluation_kb") + `)
 AND NOT(evaluation_kb.id=` + kbPlaceholder + ` AND evaluation_kb.tenant_id=` + tenantPlaceholder + `))`
}

// IsEvaluationCorpus resolves privacy from persisted metadata, never its name.
func IsEvaluationCorpus(db *gorm.DB, kb string) (bool, error) {
	schema := evaluationSchema(db)
	if !schema.typed && !schema.history {
		return false, nil
	}
	var protected bool
	err := db.Raw(`SELECT EXISTS(SELECT 1 FROM knowledge_bases evaluation_kb
 WHERE evaluation_kb.id=? AND (`+schema.protected("evaluation_kb")+`))`, kb).Scan(&protected).Error
	return protected, err
}

// FilterEvaluationCorpora resolves the application metadata BEFORE a remote
// retriever sees the request. An empty positive allow-set must never mean all.
// Remote stores need not have access to application tables or evaluation data.
func FilterEvaluationCorpora(ctx context.Context, db *gorm.DB, params RetrieveParams) (RetrieveParams, error) {
	if !EvaluationCorpusGuardsEnabled(db) {
		return params, nil
	}
	const maximumKBs = 10000
	if len(params.KnowledgeBaseIDs) > maximumKBs {
		return params, fmt.Errorf("evaluation isolation: knowledge-base scope exceeds resource limit")
	}
	tenant, kb := EvaluationCorpusAccess(ctx)
	predicate := EvaluationCorpusSQL(db, "evaluation_candidate.id", "?", "?")
	query := "SELECT id FROM knowledge_bases evaluation_candidate WHERE " + predicate
	args := []any{kb, tenant}
	if evaluationSchema(db).softDelete {
		query += " AND evaluation_candidate.deleted_at IS NULL"
	}
	if len(params.KnowledgeBaseIDs) > 0 {
		query += " AND id IN ?"
		args = append(args, params.KnowledgeBaseIDs)
	} else if len(params.KnowledgeIDs) > 0 {
		if len(params.KnowledgeIDs) > maximumKBs {
			return params, fmt.Errorf("evaluation isolation: document scope exceeds resource limit")
		}
		query += " AND id IN (SELECT knowledge_base_id FROM knowledges WHERE id IN ?)"
		args = append(args, params.KnowledgeIDs)
	} else {
		executionTenant, ok := TenantIDFromContext(ctx)
		if !ok || executionTenant == 0 {
			return params, ErrPrivateKnowledgeBase
		}
		query += " AND evaluation_candidate.tenant_id=?"
		args = append(args, executionTenant)
	}
	query += " ORDER BY id LIMIT ?"
	args = append(args, maximumKBs+1)
	var ids []string
	if err := db.WithContext(ctx).Raw(query, args...).Scan(&ids).Error; err != nil {
		return params, err
	}
	if len(ids) == 0 {
		return params, ErrPrivateKnowledgeBase
	}
	if len(ids) > maximumKBs {
		return params, fmt.Errorf("evaluation isolation: select a narrower knowledge-base scope")
	}
	params.KnowledgeBaseIDs = ids
	return params, nil
}

// CheckEvaluationCorpusRead also protects direct/AfterFind reads and retained
// historical KBs. A caller role or creator identity is not an internal scope.
func CheckEvaluationCorpusRead(db *gorm.DB, kb string) error {
	if kb == "" || !EvaluationCorpusGuardsEnabled(db) {
		return nil
	}
	ctx := context.Background()
	if db.Statement != nil && db.Statement.Context != nil {
		ctx = db.Statement.Context
	}
	tenant, allowedKB := EvaluationCorpusAccess(ctx)
	predicate := EvaluationCorpusSQL(db, "checked_kb.id", "?", "?")
	var denied bool
	err := db.Raw(`SELECT EXISTS(SELECT 1 FROM knowledge_bases checked_kb
 WHERE checked_kb.id=? AND NOT (`+predicate+`))`, kb, allowedKB, tenant).Scan(&denied).Error
	if err != nil {
		return err
	}
	if denied {
		return ErrPrivateKnowledgeBase
	}
	return nil
}
