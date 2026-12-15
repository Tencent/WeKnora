package quality

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
)

// A deleted user, message, session or revoked sharing decision takes effect
// immediately. Never depend on the expiry sweep when deciding visibility.
func liveSources(tx *gorm.DB, t uint64) *gorm.DB {
	return tx.Table("quality_case_sources AS q").
		Joins("JOIN answer_feedback AS f ON f.tenant_id=q.tenant_id AND f.id=q.feedback_id "+
			"AND f.version=q.feedback_version").
		Where("q.tenant_id=? AND q.revoked_at IS NULL AND q.expires_at>? AND "+
			"f.share_state='shared' AND f.channel_id='web'", t, time.Now().UTC()).
		Where("EXISTS (?)", webAnswers(tx, t).Select("1").Where("s.id=f.session_id AND m.id=f.message_id"))
}

// Authorization is independent of the display page. A busy case may have
// hundreds of later submissions while this exact version is still authorized.
func authorizedSource(tx *gorm.DB, a Actor, kb, caseID, source string) bool {
	if caseID == "" || source == "" || !admin(a) {
		return false
	}
	var row struct{ OwnerID, Original string }
	found := liveSources(tx, a.Tenant).
		Joins("JOIN sessions s ON s.id=f.session_id AND s.tenant_id=f.tenant_id").
		Joins("JOIN quality_cases c ON c.id=q.case_id AND c.tenant_id=q.tenant_id").
		Select("s.user_id AS owner_id, f.actor_key AS original").
		Where("q.id=? AND q.case_id=? AND c.kb_id=?", source, caseID, kb).Scan(&row)
	return found.Error == nil && found.RowsAffected == 1 &&
		(Actor{Tenant: a.Tenant, User: row.OwnerID}).key() == row.Original
}

func getSources(tx *gorm.DB, t uint64, id string) ([]repo.Source, error) {
	var rows []struct {
		repo.Source
		OwnerID  string
		Original string
	}
	if err := liveSources(tx, t).Select("q.*, s.user_id AS owner_id, f.actor_key AS original").
		Joins("JOIN sessions AS s ON s.id=f.session_id AND s.tenant_id=f.tenant_id").Where("q.case_id=?", id).
		Order("q.created_at DESC").Limit(100).Scan(&rows).Error; err != nil {
		return nil, err
	}
	var out []repo.Source
	for _, r := range rows {
		if (Actor{Tenant: t, User: r.OwnerID}).key() == r.Original {
			out = append(out, r.Source)
		}
	}
	return out, nil
}

func eraseTraces(tx *gorm.DB, f repo.Feedback) error {
	sel := func() *gorm.DB {
		return repo.Scoped(tx.Model(&repo.Trace{}), f.TenantID).
			Where("actor_key=? AND session_id=? AND message_id=?", f.ActorKey, f.SessionID, f.MessageID)
	}
	if err := repo.Scoped(tx, f.TenantID).
		Where("trace_id IN (?)", sel().Select("id")).
		Delete(&repo.TraceDetail{}).
		Error; err != nil {
		return err
	}
	return sel().Delete(&repo.Trace{}).Error
}

func revokeFeedback(tx *gorm.DB, f repo.Feedback) error {
	var sources []repo.Source
	if err := repo.Scoped(tx, f.TenantID).
		Where("feedback_id=? AND feedback_version=? AND revoked_at IS NULL", f.ID, f.Version).
		Find(&sources).
		Error; err != nil {
		return err
	}
	for _, src := range sources {
		if err := revokeSource(tx, src); err != nil {
			return err
		}
	}
	return nil
}

func revokeSource(tx *gorm.DB, s repo.Source) error {
	t := s.TenantID
	now := time.Now().UTC()
	if err := cas(
		tx,
		&s,
		s.Row,
		map[string]any{
			"revoked_at":        now,
			"submission":        nil,
			"shared_projection": nil,
			"trace_ids":         nil,
			"projection_state":  "revoked",
		},
	); err != nil {
		return err
	}
	var versions []repo.TestVersion
	if err := repo.Scoped(tx, t).Where("source_id=? AND revoked_at IS NULL", s.ID).Find(&versions).Error; err != nil {
		return err
	}
	for _, v := range versions {
		if err := cas(tx, &v, v.Row, map[string]any{"spec": nil, "hash": "", "revoked_at": now}); err != nil {
			return err
		}
		if err := repo.ByID(tx.Model(&repo.Test{}), t, v.TestID).
			Where("current_rev=?", v.Rev).
			Updates(map[string]any{"state": "revoked", "version": gorm.Expr("version + 1")}).
			Error; err != nil {
			return err
		}
		items := func() *gorm.DB {
			return repo.Scoped(tx.Model(&repo.Item{}), t).Where("test_id=? AND test_rev=?", v.TestID, v.Rev)
		}
		if err := invalidateLinkedVerifications(tx, t, s.CaseID, items().Select("run_id")); err != nil {
			return err
		}
		if err := repo.Scoped(tx.Model(&repo.Run{}), t).
			Where("id IN (?)", items().Select("run_id")).
			Updates(map[string]any{
				"status":  "revoked",
				"verdict": "revoked", "report": nil, "version": gorm.Expr("version + 1"),
			}).
			Error; err != nil {
			return err
		}
		if err := repo.Scoped(tx, t).
			Where("run_id IN (?)", items().Select("run_id")).
			Delete(&repo.Slot{}).
			Error; err != nil {
			return err
		}
		if err := repo.Scoped(tx, t).
			Where("item_id IN (?)", items().Select("id")).
			Delete(&repo.Review{}).
			Error; err != nil {
			return err
		}
		if err := items().Updates(map[string]any{
			"result": nil, "status": "revoked",
			"lease_token": "", "lease_until": nil,
		}).
			Error; err != nil {
			return err
		}
	}
	if err := repo.Scoped(tx.Model(&repo.Repair{}), t).
		Where("case_id=?", s.CaseID).
		Updates(map[string]any{
			"draft": nil, "state": "revoked", "verification_run_id": "", "version": gorm.Expr("version + 1"),
		}).
		Error; err != nil {
		return err
	}
	var c repo.Case
	if err := repo.ByID(tx, t, s.CaseID).Take(&c).Error; err != nil {
		return err
	}
	var n int64
	if err := liveSources(tx, t).Where("q.case_id=?", c.ID).Count(&n).Error; err != nil {
		return err
	}
	from := c.Status
	changes := map[string]any{}
	// The case's own drafts were erased above. With surviving submissions
	// it can be repaired again, but no erased repair can keep it resolved.
	if n > 0 && allowed(c.Status, "resolved", "verifying") {
		c.Status = "fixing"
		changes["status"] = c.Status
		if from == "resolved" {
			changes["open_key"] = availableOpenKey(tx, c)
		}
	}
	if n == 0 {
		c.Status = "revoked"
		changes = map[string]any{
			"open_key":    nil,
			"expected":    nil,
			"status":      c.Status,
			"diagnosis":   "",
			"assignee_id": "",
		}
	}
	if err := cas(tx, &repo.Case{}, c.Row, changes); err != nil {
		return err
	}
	c.Version++
	return addEvent(tx, Actor{Tenant: t}, c, from, "revoked", s.ID, "")
}

