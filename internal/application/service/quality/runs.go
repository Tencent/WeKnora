package quality

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval"
)

// Metrics pins the scoring version and requested rank cutoffs.
type Metrics struct {
	Version string `json:"version"`
	K       []int  `json:"k"`
}

// IndexPlan selects the splitter parameters and embedding model for a private index.
type IndexPlan struct {
	Embedding string `json:"embedding_model_id"`
	Size      int    `json:"chunk_size"`
	Overlap   int    `json:"chunk_overlap"`
}

// Arm defines one side of a retrieval or answer experiment.
type Arm struct {
	Mode      string     `json:"mode,omitempty"`
	Limit     int        `json:"limit,omitempty"`
	Source    string     `json:"source,omitempty"`
	Overrides Overrides  `json:"overrides"`
	Model     string     `json:"answer_model_id,omitempty"`
	Index     *IndexPlan `json:"index,omitempty"`
}

// RunInput references an immutable suite revision and one or two arms.
type RunInput struct {
	Suite     string  `json:"suite_id"`
	Revision  int     `json:"suite_rev"`
	Mode      string  `json:"mode"`
	Profile   string  `json:"profile"`
	Baseline  Arm     `json:"baseline"`
	Candidate *Arm    `json:"candidate,omitempty"`
	Purpose   string  `json:"purpose,omitempty"`
	Repair    string  `json:"repair_id,omitempty"`
	Repeat    int     `json:"repeat"`
	Metrics   Metrics `json:"metrics"`
}

// Frozen records the effective policy per question after resolving an arm.
type Frozen struct {
	Arm
	Effective  map[string]Policy   `json:"effective"`
	Ignored    map[string][]string `json:"ignored"`
	Generation string              `json:"generation_hash,omitempty"`
}

func (f Frozen) hash(id string) string {
	return f.executionHash(f.Effective[id])
}

func (f Frozen) executionHash(p Policy) string {
	return Fingerprint([]any{p.comparable(), f.Index, f.Model, f.Generation})
}

func validateRun(a Actor, in *RunInput) error {
	if !evaluations(a) {
		return ErrDenied
	}
	flags := FeaturesFor(a.Tenant)
	if in.Purpose == "" {
		in.Purpose = "compare"
	}
	if in.Metrics.Version == "" {
		in.Metrics.Version = "quality-v1"
	}
	if len(in.Metrics.K) == 0 {
		in.Metrics.K = []int{3, 5, 10}
	}
	if len(in.Metrics.K) > 8 || in.Metrics.Version != "quality-v1" ||
		in.Revision < 1 || in.Repeat < 1 || in.Repeat > 3 ||
		!allowed(in.Mode, "retrieval", "quick_answer", "index") ||
		!allowed(in.Profile, retrieval.SearchAPI, retrieval.Quick, retrieval.AgentTool) ||
		!allowed(in.Purpose, "compare", "verify") ||
		in.Mode == "quick_answer" && (!flags.Answers || in.Profile != retrieval.Quick) ||
		in.Mode == "index" && (!flags.Index || in.Profile != retrieval.SearchAPI || in.Purpose != "compare") ||
		in.Purpose == "compare" && (in.Candidate == nil || in.Repair != "") ||
		in.Purpose == "verify" && (in.Candidate != nil || in.Repair == "" || in.Baseline.Overrides != (Overrides{})) {
		return ErrInvalid
	}
	for i, k := range in.Metrics.K {
		if k < 1 || k > 200 || slices.Contains(in.Metrics.K[:i], k) {
			return ErrInvalid
		}
	}
	for _, arm := range []*Arm{&in.Baseline, in.Candidate} {
		if arm == nil {
			continue
		}
		if (in.Profile != retrieval.AgentTool || in.Purpose == "verify") && (arm.Mode != "" || arm.Limit != 0) {
			return ErrInvalid
		}
		if !allowed(arm.Source, "", "current") ||
			(arm.Model != "") != (in.Mode == "quick_answer" && in.Purpose == "compare") ||
			(arm.Index != nil) != (in.Mode == "index") {
			return ErrInvalid
		}
		if idx := arm.Index; idx != nil &&
			(idx.Size < 64 || idx.Size > 4096 || idx.Overlap < 0 || idx.Overlap > idx.Size/2 || idx.Embedding == "") {
			return ErrInvalid
		}
	}
	return nil
}

