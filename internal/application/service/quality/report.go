package quality

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/logger"
)

// Aggregate tracks running means over judged questions with positive evidence.
type Aggregate struct {
	N      int     `json:"n"`
	Hit    float64 `json:"hit"`
	Recall float64 `json:"recall"`
	MRR    float64 `json:"mrr"`
	NDCG   float64 `json:"ndcg"`
}

func (g *Aggregate) add(s Score) {
	if s.Groups == 0 || s.Verdict == "inconclusive" {
		return
	}
	g.N++
	n := float64(g.N)
	hit := 0.
	if s.Hit {
		hit = 1
	}
	g.Hit += (hit - g.Hit) / n
	g.Recall += (s.Recall - g.Recall) / n
	g.MRR += (s.RR - g.MRR) / n
	g.NDCG += (s.NDCG - g.NDCG) / n
}

// Pair aligns the verdicts for the same question and repetition.
type Pair struct {
	Test       string `json:"test_id"`
	Rev        int    `json:"rev"`
	Repeat     int    `json:"repeat"`
	Cohort     string `json:"cohort"`
	Severity   string `json:"severity"`
	Required   bool   `json:"required"`
	A          string `json:"baseline"`
	B          string `json:"candidate,omitempty"`
	Regression bool   `json:"regression"`
}

// ArmStats reports independent costs and human judgments for each arm.
type ArmStats struct {
	N       int            `json:"n"`
	P50     int64          `json:"p50_ms"`
	P95     int64          `json:"p95_ms"`
	Answers *AnswerMetrics `json:"answers,omitempty"`
}

// Summary reports coverage, regressions and counts that explain each denominator.
type Summary struct {
	Unchanged    int                   `json:"unchanged"`
	Arms         map[string]*ArmStats  `json:"arms,omitempty"`
	Planned      int                   `json:"planned"`
	Executed     int                   `json:"executed"`
	Comparable   int                   `json:"comparable"`
	Judged       int                   `json:"judged"`
	Gains        int                   `json:"gains"`
	Losses       int                   `json:"losses"`
	Failures     int                   `json:"failures"`
	Degraded     int                   `json:"degraded"`
	Inconclusive int                   `json:"inconclusive"`
	P50          int64                 `json:"p50_ms"`
	P95          int64                 `json:"p95_ms"`
	Metrics      map[string]*Aggregate `json:"ranking"`
	Pairs        []Pair                `json:"pairs"`
	Reasons      map[string]int        `json:"reasons"`
	Answers      *AnswerMetrics        `json:"answers,omitempty"`
}

// AnswerMetrics separates human judgments from confirmed model input coverage.
type AnswerMetrics struct {
	Reviewed           int `json:"reviewed"`
	Passed             int `json:"passed"`
	Citations          int `json:"citations"`
	Supported          int `json:"supported"`
	Facts              int `json:"facts"`
	Grounded           int `json:"grounded"`
	Answerable         int `json:"answerable"`
	Unanswerable       int `json:"unanswerable"`
	CorrectRefusals    int `json:"correct_refusals"`
	NeedsClarification int `json:"needs_clarification"`
	Clarified          int `json:"clarified"`
	SentGroups         int `json:"sent_groups"`
	CoveredGroups      int `json:"covered_groups"`
	FalseRefusals      int `json:"false_refusals"`
}

// ReviewInput records the observed behavior and per-claim findings for one answer.
type ReviewInput struct {
	ItemVersion int    `json:"item_version,omitempty"`
	Decision    string `json:"decision"`
	Behavior    string `json:"behavior,omitempty"`
	Facts       []bool `json:"required_facts,omitempty"`
	Forbidden   []bool `json:"forbidden_claims,omitempty"`
	Supported   []bool `json:"supported,omitempty"`
	Grounded    []bool `json:"grounded,omitempty"`
	Round       int    `json:"round"`
}