// A revoked question can also have been required by another case's suite.
// Keep the independent edit but withdraw the verification it depended on.
func invalidateLinkedVerifications(tx *gorm.DB, t uint64, sourceCase string, runs *gorm.DB) error {
	var linked []repo.Repair
	if err := repo.Scoped(tx.Clauses(clause.Locking{Strength: "UPDATE"}), t).
		Where("case_id<>? AND verification_run_id IN (?)", sourceCase, runs).
		Where("state IN ?", []string{"verified", "applied"}).
		Find(&linked).Error; err != nil {
		return err
	}
	for _, rep := range linked {
		if err := withdrawVerification(tx, rep, "verification_revoked"); err != nil {
			return err
		}
	}
	return nil
}

// Only the exact verification referenced by the latest closure may reopen it.
// A historical run becoming invalid must not undo a subsequent repair.
func withdrawVerification(tx *gorm.DB, rep repo.Repair, reason string) error {
	if err := cas(
		tx,
		&repo.Repair{},
		rep.Row,
		map[string]any{"state": "applied", "verification_run_id": ""},
	); err != nil {
		return err
	}
	if rep.State != "verified" {
		return nil
	}
	return reopenVerifiedCase(tx, rep, reason)
}

// When a later incident already holds the key, leave both histories intact.
func availableOpenKey(tx *gorm.DB, c repo.Case) *string {
	sources, err := getSources(tx, c.TenantID, c.ID)
	if err != nil || len(sources) == 0 {
		return nil
	}
	var sh Share
	if json.Unmarshal(sources[0].Submission, &sh) != nil || !sh.Include {
		return nil
	}
	key := Fingerprint([]string{c.KBID, sh.ScopeHash, strings.Join(strings.Fields(sh.Question), " "), c.Symptom})
	var count int64
	if repo.Scoped(tx.Model(&repo.Case{}), c.TenantID).
		Where("kb_id=? AND open_key=?", c.KBID, key).Count(&count).Error != nil || count > 0 {
		return nil
	}
	return &key
}

func reopenVerifiedCase(tx *gorm.DB, rep repo.Repair, reason string) error {
	t := rep.TenantID
	var c repo.Case
	if err := repo.ByID(tx, t, rep.CaseID).Take(&c).Error; err != nil {
		return err
	}
	if c.Status != "resolved" {
		return nil
	}
	var closing repo.Event
	if err := repo.Scoped(tx, t).Where("case_id=? AND action=? AND to_state=?", c.ID, "transition", "resolved").
		Order("seq DESC").Take(&closing).Error; err != nil {
		return err
	}
	if closing.RefID != rep.ID {
		return nil
	}
	next := "verifying"
	if reason == "repair_invalidated" {
		next = "fixing"
	}
	changes := map[string]any{"status": next, "open_key": availableOpenKey(tx, c)}
	if err := cas(tx, &repo.Case{}, c.Row, changes); err != nil {
		return err
	}
	c.Version++
	c.Status = next
	return addEvent(tx, Actor{Tenant: t}, c, "resolved", reason, rep.ID, "")
}

func checkChannelAnswers(tx *gorm.DB, a Actor, session string, messages []string) error {
	if strings.HasPrefix(a.Channel, "embed:") {
		var n int64
		if err := repo.LiveAnswers(tx, a.Tenant).
			Where("s.id=? AND m.id IN ? AND s.user_id=? AND s.description=?", session, messages,
				a.User, types.EmbedSessionMarkerPrefix+strings.TrimPrefix(a.Channel, "embed:")).
			Count(&n).
			Error; err != nil {
			return err
		}
		if n != int64(len(messages)) {
			return ErrMissing
		}
		return nil
	}
	if !strings.HasPrefix(a.Channel, "im:") {
		return ErrDenied
	}
	var n int64
	if err := repo.IMAnswers(tx, a.Tenant, strings.TrimPrefix(a.Channel, "im:"), a.key()).
		Where("s.id=? AND m.id IN ?", session, messages).Count(&n).Error; err != nil {
		return err
	}
	if n != int64(len(messages)) {
		return ErrMissing
	}
	return nil
}
