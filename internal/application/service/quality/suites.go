package quality

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
)

// Group accepts any one of its alternative source anchors.
type Group struct {
	Any []Anchor `json:"any_of"`
}

// EvidenceSet lists the groups needed for full evidence coverage.
type EvidenceSet struct {
	All []Group `json:"all_of"`
}

// Expectation describes required facts, disallowed claims and expected behavior.
type Expectation struct {
	Behavior  string      `json:"behavior"`
	Facts     []string    `json:"required_facts,omitempty"`
	Forbidden []string    `json:"forbidden_claims,omitempty"`
	Evidence  EvidenceSet `json:"evidence"`
}

// Assertion sets a retrieval condition at a specified stage and rank cutoff.
type Assertion struct {
	Stage string `json:"stage"`
	K     int    `json:"k"`
	Match string `json:"match"`
}

// Spec freezes the question, evidence and acceptance criteria.
type Spec struct {
	Question   string      `json:"question"`
	Scope      Scope       `json:"scope"`
	Assert     Assertion   `json:"retrieval_assertion"`
	Expect     Expectation `json:"expect"`
	Severity   string      `json:"severity"`
	Cohort     string      `json:"cohort"`
	Group      string      `json:"group,omitempty"`
	QueryInput string      `json:"query_input,omitempty"`
}

// TestInput describes the next revision of a regression question.
type TestInput struct {
	Spec
	Derived     *Member `json:"derived_from,omitempty"`
	Case        string  `json:"case_id,omitempty"`
	Source      string  `json:"source_id,omitempty"`
	Independent bool    `json:"independently_rewritten,omitempty"`
}

// Member pins a question revision and its required status.
type Member struct {
	ID       string `json:"test_id"`
	Rev      int    `json:"rev"`
	Required bool   `json:"required"`
}

// SuiteInput defines a named set of question revisions.
type SuiteInput struct {
	KB      string   `json:"kb_id"`
	Name    string   `json:"name"`
	Members []Member `json:"members"`
}

// Revision selects the stored version of a test or suite.
type Revision struct {
	Rev int `form:"rev"`
}

// TestDetail pairs a test head with the selected question snapshot.
type TestDetail struct {
	Test    repo.Test        `json:"test"`
	Version repo.TestVersion `json:"snapshot"`
}

// SuiteDetail pairs a suite head with its selected membership snapshot.
type SuiteDetail struct {
	Suite   repo.Suite        `json:"suite"`
	Version repo.SuiteVersion `json:"snapshot"`
}

func evaluations(a Actor) bool { return admin(a) && FeaturesFor(a.Tenant).Evaluation }

func (s *Service) validateSpec(ctx context.Context, a Actor, v *Spec) error {
	if !evaluations(a) {
		return ErrDenied
	}
	v.Question = strings.TrimSpace(v.Question)
	if v.Question == "" || !validText(v.Question, 2048) ||
		!allowed(v.Expect.Behavior, "answer", "clarify", "abstain") ||
		!allowed(v.Severity, "normal", "high", "critical", "low") ||
		!allowed(v.Cohort, "holdout", "tuning", "control", "incident") ||
		!validText(v.Group, 96) ||
		!allowed(v.QueryInput, "", "original", "effective") {
		return ErrInvalid
	}
	facts := slices.Concat(v.Expect.Facts, v.Expect.Forbidden)
	if len(facts) > 30 {
		return ErrInvalid
	}
	for _, f := range facts {
		if strings.TrimSpace(f) == "" || !validText(f, 500) {
			return ErrInvalid
		}
	}
	if _, err := s.ResolveScope(ctx, a.Tenant, v.Scope); err != nil {
		return err
	}
	groups := v.Expect.Evidence.All
	if len(groups) > 10 || v.Expect.Behavior == "answer" && len(groups) == 0 {
		return ErrInvalid
	}
	assert := &v.Assert
	if assert.Stage == "" {
		assert.Stage = "final"
	}
	if assert.Match == "" {
		if len(groups) > 0 {
			assert.Match = "all_groups"
		} else {
			assert.Match = "none"
		}
	}
	if assert.K == 0 {
		assert.K = 5
	}
	if assert.K < 1 || assert.K > 200 ||
		!allowed(assert.Stage, "final", "rerank_select", "tool_output", "context_prepared") ||
		!allowed(assert.Match, "none", "all_groups", "any_group", "empty", "exclude") ||
		len(groups) == 0 && !allowed(assert.Match, "none", "empty") ||
		len(groups) > 0 && assert.Match == "empty" {
		return ErrInvalid
	}
	total := 0
	for _, g := range groups {
		total += len(g.Any)
		if len(g.Any) == 0 || total > 30 {
			return ErrInvalid
		}
		for i := range g.Any {
			if _, err := s.resolveAnchor(ctx, a.Tenant, v.Scope.KBs[0], &g.Any[i], true); err != nil {
				return err
			}
		}
	}
	return nil
}
func quoteHash(text string) string { return Fingerprint(strings.Join(strings.Fields(text), " ")) }

