package quality

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestIMFeedbackBindsTheTurnToItsQuestionerAndDeduplicatesEvents(t *testing.T) {
	s, db, _ := qualityFixture(t)
	t.Setenv("WEKNORA_QUALITY_IM", "41")
	// IM creates a shared session with no Web owner. Only its verified receipt identifies a questioner.
	require.NoError(t, db.Exec("UPDATE sessions SET user_id='', owner_auth_source='unknown' WHERE id='s'").Error)
	ch := uuid.NewString()
	participant := func(name string) context.Context {
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(41))
		p := types.Principal{Type: types.PrincipalIMUser, ID: "41:" + ch + ":feishu:" + name}
		return types.WithPrincipalAuthSource(types.WithPrincipal(ctx, p), types.AuthSourceIM)
	}
	owner, other := participant("提问者-"+uuid.NewString()), participant("同群其他人")
	const bind = `INSERT INTO im_channel_sessions
   (id,platform,user_id,chat_id,session_id,tenant_id,im_channel_id)
   VALUES (?,'feishu','user','群聊',?,41,?)`
	require.NoError(t, db.Exec(bind, uuid.NewString(), "s", ch).Error)
	event := strings.Repeat("中文事件-"+uuid.NewString(), 3)
	s.RecordIM(owner, ch, event, "s", "m")
	s.RecordIM(owner, ch, event, "s", "m")
	var receipts []repo.ChannelReceipt
	require.NoError(t, db.Find(&receipts).Error)
	require.Len(t, receipts, 1)
	code := receipts[0].ExternalID
	require.NoError(t, db.Model(&receipts[0]).UpdateColumn("expires_at", time.Now().UTC().Add(day)).Error)
	tip, err := s.IMVote(owner, ch, "command1", "s", nil)
	require.NoError(t, err)
	require.Contains(t, tip, code+" 0")
	down := []string{"down", code, "0"}
	_, err = s.IMVote(other, ch, "command2", "s", down)
	require.ErrorIs(t, err, ErrMissing)
	_, err = s.IMVote(owner, uuid.NewString(), "command3", "s", down)
	require.ErrorIs(t, err, ErrDenied)
	first, err := s.IMVote(owner, ch, "command4", "s", down)
	require.NoError(t, err)
	again, err := s.IMVote(owner, ch, "command4", "s", down)
	require.NoError(t, err)
	require.Equal(t, first, again)
	var renewed repo.ChannelReceipt
	var active repo.Feedback
	require.NoError(t, db.Take(&renewed).Error)
	require.NoError(t, db.Take(&active).Error)
	require.True(t, renewed.ExpiresAt.Equal(active.ExpiresAt))
	t.Setenv("WEKNORA_QUALITY_IM", "")
	tip, err = s.IMVote(owner, ch, "check-off", "s", nil)
	require.NoError(t, err)
	require.Contains(t, tip, "undo "+code+" 1")
	_, err = s.IMVote(owner, ch, "command5", "s", []string{"undo", code, "1"})
	require.NoError(t, err)
	t.Setenv("WEKNORA_QUALITY_IM", "41")
	_, err = s.IMVote(owner, ch, "command6", "s", down)
	require.ErrorIs(t, err, ErrStale)
	_, err = s.IMVote(owner, ch, "command4", "s", down)
	require.NoError(t, err)
	var rows []repo.Feedback
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, "withdrawn", rows[0].ShareState)
	require.Equal(t, 2, rows[0].Version)

	// /clear soft-deletes the channel binding. The next command arrives in a fresh session.
	_, err = s.IMVote(owner, ch, "new-vote", "s", []string{"down", code, "2"})
	require.NoError(t, err)
	require.NoError(t, db.Exec("UPDATE im_channel_sessions SET deleted_at=CURRENT_TIMESTAMP").Error)
	_, err = s.IMVote(owner, ch, "command7", "s", nil)
	require.ErrorIs(t, err, ErrMissing)
	next := uuid.NewString()
	require.NoError(t, db.Exec(`INSERT INTO sessions (id,tenant_id,user_id,owner_auth_source)
		VALUES (?,41,'','unknown')`, next).Error)
	require.NoError(t, db.Exec(bind, uuid.NewString(), next, ch).Error)
	undo := []string{"undo", code, "3"}
	_, err = s.IMVote(other, ch, "other", next, undo)
	require.ErrorIs(t, err, ErrMissing)
	require.NoError(t, db.Model(&renewed).UpdateColumn("expires_at", time.Now().UTC().Add(-day)).Error)
	_, err = s.IMVote(owner, ch, "expired", next, undo)
	require.ErrorIs(t, err, ErrMissing)
	require.NoError(t, db.Model(&renewed).UpdateColumn("expires_at", active.ExpiresAt).Error)
	_, err = s.IMVote(owner, ch, "change", next, []string{"up", code, "3"})
	require.ErrorIs(t, err, ErrMissing)
	_, err = s.IMVote(owner, ch, "stale", next, []string{"undo", code, "2"})
	require.ErrorIs(t, err, ErrStale)
	_, err = s.IMVote(owner, ch, "after-clear", next, undo)
	require.NoError(t, err)
	_, err = s.IMVote(owner, ch, "restore", next, []string{"down", code, "4"})
	require.ErrorIs(t, err, ErrMissing)
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, active.ID, rows[0].ID)
	require.Equal(t, "s", rows[0].SessionID)
	require.Empty(t, rows[0].Vote)
	require.Equal(t, "withdrawn", rows[0].ShareState)
	require.Equal(t, 4, rows[0].Version)
	var op repo.Operation
	require.NoError(t, db.Where("operation=?", "withdraw_im").Order("created_at DESC").Take(&op).Error)
	require.Equal(t, rows[0].Version, op.ResultVersion)
}

