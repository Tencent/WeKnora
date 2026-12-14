package quality

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/types"
)

// Write carries a retry token and the expected resource revision.
type Write struct {
	Token   string
	Version int
}

// Receipt identifies the record and version resulting from a write.
type Receipt struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

func (a Actor) key() string { return Fingerprint([]any{a.Tenant, a.User, a.Channel}) }

func data(v any) types.JSON {
	b, err := json.Marshal(v)
	if err != nil {
		panic("invalid internal quality data")
	}
	return b
}

func validText(v string, limit int) bool {
	return utf8.ValidString(v) && utf8.RuneCountInString(v) <= limit && !containsNUL(v)
}

func containsNUL(s string) bool {
	for _, c := range s {
		if c == 0 {
			return true
		}
	}
	return false
}

func cas(tx *gorm.DB, model any, r repo.Row, changes map[string]any) error {
	db := repo.CAS(tx, model, r, changes)
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected != 1 {
		return ErrStale
	}
	return nil
}

func lookup(db *gorm.DB) error {
	if errors.Is(db.Error, gorm.ErrRecordNotFound) {
		return ErrMissing
	}
	return db.Error
}

func (s *Service) audit(ctx context.Context, a Actor, op, id string) {
	if s.deps.Audit == nil || a.Channel != "" {
		return
	}
	_ = s.deps.Audit.Log(ctx, &types.AuditLog{
		TenantID: a.Tenant, ActorUserID: a.User, ActorRole: string(a.Role), Action: types.AuditAction("quality." + op),
		TargetType: "quality", TargetID: id, Outcome: "success", Details: data(struct{}{}),
	})
}

// Reserve the receipt before the mutation in the same transaction. Concurrent
// retries wait on the unique key, then read the original result. An error
// rolls back both, so neither a partial response nor raw content is cached.
func (s *Service) write(ctx context.Context, a Actor, w Write, op, target string, body any,
	apply func(*gorm.DB) (Receipt, error),
) (Receipt, error) {
	if a.Tenant == 0 || a.User == "" || w.Version < 0 || len(w.Token) < 1 || len(w.Token) > 96 {
		return Receipt{}, ErrInvalid
	}
	for _, b := range w.Token {
		if b < 33 || b > 126 {
			return Receipt{}, ErrInvalid
		}
	}
	key := repo.Operation{
		Row: repo.NewRow(a.Tenant), ActorKey: a.key(), Operation: op, TargetKey: Fingerprint(target), Token: w.Token,
		PayloadHash: Fingerprint([]any{body, w.Version}), ExpiresAt: time.Now().UTC().Add(24 * time.Hour),
	}
	var out Receipt
	var created bool
	err := s.deps.Store.DB(ctx).Transaction(func(tx *gorm.DB) error {
		db := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&key)
		if db.Error != nil {
			return db.Error
		}
		if db.RowsAffected == 0 {
			var prior repo.Operation
			if err := repo.Scoped(tx, a.Tenant).
				Where("actor_key=? AND operation=? AND target_key=? AND token=?", key.ActorKey, op,
					key.TargetKey, key.Token).
				Take(&prior).
				Error; err != nil {
				return err
			}
			if err := authorizeReplay(tx, a, op, target, prior.ResourceID); err != nil {
				return err
			}
			if prior.PayloadHash != key.PayloadHash {
				return ErrConflict
			}
			out = Receipt{prior.ResourceID, prior.ResultVersion}
			return nil
		}
		var err error
		out, err = apply(tx)
		if err != nil {
			return err
		}
		created = true
		return repo.ByID(tx.Model(&repo.Operation{}), a.Tenant, key.ID).
			Updates(map[string]any{"resource_id": out.ID, "result_version": out.Version}).
			Error
	})
	if err == nil && created {
		if vote, ok := body.(*Vote); ok && vote != nil && vote.Share.Enabled {
			op = "share"
		}
		s.audit(ctx, a, op, out.ID)
	}
	return out, err
}

// A receipt proves the original commit, not continuing authorization.
func authorizeReplay(tx *gorm.DB, a Actor, op, target, id string) error {
	switch op {
	case "triage", "case_transition", "propose":
		_, _, err := requireCase(tx, a, target)
		return err
	case "repair_transition", "apply":
		var r repo.Repair
		if err := lookup(repo.ByID(tx, a.Tenant, target).Take(&r)); err != nil {
			return err
		}
		_, _, err := requireCase(tx, a, r.CaseID)
		return err
	case "test":
		_, err := loadTest(tx, a, id, 0)
		return err
	case "suite":
		_, err := loadSuite(tx, a, id, 0)
		return err
	case "run", "retry", "cancel":
		r, err := runFor(tx, a, id, false)
		if err != nil {
			return err
		}
		if r.Status == "revoked" {
			return ErrMissing
		}
	case "review":
		var it repo.Item
		if err := lookup(repo.ByID(tx, a.Tenant, target).Take(&it)); err != nil {
			return err
		}
		_, err := loadTest(tx, a, it.TestID, it.TestRev)
		return err
	}
	return nil
}
