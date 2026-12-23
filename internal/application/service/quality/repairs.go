package quality

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/types"
)

// Proposal describes a suggested fix and the tests that must pass afterward.
// Proposals are never indexed and do not confer write permission on their
// targets. An editor link does not count as evidence that a change landed.
type Proposal struct {
	Original string   `json:"original,omitempty"`
	Kind     string   `json:"kind"`
	Target   string   `json:"target_ref"`
	Before   string   `json:"base_rev,omitempty"`
	Text     string   `json:"text"`
	Evidence []Anchor `json:"evidence"`
	Tests    []Member `json:"required_tests"`
}

// Approval requests a specific reviewed repair transition.
type Approval struct {
	Relabel  *Member `json:"relabel,omitempty"`
	To       string  `json:"to"`
	Revision string  `json:"revision"`
}

// Target reports a resource revision and whether it is ready for verification.
type Target struct {
	Revision string `json:"revision"`
	Ready    bool   `json:"ready"`
}

// RepairView shows each proposed repair alongside the current target state.
type RepairView struct {
	Repair  repo.Repair `json:"repair"`
	Current Target      `json:"current"`
}

func targetAt(tx *gorm.DB, c repo.Case, kind, id string) (Target, error) {
	t := c.TenantID
	var out Target
	if id == "" || len(id) > 36 {
		return out, ErrInvalid
	}
	q := repo.ByID(tx, t, id)
	switch kind {
	case "chunk", "faq":
		var chunk types.Chunk
		if err := lookup(q.Where("knowledge_base_id=?", c.KBID).Take(&chunk)); err != nil {
			return out, err
		}
		if (chunk.ChunkType == types.ChunkTypeFAQ) != (kind == "faq") {
			return out, ErrInvalid
		}
		out.Revision = Fingerprint(
			[]any{chunk.ID, chunk.ContentRevision, chunk.Content, chunk.Metadata, chunk.IsEnabled},
		)
		out.Ready = chunk.IndexStatus == "ready" && chunk.IsEnabled
	case "document":
		var doc types.Knowledge
		if err := lookup(q.Where("knowledge_base_id=?", c.KBID).Take(&doc)); err != nil {
			return out, err
		}
		out.Revision = Fingerprint([]any{doc.FileHash, doc.UpdatedAt, doc.ProcessedAt})
		out.Ready = doc.ParseStatus == "completed" && doc.EnableStatus == "enabled"
	case "wiki":
		var page types.WikiPage
		if err := lookup(q.Where("knowledge_base_id=?", c.KBID).Take(&page)); err != nil {
			return out, err
		}
		out.Revision = Fingerprint([]any{page.Version, page.Content, page.Title})
		out.Ready = page.Status == "published"
	case "policy":
		if id != c.KBID {
			return out, ErrInvalid
		}
		var tenant types.Tenant
		if err := lookup(tx.Select("id,retrieval_config").Where("id=?", t).Take(&tenant)); err != nil {
			return out, err
		}
		out.Revision = Fingerprint(tenant.RetrievalConfig)
		out.Ready = true
	default:
		return out, ErrInvalid
	}
	return out, nil
}

// Propose pins the current target and required test revisions.
func (s *Service) Propose(ctx context.Context, a Actor, w Write, id string, p Proposal) (Receipt, error) {
	if !evaluations(a) {
		return Receipt{}, ErrDenied
	}
	if len(p.Tests) == 0 || len(p.Tests) > 50 || strings.TrimSpace(p.Text) == "" || !validText(p.Text, 8000) ||
		len(p.Evidence) > 10 {
		return Receipt{}, ErrInvalid
	}
	c, _, err := requireCase(s.deps.Store.DB(ctx), a, id)
	if err != nil {
		return Receipt{}, err
	}
	for i := range p.Evidence {
		if _, err := s.resolveAnchor(ctx, a.Tenant, c.KBID, &p.Evidence[i], true); err != nil {
			return Receipt{}, err
		}
	}
	return s.write(ctx, a, w, "propose", id, p, func(tx *gorm.DB) (Receipt, error) {
		c, _, err := requireCase(tx, a, id)
		if err != nil {
			return Receipt{}, err
		}
		if c.Version != w.Version {
			return Receipt{}, ErrStale
		}
		if c.Status != "fixing" {
			return Receipt{}, ErrConflict
		}
		linked := false
		seen := map[string]bool{}
		for _, m := range p.Tests {
			if m.Rev <= 0 || seen[m.ID] {
				return Receipt{}, ErrInvalid
			}
			seen[m.ID] = true
			d, err := loadTest(tx, a, m.ID, m.Rev)
			if err != nil || d.Test.KBID != c.KBID {
				return Receipt{}, ErrMissing
			}
			linked = linked || d.Test.CaseID == c.ID
		}
		if !linked {
			return Receipt{}, ErrInvalid
		}
		target, err := targetAt(tx, c, p.Kind, p.Target)
		if err != nil {
			return Receipt{}, err
		}
		if p.Original != "" {
			if !validText(p.Original, 8000) || p.Before == "" || p.Original == p.Text || len(p.Evidence) == 0 {
				return Receipt{}, ErrInvalid
			}
			original, err := readDraftTarget(tx, c, p.Kind, p.Target)
			if err != nil || strings.Count(original, p.Original) != 1 {
				return Receipt{}, ErrStale
			}
		}
		if p.Before != "" && p.Before != target.Revision {
			return Receipt{}, ErrStale
		}
		p.Before = target.Revision
		rep := repo.Repair{
			Row:           repo.NewRow(a.Tenant),
			CaseID:        c.ID,
			Kind:          p.Kind,
			TargetRef:     p.Target,
			BaseRev:       target.Revision,
			Draft:         data(p),
			RequiredTests: data(p.Tests),
			State:         "draft",
		}
		if err := tx.Create(&rep).Error; err != nil {
			return Receipt{}, err
		}
		if err := cas(tx, &repo.Case{}, c.Row, map[string]any{}); err != nil {
			return Receipt{}, err
		}
		c.Version++
		return Receipt{rep.ID, rep.Version}, addEvent(tx, a, c, c.Status, "proposal", rep.ID, "")
	})
}