func reviewed(result Result, spec Spec, decision ReviewInput) bool {
	answer := result.Answer
	if decision.Decision != "pass" {
		return false
	}
	if answer == nil {
		return !result.Degraded && result.Score.Verdict == "pass"
	}
	return decision.Behavior == spec.Expect.Behavior && answer.Invalid == 0 && !answer.Truncated &&
		!slices.Contains(decision.Facts, false) && !slices.Contains(decision.Forbidden, true) &&
		!slices.Contains(decision.Supported, false) && !slices.Contains(decision.Grounded, false) &&
		(decision.Behavior != "answer" || len(answer.Citations) > 0)
}

// Only the newest round counts. Starting another round keeps the item
// inconclusive until at least two different people agree on all findings.
// The database also enforces unique (tenant, item, reviewer, round).
func consensus(reviews []repo.Review) (ReviewInput, bool) {
	var last int
	for _, r := range reviews {
		last = max(last, r.Round)
	}
	var decision ReviewInput
	seen := map[string]bool{}
	for _, r := range reviews {
		if r.Round != last {
			continue
		}
		var d ReviewInput
		if seen[r.ReviewerID] || json.Unmarshal(r.Findings, &d) != nil || d.Round != last || d.Decision != r.Decision ||
			!allowed(d.Decision, "pass", "fail") {
			return ReviewInput{}, false
		}
		if len(seen) > 0 &&
			(d.Decision != decision.Decision || d.Behavior != decision.Behavior ||
				!slices.Equal(d.Facts, decision.Facts) ||
				!slices.Equal(d.Forbidden, decision.Forbidden) ||
				!slices.Equal(d.Grounded, decision.Grounded) || !slices.Equal(d.Supported, decision.Supported)) {
			return ReviewInput{}, false
		}
		decision = d
		seen[r.ReviewerID] = true
	}
	return decision, last > 0 && (last == 1 || len(seen) >= 2)
}

func verdictOf(it repo.Item, v Result, spec Spec, reviews []repo.Review, out *Summary) string {
	if it.Status != "succeeded" || v.Degraded {
		return "inconclusive"
	}
	if v.Answer == nil {
		return v.Score.Verdict
	}
	m := out.Answers
	if m == nil {
		return "inconclusive"
	}
	if v.Answer.Sent && allowed(spec.Assert.Match, "all_groups", "any_group") {
		for _, g := range spec.Expect.Evidence.All {
			m.SentGroups++
			if slices.ContainsFunc(g.Any, func(e Anchor) bool { return matches(e, v.Answer.Sources) }) {
				m.CoveredGroups++
			}
		}
	}
	d, ok := consensus(reviews)
	if !ok {
		return "inconclusive"
	}
	passed := reviewed(v, spec, d)
	m.Reviewed++
	m.Citations += len(d.Supported)
	m.Facts += len(d.Grounded)
	for _, ok := range d.Supported {
		if ok {
			m.Supported++
		}
	}
	for _, ok := range d.Grounded {
		if ok {
			m.Grounded++
		}
	}
	switch spec.Expect.Behavior {
	case "answer":
		m.Answerable++
		if d.Behavior == "abstain" {
			m.FalseRefusals++
		}
	case "abstain":
		m.Unanswerable++
		if passed {
			m.CorrectRefusals++
		}
	case "clarify":
		m.NeedsClarification++
		if passed {
			m.Clarified++
		}
	}
	if passed {
		m.Passed++
	} else {
		return "fail"
	}
	// Keep the answer score independent. A passing answer must not silently
	// waive an explicit retrieval requirement for the same test.
	if spec.Assert.Match != "none" {
		return v.Score.Verdict
	}
	return "pass"
}

