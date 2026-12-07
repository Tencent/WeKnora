package service

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	// InvitationCandidateMaxKeywordRunes bounds the search keyword.
	InvitationCandidateMaxKeywordRunes = 128
	// InvitationCandidateDefaultPageSize is used when pageSize <= 0.
	InvitationCandidateDefaultPageSize = 20
	// InvitationCandidateMaxPageSize caps one page of the directory.
	InvitationCandidateMaxPageSize = 50
)

// ErrInvitationCandidateKeywordTooLong is returned for oversize keywords.
var ErrInvitationCandidateKeywordTooLong = errors.New("keyword is too long")

type invitationCandidateService struct {
	repo interfaces.InvitationCandidateRepository
}

// NewInvitationCandidateService wires the candidate directory service.
func NewInvitationCandidateService(
	repo interfaces.InvitationCandidateRepository,
) interfaces.InvitationCandidateService {
	return &invitationCandidateService{repo: repo}
}

// List validates paging and keyword then delegates to the repository.
func (s *invitationCandidateService) List(
	ctx context.Context, tenantID uint64, keyword string, page, pageSize int,
) ([]types.InvitationCandidate, int64, error) {
	keyword = strings.TrimSpace(keyword)
	if utf8.RuneCountInString(keyword) > InvitationCandidateMaxKeywordRunes {
		return nil, 0, ErrInvitationCandidateKeywordTooLong
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = InvitationCandidateDefaultPageSize
	}
	if pageSize > InvitationCandidateMaxPageSize {
		pageSize = InvitationCandidateMaxPageSize
	}
	rows, total, err := s.repo.ListInvitationCandidates(ctx, types.InvitationCandidateQuery{
		TenantID: tenantID,
		Keyword:  keyword,
		Offset:   (page - 1) * pageSize,
		Limit:    pageSize,
	})
	if err != nil {
		return nil, 0, err
	}
	out := make([]types.InvitationCandidate, 0, len(rows))
	for _, r := range rows {
		out = append(out, types.NewInvitationCandidate(r))
	}
	return out, total, nil
}