func TestEmbedFeedbackBoundVisitorDoesNotTrustHeaderOrSessionAlone(t *testing.T) {
	s, db, web := qualityFixture(t)
	ctx := context.Background()
	channel := uuid.NewString()
	t.Setenv("WEKNORA_QUALITY_EMBED", "41")
	owner := Actor{
		Tenant:  41,
		Channel: "embed:" + channel,
		User:    types.EmbedUserPrincipal(41, channel, "中文访客ID").StorageID(),
	}
	require.NoError(t, db.Exec("UPDATE sessions SET user_id=?,description=?,owner_auth_source='embed' WHERE id='s'",
		owner.User, types.EmbedSessionMarkerPrefix+channel).Error)
	v := &Vote{Vote: "down"}
	receipt, err := s.SetFeedback(ctx, owner, Write{"save", 0}, "s", "m", v)
	require.NoError(t, err)
	stranger := owner
	stranger.User = types.EmbedUserPrincipal(41, channel, "另一名访客").StorageID()
	unbound := owner
	unbound.User = types.EmbedSessionPrincipal(41, channel, "s").StorageID()
	for _, a := range []Actor{web, stranger, unbound, {Tenant: 41, Channel: "embed:other", User: owner.User}} {
		_, err = s.Feedback(ctx, a, "s", []string{"m"})
		require.ErrorIs(t, err, ErrMissing)
	}
	v.Share = Share{Enabled: true, Target: "kb", Question: "不可分享"}
	_, err = s.SetFeedback(ctx, owner, Write{"share", receipt.Version}, "s", "m", v)
	require.ErrorIs(t, err, ErrInvalid)
	t.Setenv("WEKNORA_QUALITY_EMBED", "")
	rows, err := s.Feedback(ctx, owner, "s", []string{"m"})
	require.NoError(t, err)
	require.True(t, rows[0].WithdrawOnly)
	_, err = s.SetFeedback(ctx, owner, Write{"undo", rows[0].Version}, "s", "m", nil)
	require.NoError(t, err)
}