func summarize(
	r repo.Run,
	items []repo.Item,
	members []Member,
	specs map[string]Spec,
	reviews map[string][]repo.Review,
) (Summary, string, string) {
	out := Summary{
		Arms: map[string]*ArmStats{}, Planned: len(items), Metrics: map[string]*Aggregate{}, Reasons: map[string]int{},
	}
	if r.Mode == "quick_answer" {
		out.Answers = &AnswerMetrics{}
	}
	type identity struct {
		id  string
		rep int
	}
	pairs := map[identity]*Pair{}
	// Only complete pairs may contribute to comparative ranking means.
	scores := map[identity]map[string][]Score{}
	actualConfigs := map[identity]string{}
	byArm := map[string][]int64{}
	var times []int64
	status := "succeeded"
	verdict := "passed"
	for _, it := range items {
		key := identity{it.TestID, it.RepeatNo}
		spec := specs[it.TestID]
		if pairs[key] == nil {
			pairs[key] = &Pair{
				Test:     it.TestID,
				Rev:      it.TestRev,
				Repeat:   it.RepeatNo,
				Cohort:   spec.Cohort,
				Severity: spec.Severity,
			}
		}
		if it.Status == "skipped" && it.ErrorCode == "no_effect" {
			pairs[key].A, pairs[key].B = "no_effect", "no_effect"
			continue
		}
		var v Result
		if it.Status != "succeeded" || json.Unmarshal(it.Result, &v) != nil {
			out.Failures++
			out.Reasons[it.ErrorCode]++
		} else {
			if r.Purpose == "compare" && v.Tool != nil && v.Config != "" {
				if actualConfigs[key] == v.Config {
					pairs[key].A, pairs[key].B = "no_effect", "no_effect"
				}
				actualConfigs[key] = v.Config
			}
			out.Executed++
			times = append(times, v.Elapsed)
			byArm[it.Arm] = append(byArm[it.Arm], v.Elapsed)
			stats := out.Arms[it.Arm]
			if stats == nil {
				stats = &ArmStats{}
				if r.Mode == "quick_answer" {
					stats.Answers = &AnswerMetrics{}
				}
				out.Arms[it.Arm] = stats
			}
			stats.N++
			if stats.Answers != nil {
				verdictOf(it, v, spec, reviews[it.ID], &Summary{Answers: stats.Answers})
			}
			if v.Degraded {
				out.Degraded++
			}
			if v.Score.Reason != "" {
				out.Reasons[v.Score.Reason]++
			}
			if !v.Degraded && allowed(spec.Assert.Match, "all_groups", "any_group") {
				if scores[key] == nil {
					scores[key] = map[string][]Score{}
				}
				scores[key][it.Arm] = v.AtK
			}
		}
		if pairs[key].B == "no_effect" {
			continue
		}
		val := verdictOf(it, v, spec, reviews[it.ID], &out)
		if !allowed(val, "pass", "fail") {
			val = "inconclusive"
		}
		if it.Arm == "baseline" {
			pairs[key].A = val
		} else {
			pairs[key].B = val
		}
	}
	if out.Failures > 0 {
		status = "partial"
		if out.Executed == 0 {
			status = "failed"
		}
	}
	for arm, durations := range byArm {
		slices.Sort(durations)
		stats := out.Arms[arm]
		stats.P50 = durations[(len(durations)-1)/2]
		stats.P95 = durations[int(math.Ceil(float64(len(durations))*.95))-1]
	}
	if len(times) > 0 {
		slices.Sort(times)
		out.P50 = times[(len(times)-1)/2]
		out.P95 = times[int(math.Ceil(float64(len(times))*.95))-1]
	}
	for _, m := range members {
		for rep := 1; rep <= r.RepeatCount; rep++ {
			p := pairs[identity{m.ID, rep}]
			if p == nil {
				verdict = "blocked"
				continue
			}
			p.Required = m.Required
			if p.B == "no_effect" {
				out.Unchanged++
				out.Reasons["no_effect"]++
				if (m.Required || p.Severity == "critical") && verdict == "passed" {
					verdict = "inconclusive"
				}
				out.Pairs = append(out.Pairs, *p)
				continue
			}
			for _, v := range []string{p.A, p.B} {
				if allowed(v, "pass", "fail") {
					out.Judged++
				} else if v != "" {
					out.Inconclusive++
				}
			}
			ranked := scores[identity{m.ID, rep}]
			if r.Purpose != "compare" || len(ranked["baseline"]) > 0 && len(ranked["candidate"]) > 0 {
				for arm, values := range ranked {
					for _, score := range values {
						k := arm + "@" + strconv.Itoa(score.K)
						if out.Metrics[k] == nil {
							out.Metrics[k] = &Aggregate{}
						}
						out.Metrics[k].add(score)
					}
				}
			}
			actual := p.A
			if r.Purpose == "compare" {
				actual = p.B
				if allowed(p.A, "pass", "fail") && allowed(p.B, "pass", "fail") {
					out.Comparable++
				}
				if p.A == "pass" && p.B == "fail" {
					p.Regression = true
					out.Losses++
				}
				if p.A == "fail" && p.B == "pass" {
					out.Gains++
				}
			}
			if actual == "fail" && (m.Required || p.Severity == "critical") || p.Regression && p.Severity == "high" {
				verdict = "blocked"
			}
			if verdict == "passed" &&
				(!allowed(actual, "pass", "fail") || r.Purpose == "compare" && !allowed(p.A, "pass", "fail")) {
				verdict = "inconclusive"
			}
			out.Pairs = append(out.Pairs, *p)
		}
	}
	if status != "succeeded" && verdict == "passed" || len(out.Pairs) == 0 {
		verdict = "inconclusive"
	}
	return out, status, verdict
}