func (s *Service) prepare(ctx context.Context, a Actor, p RunInput) (repo.Run, []repo.Item, error) {
	var r repo.Run
	db := s.deps.Store.DB(ctx)
	suite, err := loadSuite(db, a, p.Suite, p.Revision)
	if err != nil {
		return r, nil, err
	}
	var members []Member
	if json.Unmarshal(suite.Version.Members, &members) != nil || len(members) == 0 {
		return r, nil, ErrConflict
	}
	r = repo.Run{
		Row:           repo.NewRow(a.Tenant),
		KBID:          suite.Suite.KBID,
		OwnerID:       a.User,
		SuiteID:       p.Suite,
		SuiteRev:      p.Revision,
		Mode:          p.Mode,
		Profile:       p.Profile,
		Purpose:       p.Purpose,
		RepairID:      p.Repair,
		MetricVersion: p.Metrics.Version,
		Metrics:       data(p.Metrics),
		RepeatCount:   p.Repeat,
		Status:        "queued",
		Verdict:       "inconclusive",
	}
	// Only comparisons may override the model. A verification follows the
	// same default single-base fast-answer resolver as an online request.
	if p.Purpose == "verify" && p.Mode == "quick_answer" {
		p.Baseline.Model, err = s.defaultAnswerModel(ctx, r.KBID)
		if err != nil {
			return r, nil, err
		}
	}
	arms := []*Arm{&p.Baseline, p.Candidate}
	var frozen []Frozen
	var models []string
	for _, arm := range arms {
		if arm == nil {
			continue
		}
		f := Frozen{Arm: *arm, Effective: map[string]Policy{}, Ignored: map[string][]string{}}
		if arm.Model != "" {
			model, err := s.deps.Models.GetModelByID(ctx, arm.Model)
			if err != nil || model == nil || string(model.Type) != "KnowledgeQA" {
				return r, nil, ErrMissing
			}
			models = append(models, arm.Model)
			f.Generation = answerFingerprint(s.deps.Runner)
			if f.Generation == "" {
				return r, nil, ErrUnavailable
			}
		}
		if arm.Index != nil {
			model, err := s.deps.Models.GetModelByID(ctx, arm.Index.Embedding)
			if err != nil || model == nil || string(model.Type) != "Embedding" {
				return r, nil, ErrMissing
			}
			models = append(models, arm.Index.Embedding)
		}
		frozen = append(frozen, f)
	}
	if len(members)*len(frozen)*p.Repeat > 300 {
		return r, nil, ErrInvalid
	}
	scopes := map[string]string{}
	files := map[string]string{}
	effects := 0
	items := []repo.Item{}
	for i, m := range members {
		d, err := loadTest(db, a, m.ID, m.Rev)
		if err != nil || d.Test.KBID != r.KBID {
			return r, nil, ErrMissing
		}
		var spec Spec
		if json.Unmarshal(d.Version.Spec, &spec) != nil {
			return r, nil, ErrConflict
		}
		if err := s.validateSpec(ctx, a, &spec); err != nil {
			return r, nil, err
		}
		targets, err := s.ResolveScope(ctx, a.Tenant, spec.Scope)
		if err != nil {
			return r, nil, err
		}
		scopes[m.ID] = Fingerprint(targets)
		if p.Mode == "index" &&
			(len(spec.Scope.Documents) != 1 || len(spec.Scope.Tags) != 0 || spec.Assert.Stage != "final") {
			return r, nil, ErrInvalid
		}
		if p.Mode == "index" && files[spec.Scope.Documents[0]] == "" {
			if len(files) >= 10 {
				return r, nil, ErrBusy
			}
			src, err := s.source(ctx, a, spec.Scope)
			if err != nil {
				return r, nil, err
			}
			files[spec.Scope.Documents[0]] = Fingerprint(src)
		}
		for j := range frozen {
			f := &frozen[j]
			cfg, ignored, err := s.ResolvePolicy(
				ctx,
				a.Tenant,
				Probe{Profile: p.Profile, Scope: spec.Scope, Overrides: f.Overrides, Mode: f.Mode, Limit: f.Limit},
				targets.HasRecallThresholdOverride(),
			)
			if err != nil {
				return r, nil, err
			}
			f.Effective[m.ID] = cfg
			if len(ignored) > 0 {
				f.Ignored[m.ID] = ignored
			}
			if cfg.RerankEnabled {
				models = append(models, cfg.RerankModelID)
			}
		}
		// Persist both placeholders for revocation and report lineage. The worker
		// dispatches neither side when this question sees identical settings.
		status, reason := "pending", ""
		if len(frozen) == 2 && frozen[0].hash(m.ID) == frozen[1].hash(m.ID) {
			status, reason = "skipped", "no_effect"
		} else {
			effects++
		}
		for rep := 1; rep <= p.Repeat; rep++ {
			for j := range frozen {
				arm := []string{"baseline", "candidate"}[(i+j+rep-1)%len(frozen)]
				items = append(
					items,
					repo.Item{
						Row:      repo.NewRow(a.Tenant),
						RunID:    r.ID,
						TestID:   m.ID,
						TestRev:  m.Rev,
						Arm:      arm,
						RepeatNo: rep,
						Status:   status, ErrorCode: reason,
					},
				)
			}
		}
	}
	manifest, err := s.corpus(ctx, a, r.KBID, p.Profile, models)
	if err != nil {
		return r, nil, err
	}
	manifest.Files = files
	manifest.Scope = scopes
	manifest.Suite = suite.Version.Hash
	r.Manifest = data(manifest)
	r.Baseline = data(frozen[0])
	if len(frozen) > 1 {
		r.Candidate = data(frozen[1])
	}
	if effects == 0 {
		r.Status = "succeeded"
		r.Verdict = "no_effect"
	}
	now := time.Now().UTC()
	r.ExpiresAt = now.Add(90 * day)
	r.Deadline = now.Add(45 * time.Minute)
	return r, items, nil
}

