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

type Group struct {
	Any []Anchor `json:"any_of"`
}
type EvidenceSet struct {
	All []Group `json:"all_of"`
}
type Expectation struct {
	Behavior  string      `json:"behavior"`
	Facts     []string    `json:"required_facts,omitempty"`
	Forbidden []string    `json:"forbidden_claims,omitempty"`
	Evidence  EvidenceSet `json:"evidence"`
}
type Assertion struct {
	Stage string `json:"stage"`
	K     int    `json:"k"`
	Match string `json:"match"`
}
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
type TestInput struct {
	Spec
	Case        string `json:"case_id,omitempty"`
	Source      string `json:"source_id,omitempty"`
	Independent bool   `json:"independently_rewritten,omitempty"`
}
type Member struct {
	ID       string `json:"test_id"`
	Rev      int    `json:"rev"`
	Required bool   `json:"required"`
}
type SuiteInput struct {
	KB      string   `json:"kb_id"`
	Name    string   `json:"name"`
	Members []Member `json:"members"`
}
type Revision struct {
	Rev int `form:"rev"`
}
type TestDetail struct {
	Test    repo.Test        `json:"test"`
	Version repo.TestVersion `json:"snapshot"`
}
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
	if v.Question == "" || !validText(v.Question, 2048) || !allowed(v.Expect.Behavior, "answer", "clarify", "abstain") ||
		!allowed(v.Severity, "normal", "high", "critical", "low") || !allowed(v.Cohort, "holdout", "tuning", "control", "incident") ||
		!validText(v.Group, 96) || !allowed(v.QueryInput, "", "original", "effective") {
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
	if assert.K < 1 || assert.K > 200 || !allowed(assert.Stage, "final", "rerank_select", "tool_output", "context_prepared") ||
		!allowed(assert.Match, "none", "all_groups", "any_group", "empty", "exclude") ||
		len(groups) == 0 && !allowed(assert.Match, "none", "empty") || len(groups) > 0 && assert.Match == "empty" {
		return ErrInvalid
	}
	total := 0
	for _, g := range groups {
		total += len(g.Any)
		if len(g.Any) == 0 || total > 30 {
			return ErrInvalid
		}
		for i, e := range g.Any {
			if err := s.validateAnchor(ctx, a.Tenant, v.Scope.KBs[0], e); err != nil {
				return err
			}
			if e.Chunk == "" {
				if e.Revision != nil || e.Locator != nil || e.QuoteHash != "" {
					return ErrInvalid
				}
				continue
			}
			chunk, err := s.deps.Chunks.GetChunkByID(ctx, e.Chunk)
			if err != nil || chunk == nil || chunk.TenantID != a.Tenant || chunk.KnowledgeID != e.Document || chunk.KnowledgeBaseID != v.Scope.KBs[0] || !chunk.IsEnabled {
				return ErrMissing
			}
			if e.Revision != nil && *e.Revision != chunk.ContentRevision {
				return ErrStale
			}
			anchor := &g.Any[i]
			rev := chunk.ContentRevision
			anchor.Revision = &rev
			hash := quoteHash(chunk.Content)
			if e.QuoteHash != "" && e.QuoteHash != hash {
				return ErrStale
			}
			anchor.QuoteHash = hash
			anchor.Locator = &Locator{Start: chunk.StartAt, End: chunk.EndAt}
		}
	}
	return nil
}
func quoteHash(text string) string { return Fingerprint(strings.Join(strings.Fields(text), " ")) }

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
		test := repo.Test{Row: repo.NewRow(a.Tenant), KBID: kb, CaseID: p.Case, State: "approved", CurrentRev: 1}
		if id != "" {
			if err := lookup(repo.ByID(tx, a.Tenant, id).Where("kb_id=?", kb).Take(&test)); err != nil {
				return Receipt{}, err
			}
			if test.Version != w.Version {
				return Receipt{}, ErrStale
			}
			if test.CaseID != p.Case || test.State == "revoked" {
				return Receipt{}, ErrConflict
			}
		}
		source := p.Source
		if p.Case != "" {
			c, sources, err := requireCase(tx, a, p.Case)
			if err != nil || c.KBID != kb {
				return Receipt{}, ErrMissing
			}
			i := slices.IndexFunc(sources, func(src repo.Source) bool { return src.ID == source })
			if i < 0 {
				return Receipt{}, ErrMissing
			}
			// Serialize test derivation and withdrawal. Withdrawal also scrubs
			// versions created after the case was first read.
			var src repo.Source
			if err := repo.ByID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), a.Tenant, source).Where("revoked_at IS NULL").Take(&src).Error; err != nil {
				return Receipt{}, ErrMissing
			}
			if p.Independent {
				var sh Share
				if json.Unmarshal(src.Submission, &sh) != nil || quoteHash(sh.Question) == quoteHash(p.Question) {
					return Receipt{}, ErrInvalid
				}
				source = ""
			}
		} else if p.Source != "" || p.Independent {
			return Receipt{}, ErrInvalid
		}
		if id == "" {
			if err := tx.Create(&test).Error; err != nil {
				return Receipt{}, err
			}
		} else {
			test.CurrentRev++
			if err := cas(tx, &repo.Test{}, test.Row, map[string]any{"current_rev": test.CurrentRev}); err != nil {
				return Receipt{}, err
			}
		}
		v := repo.TestVersion{Row: repo.NewRow(a.Tenant), TestID: test.ID, Rev: test.CurrentRev, SourceID: source, Hash: Fingerprint(p.Spec), Spec: data(p.Spec), ApprovedBy: a.User}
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
	if err := lookup(repo.Scoped(db, a.Tenant).Where("test_id=? AND rev=? AND revoked_at IS NULL", id, rev).Take(&d.Version)); err != nil {
		return TestDetail{}, err
	}
	if src := d.Version.SourceID; src != "" {
		_, sources, err := requireCase(db, a, d.Test.CaseID)
		if err != nil || !slices.ContainsFunc(sources, func(v repo.Source) bool { return v.ID == src }) {
			return TestDetail{}, ErrMissing
		}
	}
	return d, nil
}
func (s *Service) Test(ctx context.Context, a Actor, id string, rev int) (TestDetail, error) {
	d, err := loadTest(s.deps.Store.DB(ctx), a, id, rev)
	if err == nil {
		s.audit(ctx, a, "test_view", id)
	}
	return d, err
}
func (s *Service) Tests(ctx context.Context, a Actor, f Filter) (Page[repo.Test], error) {
	db := s.deps.Store.DB(ctx)
	if !evaluations(a) || !owned(db, a.Tenant, f.KB) {
		return Page[repo.Test]{}, ErrMissing
	}
	return page(repo.Scoped(db, a.Tenant).Where("kb_id=?", f.KB), f, func(t repo.Test) repo.Row { return t.Row })
}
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
			for _, group := range []string{"q:" + quoteHash(spec.Question), "case:" + d.Test.CaseID, "group:" + spec.Group} {
				if strings.HasSuffix(group, ":") {
					continue
				}
				if first, ok := cohorts[group]; ok && first != spec.Cohort {
					return Receipt{}, ErrConflict
				}
				cohorts[group] = spec.Cohort
			}
		}
		suite := repo.Suite{Row: repo.NewRow(a.Tenant), Name: p.Name, KBID: p.KB, CurrentRev: 1}
		if id == "" {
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
			if err := cas(tx, &repo.Suite{}, suite.Row, map[string]any{"name": p.Name, "current_rev": suite.CurrentRev}); err != nil {
				return Receipt{}, err
			}
		}
		ver := repo.SuiteVersion{Row: repo.NewRow(a.Tenant), SuiteID: suite.ID, Rev: suite.CurrentRev, Members: data(p.Members), Hash: Fingerprint(p.Members)}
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
func (s *Service) Suite(ctx context.Context, a Actor, id string, rev int) (SuiteDetail, error) {
	return loadSuite(s.deps.Store.DB(ctx), a, id, rev)
}
func (s *Service) Suites(ctx context.Context, a Actor, f Filter) (Page[repo.Suite], error) {
	db := s.deps.Store.DB(ctx)
	if !evaluations(a) || !owned(db, a.Tenant, f.KB) {
		return Page[repo.Suite]{}, ErrMissing
	}
	return page(repo.Scoped(db, a.Tenant).Where("kb_id=?", f.KB), f, func(v repo.Suite) repo.Row { return v.Row })
}