func report(tx *gorm.DB, a Actor, r repo.Run) (Summary, string, string, error) {
	var out Summary
	var items []repo.Item
	if err := itemsFor(tx, r).Order("created_at,id").Find(&items).Error; err != nil {
		return out, "", "", err
	}
	suite, err := loadSuite(tx, a, r.SuiteID, r.SuiteRev)
	if err != nil {
		return out, "", "", err
	}
	var members []Member
	if json.Unmarshal(suite.Version.Members, &members) != nil {
		return out, "", "", ErrConflict
	}
	specs := map[string]Spec{}
	for _, m := range members {
		d, err := loadTest(tx, a, m.ID, m.Rev)
		if err != nil {
			return out, "", "", err
		}
		var spec Spec
		if json.Unmarshal(d.Version.Spec, &spec) != nil {
			return out, "", "", ErrConflict
		}
		specs[m.ID] = spec
	}
	var records []repo.Review
	if err := repo.Scoped(tx, a.Tenant).
		Where("item_id IN (?)", itemsFor(tx, r).Select("id")).
		Order("created_at").
		Find(&records).
		Error; err != nil {
		return out, "", "", err
	}
	reviews := map[string][]repo.Review{}
	for _, review := range records {
		reviews[review.ItemID] = append(reviews[review.ItemID], review)
	}
	out, status, verdict := summarize(r, items, members, specs, reviews)
	var manifest Manifest
	if json.Unmarshal(r.Manifest, &manifest) != nil || !manifest.Ready {
		verdict = "inconclusive"
	}
	return out, status, verdict, nil
}

func (s *Service) finalize(ctx context.Context, r repo.Run) {
	defer s.indexes.release(r.ID)
	db := s.deps.Store.DB(ctx)
	ctx, a, err := s.owner(ctx, r)
	valid := false
	if err == nil {
		valid, err = s.current(ctx, a, r)
	}
	var published *Summary
	commitErr := db.Transaction(func(tx *gorm.DB) error {
		if err != nil || !valid {
			return terminate(tx, r, "failed", "stale")
		}
		out, status, verdict, err := report(tx, a, r)
		if err != nil {
			return terminate(tx, r, "failed", "revoked")
		}
		if err := cas(
			tx,
			&repo.Run{},
			r.Row,
			map[string]any{"report": data(out), "status": status, "verdict": verdict},
		); err != nil {
			return err
		}
		published = &out
		return release(tx, r)
	})
	if commitErr == nil && published != nil {
		emitQualityMetric(
			logger.Fields{
				"quality_planned":      published.Planned,
				"quality_inconclusive": published.Inconclusive,
				"quality_comparable":   published.Comparable,
			},
		)
	}
}

