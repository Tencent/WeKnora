package quality

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/types"
)

// Share contains the caller's explicit selection of text and diagnostic data.
type Share struct {
	Enabled   bool   `json:"enabled"`
	Question  string `json:"question,omitempty"`
	Answer    string `json:"answer,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Target    string `json:"target_kb_id,omitempty"`
	Include   bool   `json:"include_diagnostics,omitempty"`
	ScopeHash string `json:"scope_hash,omitempty"`
}

// Vote combines the rating with an optional consented projection.
type Vote struct {
	Vote    string   `json:"vote"`
	Reasons []string `json:"reasons"`
	Share   Share    `json:"share"`
}

// FeedbackQuery batches message IDs from the same session.
type FeedbackQuery struct {
	Messages []string `json:"message_ids"`
}

// State exposes only the calling actor's vote and revision.
type State struct {
	WithdrawOnly bool       `json:"withdraw_only,omitempty"`
	Message      string     `json:"message_id"`
	Version      int        `json:"version"`
	Vote         string     `json:"vote"`
	Reasons      types.JSON `json:"reasons"`
	ShareState   string     `json:"share_state"`
}

const day = 24 * time.Hour

func (a Actor) channelID() string {
	if a.Channel == "" {
		return "web"
	}
	return a.Channel
}

func webAnswers(tx *gorm.DB, t uint64) *gorm.DB {
	return webTurns(tx, t).Where("m.is_completed AND COALESCE(m.run_state, '') = ''")
}

func webTurns(tx *gorm.DB, t uint64) *gorm.DB {
	return repo.Turns(tx, t).
		Joins("JOIN users AS u ON u.id = s.user_id AND u.is_active AND u.deleted_at IS NULL").
		Joins("JOIN tenant_members AS tm ON tm.tenant_id = s.tenant_id AND tm.user_id = "+
			"s.user_id AND tm.status = 'active' AND tm.deleted_at IS NULL").
		Where("s.owner_auth_source IN ? AND NOT EXISTS (SELECT 1 FROM im_channel_sessions im "+
			"WHERE im.session_id = s.id)", []string{"", types.AuthSourceWeb})
}

func checkAnswers(tx *gorm.DB, a Actor, session string, messages []string) error {
	if a.User == "" || session == "" || len(session) > 36 || len(messages) == 0 || !validIDs(messages, 50) {
		return ErrInvalid
	}
	if a.Channel != "" {
		return checkChannelAnswers(tx, a, session, messages)
	}
	var sessions []types.Session
	if err := webAnswers(
		tx,
		a.Tenant,
	).Select("s.user_id,s.description").
		Where("s.id = ? AND s.user_id = ? AND m.id IN ?", session, a.User, messages).
		Scan(&sessions).
		Error; err != nil {
		return err
	}
	if len(sessions) != len(messages) || types.SessionRequiresAdminConsoleRead(&sessions[0], "") {
		return ErrMissing
	}
	return nil
}

func feedbackRows(tx *gorm.DB, a Actor, session string) *gorm.DB {
	return repo.Scoped(tx, a.Tenant).
		Where("session_id=? AND actor_key=? AND channel_id=?", session, a.key(), a.channelID())
}

func acceptsVotes(a Actor) bool {
	f := FeaturesFor(a.Tenant)
	switch {
	case a.Channel == "":
		return f.Feedback
	case strings.HasPrefix(a.Channel, "embed:"):
		return f.Embed
	case strings.HasPrefix(a.Channel, "im:"):
		return f.IM
	default:
		return false
	}
}

// HasVotes keeps withdrawal available when new votes are disabled.
// The user may have existing votes even after an administrator switches
// off new feedback. Do not disclose other users' votes or channel activity.
func (s *Service) HasVotes(ctx context.Context, a Actor) bool {
	var rows []repo.Row
	err := repo.Scoped(s.deps.Store.DB(ctx).Model(&repo.Feedback{}), a.Tenant).
		Select("id").Where("actor_key=? AND channel_id=? AND vote<>'' AND expires_at>?",
		a.key(), a.channelID(), time.Now().UTC()).Limit(1).Scan(&rows).Error
	return err == nil && len(rows) > 0
}

// Feedback reads a bounded set of votes after validating every message.
func (s *Service) Feedback(ctx context.Context, a Actor, session string, messages []string) ([]State, error) {
	withdrawOnly := !acceptsVotes(a)
	db := s.deps.Store.DB(ctx)
	if err := checkAnswers(db, a, session, messages); err != nil {
		return nil, err
	}
	var votes []repo.Feedback
	if err := feedbackRows(db, a, session).Where("message_id IN ?", messages).Find(&votes).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]State)
	now := time.Now()
	for _, v := range votes {
		state := State{Message: v.MessageID, Version: v.Version}
		if now.Before(v.ExpiresAt) {
			state.Vote = v.Vote
			state.Reasons = v.Reasons
			state.ShareState = v.ShareState
			if state.ShareState == "shared" && now.After(v.UpdatedAt.Add(30*day)) {
				state.ShareState = "expired"
			}
		}
		byID[v.MessageID] = state
	}
	out := make([]State, 0, len(messages))
	for _, id := range messages {
		st := byID[id]
		st.Message = id
		st.WithdrawOnly = withdrawOnly
		out = append(out, st)
	}
	return out, nil
}

func (v Vote) valid() bool {
	if v.Vote != "down" && v.Vote != "up" || v.Vote == "up" && len(v.Reasons) > 0 || !validIDs(v.Reasons, 6) {
		return false
	}
	for _, r := range v.Reasons {
		switch r {
		case "unanswered", "incorrect", "outdated", "missing_condition", "unsupported_citation", "other":
		default:
			return false
		}
	}
	sh := v.Share
	if !sh.Enabled {
		return sh == (Share{})
	}
	return v.Vote == "down" && strings.TrimSpace(sh.Question) != "" && validText(sh.Question, 2048) &&
		validText(sh.Answer, 2048) &&
		validText(sh.Comment, 500) &&
		len(sh.Target) <= 36 &&
		len(sh.ScopeHash) <= 64
}

// SetFeedback updates a vote and invalidates any superseded consent atomically.
// A nil vote is a withdrawal. Keep the last version as a tombstone, so a
// delayed retry cannot silently restore consent.
func (s *Service) SetFeedback(
	ctx context.Context,
	a Actor,
	w Write,
	session, message string,
	v *Vote,
) (Receipt, error) {
	if v != nil && !acceptsVotes(a) {
		return Receipt{}, ErrMissing
	}
	if v != nil && (!v.valid() || a.Channel != "" && v.Share.Enabled) {
		return Receipt{}, ErrInvalid
	}
	// Validate even a request that replays a committed receipt. Its owner
	// or the visibility of this turn may have changed since the first write.
	if err := checkAnswers(s.deps.Store.DB(ctx), a, session, []string{message}); err != nil {
		return Receipt{}, err
	}
	op := "feedback"
	if v == nil {
		op = "withdraw"
	}
	return s.write(ctx, a, w, op, Fingerprint([]string{session, message}), v, func(tx *gorm.DB) (Receipt, error) {
		// Same lock order as late trace persistence.
		var settings []repo.Setting
		if err := repo.ByID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), a.Tenant, "sampling").
			Find(&settings).
			Error; err != nil {
			return Receipt{}, err
		}
		if err := checkAnswers(tx, a, session, []string{message}); err != nil {
			return Receipt{}, err
		}
		var old repo.Feedback
		err := feedbackRows(tx, a, session).Where("message_id=?", message).Take(&old).Error
		first := errors.Is(err, gorm.ErrRecordNotFound)
		if err != nil && !first {
			return Receipt{}, err
		}
		if old.Version != w.Version {
			return Receipt{}, ErrStale
		}
		if old.Vote == "" && v == nil {
			return Receipt{old.ID, old.Version}, nil
		}
		next := repo.Feedback{
			Row:        old.Row,
			SessionID:  session,
			MessageID:  message,
			ChannelID:  a.channelID(),
			ActorKey:   a.key(),
			ShareState: "private",
			ExpiresAt:  time.Now().UTC().Add(90 * day),
		}
		next.Version++
		if v == nil {
			next.ShareState = "withdrawn"
		} else {
			next.Vote = v.Vote
			next.Reasons = data(v.Reasons)
			if v.Share.Enabled {
				next.ShareState = "shared"
			}
		}
		if first {
			next.Row = repo.NewRow(a.Tenant)
			db := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&next)
			if db.Error != nil {
				return Receipt{}, db.Error
			}
			if db.RowsAffected == 0 {
				return Receipt{}, ErrStale
			}
		} else {
			if err := cas(
				tx,
				&repo.Feedback{},
				old.Row,
				map[string]any{
					"vote":        next.Vote,
					"reasons":     next.Reasons,
					"share_state": next.ShareState,
					"expires_at":  next.ExpiresAt,
				},
			); err != nil {
				return Receipt{}, err
			}
		}
		if v != nil && strings.HasPrefix(a.Channel, "im:") {
			// Keep the questioner's withdrawal credential for the lifetime of the vote.
			res := repo.Scoped(tx.Model(&repo.ChannelReceipt{}), a.Tenant).
				Where("channel_id=? AND session_id=? AND actor_key=? AND message_id=? AND expires_at>?",
					a.Channel, session, a.key(), message, time.Now().UTC()).
				UpdateColumn("expires_at", next.ExpiresAt)
			if res.Error != nil {
				return Receipt{}, res.Error
			}
			if res.RowsAffected == 0 {
				return Receipt{}, ErrMissing
			}
		}
		if old.ShareState == "shared" {
			if err := revokeFeedback(tx, old); err != nil {
				return Receipt{}, err
			}
		}
		if v != nil && v.Share.Enabled {
			if err := shareVote(tx, a, next, *v); err != nil {
				return Receipt{}, err
			}
		}
		if v == nil || old.ShareState == "shared" && next.ShareState != "shared" {
			if err := eraseTraces(tx, next); err != nil {
				return Receipt{}, err
			}
		}
		return Receipt{next.ID, next.Version}, nil
	})
}

func shareVote(tx *gorm.DB, a Actor, f repo.Feedback, v Vote) error {
	preview, projection, err := previewFor(tx, a, f.SessionID, f.MessageID)
	if err != nil {
		return err
	}
	sh := v.Share
	kb := sh.Target
	if kb == "" {
		kb = preview.KB
	}
	if kb == "" || !owned(tx, a.Tenant, kb) {
		return ErrMissing
	}
	state := "manual_no_trace"
	var traces []string
	if sh.Include {
		if kb != preview.KB || sh.ScopeHash == "" || sh.ScopeHash != preview.ScopeHash || !preview.Available {
			return ErrConflict
		}
		state = preview.Coverage
		traces = preview.traces
	} else {
		projection = nil
	}
	symptom := "other"
	if len(v.Reasons) > 0 {
		symptom = v.Reasons[0]
	}
	// Without a verified scope, don't merge unrelated manual submissions.
	var key *string
	if sh.Include {
		fp := Fingerprint([]string{kb, sh.ScopeHash, strings.Join(strings.Fields(sh.Question), " "), symptom})
		key = &fp
	}
	c := repo.Case{
		Row:      repo.NewRow(a.Tenant),
		KBID:     kb,
		OpenKey:  key,
		Status:   "open",
		Severity: "normal",
		Symptom:  symptom,
	}
	db := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&c)
	if db.Error != nil {
		return db.Error
	}
	fresh := db.RowsAffected == 1
	if !fresh {
		if key == nil {
			return ErrConflict
		}
		c = repo.Case{}
		if err := repo.Scoped(tx, a.Tenant).Where("kb_id=? AND open_key=?", kb, *key).Take(&c).Error; err != nil {
			return err
		}
	}
	sh.Target = kb
	source := repo.Source{
		Row:              repo.NewRow(a.Tenant),
		CaseID:           c.ID,
		FeedbackID:       f.ID,
		FeedbackVersion:  f.Version,
		Submission:       data(sh),
		TraceIDs:         data(traces),
		ProjectionState:  state,
		SharedProjection: projection,
		ExpiresAt:        time.Now().UTC().Add(30 * day),
	}
	if err := tx.Create(&source).Error; err != nil {
		return err
	}
	from := ""
	if !fresh {
		from = c.Status
		if err := cas(tx, &repo.Case{}, c.Row, map[string]any{}); err != nil {
			return err
		}
		c.Version++
	}
	return addEvent(tx, a, c, from, "submitted", source.ID, "")
}

func owned(tx *gorm.DB, t uint64, kb string) bool {
	var count int64
	return kb != "" &&
		repo.ByID(tx.Model(&types.KnowledgeBase{}), t, kb).
			Where("NOT is_temporary AND type IN ?", []string{"", "document", "faq"}).
			Count(&count).
			Error == nil &&
		count == 1
}

func addEvent(tx *gorm.DB, a Actor, c repo.Case, from, action, ref, reason string) error {
	return tx.Create(
		&repo.Event{
			Row:        repo.NewRow(a.Tenant),
			CaseID:     c.ID,
			Seq:        c.Version,
			ActorKey:   a.key(),
			Action:     action,
			RefID:      ref,
			ReasonCode: reason,
			FromState:  from,
			ToState:    c.Status,
		},
	).Error
}

func allowed(s string, values ...string) bool { return slices.Contains(values, s) }
