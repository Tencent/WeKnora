package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func requireNameRejected(t *testing.T, err error) {
	t.Helper()
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, http.StatusBadRequest, appErr.HTTPCode)
}

func TestExistingLongKnowledgeBaseNameRemainsEditable(t *testing.T) {
	repo := newFakeKBRepo()
	svc := newPR3KBService(repo, &fakeRegistry{registered: map[string]struct{}{}}, &fakeOwnership{})
	name := strings.Repeat("文", 256)
	repo.rows["legacy"] = &types.KnowledgeBase{ID: "legacy", TenantID: 1, Name: name}
	updated, err := svc.UpdateKnowledgeBase(ctxWithTenant(1), "legacy", name, "new description", nil, nil)
	require.NoError(t, err)
	require.Equal(t, name, updated.Name)
	require.Equal(t, "new description", updated.Description)
}

func TestKnowledgeTitleUpdateRejectsOversizedValue(t *testing.T) {
	f := newDocumentWriteFixture(t)
	err := f.svc.UpdateKnowledge(f.ctx, &types.Knowledge{ID: "doc", Title: strings.Repeat("文", 256)})
	requireNameRejected(t, err)
	require.Zero(t, f.repo.writes)
	stored, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, "original", stored.Title)
	require.NoError(t, f.svc.UpdateKnowledge(f.ctx, &types.Knowledge{ID: "doc", Title: strings.Repeat("文", 255)}))
}

func TestUploadedNameLengthErrorIsPermanentItemValidation(t *testing.T) {
	repo := &createKnowledgeFileRepoStub{}
	files := &createKnowledgeFileServiceStub{}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   files,
	}
	_, err := svc.CreateKnowledgeFromFile(newCreateKnowledgeFileContext(), "kb-1",
		newMultipartFileHeader(t, strings.Repeat("文", 252)+".txt", "body"), nil, nil, "", nil, "notion", nil)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrValidation, appErr.Code)
	require.Equal(t, http.StatusBadRequest, appErr.HTTPCode)
	require.Zero(t, repo.createCalls)
	require.Zero(t, files.saveCalls)
	for _, streaming := range []bool{false, true} {
		h := newIngestAckHarness(t, streaming)
		h.sink.failure = err
		require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
		log := h.syncLogRepo.logs[h.syncLogID]
		require.Equal(t, types.SyncLogStatusPartial, log.Status)
		require.Equal(t, 2, log.ItemsCreated)
		require.Equal(t, 1, log.ItemsFailed)
		cursor, cursorErr := h.ds.ParseSyncCursor()
		require.NoError(t, cursorErr)
		require.Equal(t, 3, ingestAckOffset(cursor))
		result, resultErr := log.ParseResult()
		require.NoError(t, resultErr)
		require.Len(t, result.Errors, 1)
		require.Contains(t, result.Errors[0].Message, "length")
	}
}

func TestKnowledgeBaseNameLengthIsCheckedInCharacters(t *testing.T) {
	repo := newFakeKBRepo()
	svc := newPR3KBService(repo, &fakeRegistry{registered: map[string]struct{}{}}, &fakeOwnership{})

	_, err := svc.CreateKnowledgeBase(ctxWithTenant(1), &types.KnowledgeBase{
		ID: "too-long", Name: strings.Repeat("文", 256), Type: types.KnowledgeBaseTypeDocument,
	})
	requireNameRejected(t, err)
	require.Empty(t, repo.rows)

	created, err := svc.CreateKnowledgeBase(ctxWithTenant(1), &types.KnowledgeBase{
		ID: "at-limit", Name: strings.Repeat("文", 255), Type: types.KnowledgeBaseTypeDocument,
	})
	require.NoError(t, err)

	_, err = svc.UpdateKnowledgeBase(ctxWithTenant(1), created.ID, strings.Repeat("a", 256), "", nil, nil)
	requireNameRejected(t, err)
	require.Equal(t, strings.Repeat("文", 255), repo.rows[created.ID].Name)
}

