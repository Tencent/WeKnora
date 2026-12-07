package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type fakeCandidateRepo struct {
	gotQuery types.InvitationCandidateQuery
	rows     []types.InvitationCandidateRow
	total    int64
	err      error
}

func (f *fakeCandidateRepo) ListInvitationCandidates(
	_ context.Context, q types.InvitationCandidateQuery,
) ([]types.InvitationCandidateRow, int64, error) {
	f.gotQuery = q
	return f.rows, f.total, f.err
}

func TestInvitationCandidateService_PaginationAndKeywordGuards(t *testing.T) {
	repo := &fakeCandidateRepo{
		rows: []types.InvitationCandidateRow{
			{
				UserID:     "u-1",
				Username:   "zhangsan",
				Email:      "zhangsan@corp.test",
				RealName:   " 张三 ",
				RJName:     " 三哥 ",
				EmployeeNo: " 1001 ",
				Department: " 研发部 ",
				Pending:    true,
			},
		},
		total: 1,
	}
	svc := NewInvitationCandidateService(repo)

	got, total, err := svc.List(context.Background(), 7, "  张  ", 0, 999)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 1 || len(got) != 1 {
		t.Fatalf("unexpected result: total=%d len=%d", total, len(got))
	}
	if repo.gotQuery.TenantID != 7 || repo.gotQuery.Keyword != "张" ||
		repo.gotQuery.Offset != 0 || repo.gotQuery.Limit != InvitationCandidateMaxPageSize {
		t.Fatalf("unexpected repo query: %+v", repo.gotQuery)
	}
	if got[0].Name != "张三" || got[0].CompanyName != "三哥" ||
		got[0].EmployeeNo != "1001" || got[0].Department != "研发部" ||
		got[0].Status != types.InvitationCandidateStatusPending {
		t.Fatalf("unexpected projected DTO: %+v", got[0])
	}

	// Default pageSize when <= 0 and offset math for page 3.
	if _, _, err := svc.List(context.Background(), 7, "", 3, 0); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.gotQuery.Offset != 40 || repo.gotQuery.Limit != InvitationCandidateDefaultPageSize {
		t.Fatalf("unexpected page 3 query: %+v", repo.gotQuery)
	}

	// Overlong keyword (> 128 runes) rejected cleanly.
	tooLong := strings.Repeat("张", InvitationCandidateMaxKeywordRunes+1)
	if _, _, err := svc.List(context.Background(), 7, tooLong, 1, 20); !errors.Is(err, ErrInvitationCandidateKeywordTooLong) {
		t.Fatalf("expected ErrInvitationCandidateKeywordTooLong, got %v", err)
	}
}