func createRun(tx *gorm.DB, a Actor, r repo.Run, items []repo.Item) (Receipt, error) {
	if !owned(tx, a.Tenant, r.KBID) {
		return Receipt{}, ErrMissing
	}
	// Serialize admission with withdrawal and recheck consent inside this transaction.
	// Even all-skipped runs keep their pinned lineage for later revocation.
	pinned := map[string]int{}
	for _, it := range items {
		pinned[it.TestID] = it.TestRev
	}
	ids := make([]string, 0, len(pinned))
	for id := range pinned {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		var v repo.TestVersion
		if err := repo.Scoped(tx.Clauses(clause.Locking{Strength: "UPDATE"}), a.Tenant).
			Where("test_id=? AND rev=? AND revoked_at IS NULL", id, pinned[id]).Take(&v).Error; err != nil {
			return Receipt{}, ErrMissing
		}
		if v.SourceID != "" {
			d, err := loadTest(tx, a, id, pinned[id])
			if err != nil || d.Test.KBID != r.KBID {
				return Receipt{}, ErrMissing
			}
		}
	}
	if r.RepairID != "" {
		if err := checkVerification(tx, a, r, items, true); err != nil {
			return Receipt{}, err
		}
	}
	if r.Status == "queued" {
		slot := repo.Slot{Row: repo.NewRow(a.Tenant), SlotType: "run", RunID: r.ID, LeaseUntil: r.Deadline}
		db := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&slot)
		if db.Error != nil {
			return Receipt{}, db.Error
		}
		if db.RowsAffected != 1 {
			return Receipt{}, ErrBusy
		}
	}
	if err := tx.Create(&r).Error; err != nil {
		return Receipt{}, err
	}
	// Preserve the planned alternating order even on SQLite, where all
	// timestamps in one bulk insert would otherwise be identical.
	start := time.Now().UTC()
	for i := range items {
		items[i].CreatedAt = start.Add(time.Duration(i) * time.Microsecond)
	}
	if len(items) > 0 {
		if err := tx.CreateInBatches(&items, 40).Error; err != nil {
			return Receipt{}, err
		}
	}
	return Receipt{r.ID, r.Version}, nil
}

// RunPreview shows the exact settings after scope overrides, without reserving
// a run slot, binding a repair or issuing any model requests.
type RunPreview struct {
	Planned    int     `json:"planned"`
	Executable int     `json:"executable"`
	Unchanged  int     `json:"unchanged"`
	Ready      bool    `json:"ready"`
	Baseline   Frozen  `json:"baseline"`
	Candidate  *Frozen `json:"candidate,omitempty"`
}

