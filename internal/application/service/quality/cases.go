package quality

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Filter restricts a cursor page to an authorized subset of records.
type Filter struct {
	Case      string `form:"case_id"`
	Test      string `form:"test_id"`
	Repeat    int    `form:"repeat_no"`
	KB        string `form:"kb_id"`
	State     string `form:"status"`
	Severity  string `form:"severity"`
	Symptom   string `form:"symptom"`
	Diagnosis string `form:"diagnosis"`
	Assignee  string `form:"assignee_id"`
	Source    string `form:"source"`
	Cursor    string `form:"cursor"`
	Limit     int    `form:"limit"`
}
type cursor struct {
	At time.Time
	ID string
}

// Page carries an ordered batch and a continuation cursor.
type Page[T any] struct {
	Rows []T    `json:"rows"`
	Next string `json:"next,omitempty"`
}

func page[T any](db *gorm.DB, f Filter, key func(T) repo.Row) (Page[T], error) {
	var out Page[T]
	if f.Limit == 0 {
		f.Limit = 20
	}
	if f.Limit < 1 || f.Limit > 100 || len(f.Cursor) > 256 {
		return out, ErrInvalid
	}
	if f.Cursor != "" {
		var c cursor
		raw, err := base64.RawURLEncoding.DecodeString(f.Cursor)
		if err != nil || json.Unmarshal(raw, &c) != nil || c.ID == "" || len(c.ID) > 36 || c.At.IsZero() {
			return out, ErrInvalid
		}
		db = db.Where("updated_at < ? OR (updated_at=? AND id < ?)", c.At, c.At, c.ID)
	}
	if err := db.Order("updated_at DESC,id DESC").Limit(f.Limit + 1).Find(&out.Rows).Error; err != nil {
		return out, err
	}
	if len(out.Rows) > f.Limit {
		out.Rows = out.Rows[:f.Limit]
		k := key(out.Rows[f.Limit-1])
		out.Next = base64.RawURLEncoding.EncodeToString(data(cursor{k.UpdatedAt, k.ID}))
	}
	return out, nil
}

func admin(a Actor) bool {
	return a.Channel == "" && a.Role.HasPermission(types.TenantRoleAdmin) && FeaturesFor(a.Tenant).Studio
}

// Cases lists cases for a single owned knowledge base.
func (s *Service) Cases(ctx context.Context, a Actor, f Filter) (Page[repo.Case], error) {
	db := s.deps.Store.DB(ctx)
	if !admin(a) || !owned(db, a.Tenant, f.KB) {
		return Page[repo.Case]{}, ErrMissing
	}
	visible := liveSources(db, a.Tenant).Select("1").Where("q.case_id=quality_cases.id")
	if f.Source != "" {
		visible = visible.Where("q.projection_state=?", f.Source)
	}
	q := repo.Scoped(db, a.Tenant).Where("kb_id=? AND EXISTS (?)", f.KB, visible)
	for column, v := range map[string]string{
		"severity": f.Severity, "diagnosis": f.Diagnosis,
		"status": f.State, "symptom": f.Symptom, "assignee_id": f.Assignee,
	} {
		if v != "" {
			q = q.Where(column+" = ?", v)
		}
	}
	out, err := page(q, f, func(c repo.Case) repo.Row { return c.Row })
	if err != nil || len(out.Rows) == 0 {
		return out, err
	}
	ids := make([]string, len(out.Rows))
	for i, row := range out.Rows {
		ids[i] = row.ID
	}
	var owners []struct {
		CaseID     string
		OwnerID    string
		Original   string
		Submission []byte
	}
	if err := liveSources(db, a.Tenant).
		Select("q.case_id,s.user_id AS owner_id,f.actor_key AS original,q.submission").
		Joins("JOIN sessions AS s ON s.id=f.session_id AND s.tenant_id=f.tenant_id").
		Where("q.case_id IN ?", ids).
		Order("q.created_at DESC,q.id DESC").
		Scan(&owners).Error; err != nil {
		return Page[repo.Case]{}, err
	}
	visibleIDs := map[string]bool{}
	previews := map[string]string{}
	for _, owner := range owners {
		if (Actor{Tenant: a.Tenant, User: owner.OwnerID}).key() == owner.Original {
			visibleIDs[owner.CaseID] = true
			if _, ok := previews[owner.CaseID]; !ok {
				if text := questionPreview(owner.Submission); text != "" {
					previews[owner.CaseID] = text
				}
			}
		}
	}
	out.Rows = slices.DeleteFunc(out.Rows, func(c repo.Case) bool { return !visibleIDs[c.ID] })
	for i := range out.Rows {
		if text := previews[out.Rows[i].ID]; text != "" {
			out.Rows[i].Question = text
			s.audit(ctx, a, "case_view", out.Rows[i].ID)
		}
	}
	return out, nil
}

