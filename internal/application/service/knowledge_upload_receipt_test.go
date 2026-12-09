package service

import (
	"context"
	"net/http"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCaptureUploadReceiptReconcilesDuplicateAndKeepsOriginalMetadata(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:?_foreign_keys=on"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeTag{}, &types.KnowledgeTagRelation{}))
	require.NoError(t, db.Exec("CREATE TABLE users (id TEXT PRIMARY KEY); INSERT INTO users VALUES ('first'), ('second')").Error)
	require.NoError(t, db.Exec("CREATE TABLE knowledge_bases (id TEXT PRIMARY KEY); INSERT INTO knowledge_bases VALUES ('kb'), ('other-kb')").Error)
	schema, err := os.ReadFile("../../../migrations/sqlite/000060_knowledge_upload_receipts.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(schema)).Error)

	repo := repository.NewKnowledgeRepository(db)
	files := &createKnowledgeFileServiceStub{}
	tasks := &createKnowledgeTaskEnqueuerStub{}
	svc := &knowledgeService{
		repo:       repo,
		kbService:  &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb", TenantID: 1}},
		tenantRepo: &createDocumentTenantRepo{tenant: &types.Tenant{ID: 1}},
		fileSvc:    files,
		task:       tasks,
	}
	caller := func(user string) context.Context {
		return types.WithPrincipal(newCreateKnowledgeFileContext(),
			types.Principal{Type: types.PrincipalWebUser, ID: user})
	}
	upload := func(user, uploadID, name, contents string) (*types.Knowledge, error) {
		return svc.CreateKnowledgeFromFile(caller(user), "kb", newMultipartFileHeader(t, name, contents),
			map[string]string{types.CaptureUploadIDKey: uploadID, "owner_metadata": user},
			nil, "", nil, "api", nil)
	}
	lookup := func(ctx context.Context, kbID, uploadID string) []*types.Knowledge {
		rows, total, err := repo.ListPagedKnowledgeByKnowledgeBaseID(ctx, 1, kbID,
			&types.Pagination{Page: 1, PageSize: 10}, types.KnowledgeListFilter{CaptureUploadID: uploadID})
		require.NoError(t, err)
		require.EqualValues(t, len(rows), total)
		return rows
	}

	first, err := upload("first", "first-upload", "original.txt", "same file")
	require.NoError(t, err)
	require.Len(t, lookup(caller("first"), "kb", "first-upload"), 1)

	duplicate, err := upload("second", "second-upload", "renamed.txt", "same file")
	var duplicateErr *types.DuplicateKnowledgeError
	require.ErrorAs(t, err, &duplicateErr)
	require.Equal(t, first.ID, duplicate.ID)
	require.Equal(t, 1, files.saveCalls)
	require.Equal(t, 1, tasks.calls)

	// The client that lost the duplicate response can resolve it by upload ID
	// alone, even though the stored filename and metadata belong to the first upload.
	rows := lookup(caller("second"), "kb", "second-upload")
	require.Len(t, rows, 1)
	require.Equal(t, first.ID, rows[0].ID)
	require.Equal(t, "original.txt", rows[0].FileName)
	require.JSONEq(t, `{"capture_upload_id":"first-upload","owner_metadata":"first"}`, string(rows[0].Metadata))
	require.Empty(t, lookup(caller("first"), "kb", "second-upload"))
	require.Empty(t, lookup(caller("second"), "other-kb", "second-upload"))
	require.Empty(t, lookup(types.WithPrincipal(caller("second"), types.Principal{
		Type: types.PrincipalAPITenant, ID: "second",
	}), "kb", "second-upload"))

	_, err = upload("second", "second-upload", "renamed.txt", "same file")
	require.ErrorAs(t, err, &duplicateErr)
	_, err = upload("second", "second-upload", "different.txt", "different file")
	require.ErrorIs(t, err, types.ErrCaptureUploadIDConflict)
	require.Equal(t, 1, files.deleteCalls)
	require.Equal(t, 1, tasks.calls)
	var count int64
	require.NoError(t, db.Model(&types.Knowledge{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	_, err = upload("second", "failed-upload", "video.mp4", "unsupported")
	require.Error(t, err)
	require.Empty(t, lookup(caller("second"), "kb", "failed-upload"))

	other, err := upload("first", "second-upload", "different.txt", "different file")
	require.NoError(t, err)
	require.Equal(t, other.ID, lookup(caller("first"), "kb", "second-upload")[0].ID)
	require.Equal(t, first.ID, lookup(caller("second"), "kb", "second-upload")[0].ID)

	notePayload := &types.ManualKnowledgePayload{
		Title: "Saved answer", Content: "The original answer", Status: types.ManualKnowledgeStatusPublish,
		CaptureUploadID: "answer-save",
	}
	beforeNote := tasks.calls
	note, err := svc.CreateKnowledgeFromManual(caller("first"), "kb", notePayload, "api")
	require.NoError(t, err)
	_, err = svc.CreateKnowledgeFromManual(caller("first"), "kb", notePayload, "api")
	conflict, ok := werrors.IsAppError(err)
	require.True(t, ok)
	require.Equal(t, http.StatusConflict, conflict.HTTPCode)
	require.Equal(t, beforeNote+1, tasks.calls)
	receipts := lookup(caller("first"), "kb", "answer-save")
	require.Len(t, receipts, 1)
	require.Equal(t, note.ID, receipts[0].ID)
	require.Empty(t, lookup(caller("second"), "kb", "answer-save"))

	t.Setenv("SSRF_WHITELIST", "documents.example")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	for _, source := range []string{"article", "document.txt"} {
		t.Run(source, func(t *testing.T) {
			createLink := func(user, id string) (*types.Knowledge, error) {
				ctx := types.WithCaptureUploadID(caller(user), id)
				return svc.CreateKnowledgeFromURL(ctx, "kb", "https://documents.example/"+source,
					"", "", nil, "", nil, "api", nil)
			}
			// Use separate IDs for each URL and each participating caller.
			firstID, secondID := "link-first-"+source[:3], "link-second-"+source[:3]
			newLink, err := createLink("first", firstID)
			require.NoError(t, err)
			repeated, err := createLink("second", secondID)
			require.ErrorAs(t, err, &duplicateErr)
			require.Equal(t, newLink.ID, repeated.ID)
			require.Equal(t, newLink.ID, lookup(caller("first"), "kb", firstID)[0].ID)
			require.Equal(t, newLink.ID, lookup(caller("second"), "kb", secondID)[0].ID)
			require.Empty(t, lookup(caller("first"), "kb", secondID))
		})
	}
}