// PreviewRun validates the request without persisting or executing the plan.
func (s *Service) PreviewRun(ctx context.Context, a Actor, p RunInput) (RunPreview, error) {
	var out RunPreview
	if err := validateRun(a, &p); err != nil {
		return out, err
	}
	r, items, err := s.prepare(isolated(ctx), a, p)
	if err != nil {
		return out, err
	}
	if r.RepairID != "" {
		if err := s.deps.Store.DB(ctx).Transaction(func(tx *gorm.DB) error {
			return checkVerification(tx, a, r, items, false)
		}); err != nil {
			return out, err
		}
	}
	var manifest Manifest
	if json.Unmarshal(r.Manifest, &manifest) != nil || json.Unmarshal(r.Baseline, &out.Baseline) != nil {
		return out, ErrConflict
	}
	out.Ready = manifest.Ready
	out.Planned = len(out.Baseline.Effective) * p.Repeat
	if p.Candidate != nil {
		if json.Unmarshal(r.Candidate, &out.Candidate) != nil {
			return out, ErrConflict
		}
		out.Planned *= 2
	}
	for _, item := range items {
		if item.Status == "pending" {
			out.Executable++
		}
	}
	out.Unchanged = (out.Planned - out.Executable) / 2
	return out, nil
}

// StartRun persists the evaluation plan and reserves its tenant slot.
func (s *Service) StartRun(ctx context.Context, a Actor, w Write, p RunInput) (Receipt, error) {
	if err := validateRun(a, &p); err != nil {
		return Receipt{}, err
	}
	r, items, err := s.prepare(isolated(ctx), a, p)
	if err != nil {
		return Receipt{}, err
	}
	receipt, err := s.write(
		ctx,
		a,
		w,
		"run",
		p.Suite,
		p,
		func(tx *gorm.DB) (Receipt, error) { return createRun(tx, a, r, items) },
	)
	if err == nil {
		s.wake()
	}
	return receipt, err
}

// A run is only as current as every source in the suite. Revalidate the
// whole page in one query, even for questions outside a repair's minimum set.
// A session transfer cannot keep the original owner's authorization alive.
func maskRevokedRuns(db *gorm.DB, tenant uint64, runs []repo.Run) error {
	if len(runs) == 0 {
		return nil
	}
	ids := make([]string, len(runs))
	for i, r := range runs {
		ids[i] = r.ID
	}
	visible := liveSources(db, tenant).
		Joins("JOIN sessions AS s ON s.tenant_id=f.tenant_id AND s.id=f.session_id").
		Select("q.id AS source_id,s.user_id AS owner_id,f.actor_key AS original")
	var refs []struct{ RunID, OwnerID, Original string }
	err := db.Table("quality_run_items AS i").
		Select("DISTINCT i.run_id,consent.owner_id,consent.original").
		Joins("LEFT JOIN quality_test_versions AS v ON v.tenant_id=i.tenant_id AND v.test_id=i.test_id "+
			"AND v.rev=i.test_rev AND v.revoked_at IS NULL").
		Joins("LEFT JOIN (?) AS consent ON consent.source_id=v.source_id", visible).
		Where("i.tenant_id=? AND i.run_id IN ? AND (v.id IS NULL OR COALESCE(v.source_id,'')<>'')", tenant, ids).
		Scan(&refs).Error
	if err != nil {
		return err
	}
	invalid := map[string]bool{}
	for _, ref := range refs {
		if ref.OwnerID == "" || (Actor{Tenant: tenant, User: ref.OwnerID}).key() != ref.Original {
			invalid[ref.RunID] = true
		}
	}
	for i, r := range runs {
		if invalid[r.ID] || r.Status == "revoked" {
			runs[i].Status = "revoked"
			runs[i].Verdict = "revoked"
			runs[i].Report = nil
		}
	}
	return nil
}

func runFor(db *gorm.DB, a Actor, id string, lock bool) (repo.Run, error) {
	var r repo.Run
	if !evaluations(a) {
		return r, ErrDenied
	}
	query := repo.ByID(db, a.Tenant, id)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := lookup(query.Take(&r)); err != nil {
		return r, err
	}
	if !owned(db, a.Tenant, r.KBID) {
		return repo.Run{}, ErrMissing
	}
	rows := []repo.Run{r}
	if err := maskRevokedRuns(db, a.Tenant, rows); err != nil {
		return repo.Run{}, err
	}
	return rows[0], nil
}

// Runs lists historical runs for the selected knowledge base.
func (s *Service) Runs(ctx context.Context, a Actor, f Filter) (Page[repo.Run], error) {
	db := s.deps.Store.DB(ctx)
	if !evaluations(a) || !owned(db, a.Tenant, f.KB) {
		return Page[repo.Run]{}, ErrMissing
	}
	query := repo.Scoped(db, a.Tenant).Where("kb_id=?", f.KB)
	if f.State != "" {
		query = query.Where("status=?", f.State)
	}
	out, err := page(query, f, func(r repo.Run) repo.Row { return r.Row })
	if err == nil {
		err = maskRevokedRuns(db, a.Tenant, out.Rows)
	}
	if err != nil {
		return Page[repo.Run]{}, err
	}
	return out, nil
}