// SaveTest validates a question before appending an immutable revision.
func (s *Service) SaveTest(ctx context.Context, a Actor, w Write, id string, p TestInput) (Receipt, error) {
	raw := Fingerprint(p)
	if err := s.validateSpec(ctx, a, &p.Spec); err != nil {
		return Receipt{}, err
	}
	kb := p.Scope.KBs[0]
	return s.write(ctx, a, w, "test", id, raw, func(tx *gorm.DB) (Receipt, error) {
		if !owned(tx, a.Tenant, kb) {
			return Receipt{}, ErrMissing
		}
		// A copied question is pinned to the exact version displayed in the report.
		// Re-read its consent in this transaction, including when a form was left open.
		if parent := p.Derived; parent != nil {
			if id != "" || parent.Rev < 1 || parent.ID == "" || len(parent.ID) > 36 || p.Independent {
				return Receipt{}, ErrInvalid
			}
			src, err := loadTest(tx, a, parent.ID, parent.Rev)
			if err != nil || src.Test.KBID != kb {
				return Receipt{}, ErrMissing
			}
			if p.Case != "" && p.Case != src.Test.CaseID || p.Source != "" && p.Source != src.Version.SourceID {
				return Receipt{}, ErrConflict
			}
			p.Case, p.Source = src.Test.CaseID, src.Version.SourceID
		}
		var test repo.Test
		if id != "" {
			if err := lookup(repo.ByID(tx, a.Tenant, id).Where("kb_id=?", kb).Take(&test)); err != nil {
				return Receipt{}, err
			}
			if test.Version != w.Version {
				return Receipt{}, ErrStale
			}
			current, err := loadTest(tx, a, id, test.CurrentRev)
			if err != nil {
				return Receipt{}, err
			}
			if test.CaseID != p.Case || test.State == "revoked" ||
				p.Source != current.Version.SourceID || p.Independent {
				return Receipt{}, ErrConflict
			}
		}
		source := p.Source
		if p.Case != "" && (source != "" || id == "" && p.Derived == nil) {
			if !authorizedSource(tx, a, kb, p.Case, source) {
				return Receipt{}, ErrMissing
			}
			// Serialize test derivation and withdrawal. Withdrawal also scrubs
			// versions created after the case was first read.
			var src repo.Source
			if err := repo.ByID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), a.Tenant, source).
				Where("case_id=? AND revoked_at IS NULL", p.Case).
				Take(&src).
				Error; err != nil {
				return Receipt{}, ErrMissing
			}
			if p.Independent {
				var sh Share
				if json.Unmarshal(src.Submission, &sh) != nil || quoteHash(sh.Question) == quoteHash(p.Question) {
					return Receipt{}, ErrInvalid
				}
				source = ""
				p.Case = ""
			}
		} else if p.Source != "" || p.Independent {
			return Receipt{}, ErrInvalid
		}
		if id == "" {
			test = repo.Test{Row: repo.NewRow(a.Tenant), KBID: kb, CaseID: p.Case, State: "approved", CurrentRev: 1}
			if err := tx.Create(&test).Error; err != nil {
				return Receipt{}, err
			}
		} else {
			test.CurrentRev++
			if err := cas(tx, &repo.Test{}, test.Row, map[string]any{"current_rev": test.CurrentRev}); err != nil {
				return Receipt{}, err
			}
		}
		v := repo.TestVersion{
			Row:        repo.NewRow(a.Tenant),
			TestID:     test.ID,
			Rev:        test.CurrentRev,
			SourceID:   source,
			Hash:       Fingerprint(p.Spec),
			Spec:       data(p.Spec),
			ApprovedBy: a.User,
		}
		return Receipt{test.ID, v.Rev}, tx.Create(&v).Error
	})
}

