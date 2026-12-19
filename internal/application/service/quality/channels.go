package quality

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/types"
)

func imActor(ctx context.Context, channel string) (Actor, error) {
	t, ok := types.TenantIDFromContext(ctx)
	p, _ := types.PrincipalFromContext(ctx)
	prefix := fmt.Sprintf("%d:%s:", t, channel)
	platform, user, found := strings.Cut(strings.TrimPrefix(p.ID, prefix), ":")
	if !ok || t == 0 || channel == "" || len(channel) > 36 || p.Type != types.PrincipalIMUser ||
		!strings.HasPrefix(p.ID, prefix) ||
		!found ||
		platform == "" ||
		user == "" ||
		types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceIM {
		return Actor{}, ErrDenied
	}
	return Actor{Tenant: t, Channel: "im:" + channel, User: p.StorageID()}, nil
}

// RecordIM links an answered IM event to its authenticated sender.
func (s *Service) RecordIM(ctx context.Context, channel, event, session, message string) {
	a, err := imActor(ctx, channel)
	if err != nil || !acceptsVotes(a) || event == "" || session == "" || message == "" {
		return
	}
	row := repo.ChannelReceipt{
		Row: repo.NewRow(a.Tenant), SessionID: session, MessageID: message, ChannelID: a.Channel, ActorKey: a.key(),
		EventKey: Fingerprint([]string{session, a.key(), event}), ExpiresAt: time.Now().UTC().Add(90 * day),
	}
	row.ExternalID = Fingerprint(row.ID)[:12]
	s.deps.Store.DB(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
}

// IMVote resolves a receipt in the sender's channel before reading or changing a vote.
// An explicit code and version avoid attaching an old event to the newest
// answer. This works on adapters that never return an outbound message ID.
func (s *Service) IMVote(ctx context.Context, channel, event, session string, args []string) (string, error) {
	a, err := imActor(ctx, channel)
	if err != nil || event == "" {
		return "", ErrDenied
	}
	// A clear rotates the session mapping, not the sender's withdrawal right.
	// Resolve only explicit undo by receipt. No historical session is exposed.
	if len(args) == 3 && args[0] == "undo" {
		return s.undoIM(ctx, a, event, args[1], args[2])
	}
	db := repo.Scoped(s.deps.Store.DB(ctx), a.Tenant).
		Where("session_id=? AND channel_id=? AND actor_key=? AND expires_at>?", session,
			a.Channel, a.key(), time.Now().UTC())
	if len(args) == 0 && !acceptsVotes(a) {
		db = db.Where("message_id IN (?)", feedbackRows(s.deps.Store.DB(ctx), a, session).Model(&repo.Feedback{}).
			Select("message_id").Where("vote<>'' AND expires_at>?", time.Now().UTC()))
	}
	if len(args) > 0 {
		if len(args) != 3 || !allowed(args[0], "up", "down") || len(args[1]) != 12 {
			return "", ErrInvalid
		}
		db = db.Where("external_id=?", args[1])
	}
	var row repo.ChannelReceipt
	if err := lookup(db.Order("created_at DESC").Take(&row)); err != nil {
		return "", err
	}
	states, err := s.Feedback(ctx, a, session, []string{row.MessageID})
	if err != nil {
		return "", err
	}
	version := states[0].Version
	if len(args) == 0 && states[0].WithdrawOnly {
		return fmt.Sprintf("已停止收集评价。发送 /feedback undo %s %d 可撤回。", row.ExternalID, version), nil
	}
	if len(args) == 0 {
		return fmt.Sprintf(
			"评价你最近提问收到的回答。发送 /feedback up %s %d 赞同，将 up 换成 down 或 undo 可点踩或撤回。",
			row.ExternalID,
			version,
		), nil
	}
	wanted, err := strconv.Atoi(args[2])
	if err != nil || wanted < 0 {
		return "", ErrInvalid
	}
	v := &Vote{Vote: args[0]}
	w := Write{Token: Fingerprint([]string{a.Channel, a.key(), event}), Version: wanted}
	receipt, err := s.SetFeedback(ctx, a, w, session, row.MessageID, v)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("评价操作已处理。发送 /feedback undo %s %d 可撤回。", row.ExternalID, receipt.Version), nil
}

// A valid, unexpired sender-bound receipt authorizes tombstoning exactly one
// private vote. It cannot authorize reading the answer, creating a vote or sharing.
func (s *Service) undoIM(ctx context.Context, a Actor, event, code, version string) (string, error) {
	n, err := strconv.Atoi(version)
	if err != nil || n < 0 || len(code) != 12 {
		return "", ErrInvalid
	}
	w := Write{Token: Fingerprint([]string{a.Channel, a.key(), event}), Version: n}
	_, err = s.write(ctx, a, w, "withdraw_im", code, nil, func(tx *gorm.DB) (Receipt, error) {
		var row repo.ChannelReceipt
		now := time.Now().UTC()
		if err := lookup(repo.Scoped(tx, a.Tenant).
			Where("channel_id=? AND actor_key=? AND external_id=? AND expires_at>?", a.Channel, a.key(), code, now).
			Take(&row)); err != nil {
			return Receipt{}, err
		}
		var vote repo.Feedback
		if err := lookup(feedbackRows(tx, a, row.SessionID).Where("message_id=? AND expires_at>?", row.MessageID, now).
			Take(&vote)); err != nil {
			return Receipt{}, err
		}
		if vote.Version != n {
			return Receipt{}, ErrStale
		}
		if vote.Vote == "" {
			return Receipt{vote.ID, vote.Version}, nil
		}
		if err := cas(tx, &repo.Feedback{}, vote.Row, map[string]any{
			"vote": "", "reasons": nil, "share_state": "withdrawn",
		}); err != nil {
			return Receipt{}, err
		}
		return Receipt{vote.ID, vote.Version + 1}, nil
	})
	if err != nil {
		return "", err
	}
	return "评价已撤回。", nil
}