// Review appends a finding and recalculates the run verdict transactionally.
func (s *Service) Review(ctx context.Context, a Actor, w Write, id, item string, p ReviewInput) (Receipt, error) {
	if !allowed(p.Decision, "pass", "fail", "inconclusive") || p.Round < 1 || p.Round > 10 {
		return Receipt{}, ErrInvalid
	}
	return s.write(ctx, a, w, "review", item, p, func(tx *gorm.DB) (Receipt, error) {
		// Close, withdraw and review all serialize on the repair before the run.
		var linked []repo.Repair
		if err := repo.Scoped(tx.Clauses(clause.Locking{Strength: "UPDATE"}), a.Tenant).
			Where("verification_run_id=?", id).Find(&linked).Error; err != nil {
			return Receipt{}, err
		}
		r, err := runFor(tx, a, id, true)
		if err != nil {
			return Receipt{}, err
		}
		if p.ItemVersion == 0 && w.Version != r.Version {
			return Receipt{}, ErrStale
		}
		if !allowed(r.Status, "succeeded", "partial") {
			return Receipt{}, ErrConflict
		}
		var it repo.Item
		if err := lookup(itemsFor(tx, r).Where("id=? AND status='succeeded'", item).Take(&it)); err != nil {
			return Receipt{}, err
		}
		if p.ItemVersion != 0 && p.ItemVersion != it.Version {
			return Receipt{}, ErrStale
		}
		test, err := loadTest(tx, a, it.TestID, it.TestRev)
		if err != nil {
			return Receipt{}, err
		}
		var spec Spec
		var v Result
		if json.Unmarshal(test.Version.Spec, &spec) != nil || json.Unmarshal(it.Result, &v) != nil ||
			time.Since(it.UpdatedAt) > 30*day {
			return Receipt{}, ErrConflict
		}
		if v.Answer == nil || r.Mode != "quick_answer" || v.Degraded {
			return Receipt{}, ErrConflict
		}
		if !allowed(p.Behavior, "abstain", "answer", "clarify") || len(p.Facts) != len(spec.Expect.Facts) ||
			len(p.Forbidden) != len(spec.Expect.Forbidden) ||
			len(p.Supported) != len(v.Answer.Citations) ||
			len(p.Grounded) != len(spec.Expect.Facts) {
			return Receipt{}, ErrInvalid
		}
		if p.Decision == "pass" && !reviewed(v, spec, p) {
			return Receipt{}, ErrConflict
		}
		var last int
		if err := repo.Scoped(tx.Model(&repo.Review{}), a.Tenant).
			Where("item_id=?", item).
			Select("COALESCE(MAX(round),0)").
			Scan(&last).
			Error; err != nil {
			return Receipt{}, err
		}
		if p.Round < last || p.Round > last+1 {
			return Receipt{}, ErrConflict
		}
		review := repo.Review{
			Row:           repo.NewRow(a.Tenant),
			ItemID:        item,
			ReviewerID:    a.User,
			Round:         p.Round,
			Decision:      p.Decision,
			RubricVersion: "quality-v1",
			Findings:      data(p),
			ExpiresAt:     it.UpdatedAt.Add(30 * day),
		}
		if err := tx.Create(&review).Error; err != nil {
			return Receipt{}, ErrConflict
		}
		// Keep the result's expiry anchored at execution time. Updating updated_at
		// for a review would both extend retention and reorder cursor pages.
		changed := repo.ByID(tx.Model(&repo.Item{}), a.Tenant, it.ID).Where("version=?", it.Version).
			UpdateColumn("version", it.Version+1)
		if changed.Error != nil {
			return Receipt{}, changed.Error
		}
		if changed.RowsAffected != 1 {
			return Receipt{}, ErrStale
		}
		out, _, verdict, err := report(tx, a, r)
		if err != nil {
			return Receipt{}, err
		}
		var manifest Manifest
		if json.Unmarshal(r.Manifest, &manifest) != nil || !manifest.Ready {
			verdict = "inconclusive"
		}
		if verdict != "passed" && r.Purpose == "verify" && r.RepairID != "" {
			for _, rep := range linked {
				if rep.ID != r.RepairID || rep.State != "verified" {
					continue
				}
				if err := withdrawVerification(tx, rep, "verification_disputed"); err != nil {
					return Receipt{}, err
				}
			}
		}
		changes := map[string]any{"report": data(out), "verdict": verdict}
		return Receipt{review.ID, r.Version + 1}, cas(tx, &repo.Run{}, r.Row, changes)
	})
}