func loadTest(db *gorm.DB, a Actor, id string, rev int) (TestDetail, error) {
	var d TestDetail
	if !evaluations(a) {
		return d, ErrDenied
	}
	if err := lookup(repo.ByID(db, a.Tenant, id).Take(&d.Test)); err != nil {
		return d, err
	}
	if !owned(db, a.Tenant, d.Test.KBID) {
		return TestDetail{}, ErrMissing
	}
	if rev == 0 {
		rev = d.Test.CurrentRev
	}
	if err := lookup(
		repo.Scoped(db, a.Tenant).Where("test_id=? AND rev=? AND revoked_at IS NULL", id, rev).Take(&d.Version),
	); err != nil {
		return TestDetail{}, err
	}
	if src := d.Version.SourceID; src != "" && !authorizedSource(db, a, d.Test.KBID, d.Test.CaseID, src) {
		return TestDetail{}, ErrMissing
	}
	return d, nil
}

// Test rechecks the linked consent before returning a question.
func (s *Service) Test(ctx context.Context, a Actor, id string, rev int) (TestDetail, error) {
	d, err := loadTest(s.deps.Store.DB(ctx), a, id, rev)
	if err == nil {
		s.audit(ctx, a, "test_view", id)
	}
	return d, err
}

// Tests lists the visible regression questions of one base.
func (s *Service) Tests(ctx context.Context, a Actor, f Filter) (Page[repo.Test], error) {
	db := s.deps.Store.DB(ctx)
	if !evaluations(a) || !owned(db, a.Tenant, f.KB) {
		return Page[repo.Test]{}, ErrMissing
	}
	query := repo.Scoped(db, a.Tenant).Where("kb_id=?", f.KB)
	if f.Case != "" {
		query = query.Where("case_id=?", f.Case)
	}
	out, err := page(query, f, func(t repo.Test) repo.Row { return t.Row })
	if err != nil || len(out.Rows) == 0 {
		return out, err
	}
	if err := enrichTestPreviews(db, a, f.KB, out.Rows); err != nil {
		return Page[repo.Test]{}, err
	}
	for _, row := range out.Rows {
		if row.Question != "" {
			s.audit(ctx, a, "test_view", row.ID)
		}
	}
	return out, nil
}