// Progress reports the current run and counts by item status.
type Progress struct {
	Questions map[string]string `json:"questions,omitempty"`
	Run       repo.Run          `json:"run"`
	Counts    map[string]int    `json:"counts"`
}

// Run returns the current evaluation state with its authorized report.
func (s *Service) Run(ctx context.Context, a Actor, id string) (Progress, error) {
	db := s.deps.Store.DB(ctx)
	r, err := runFor(db, a, id, false)
	if err != nil {
		return Progress{}, err
	}
	var stats []struct {
		Status string
		Total  int
	}
	err = repo.Scoped(db.Model(&repo.Item{}), a.Tenant).
		Select("status, count(*) AS total").
		Where("run_id=?", id).
		Group("status").
		Scan(&stats).
		Error
	out := Progress{Run: r, Counts: map[string]int{}}
	// Only enrich this response. Never persist shared question text in the report.
	// runFor above masks the whole report when any current consent has expired.
	if err == nil && len(r.Report) > 0 && r.Status != "revoked" {
		var previews []struct {
			TestID string
			Spec   []byte
		}
		err = db.Table("quality_run_items AS i").Select("DISTINCT i.test_id,v.spec").
			Joins("JOIN quality_test_versions AS v ON v.test_id=i.test_id "+
				"AND v.tenant_id=i.tenant_id AND v.rev=i.test_rev").
			Where("i.tenant_id=? AND i.run_id=? AND i.updated_at>? AND v.revoked_at IS NULL",
				a.Tenant, r.ID, time.Now().UTC().Add(-30*day)).
			Scan(&previews).Error
		if err != nil {
			return Progress{}, err
		}
		out.Questions = map[string]string{}
		for _, preview := range previews {
			out.Questions[preview.TestID] = questionPreview(preview.Spec)
		}
	}
	for _, stat := range stats {
		out.Counts[stat.Status] = stat.Total
	}
	return out, err
}

func questionPreview(spec []byte) string {
	var preview struct{ Question string }
	if json.Unmarshal(spec, &preview) != nil {
		return ""
	}
	text := []rune(preview.Question)
	return string(text[:min(len(text), 96)])
}

// Items redacts expired results and checks the current test source before display.
func (s *Service) Items(ctx context.Context, a Actor, id string, f Filter) (Page[repo.Item], error) {
	db := s.deps.Store.DB(ctx)
	r, err := runFor(db, a, id, false)
	if err != nil {
		return Page[repo.Item]{}, err
	}
	q := repo.Scoped(db, a.Tenant).Where("run_id=?", id)
	if f.State != "" {
		q = q.Where("status=?", f.State)
	}
	if f.Test != "" {
		q = q.Where("test_id=?", f.Test)
	}
	if f.Repeat != 0 {
		q = q.Where("repeat_no=?", f.Repeat)
	}
	out, err := page(q, f, func(it repo.Item) repo.Row { return it.Row })
	if err != nil {
		return Page[repo.Item]{}, err
	}
	rounds := map[string]int{}
	if r.Mode == "quick_answer" && r.Status != "revoked" && len(out.Rows) > 0 {
		ids := make([]string, 0, len(out.Rows))
		for _, v := range out.Rows {
			ids = append(ids, v.ID)
		}
		var latest []struct {
			ItemID string
			Latest int
		}
		err := repo.Scoped(db.Model(&repo.Review{}), a.Tenant).Select("item_id, MAX(round) AS latest").
			Where("item_id IN ? AND expires_at>?", ids, time.Now().UTC()).Group("item_id").Scan(&latest).Error
		if err != nil {
			return Page[repo.Item]{}, err
		}
		for _, v := range latest {
			rounds[v.ItemID] = v.Latest
		}
	}
	for i, v := range out.Rows {
		if detail, err := loadTest(
			db,
			a,
			v.TestID,
			v.TestRev,
		); err != nil || r.Status == "revoked" ||
			time.Since(v.UpdatedAt) > 30*day {
			out.Rows[i].Result = nil
			out.Rows[i].ErrorCode = "unavailable"
		} else {
			out.Rows[i].ReviewRound = rounds[v.ID]
			out.Rows[i].Question = questionPreview(detail.Version.Spec)
		}
	}
	s.audit(ctx, a, "run_items", id)
	return out, nil
}