// Drafts may incorporate any required version, including a control linked to
// another submission. A surviving source in the same case is insufficient.
func repairSourcesLive(tx *gorm.DB, a Actor, c repo.Case, rep repo.Repair) bool {
	var tests []Member
	if json.Unmarshal(rep.RequiredTests, &tests) != nil || len(tests) == 0 {
		return false
	}
	for _, m := range tests {
		d, err := loadTest(tx, a, m.ID, m.Rev)
		if err != nil || d.Test.KBID != c.KBID {
			return false
		}
	}
	return true
}

// Repairs loads the case's fixes with current resource readiness.
func (s *Service) Repairs(ctx context.Context, a Actor, id string) ([]RepairView, error) {
	db := s.deps.Store.DB(ctx)
	if !evaluations(a) {
		return nil, ErrDenied
	}
	c, _, err := requireCase(db, a, id)
	if err != nil {
		return nil, err
	}
	var list []repo.Repair
	if err := repo.Scoped(db, a.Tenant).
		Where("case_id=?", id).
		Order("created_at DESC").
		Limit(50).
		Find(&list).
		Error; err != nil {
		return nil, err
	}
	out := []RepairView{}
	for _, r := range list {
		current, err := targetAt(db, c, r.Kind, r.TargetRef)
		if err != nil || !repairSourcesLive(db, a, c, r) {
			r.Draft = nil
		}
		out = append(out, RepairView{r, current})
	}
	s.audit(ctx, a, "repair_view", id)
	return out, nil
}

func retrievalSufficient(c repo.Case, d TestDetail) bool {
	var spec Spec
	return json.Unmarshal(d.Version.Spec, &spec) == nil &&
		!allowed(c.Diagnosis, "citation", "answer") && spec.Expect.Behavior == "answer" &&
		len(spec.Expect.Facts)+len(spec.Expect.Forbidden) == 0
}

func checkVerification(tx *gorm.DB, a Actor, r repo.Run, items []repo.Item, bind bool) error {
	var repair repo.Repair
	if err := lookup(
		repo.ByID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), a.Tenant, r.RepairID).Take(&repair),
	); err != nil {
		return err
	}
	c, _, err := requireCase(tx, a, repair.CaseID)
	if err != nil || c.KBID != r.KBID || c.AssigneeID != a.User {
		return ErrMissing
	}
	if c.Status != "verifying" || repair.State != "applied" {
		return ErrConflict
	}
	target, err := targetAt(tx, c, repair.Kind, repair.TargetRef)
	if err != nil || target.Revision != repair.AppliedRev || !target.Ready {
		return ErrStale
	}
	var required []Member
	if json.Unmarshal(repair.RequiredTests, &required) != nil || len(required) == 0 {
		return ErrConflict
	}
	suite, err := loadSuite(tx, a, r.SuiteID, r.SuiteRev)
	var pinned []Member
	if err != nil || json.Unmarshal(suite.Version.Members, &pinned) != nil {
		return ErrConflict
	}
	for _, m := range required {
		if r.Mode != "quick_answer" {
			d, err := loadTest(tx, a, m.ID, m.Rev)
			if err != nil {
				return err
			}
			if !retrievalSufficient(c, d) {
				return ErrConflict
			}
		}
		if !slices.ContainsFunc(pinned, func(test Member) bool {
			return test.ID == m.ID && test.Rev == m.Rev && test.Required
		}) {
			return ErrConflict
		}
		if !slices.ContainsFunc(items, func(it repo.Item) bool { return it.TestID == m.ID && it.TestRev == m.Rev }) {
			return ErrConflict
		}
	}
	if !bind {
		return nil
	}
	return cas(tx, &repo.Repair{}, repair.Row, map[string]any{"verification_run_id": r.ID})
}