// The stored filename, including the appended ".md", must fit.
func TestManualKnowledgeRejectsTitleWhoseFileNameWouldOverflow(t *testing.T) {
	f := newDocumentWriteFixture(t)
	ctx := context.WithValue(f.ctx, types.TenantIDContextKey, uint64(7))
	draft := func(title string) *types.ManualKnowledgePayload {
		return &types.ManualKnowledgePayload{Title: title, Content: "body", Status: types.ManualKnowledgeStatusDraft}
	}
	countRows := func() int64 {
		var n int64
		require.NoError(t, f.db.Model(&types.Knowledge{}).Count(&n).Error)
		return n
	}
	before := countRows()

	_, err := f.svc.CreateKnowledgeFromManual(ctx, "kb", draft(strings.Repeat("文", 253)), "")
	requireNameRejected(t, err)
	require.Equal(t, before, countRows())

	created, err := f.svc.CreateKnowledgeFromManual(ctx, "kb", draft(strings.Repeat("文", 252)), "")
	require.NoError(t, err)
	require.Len(t, []rune(created.FileName), 255)

	_, err = f.svc.UpdateManualKnowledge(ctx, "doc", draft(strings.Repeat("文", 253)))
	requireNameRejected(t, err)
	require.Zero(t, f.repo.writes)
	stored, err := f.repo.GetKnowledgeByID(ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, "original", stored.Title)
}

func TestUploadedKnowledgeNameUsesFinalStoredValue(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fileName string
		custom   string
		wantErr  bool
	}{
		{"trimmed original fits", " " + strings.Repeat("a", 251) + ".txt", "", false},
		{"custom folder excluded", "fixture.txt", "folder/" + strings.Repeat("文", 251) + ".txt", false},
		{"original overflows", strings.Repeat("a", 252) + ".txt", "", true},
		{"custom overflows", "fixture.txt", "folder/" + strings.Repeat("文", 252) + ".txt", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &createKnowledgeFileRepoStub{}
			files := &createKnowledgeFileServiceStub{}
			tasks := &createKnowledgeTaskEnqueuerStub{}
			svc := &knowledgeService{
				repo:      repo,
				kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
				fileSvc:   files,
				task:      tasks,
			}
			got, err := svc.CreateKnowledgeFromFile(newCreateKnowledgeFileContext(), "kb-1",
				newMultipartFileHeader(t, tc.fileName, "body"), nil, nil, tc.custom, nil, "", nil)
			if tc.wantErr {
				requireNameRejected(t, err)
				require.Zero(t, repo.createCalls)
				require.Zero(t, files.saveCalls)
				require.Zero(t, tasks.calls)
				return
			}
			require.NoError(t, err)
			require.Len(t, []rune(got.FileName), 255)
			require.Equal(t, got.FileName, got.Title)
			require.Equal(t, 1, repo.createCalls)
		})
	}
}

func TestManualKnowledgeFileNameBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		title   string
		wantErr bool
	}{
		{"appended suffix fits", strings.Repeat("文", 252), false},
		{"appended suffix overflows", strings.Repeat("文", 253), true},
		{"existing suffix fits", strings.Repeat("文", 252) + ".md", false},
		{"existing suffix overflows", strings.Repeat("文", 253) + ".md", true},
		{"uppercase suffix fits", strings.Repeat("文", 252) + ".MD", false},
	} {
		for _, operation := range []string{"create", "update"} {
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				f := newDocumentWriteFixture(t)
				ctx := context.WithValue(f.ctx, types.TenantIDContextKey, uint64(7))
				payload := &types.ManualKnowledgePayload{Title: tc.title, Content: "body", Status: "draft"}
				var got *types.Knowledge
				var err error
				if operation == "create" {
					got, err = f.svc.CreateKnowledgeFromManual(ctx, "kb", payload, "")
				} else {
					got, err = f.svc.UpdateManualKnowledge(ctx, "doc", payload)
				}
				if tc.wantErr {
					requireNameRejected(t, err)
					require.Zero(t, f.repo.writes)
					return
				}
				require.NoError(t, err)
				require.Equal(t, tc.title, got.Title)
				require.Len(t, []rune(got.FileName), 255)
			})
		}
	}
}
