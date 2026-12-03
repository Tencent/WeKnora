package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestCSVResourceFailureUsesExistingTerminalPolicy(t *testing.T) {
	for _, cause := range []error{
		docparser.ErrCSVMarkdownTooLarge, fmt.Errorf("reader: %w", docparser.ErrCSVMarkdownTooLarge),
	} {
		ctx := types.WithTaskRetryMetadata(t.Context(), 0, 3)
		failure, message := knowledgeParseFailureState(ctx, cause, false)
		require.Equal(
			t,
			"parser_resource_limit",
			failure.Code,
			"typed CSV limits must use the existing permanent policy",
		)
		require.False(t, failure.AutoRetry)
		require.Equal(t, "split_document", failure.Action)
		require.Equal(t, "needs_attention", failure.State)
		require.NotContains(t, message, "reader:")
		knowledge := &types.Knowledge{ID: "document", TenantID: 7, FilePath: "original"}
		repo := &parseFailureRepository{current: &types.Knowledge{
			ID: knowledge.ID, TenantID: 7, FilePath: "original", ParseStatus: types.ParseStatusProcessing,
		}}
		svc := &knowledgeService{repo: repo}
		_, err := svc.recordKnowledgeParseFailure(ctx, knowledge, cause, false)
		require.ErrorIs(t, err, asynq.SkipRetry)
		require.ErrorIs(t, err, docparser.ErrCSVMarkdownTooLarge)
		require.Equal(t, 1, repo.writes)
		require.Equal(t, types.ParseStatusFailed, repo.current.ParseStatus)
	}
}

type csvTerminalTemporaryRepo struct {
	interfaces.TemporaryDocumentRepository
	document *types.TemporaryDocument
	saveErr  error
	message  string
	writes   int
}

func (r *csvTerminalTemporaryRepo) GetByID(context.Context, uint64, string) (*types.TemporaryDocument, error) {
	return r.document, nil
}

func (r *csvTerminalTemporaryRepo) MarkProcessing(context.Context, uint64, string, time.Time) error {
	return nil
}

func (r *csvTerminalTemporaryRepo) MarkFailed(ctx context.Context, tenant uint64, id, message string) error {
	if tenant != r.document.TenantID || id != r.document.ID {
		return errors.New("wrong attachment ownership")
	}
	r.writes++
	r.message = message
	return r.saveErr
}

type csvTerminalSource struct {
	interfaces.FileService
	cause error
}

func (s csvTerminalSource) GetFile(context.Context, string) (io.ReadCloser, error) {
	return nil, s.cause
}

func TestTemporaryDocumentCSVTerminalStateRequiresDurableSave(t *testing.T) {
	for _, saveFailure := range []bool{false, true} {
		t.Run(fmt.Sprint(saveFailure), func(t *testing.T) {
			options, err := json.Marshal(types.TemporaryDocumentCreateOptions{ParserEngine: "simple"})
			require.NoError(t, err)
			doc := &types.TemporaryDocument{
				ID: "doc", TenantID: 1, FileType: ".csv", FileName: "wide.csv", ResourceRef: "local://wide.csv",
				ProcessingOptions: options,
			}
			repo := &csvTerminalTemporaryRepo{document: doc}
			if saveFailure {
				repo.saveErr = errors.New("synthetic database unavailable")
			}
			data := []byte(strings.Repeat("x\n", 10000) + strings.Repeat(",", 9999) + "x\n")
			svc := &temporaryDocumentService{
				repo:          repo,
				fileService:   &stagingFileService{files: map[string][]byte{doc.ResourceRef: data}},
				tenantService: &stubTenantServiceForModelDelete{},
			}
			raw, err := json.Marshal(types.TemporaryDocumentTaskPayload{TenantID: 1, DocumentID: "doc"})
			require.NoError(t, err)
			ctx := types.WithTaskRetryMetadata(t.Context(), 0, 3)
			err = svc.Process(ctx, asynq.NewTask("temporary-document", raw))
			if saveFailure {
				require.ErrorIs(t, err, repo.saveErr, "failed terminal persistence must remain retryable")
				require.NotErrorIs(t, err, asynq.SkipRetry)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, 1, repo.writes, "permanent CSV rejection must be saved before retry is acknowledged")
			require.Contains(t, repo.message, "CSV conversion exceeds maximum Markdown size")
		})
	}
}