// Submission contains only the fields released by the person sharing a vote.
type Submission struct {
	ID         string     `json:"id"`
	State      string     `json:"projection_state"`
	Expires    time.Time  `json:"expires_at"`
	Content    types.JSON `json:"submission,omitempty"`
	Projection types.JSON `json:"projection,omitempty"`
}

// Detail reports whether per-candidate decisions are requested for this call.
type Detail struct {
	Case     repo.Case    `json:"case"`
	Sources  []Submission `json:"sources"`
	Timeline []repo.Event `json:"timeline"`
}

func requireCase(tx *gorm.DB, a Actor, id string) (repo.Case, []repo.Source, error) {
	var c repo.Case
	if !admin(a) {
		return c, nil, ErrDenied
	}
	if err := lookup(repo.ByID(tx, a.Tenant, id).Take(&c)); err != nil {
		return c, nil, err
	}
	if !owned(tx, a.Tenant, c.KBID) {
		return c, nil, ErrMissing
	}
	sources, err := getSources(tx, a.Tenant, id)
	if err != nil {
		return c, nil, err
	}
	if len(sources) == 0 {
		return c, nil, ErrMissing
	}
	return c, sources, nil
}

// Case reads a case after checking current visibility of its sources.
func (s *Service) Case(ctx context.Context, a Actor, id string, evidence bool) (Detail, error) {
	db := s.deps.Store.DB(ctx)
	c, sources, err := requireCase(db, a, id)
	if err != nil {
		return Detail{}, err
	}
	out := Detail{Case: c}
	if err := repo.Scoped(db, a.Tenant).
		Where("case_id=?", id).
		Order("seq DESC").
		Limit(100).
		Find(&out.Timeline).
		Error; err != nil {
		return Detail{}, err
	}
	for _, src := range sources {
		sub := Submission{ID: src.ID, State: src.ProjectionState, Expires: src.ExpiresAt}
		if !evidence {
			sub.Content = src.Submission
		} else if len(src.SharedProjection) > 0 {
			var snaps []trace.Snapshot
			if json.Unmarshal(src.SharedProjection, &snaps) != nil || !visibleProjection(db, a.Tenant, c.KBID, snaps) {
				sub.State = "redacted"
			} else {
				sub.Projection = src.SharedProjection
			}
		}
		out.Sources = append(out.Sources, sub)
	}
	s.audit(ctx, a, "case_view", id)
	return out, nil
}

// Triage describes the classification, ownership and evidence for a case.
type Triage struct {
	Assignee  *string   `json:"assignee_id,omitempty"`
	Diagnosis *string   `json:"diagnosis,omitempty"`
	Severity  *string   `json:"severity,omitempty"`
	Expected  *[]Anchor `json:"expected,omitempty"`
}

// Transition requests a case state change against a known revision.
type Transition struct {
	To     string `json:"to"`
	Reason string `json:"reason,omitempty"`
	Ref    string `json:"ref_id,omitempty"`
}

// Triage updates the classification and validates evidence against live records.
func (s *Service) Triage(ctx context.Context, a Actor, w Write, id string, p Triage) (Receipt, error) {
	if (p == Triage{}) || p.Severity != nil && !allowed(*p.Severity, "low", "normal", "high", "critical") ||
		p.Diagnosis != nil &&
			!allowed(
				*p.Diagnosis,
				"insufficient",
				"scope",
				"chunk",
				"recall",
				"fusion",
				"rerank",
				"budget",
				"citation",
				"answer",
				"content",
				"service",
				"permission",
				"unknown",
			) {
		return Receipt{}, ErrInvalid
	}
	if p.Assignee != nil && *p.Assignee != "" {
		m, err := s.deps.Members.GetMembership(ctx, *p.Assignee, a.Tenant)
		if err != nil || m == nil || m.Status != types.TenantMemberStatusActive ||
			!m.Role.HasPermission(types.TenantRoleAdmin) {
			return Receipt{}, ErrMissing
		}
	}
	if p.Expected != nil {
		c, _, err := requireCase(s.deps.Store.DB(ctx), a, id)
		if err != nil {
			return Receipt{}, err
		}
		if len(*p.Expected) > 20 {
			return Receipt{}, ErrInvalid
		}
		for i := range *p.Expected {
			if _, err := s.resolveAnchor(ctx, a.Tenant, c.KBID, &(*p.Expected)[i], true); err != nil {
				return Receipt{}, err
			}
		}
	}
	return s.write(ctx, a, w, "triage", id, p, func(tx *gorm.DB) (Receipt, error) {
		c, _, err := requireCase(tx, a, id)
		if err != nil {
			return Receipt{}, err
		}
		if c.Version != w.Version {
			return Receipt{}, ErrStale
		}
		if !allowed(c.Status, "open", "triaged", "fixing") {
			return Receipt{}, ErrConflict
		}
		assign(&c.AssigneeID, p.Assignee)
		assign(&c.Severity, p.Severity)
		assign(&c.Diagnosis, p.Diagnosis)
		if p.Expected != nil {
			c.Expected = data(*p.Expected)
		}
		if err := cas(
			tx,
			&repo.Case{},
			c.Row,
			map[string]any{
				"assignee_id": c.AssigneeID,
				"severity":    c.Severity,
				"diagnosis":   c.Diagnosis,
				"expected":    c.Expected,
			},
		); err != nil {
			return Receipt{}, err
		}
		c.Version++
		return Receipt{id, c.Version}, addEvent(tx, a, c, c.Status, "triage", "", "")
	})
}