// Cancel requests cancellation without releasing an active lease prematurely.
func (s *Service) Cancel(ctx context.Context, a Actor, w Write, id string) (Receipt, error) {
	out, err := s.write(ctx, a, w, "cancel", id, nil, func(tx *gorm.DB) (Receipt, error) {
		r, err := runFor(tx, a, id, true)
		if err != nil {
			return Receipt{}, err
		}
		if r.Version != w.Version {
			return Receipt{}, ErrStale
		}
		if !allowed(r.Status, "running", "queued") {
			return Receipt{}, ErrConflict
		}
		return Receipt{r.ID, r.Version + 1}, cas(tx, &repo.Run{}, r.Row, map[string]any{"status": "cancelling"})
	})
	if err == nil {
		s.wake()
	}
	return out, err
}

// Retry creates a new run from a still-valid plan without overwriting history.
func (s *Service) Retry(ctx context.Context, a Actor, w Write, id string) (Receipt, error) {
	db := s.deps.Store.DB(ctx)
	r, err := runFor(db, a, id, false)
	if err != nil {
		return Receipt{}, err
	}
	if !allowed(r.Status, "partial", "failed", "cancelled") {
		return Receipt{}, ErrConflict
	}
	if valid, err := s.current(ctx, a, r); err != nil || !valid {
		return Receipt{}, ErrStale
	}
	var items []repo.Item
	if err := itemsFor(db, r).Order("created_at,id").Find(&items).Error; err != nil {
		return Receipt{}, err
	}
	child := r
	child.Row = repo.NewRow(a.Tenant)
	child.ParentRunID = r.ID
	child.OwnerID = a.User
	child.Report = nil
	child.Status = "queued"
	child.Verdict = "inconclusive"
	child.Deadline = time.Now().UTC().Add(45 * time.Minute)
	child.ExpiresAt = time.Now().UTC().Add(90 * day)
	for i, v := range items {
		if _, err := loadTest(db, a, v.TestID, v.TestRev); err != nil {
			return Receipt{}, err
		}
		items[i] = repo.Item{
			Row:      repo.NewRow(a.Tenant),
			RunID:    child.ID,
			TestID:   v.TestID,
			TestRev:  v.TestRev,
			Arm:      v.Arm,
			RepeatNo: v.RepeatNo,
			Status:   "pending",
		}
		if v.ErrorCode == "no_effect" {
			items[i].Status, items[i].ErrorCode = "skipped", "no_effect"
		}
	}
	out, err := s.write(ctx, a, w, "retry", id, nil, func(tx *gorm.DB) (Receipt, error) {
		if w.Version != r.Version {
			return Receipt{}, ErrStale
		}
		return createRun(tx, a, child, items)
	})
	if err == nil {
		s.wake()
	}
	return out, err
}
