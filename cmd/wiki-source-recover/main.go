// wiki-source-recover plans one existing ingest operation, backs it up, and
// enqueues a bounded source delivery. It never regenerates an entire KB or
// changes a source's completion status, counters, claims or original payload.
package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type sourcePreview struct {
	SourceAttemptKey        string                               `json:"source_attempt_key"`
	LatestProcessingAttempt int                                  `json:"latest_processing_attempt"`
	Plan                    repository.WikiSourceRecoveryPlan    `json:"plan"`
	Source                  json.RawMessage                      `json:"source_backup"`
	Operation               types.TaskPendingOp                  `json:"operation_backup"`
	Pages                   []json.RawMessage                    `json:"page_backups"`
	Proofs                  []json.RawMessage                    `json:"proof_backups"`
	PriorPlan               *types.TaskPendingOp                 `json:"prior_plan_backup,omitempty"`
	KnownResultRebuilds     []repository.WikiKnownResultEvidence `json:"known_result_rebuilds,omitempty"`
	Snapshot                string                               `json:"snapshot"`
}

type sourceTrigger struct {
	TenantID        uint64 `json:"tenant_id"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
	KnowledgeID     string `json:"knowledge_id"`
	RecoveryPlanID  string `json:"recovery_plan_id"`
	Language        string `json:"language,omitempty"`
}

func digest(value any) string {
	raw, _ := json.Marshal(value)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func sourceStage(pages, proofs []json.RawMessage, version string) (string, error) {
	type pageStage struct{ ID, BodyETag string }
	stages := make([]pageStage, 0, len(pages))
	for _, raw := range pages {
		var page types.WikiPage
		if json.Unmarshal(raw, &page) != nil || page.ID == "" {
			return "", errors.New("invalid page backup")
		}
		stages = append(stages, pageStage{page.ID, page.BodyDependencyETag()})
	}
	seals := make([]map[string]json.RawMessage, 0, len(proofs))
	for _, raw := range proofs {
		var row map[string]json.RawMessage
		if json.Unmarshal(raw, &row) != nil {
			return "", errors.New("invalid proof backup")
		}
		seals = append(
			seals,
			map[string]json.RawMessage{
				"page_id":           row["page_id"],
				"page_sha256":       row["page_sha256"],
				"dependency_sha256": row["dependency_sha256"],
				"source_versions":   row["source_versions"],
			},
		)
	}
	return digest([]any{stages, seals, version}), nil
}

func preview(
	tx *gorm.DB,
	audit *repository.WikiRecoveryAudit,
	source string,
	attempt, callBudget int,
	knownResults ...string,
) (*sourcePreview, error) {
	knownResults, normalizeErr := repository.CanonicalWikiKnownResultCalls(knownResults)
	if normalizeErr != nil {
		return nil, normalizeErr
	}
	version := audit.SourceVersion[source]
	if !audit.ReadOnly || len(version) != 64 {
		return nil, errors.New("source has no canonical eligible input proof")
	}
	out := &sourcePreview{Pages: []json.RawMessage{}, Proofs: []json.RawMessage{}}
	q := `SELECT to_jsonb(k) FROM knowledges k JOIN knowledge_bases kb ON kb.id=k.knowledge_base_id
 JOIN tenants t ON t.id=kb.tenant_id WHERE k.id=? AND k.tenant_id=? AND k.knowledge_base_id=?
 AND kb.tenant_id=k.tenant_id AND k.deleted_at IS NULL AND kb.deleted_at IS NULL
 AND t.deleted_at IS NULL AND t.status='active' AND k.enable_status='enabled'
 AND k.parse_status IN ('completed','finalizing')`
	if err := tx.Raw(q, source, audit.TenantID, audit.KBID).Row().Scan(&out.Source); err != nil {
		return nil, err
	}
	var operations []types.TaskPendingOp
	if err := tx.Where("tenant_id=? AND scope='knowledge_base' AND scope_id=? AND "+
		"task_type='wiki:ingest' AND op='ingest' AND dedup_key=?",
		audit.TenantID, audit.KBID, source).Order("id").Limit(3).Find(&operations).Error; err != nil {
		return nil, err
	}
	if len(operations) != 1 || operations[0].ClaimedAt != nil {
		return nil, errors.New("exactly one original unclaimed operation is required")
	}
	out.Operation = operations[0]
	var identity struct {
		KnowledgeID string `json:"knowledge_id"`
		Attempt     int    `json:"attempt"`
		Op          string `json:"op"`
	}
	if json.Unmarshal(out.Operation.Payload, &identity) != nil || identity.KnowledgeID != source ||
		identity.Attempt != attempt ||
		identity.Op != "ingest" {
		return nil, errors.New("operation attempt or source identity mismatch")
	}
	if err := tx.Table("knowledge_processing_spans").Select("COALESCE(MAX(attempt),0)").
		Where("knowledge_id=?", source).Scan(&out.LatestProcessingAttempt).Error; err != nil {
		return nil, err
	}
	if out.LatestProcessingAttempt > 0 && out.LatestProcessingAttempt != attempt {
		return nil, errors.New("source processing attempt changed; investigate the original operation before recovery")
	}
	rows, err := tx.Raw(`SELECT to_jsonb(p) FROM wiki_pages p WHERE p.tenant_id=? AND p.knowledge_base_id=?
 AND p.deleted_at IS NULL AND EXISTS(SELECT 1 FROM jsonb_array_elements_text(
 CASE WHEN jsonb_typeof(p.source_refs::jsonb)='array' THEN p.source_refs::jsonb ELSE '[]'::jsonb END) ref
 WHERE split_part(ref,'|',1)=?) ORDER BY p.id LIMIT 2001`, audit.TenantID, audit.KBID, source).Rows()
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var raw json.RawMessage
		if err = rows.Scan(&raw); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out.Pages = append(out.Pages, raw)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	if len(out.Pages) > 2000 {
		return nil, errors.New("source page bound exceeded")
	}
	out.SourceAttemptKey = digest(
		[]any{"wiki-source-attempt-v1", audit.TenantID, audit.KBID, source, attempt, out.Operation.ID},
	)
	// A continuation acquires a different stage only after real page progress;
	// changing the requested budget alone cannot create another paid-call pool.
	pageIDs := make([]string, 0, len(out.Pages))
	for _, raw := range out.Pages {
		var page types.WikiPage
		if json.Unmarshal(raw, &page) != nil {
			return nil, errors.New("invalid page backup")
		}
		pageIDs = append(pageIDs, page.ID)
	}
	if len(pageIDs) > 0 {
		proofRows, e := tx.Raw("SELECT to_jsonb(v) FROM wiki_mcp_provenance v WHERE tenant_id=? AND "+
			"knowledge_base_id=? AND page_id IN ? ORDER BY page_id", audit.TenantID, audit.KBID, pageIDs).
			Rows()
		if e != nil {
			return nil, e
		}
		for proofRows.Next() {
			var raw json.RawMessage
			if e = proofRows.Scan(&raw); e != nil {
				_ = proofRows.Close()
				return nil, e
			}
			out.Proofs = append(out.Proofs, raw)
		}
		e = proofRows.Err()
		_ = proofRows.Close()
		if e != nil {
			return nil, e
		}
	}
	stage, e := sourceStage(out.Pages, out.Proofs, version)
	if e != nil {
		return nil, e
	}
	planID := digest([]string{out.SourceAttemptKey, stage})
	out.Plan = repository.WikiSourceRecoveryPlan{
		PlanID: planID, KnowledgeID: source, Attempt: attempt,
		OperationID: out.Operation.ID, SourceVersion: version, MaxModelCalls: callBudget,
		RebuildKnownResults: knownResults,
	}
	var prior types.TaskPendingOp
	err = tx.Where("tenant_id=? AND scope='wiki_source_recovery_plan' AND scope_id=? AND "+
		"task_type='wiki:source_recovery' AND dedup_key=?",
		audit.TenantID, audit.KBID, planID).
		Take(&prior).
		Error
	if err == nil {
		out.PriorPlan = &prior
		if len(out.Plan.RebuildKnownResults) == 0 {
			var previous repository.WikiSourceRecoveryPlan
			if json.Unmarshal(prior.Payload, &previous) != nil {
				return nil, errors.New("invalid previous recovery plan")
			}
			out.Plan.RebuildKnownResults, err = repository.CanonicalWikiKnownResultCalls(previous.RebuildKnownResults)
			if err != nil {
				return nil, err
			}
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	out.KnownResultRebuilds, err = repository.ReviewWikiKnownResultRebuild(tx, audit.TenantID, audit.KBID, out.Plan)
	if err != nil {
		return nil, err
	}
	out.Snapshot = digest(out)
	return out, nil
}

func writePrivate(dir, name string, value any) error {
	if !filepath.IsAbs(dir) {
		return errors.New("absolute private output directory required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return errors.New("output directory must be private and not a symlink")
	}
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if len(raw) > 64<<20 {
		return errors.New("backup bound exceeded")
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if runtime.GOOS != "windows" {
		directory, e := os.Open(dir)
		if e != nil {
			return e
		}
		defer func() { _ = directory.Close() }()
		return directory.Sync()
	}
	return nil
}

func persistPlan(ctx context.Context, db *gorm.DB, audit *repository.WikiRecoveryAudit, result *sourcePreview) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?,0))",
			"wiki-source-plan:"+result.Plan.PlanID).Error; err != nil {
			return err
		}
		// Lock the exact existing operation; never steal/release its claim.
		var op types.TaskPendingOp
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id=?", result.Operation.ID).Take(&op).Error; err != nil {
			return err
		}
		current, e := preview(tx, audit, result.Plan.KnowledgeID, result.Plan.Attempt,
			result.Plan.MaxModelCalls, result.Plan.RebuildKnownResults...)
		if e != nil {
			return e
		}
		if current.Snapshot != result.Snapshot {
			return errors.New("source stage changed before apply")
		}
		encoded, e := json.Marshal(result.Plan)
		if e != nil {
			return e
		}
		if current.PriorPlan != nil {
			if current.PriorPlan.Op != "planned" {
				return errors.New("previous recovery plan is no longer active")
			}
			var prior repository.WikiSourceRecoveryPlan
			if json.Unmarshal(current.PriorPlan.Payload, &prior) != nil {
				return errors.New("invalid previous plan")
			}
			wanted := result.Plan
			wanted.MaxModelCalls = prior.MaxModelCalls
			wanted.RebuildKnownResults = prior.RebuildKnownResults
			for _, id := range prior.RebuildKnownResults {
				found := false
				for _, requested := range result.Plan.RebuildKnownResults {
					found = found || requested == id
				}
				if !found {
					return errors.New("reviewed known-result history cannot be removed")
				}
			}
			if digest(prior) != digest(wanted) || result.Plan.MaxModelCalls < prior.MaxModelCalls {
				return errors.New("immutable recovery plan changed or budget reduced")
			}
			// The private backup above preserves the previous cap and plan.
			result := tx.Model(&types.TaskPendingOp{}).
				Where("id=? AND op='planned'", current.PriorPlan.ID).
				Update("payload", gorm.Expr("CAST(? AS jsonb)", string(encoded)))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("recovery plan changed during budget update")
			}
			return nil
		}
		return tx.Create(&types.TaskPendingOp{
			TenantID: audit.TenantID, Scope: "wiki_source_recovery_plan", ScopeID: audit.KBID,
			TaskType: "wiki:source_recovery", Op: "planned", DedupKey: result.Plan.PlanID,
			Payload: encoded, EnqueuedAt: time.Now().UTC(),
		}).Error
	})
}

func run() error {
	tenant := flag.Uint64("tenant", 0, "exact owning tenant")
	kb := flag.String("kb", "", "exact KB UUID")
	source := flag.String("source", "", "exact source UUID")
	attempt := flag.Int("attempt", 0, "original processing attempt")
	auditPath := flag.String("audit", "", "private canonical read-only proof audit JSON")
	callBudget := flag.Int("max-model-calls", 0, "durable admission cap for this stage (0..16); defaults to reuse only")
	expected := flag.String("snapshot", "", "reviewed preview snapshot")
	apply := flag.Bool("apply", false, "persist the reviewed plan and enqueue one bounded source delivery")
	dir := flag.String("output-dir", "", "absolute private backup directory")
	rearm := flag.String("rearm-archived-task", "",
		"exact archived source trigger; requires an existing zero-budget plan")
	rearmMissing := flag.Bool("rearm-missing-trigger", false,
		"reconcile an unchanged existing plan with no trigger or physical calls; keeps its existing budget")
	rebuildKnown := flag.String("rebuild-known-results", "",
		"comma-separated complete known-paid Map call IDs whose missing results require explicit bounded regeneration")
	flag.Parse()
	if *tenant == 0 || uuid.Validate(*kb) != nil || uuid.Validate(*source) != nil || *attempt < 0 || *callBudget < 0 ||
		*callBudget > 16 ||
		*auditPath == "" ||
		*rearmMissing && *rearm != "" ||
		(*rearmMissing || *rearm != "") && *rebuildKnown != "" ||
		*rearm != "" && (*callBudget != 0 || len(*rearm) > 512) ||
		*apply && (*expected == "" || *dir == "") {
		return errors.New(
			"exact source scope, attempt, audit and bounded cap required; apply also " +
				"requires snapshot and private backup directory",
		)
	}
	var knownResults []string
	if strings.TrimSpace(*rebuildKnown) != "" {
		ids, parseErr := repository.CanonicalWikiKnownResultCalls(strings.Split(*rebuildKnown, ","))
		if parseErr != nil {
			return parseErr
		}
		knownResults = ids
	}
	info, err := os.Stat(*auditPath)
	if err != nil {
		return err
	}
	if info.Size() > 64<<20 {
		return errors.New("audit bound exceeded")
	}
	raw, err := os.ReadFile(*auditPath)
	if err != nil {
		return err
	}
	var audit repository.WikiRecoveryAudit
	if json.Unmarshal(raw, &audit) != nil || audit.TenantID != *tenant || audit.KBID != *kb || !audit.ReadOnly {
		return errors.New("audit scope mismatch")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := gorm.Open(postgres.Open(os.Getenv("WIKI_REGEN_POSTGRES_DSN")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		return errors.New("cannot open recovery database")
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer func() { _ = pool.Close() }()
	pool.SetMaxOpenConns(1)
	var result *sourcePreview
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var e error
		result, e = preview(tx, &audit, *source, *attempt, *callBudget, knownResults...)
		return e
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	var rc *redis.Client
	var inspector *asynq.Inspector
	defer func() {
		if rc != nil {
			_ = rc.Close()
		}
	}()
	ensureInspector := func() error {
		if rc != nil {
			return nil
		}
		redisDB, parseErr := strconv.Atoi(os.Getenv("REDIS_DB"))
		if parseErr != nil && os.Getenv("REDIS_DB") != "" {
			return errors.New("invalid Redis database")
		}
		rc = redis.NewClient(&redis.Options{
			Addr: os.Getenv("REDIS_ADDR"), Password: os.Getenv("REDIS_PASSWORD"), DB: redisDB,
			DialTimeout: 5 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second,
		})
		inspector = asynq.NewInspectorFromRedisClient(rc)
		return nil
	}
	reviewedSnapshot := result.Snapshot
	var archived *asynq.TaskInfo
	var backupValue any = result
	if *rearmMissing {
		if err = ensureInspector(); err != nil {
			return err
		}
		if err = inspectMissingSourceTrigger(ctx, db, inspector, types.QueueWiki, result, *tenant, *kb); err != nil {
			return err
		}
	}
	if *rearm != "" {
		if err = ensureInspector(); err != nil {
			return err
		}
		archived, err = inspectZeroBudgetArchive(ctx, db, inspector, types.QueueWiki, *rearm, result, *tenant, *kb)
		if err != nil {
			return err
		}
		reviewedSnapshot = digest([]any{result.Snapshot, digest(archived)})
		backupValue = map[string]any{
			"source_backup": result, "archived_trigger_backup": archived,
			"reviewed_snapshot": reviewedSnapshot,
		}
	}
	summary := map[string]any{
		"source_attempt_key":    result.SourceAttemptKey,
		"plan":                  result.Plan,
		"snapshot":              reviewedSnapshot,
		"page_backups":          len(result.Pages),
		"apply":                 false,
		"audit_snapshot":        audit.Snapshot,
		"known_result_rebuilds": result.KnownResultRebuilds,
		"warning": "Preview is not source completion or publication authority; worker " +
			"revalidates the canonical source and all ordinary input/output guards.",
	}
	if archived != nil {
		summary["archived_trigger"] = map[string]any{
			"id": archived.ID, "state": archived.State.String(), "last_failed_at": archived.LastFailedAt,
			"last_error_sha256": digest(archived.LastErr), "max_retry": archived.MaxRetry,
		}
	}
	if len(knownResults) > 0 {
		summary["known_result_rebuild_warning"] = "Explicit regeneration may incur a new charge for these known-paid " +
			"responses; unknown outcomes remain denied and the original cumulative call cap still applies."
	}
	if *rearmMissing {
		summary["missing_trigger"] = sourceRecoveryTaskID(result)
	}
	if !*apply {
		return json.NewEncoder(os.Stdout).Encode(summary)
	}
	if reviewedSnapshot != *expected {
		return errors.New("preview changed; inspect before retrying")
	}
	// Do not commit a new SQL budget when Redis cannot even inspect its trigger.
	// A lost acknowledgement after this preflight still uses explicit reconciliation.
	if err = ensureInspector(); err != nil {
		return err
	}
	if _, err = inspector.GetTaskInfo(types.QueueWiki, sourceRecoveryTaskID(result)); err != nil &&
		!errors.Is(err, asynq.ErrTaskNotFound) {
		return errors.New("cannot inspect source trigger before persisting plan")
	}
	if err = writePrivate(*dir, result.Plan.PlanID+"-"+reviewedSnapshot+".json", backupValue); err != nil {
		return err
	}
	backupPath := filepath.Join(*dir, result.Plan.PlanID+"-"+reviewedSnapshot+".json")
	backupBytes, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}
	backupHash := sha256.Sum256(backupBytes)
	summary["backup_file"], summary["backup_sha256"] = backupPath, hex.EncodeToString(backupHash[:])
	if archived == nil && !*rearmMissing {
		if err = persistPlan(ctx, db, &audit, result); err != nil {
			return err
		}
	}
	if err = ensureInspector(); err != nil {
		return err
	}
	id := sourceRecoveryTaskID(result)
	if *rearmMissing {
		if err = rearmMissingSourceTrigger(ctx, db, &audit, inspector, rc, types.QueueWiki, result); err != nil {
			return err
		}
		summary["rearmed_missing_trigger"], summary["trigger_state"] = true, "pending"
	} else if archived != nil {
		if err = rearmZeroBudgetArchive(ctx, db, &audit, inspector, types.QueueWiki, result, archived); err != nil {
			return err
		}
		id = archived.ID
		summary["rearmed_archived_trigger"], summary["trigger_state"] = true, "pending"
	} else if task, e := inspector.GetTaskInfo(types.QueueWiki, id); e == nil {
		var payload sourceTrigger
		if task.Type != types.TypeWikiIngest || json.Unmarshal(task.Payload, &payload) != nil ||
			payload.TenantID != *tenant ||
			payload.KnowledgeBaseID != *kb ||
			payload.KnowledgeID != *source ||
			payload.RecoveryPlanID != result.Plan.PlanID {
			return errors.New("existing task identity mismatch")
		}
		summary["trigger_state"] = task.State.String()
		summary["existing_trigger"] = true
	} else if errors.Is(e, asynq.ErrTaskNotFound) {
		if result.PriorPlan != nil {
			var prior repository.WikiSourceRecoveryPlan
			if json.Unmarshal(result.PriorPlan.Payload, &prior) != nil ||
				(result.Plan.MaxModelCalls <= prior.MaxModelCalls &&
					digest(result.Plan.RebuildKnownResults) == digest(prior.RebuildKnownResults)) {
				return errors.New("existing plan has no visible trigger; " +
					"reconcile SQL/Redis/physical calls before rearming")
			}
		}
		payload, _ := json.Marshal(sourceTrigger{
			TenantID: *tenant, KnowledgeBaseID: *kb, KnowledgeID: *source,
			RecoveryPlanID: result.Plan.PlanID, Language: "zh-CN",
		})
		client := asynq.NewClientFromRedisClient(rc)
		_, err = client.EnqueueContext(ctx, asynq.NewTask(types.TypeWikiIngest, payload),
			asynq.Queue(types.QueueWiki), asynq.TaskID(id), asynq.MaxRetry(0), asynq.Timeout(60*time.Minute))
		if err != nil {
			return errors.New("enqueue acknowledgement unavailable; inspect stable task ID before retrying")
		}
		summary["trigger_state"] = "enqueued"
	} else {
		return errors.New("cannot inspect existing trigger")
	}
	summary["apply"], summary["task_id"], summary["source_completed_by_cli"] = true, id, false
	if err = writePrivate(*dir, result.Plan.PlanID+"-"+reviewedSnapshot+"-receipt.json", summary); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(summary)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