// TransitionCase applies a permitted transition and records it in the timeline.
func (s *Service) TransitionCase(ctx context.Context, a Actor, w Write, id string, p Transition) (Receipt, error) {
	var checked repo.Row
	if p.To == "resolved" {
		var err error
		checked, err = s.verification(ctx, a, p.Ref)
		if err != nil {
			return Receipt{}, err
		}
	}
	return s.write(ctx, a, w, "case_transition", id, p, func(tx *gorm.DB) (Receipt, error) {
		c, sources, err := requireCase(tx, a, id)
		if err != nil {
			return Receipt{}, err
		}
		if c.Version != w.Version {
			return Receipt{}, ErrStale
		}
		if len(p.Ref) > 36 ||
			!allowed(
				p.Reason,
				"",
				"duplicate",
				"not_knowledge",
				"invalid",
				"regression",
				"failed",
				"verified",
				"reopen",
			) {
			return Receipt{}, ErrInvalid
		}
		next := map[string][]string{
			"open": {
				"triaged",
				"dismissed",
			},
			"triaged":   {"fixing", "dismissed"},
			"fixing":    {"verifying", "dismissed"},
			"verifying": {"fixing", "resolved"},
			"resolved":  {"open"},
			"dismissed": {"open"},
		}
		if !allowed(p.To, next[c.Status]...) {
			return Receipt{}, ErrConflict
		}
		switch p.To {
		case "triaged", "fixing":
			if c.Diagnosis == "" || p.To == "fixing" && c.AssigneeID == "" {
				return Receipt{}, ErrConflict
			}
		case "dismissed":
			if !allowed(p.Reason, "not_knowledge", "invalid", "duplicate") {
				return Receipt{}, ErrInvalid
			}
			if p.Reason == "duplicate" {
				target, _, err := requireCase(tx, a, p.Ref)
				if err != nil || target.ID == id || target.KBID != c.KBID || target.Status == "dismissed" {
					return Receipt{}, ErrConflict
				}
			}
			c.OpenKey = nil
		case "verifying", "resolved":
			if c.AssigneeID != a.User || p.Ref == "" {
				return Receipt{}, ErrDenied
			}
			var rep repo.Repair
			state := "applied"
			if p.To == "resolved" {
				state = "verified"
				c.OpenKey = nil
			}
			if err := lookup(
				repo.ByID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), a.Tenant, p.Ref).
					Where("case_id=? AND state=?", id, state).Take(&rep),
			); err != nil {
				return Receipt{}, ErrConflict
			}
			if p.To == "resolved" {
				if err := verified(tx, a, c, rep, checked); err != nil {
					return Receipt{}, err
				}
			}
		case "open":
			if !allowed(p.Reason, "regression", "reopen") {
				return Receipt{}, ErrInvalid
			}
			var sh Share
			if json.Unmarshal(sources[0].Submission, &sh) != nil {
				return Receipt{}, ErrConflict
			}
			if sh.Include {
				key := Fingerprint(
					[]string{c.KBID, sh.ScopeHash, strings.Join(strings.Fields(sh.Question), " "), c.Symptom},
				)
				var n int64
				if err := repo.Scoped(tx.Model(&repo.Case{}), a.Tenant).
					Where("kb_id=? AND open_key=?", c.KBID, key).
					Count(&n).
					Error; err != nil ||
					n != 0 {
					return Receipt{}, ErrConflict
				}
				c.OpenKey = &key
			}
		}
		from := c.Status
		c.Status = p.To
		if err := cas(tx, &repo.Case{}, c.Row, map[string]any{"status": c.Status, "open_key": c.OpenKey}); err != nil {
			return Receipt{}, err
		}
		c.Version++
		if err := addEvent(tx, a, c, from, "transition", p.Ref, p.Reason); err != nil {
			return Receipt{}, err
		}
		if p.To == "resolved" {
			// Preserve the closing report version even when an invalidation later unbinds the repair.
			if err := cas(tx, &repo.Case{}, c.Row, map[string]any{}); err != nil {
				return Receipt{}, err
			}
			c.Version++
			version := "v" + strconv.Itoa(checked.Version)
			if err := addEvent(tx, a, c, c.Status, "verification_bound", checked.ID, version); err != nil {
				return Receipt{}, err
			}
		}
		return Receipt{c.ID, c.Version}, nil
	})
}