// enrichTestPreviews attaches current-revision question summaries only when
// the revision is unrevoked and any linked submission consent is still live.
func enrichTestPreviews(db *gorm.DB, a Actor, kb string, rows []repo.Test) error {
	wantRev := make(map[string]int, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.State == "approved" && row.CurrentRev > 0 {
			wantRev[row.ID] = row.CurrentRev
			ids = append(ids, row.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	type verRow struct {
		TestID   string
		Rev      int
		SourceID string
		Spec     []byte
	}
	var raw []verRow
	if err := repo.Scoped(db.Model(&repo.TestVersion{}), a.Tenant).
		Select("test_id,rev,source_id,spec").
		Where("test_id IN ? AND revoked_at IS NULL", ids).
		Scan(&raw).Error; err != nil {
		return err
	}
	current := make(map[string]verRow, len(ids))
	sourceIDs := make([]string, 0)
	for _, v := range raw {
		if wantRev[v.TestID] != v.Rev {
			continue
		}
		current[v.TestID] = v
		if v.SourceID != "" {
			sourceIDs = append(sourceIDs, v.SourceID)
		}
	}
	liveBySource := map[string]string{}
	if len(sourceIDs) > 0 {
		var owners []struct {
			SourceID string
			CaseID   string
			OwnerID  string
			Original string
		}
		if err := liveSources(db, a.Tenant).
			Joins("JOIN sessions AS s ON s.id=f.session_id AND s.tenant_id=f.tenant_id").
			Joins("JOIN quality_cases AS c ON c.id=q.case_id AND c.tenant_id=q.tenant_id").
			Select("q.id AS source_id,q.case_id,s.user_id AS owner_id,f.actor_key AS original").
			Where("q.id IN ? AND c.kb_id=?", sourceIDs, kb).
			Scan(&owners).Error; err != nil {
			return err
		}
		for _, o := range owners {
			if (Actor{Tenant: a.Tenant, User: o.OwnerID}).key() == o.Original {
				liveBySource[o.SourceID] = o.CaseID
			}
		}
	}
	for i := range rows {
		v, ok := current[rows[i].ID]
		if !ok {
			continue
		}
		if v.SourceID != "" && (rows[i].CaseID == "" || liveBySource[v.SourceID] != rows[i].CaseID) {
			continue
		}
		var meta struct {
			Severity string `json:"severity"`
			Cohort   string `json:"cohort"`
		}
		if json.Unmarshal(v.Spec, &meta) != nil {
			continue
		}
		rows[i].Question = questionPreview(v.Spec)
		rows[i].Severity = meta.Severity
		rows[i].Cohort = meta.Cohort
	}
	return nil
}

// SaveSuite validates members and cohort separation before freezing the set.
func (s *Service) SaveSuite(ctx context.Context, a Actor, w Write, id string, p SuiteInput) (Receipt, error) {
	if !evaluations(a) {
		return Receipt{}, ErrDenied
	}
	if len(p.Members) == 0 || len(p.Members) > 100 || strings.TrimSpace(p.Name) == "" || !validText(p.Name, 96) {
		return Receipt{}, ErrInvalid
	}
	return s.write(ctx, a, w, "suite", id, p, func(tx *gorm.DB) (Receipt, error) {
		if !owned(tx, a.Tenant, p.KB) {
			return Receipt{}, ErrMissing
		}
		seen := map[string]bool{}
		cohorts := map[string]string{}
		for _, member := range p.Members {
			if member.Rev < 1 || seen[member.ID] {
				return Receipt{}, ErrInvalid
			}
			seen[member.ID] = true
			d, err := loadTest(tx, a, member.ID, member.Rev)
			if err != nil || d.Test.KBID != p.KB {
				return Receipt{}, ErrMissing
			}
			var spec Spec
			if json.Unmarshal(d.Version.Spec, &spec) != nil {
				return Receipt{}, ErrConflict
			}
			for _, group := range []string{
				"q:" + quoteHash(spec.Question),
				"case:" + d.Test.CaseID, "group:" + spec.Group,
			} {
				if strings.HasSuffix(group, ":") {
					continue
				}
				if first, ok := cohorts[group]; ok && first != spec.Cohort {
					return Receipt{}, ErrConflict
				}
				cohorts[group] = spec.Cohort
			}
		}
		var suite repo.Suite
		if id == "" {
			suite = repo.Suite{Row: repo.NewRow(a.Tenant), Name: p.Name, KBID: p.KB, CurrentRev: 1}
			if err := tx.Create(&suite).Error; err != nil {
				return Receipt{}, err
			}
		} else {
			if err := lookup(repo.ByID(tx, a.Tenant, id).Where("kb_id=?", p.KB).Take(&suite)); err != nil {
				return Receipt{}, err
			}
			if suite.Version != w.Version {
				return Receipt{}, ErrStale
			}
			suite.CurrentRev++
			if err := cas(
				tx,
				&repo.Suite{},
				suite.Row,
				map[string]any{"name": p.Name, "current_rev": suite.CurrentRev},
			); err != nil {
				return Receipt{}, err
			}
		}
		ver := repo.SuiteVersion{
			Row:     repo.NewRow(a.Tenant),
			SuiteID: suite.ID,
			Rev:     suite.CurrentRev,
			Members: data(p.Members),
			Hash:    Fingerprint(p.Members),
		}
		return Receipt{suite.ID, ver.Rev}, tx.Create(&ver).Error
	})
}

func loadSuite(db *gorm.DB, a Actor, id string, rev int) (SuiteDetail, error) {
	var d SuiteDetail
	if !evaluations(a) {
		return d, ErrDenied
	}
	if err := lookup(repo.ByID(db, a.Tenant, id).Take(&d.Suite)); err != nil {
		return d, err
	}
	if !owned(db, a.Tenant, d.Suite.KBID) {
		return SuiteDetail{}, ErrMissing
	}
	if rev == 0 {
		rev = d.Suite.CurrentRev
	}
	if err := lookup(repo.Scoped(db, a.Tenant).Where("suite_id=? AND rev=?", id, rev).Take(&d.Version)); err != nil {
		return SuiteDetail{}, err
	}
	return d, nil
}

// Suite returns the selected suite snapshot.
func (s *Service) Suite(ctx context.Context, a Actor, id string, rev int) (SuiteDetail, error) {
	return loadSuite(s.deps.Store.DB(ctx), a, id, rev)
}

// Suites lists test sets belonging to the selected knowledge base.
func (s *Service) Suites(ctx context.Context, a Actor, f Filter) (Page[repo.Suite], error) {
	db := s.deps.Store.DB(ctx)
	if !evaluations(a) || !owned(db, a.Tenant, f.KB) {
		return Page[repo.Suite]{}, ErrMissing
	}
	return page(repo.Scoped(db, a.Tenant).Where("kb_id=?", f.KB), f, func(v repo.Suite) repo.Row { return v.Row })
}