// Check the live corpus outside the mutation transaction (Lite may have a
// single database connection). Recheck the run version under the row lock.
func (s *Service) verification(ctx context.Context, a Actor, id string) (repo.Row, error) {
	if !evaluations(a) {
		return repo.Row{}, ErrDenied
	}
	db := s.deps.Store.DB(ctx)
	var rep repo.Repair
	if err := lookup(repo.ByID(db, a.Tenant, id).Take(&rep)); err != nil {
		return repo.Row{}, err
	}
	c, _, err := requireCase(db, a, rep.CaseID)
	if err != nil || c.AssigneeID != a.User {
		return repo.Row{}, ErrMissing
	}
	if rep.VerificationRunID == "" {
		return repo.Row{}, ErrConflict
	}
	r, err := runFor(db, a, rep.VerificationRunID, false)
	if err != nil || r.KBID != c.KBID || r.RepairID != rep.ID || r.Verdict != "passed" || r.Purpose != "verify" {
		return repo.Row{}, ErrConflict
	}
	if live, err := s.current(isolated(ctx), a, r); err != nil || !live {
		return repo.Row{}, ErrStale
	}
	return r.Row, nil
}

func verified(tx *gorm.DB, a Actor, c repo.Case, rep repo.Repair, checked repo.Row) error {
	target, err := targetAt(tx, c, rep.Kind, rep.TargetRef)
	if err != nil || target.Revision != rep.AppliedRev || !target.Ready {
		return ErrStale
	}
	r, err := runFor(tx, a, rep.VerificationRunID, true)
	if err != nil || r.ID != checked.ID || r.Version != checked.Version || r.Status != "succeeded" ||
		r.RepairID != rep.ID || r.KBID != c.KBID || r.Purpose != "verify" || r.Verdict != "passed" {
		return ErrConflict
	}
	// Recompute the entire suite with current source authorization. The
	// serialized pass result alone cannot authorize closing a case.
	out, status, verdict, err := report(tx, a, r)
	if err != nil || status != "succeeded" || verdict != "passed" {
		return ErrConflict
	}
	var required []Member
	if json.Unmarshal(rep.RequiredTests, &required) != nil {
		return ErrConflict
	}
	for _, m := range required {
		count := 0
		d, err := loadTest(tx, a, m.ID, m.Rev)
		if err != nil {
			return ErrMissing
		}
		if r.Mode != "quick_answer" && !retrievalSufficient(c, d) {
			return ErrConflict
		}
		for _, p := range out.Pairs {
			if p.Test == m.ID && p.Rev == m.Rev && p.A == "pass" {
				count++
			}
		}
		if count != r.RepeatCount {
			return ErrConflict
		}
	}
	return nil
}

// A repair to a cited chunk changes its revision. An explicit reapproval
// may move that same test to newer evidence, without relaxing the question,
// scope, assertions, cohort or expected behavior. Keep the original proposal.
func relabel(tx *gorm.DB, a Actor, rep repo.Repair, next Member) ([]Member, error) {
	var required []Member
	if json.Unmarshal(rep.RequiredTests, &required) != nil {
		return nil, ErrConflict
	}
	idx := slices.IndexFunc(required, func(m Member) bool { return m.ID == next.ID })
	if idx < 0 || next.Rev <= required[idx].Rev || !next.Required {
		return nil, ErrInvalid
	}
	before, err := loadTest(tx, a, next.ID, required[idx].Rev)
	if err != nil {
		return nil, err
	}
	after, err := loadTest(tx, a, next.ID, next.Rev)
	if err != nil {
		return nil, err
	}
	if after.Test.CurrentRev != next.Rev || before.Version.SourceID != after.Version.SourceID {
		return nil, ErrStale
	}
	var old, newSpec Spec
	if json.Unmarshal(before.Version.Spec, &old) != nil || json.Unmarshal(after.Version.Spec, &newSpec) != nil {
		return nil, ErrConflict
	}
	if Fingerprint(old.Expect.Evidence) == Fingerprint(newSpec.Expect.Evidence) {
		return nil, ErrInvalid
	}
	old.Expect.Evidence = newSpec.Expect.Evidence
	if Fingerprint(old) != Fingerprint(newSpec) {
		return nil, ErrConflict
	}
	required[idx] = next
	return required, nil
}