func TestTemporaryDocumentCSVTransientRetryAndFailureSave(t *testing.T) {
	for _, last := range []bool{false, true} {
		t.Run(fmt.Sprint(last), func(t *testing.T) {
			doc := &types.TemporaryDocument{ID: "doc", TenantID: 1, FileType: ".csv", ResourceRef: "local://file.csv"}
			repo := &csvTerminalTemporaryRepo{document: doc, saveErr: errors.New("synthetic failure save unavailable")}
			cause := errors.New(strings.Repeat("技术数据", 300))
			svc := &temporaryDocumentService{
				repo: repo, fileService: csvTerminalSource{cause: cause},
				tenantService: &stubTenantServiceForModelDelete{},
			}
			raw, err := json.Marshal(types.TemporaryDocumentTaskPayload{TenantID: 1, DocumentID: "doc"})
			require.NoError(t, err)
			retry := 0
			if last {
				retry = 3
			}
			err = svc.Process(
				types.WithTaskRetryMetadata(t.Context(), retry, 3),
				asynq.NewTask("temporary-document", raw),
			)
			if last {
				require.ErrorIs(t, err, repo.saveErr, "terminal save errors must not be acknowledged")
				require.Equal(t, 1, repo.writes)
				require.True(t, utf8.ValidString(repo.message))
				require.LessOrEqual(t, len(repo.message), 2000)
			} else {
				require.ErrorIs(t, err, cause)
				require.Zero(t, repo.writes, "a transient failure with retry budget must not become terminal")
			}
		})
	}
}

func TestCSVTerminalFailureNativeStores(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := syncdb.Open(t, dialect)
			require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.TemporaryDocument{}))
			ctx := types.WithTaskRetryMetadata(types.WithExecutionTenant(t.Context(), 7), 0, 3)
			knowledge := &types.Knowledge{
				ID: "csv-native-knowledge", TenantID: 7, FilePath: "original",
				ParseStatus: types.ParseStatusProcessing,
				Metadata:    types.JSON(`{"process_overrides":{"graph_enabled":false}}`),
			}
			repo := repository.NewKnowledgeRepository(db)
			require.NoError(t, repo.CreateKnowledge(ctx, knowledge))
			svc := &knowledgeService{repo: repo}
			_, err := svc.recordKnowledgeParseFailure(ctx, knowledge, docparser.ErrCSVMarkdownTooLarge, false)
			require.ErrorIs(
				t,
				err,
				asynq.SkipRetry,
				"native CSV rejection must persist terminal status before SkipRetry",
			)
			retained, err := repo.GetKnowledgeByID(ctx, 7, knowledge.ID)
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusFailed, retained.ParseStatus)
			require.Contains(t, string(retained.Metadata), "process_overrides")
			require.Contains(t, string(retained.Metadata), "parser_resource_limit")
			require.NotContains(t, string(retained.Metadata), "retry_scheduled")
			_, err = repo.GetKnowledgeByID(ctx, 8, knowledge.ID)
			require.ErrorIs(t, err, repository.ErrKnowledgeNotFound)

			options, err := json.Marshal(types.TemporaryDocumentCreateOptions{ParserEngine: "simple"})
			require.NoError(t, err)
			doc := &types.TemporaryDocument{
				ID: "csv-native-attachment", TenantID: 7, SessionID: "synthetic-session",
				ResourceRef: "local://wide.csv", FileName: "wide.csv", FileType: ".csv",
				Status: types.TemporaryDocumentStatusUploaded, ProcessingOptions: options,
				ExpiresAt: time.Now().Add(time.Hour),
			}
			temporaryRepo := repository.NewTemporaryDocumentRepository(db)
			require.NoError(t, temporaryRepo.Create(ctx, doc))
			data := []byte(strings.Repeat("x\n", 10000) + strings.Repeat(",", 9999) + "x\n")
			temporary := &temporaryDocumentService{
				repo:          temporaryRepo,
				fileService:   &stagingFileService{files: map[string][]byte{doc.ResourceRef: data}},
				tenantService: &stubTenantServiceForModelDelete{},
			}
			raw, err := json.Marshal(types.TemporaryDocumentTaskPayload{TenantID: 7, DocumentID: doc.ID})
			require.NoError(t, err)
			require.NoError(t, temporary.Process(ctx, asynq.NewTask("temporary-document", raw)))
			stored, err := temporaryRepo.GetByID(ctx, 7, doc.ID)
			require.NoError(t, err)
			require.Equal(t, types.TemporaryDocumentStatusFailed, stored.Status)
			require.Contains(t, stored.ErrorMessage, "CSV conversion exceeds maximum Markdown size")
			require.Empty(t, stored.Content)
			foreign, err := temporaryRepo.GetByID(ctx, 8, doc.ID)
			require.NoError(t, err)
			require.Nil(t, foreign)
		})
	}
}
