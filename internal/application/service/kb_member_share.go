package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

const kbMemberInviteTTL = 7 * 24 * time.Hour

var (
	ErrKBMemberLoginRequired = errors.New("a signed-in WeKnora user is required")
	ErrKBMemberInvalidInput  = errors.New("invalid knowledge base member request")
	ErrKBMemberInvalidToken  = errors.New("invalid knowledge base invitation")
)

type kbMemberShareService struct {
	repo interfaces.KBMemberShareRepository
}

func NewKBMemberShareService(repo interfaces.KBMemberShareRepository) interfaces.KBMemberShareService {
	return &kbMemberShareService{repo: repo}
}

func kbMemberShareNow() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// SignedInKBMember identifies the person eligible to use member invitations.
func SignedInKBMember(ctx context.Context) (string, error) {
	caller := types.CallerFromContext(ctx)
	principal, ok := types.PrincipalFromContext(ctx)
	_, apiKey := types.TenantAPIKeyScopeFromContext(ctx)
	if !ok || apiKey || caller.TenantID == 0 || caller.UserID == "" || types.IsSyntheticUserID(caller.UserID) ||
		principal.Type != types.PrincipalWebUser || principal.ID != caller.UserID || principal.ActingVia != "" {
		return "", ErrKBMemberLoginRequired
	}
	return caller.UserID, nil
}

func (s *kbMemberShareService) List(ctx context.Context, kbID string) (*types.KBMemberShareList, error) {
	creatorID, err := SignedInKBMember(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.List(ctx, kbID, creatorID, kbMemberShareNow())
}

func (s *kbMemberShareService) ListOutgoing(ctx context.Context) ([]types.OutgoingKnowledgeBaseShare, error) {
	creatorID, err := SignedInKBMember(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.ListOutgoing(ctx, types.CallerFromContext(ctx).TenantID, creatorID, kbMemberShareNow())
}

func (s *kbMemberShareService) Issue(ctx context.Context, kbID string, request types.KBMemberInviteRequest) (*types.KBMemberInviteResult, error) {
	creatorID, err := SignedInKBMember(ctx)
	if err != nil {
		return nil, err
	}
	request.UserID = strings.TrimSpace(request.UserID)
	request.RecipientEmail = strings.TrimSpace(request.RecipientEmail)
	if kbID == "" || (request.UserID == "") == (request.RecipientEmail == "") ||
		(request.Permission != "" && !types.IsKBMemberPermission(request.Permission)) {
		return nil, ErrKBMemberInvalidInput
	}
	if request.RecipientEmail != "" {
		address, err := mail.ParseAddress(request.RecipientEmail)
		if err != nil || address.Address != request.RecipientEmail || len(address.Address) > 255 {
			return nil, ErrKBMemberInvalidInput
		}
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	now := kbMemberShareNow()
	member := types.KBMemberShare{
		ID: uuid.NewString(), KnowledgeBaseID: kbID, UserID: request.UserID, Permission: request.Permission,
		TokenHash: kbMemberTokenHash(secret[:]), ExpiresAt: now.Add(kbMemberInviteTTL),
	}
	if err := s.repo.Issue(ctx, creatorID, request.RecipientEmail, &member, now); err != nil {
		return nil, err
	}
	return &types.KBMemberInviteResult{
		Member: member.View(), InviteToken: base64.RawURLEncoding.EncodeToString(secret[:]),
	}, nil
}

func (s *kbMemberShareService) UpdateDefaultPermission(ctx context.Context, kbID string, permission types.OrgMemberRole) error {
	creatorID, err := SignedInKBMember(ctx)
	if err != nil {
		return err
	}
	if kbID == "" || !types.IsKBMemberPermission(permission) {
		return ErrKBMemberInvalidInput
	}
	return s.repo.UpdateDefaultPermission(ctx, kbID, creatorID, permission)
}

func (s *kbMemberShareService) UpdatePermission(ctx context.Context, kbID, memberID string, permission types.OrgMemberRole) (*types.KBMemberView, error) {
	creatorID, err := SignedInKBMember(ctx)
	if err != nil {
		return nil, err
	}
	if kbID == "" || memberID == "" || !types.IsKBMemberPermission(permission) {
		return nil, ErrKBMemberInvalidInput
	}
	member, err := s.repo.UpdatePermission(ctx, kbID, creatorID, memberID, permission, kbMemberShareNow())
	if err != nil {
		return nil, err
	}
	view := member.View()
	return &view, nil
}

func (s *kbMemberShareService) Revoke(ctx context.Context, kbID, memberID string) (int64, error) {
	creatorID, err := SignedInKBMember(ctx)
	if err != nil {
		return 0, err
	}
	return s.repo.Revoke(ctx, kbID, creatorID, memberID, kbMemberShareNow())
}

func (s *kbMemberShareService) Preview(ctx context.Context, token string) (*types.KBMemberInvitationView, error) {
	return s.openInvitation(ctx, token, s.repo.Preview)
}

func (s *kbMemberShareService) Accept(ctx context.Context, token string) (*types.KBMemberInvitationView, error) {
	return s.openInvitation(ctx, token, s.repo.Accept)
}

func (s *kbMemberShareService) openInvitation(ctx context.Context, token string,
	open func(context.Context, string, string, time.Time) (*types.KBMemberInvitationView, error),
) (*types.KBMemberInvitationView, error) {
	userID, err := SignedInKBMember(ctx)
	if err != nil {
		return nil, err
	}
	encoding := base64.RawURLEncoding.Strict()
	if len(token) != encoding.EncodedLen(32) {
		return nil, ErrKBMemberInvalidToken
	}
	secret, err := encoding.DecodeString(token)
	if err != nil || len(secret) != 32 {
		return nil, ErrKBMemberInvalidToken
	}
	return open(ctx, kbMemberTokenHash(secret), userID, kbMemberShareNow())
}

func kbMemberTokenHash(secret []byte) string {
	digest := sha256.Sum256(secret)
	return hex.EncodeToString(digest[:])
}