// TransitionRepair rechecks the target and verification before advancing the repair.
func (s *Service) TransitionRepair(ctx context.Context, a Actor, w Write, id string, p Approval) (Receipt, error) {
	if !evaluations(a) {
		return Receipt{}, ErrDenied
	}
	if (p.To == "relabel") != (p.Relabel != nil) {
		return Receipt{}, ErrInvalid
	}
	var checked repo.Row
	if p.To == "verified" {
		var err error
		checked, err = s.verification(ctx, a, id)
		if err != nil {
			return Receipt{}, err
		}
	}
	return s.write(ctx, a, w, "repair_transition", id, p, func(tx *gorm.DB) (Receipt, error) {
		var rep repo.Repair
		if err := lookup(
			repo.ByID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), a.Tenant, id).Take(&rep),
		); err != nil {
			return Receipt{}, err
		}
		if rep.Version != w.Version {
			return Receipt{}, ErrStale
		}
		c, _, err := requireCase(tx, a, rep.CaseID)
		if err != nil {
			return Receipt{}, err
		}
		if c.AssigneeID != a.User {
			return Receipt{}, ErrDenied
		}
		if !allowed(p.To, "reverted", "stale", "rejected", "failed") && !repairSourcesLive(tx, a, c, rep) {
			return Receipt{}, ErrMissing
		}
		next := map[string][]string{
			"draft": {
				"reviewed",
				"rejected",
				"stale",
			},
			"reviewed": {"applied", "rejected", "stale"},
			"applying": {"applied", "failed", "stale"},
			"applied":  {"verified", "failed", "reverted", "stale", "relabel"},
			"verified": {"reverted", "stale", "reverify"},
			"failed":   {"reverted"},
		}
		if !allowed(p.To, next[rep.State]...) {
			return Receipt{}, ErrConflict
		}
		changes := map[string]any{"state": p.To}
		if !allowed(p.To, "stale", "rejected", "failed") {
			target, err := targetAt(tx, c, rep.Kind, rep.TargetRef)
			if err != nil {
				return Receipt{}, err
			}
			if target.Revision != p.Revision {
				return Receipt{}, ErrStale
			}
			switch p.To {
			case "reviewed":
				if target.Revision != rep.BaseRev {
					return Receipt{}, ErrStale
				}
				changes["reviewer_id"] = a.User
			case "applied":
				if rep.ReviewerID == "" || !target.Ready || target.Revision == rep.BaseRev {
					return Receipt{}, ErrConflict
				}
				changes["applied_rev"] = target.Revision
			case "reverify":
				if !allowed(c.Status, "verifying", "resolved") || target.Revision != rep.AppliedRev || !target.Ready {
					return Receipt{}, ErrStale
				}
				changes["state"] = "applied"
				changes["verification_run_id"] = ""
			case "relabel":
				if c.Status != "verifying" || !target.Ready || target.Revision != rep.AppliedRev {
					return Receipt{}, ErrStale
				}
				required, err := relabel(tx, a, rep, *p.Relabel)
				if err != nil {
					return Receipt{}, err
				}
				changes["state"] = "applied"
				changes["required_tests"] = data(required)
				changes["verification_run_id"] = ""
				changes["reviewer_id"] = a.User
			case "verified":
				if c.Status != "verifying" {
					return Receipt{}, ErrConflict
				}
				if err := verified(tx, a, c, rep, checked); err != nil {
					return Receipt{}, err
				}
			case "reverted":
				if rep.AppliedRev == target.Revision || !target.Ready {
					return Receipt{}, ErrConflict
				}
			}
		}
		if err := cas(tx, &repo.Repair{}, rep.Row, changes); err != nil {
			return Receipt{}, err
		}
		if err := cas(tx, &repo.Case{}, c.Row, map[string]any{}); err != nil {
			return Receipt{}, err
		}
		c.Version++
		if err := addEvent(tx, a, c, c.Status, "repair_"+p.To, rep.ID, ""); err != nil {
			return Receipt{}, err
		}
		if rep.State == "verified" && c.Status == "resolved" {
			// Marking the actual closing repair stale or reverted invalidates its assurance.
			reason := "repair_invalidated"
			if p.To == "reverify" {
				reason = "verification_requested"
			}
			if err := reopenVerifiedCase(tx, rep, reason); err != nil {
				return Receipt{}, err
			}
		}
		return Receipt{rep.ID, rep.Version + 1}, nil
	})
}
