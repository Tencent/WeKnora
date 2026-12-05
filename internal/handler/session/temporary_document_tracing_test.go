package session

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

type uploadTraceRepo struct {
	interfaces.TemporaryDocumentRepository
	document   *types.TemporaryDocument
	workerSpan trace.SpanContext
	content    string
}

func (r *uploadTraceRepo) Create(_ context.Context, document *types.TemporaryDocument) error {
	r.document = document
	return nil
}

func (r *uploadTraceRepo) GetByID(
	ctx context.Context, tenantID uint64, documentID string,
) (*types.TemporaryDocument, error) {
	r.workerSpan = trace.SpanContextFromContext(ctx)
	if r.document.TenantID == tenantID && r.document.ID == documentID {
		return r.document, nil
	}
	return nil, nil
}

func (*uploadTraceRepo) MarkProcessing(context.Context, uint64, string, time.Time) error {
	return nil
}

func (r *uploadTraceRepo) MarkReady(
	_ context.Context, _ uint64, _, content string, _, _, _ types.JSON, _, _ int, _ time.Time,
) error {
	r.content = content
	return nil
}

type uploadTraceFiles struct {
	interfaces.FileService
	data []byte
}

func (f *uploadTraceFiles) SaveBytes(_ context.Context, data []byte, _ uint64, _ string, _ bool) (string, error) {
	f.data = data
	return "local://report.csv", nil
}

func (f *uploadTraceFiles) GetFile(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.data)), nil
}

type uploadTraceTenants struct{ interfaces.TenantService }

func (uploadTraceTenants) GetTenantByID(context.Context, uint64) (*types.Tenant, error) {
	return nil, nil
}

type uploadTraceQueue struct{ task *asynq.Task }

func (q *uploadTraceQueue) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.task = task
	return &asynq.TaskInfo{}, nil
}

func TestUploadTemporaryDocumentPropagatesTraceToWorker(t *testing.T) {
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(sink.Close)
	for _, tc := range []struct {
		name     string
		enabled  bool
		upstream string
	}{
		{name: "shared_chat_trace", enabled: true, upstream: "00-12345678901234567890123456789012-1234567890123456-01"},
		{name: "upload_without_incoming_trace", enabled: true},
		{name: "disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := langfuse.LoadConfigFromEnv()
			cfg.Enabled, cfg.Host = tc.enabled, sink.URL
			cfg.PublicKey, cfg.SecretKey, cfg.SampleRate = "test", "test", 1
			manager, err := langfuse.Init(cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, manager.Shutdown(context.Background())) })

			repo, queue := &uploadTraceRepo{}, &uploadTraceQueue{}
			documents := service.NewTemporaryDocumentService(
				repo, &uploadTraceFiles{}, nil, nil, nil, nil, uploadTraceTenants{}, queue, nil,
			)
			handler := &Handler{sessionService: engineTestSessions{}, temporaryDocuments: documents}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(types.TenantIDContextKey.String(), uint64(7))
				c.Next()
			}, langfuse.GinMiddleware())

			var uploadSpan, chatSpan trace.SpanContext
			router.POST("/api/v1/sessions/:session_id/attachments", func(c *gin.Context) {
				uploadSpan = trace.SpanContextFromContext(c.Request.Context())
				handler.UploadTemporaryDocument(c)
			})
			router.POST("/api/v1/agent-chat/:session_id", func(c *gin.Context) {
				chatSpan = trace.SpanContextFromContext(c.Request.Context())
				c.Status(http.StatusOK)
			})
			router.GET("/api/v1/sessions/:session_id/attachments/:attachment_id", func(c *gin.Context) {
				require.False(t, trace.SpanContextFromContext(c.Request.Context()).IsValid())
				c.Status(http.StatusOK)
			})

			const csv = "name,value\nexample,1\n"
			body := &bytes.Buffer{}
			form := multipart.NewWriter(body)
			part, err := form.CreateFormFile("file", "report.csv")
			require.NoError(t, err)
			_, err = io.WriteString(part, csv)
			require.NoError(t, err)
			require.NoError(t, form.Close())
			upload := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/session-1/attachments", body)
			upload.Header.Set("Content-Type", form.FormDataContentType())
			upload.Header.Set("traceparent", tc.upstream)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, upload)
			require.Equal(t, http.StatusAccepted, response.Code)
			require.NotNil(t, queue.task)
			require.Equal(t, types.TypeTemporaryDocumentProcess, queue.task.Type())

			mux := asynq.NewServeMux()
			mux.Use(langfuse.AsynqMiddleware())
			mux.HandleFunc(types.TypeTemporaryDocumentProcess, documents.Process)
			task := asynq.NewTask(queue.task.Type(), bytes.Clone(queue.task.Payload()))
			require.NoError(t, mux.ProcessTask(context.Background(), task))
			require.Equal(t, csv, repo.content)
			require.Equal(t, tc.enabled, repo.workerSpan.IsValid())

			if tc.enabled {
				require.True(t, uploadSpan.IsValid(),
					"multipart attachment upload has no trace while its worker starts a standalone trace")
				require.Equal(t, uploadSpan.TraceID(), repo.workerSpan.TraceID(),
					"attachment worker started a different trace from the upload")
				require.NotEqual(t, uploadSpan.SpanID(), repo.workerSpan.SpanID())
			} else {
				require.NotContains(t, string(task.Payload()), "lf_")
			}

			if tc.upstream != "" {
				chat := httptest.NewRequest(http.MethodPost, "/api/v1/agent-chat/session-1", nil)
				chat.Header.Set("traceparent", tc.upstream)
				router.ServeHTTP(httptest.NewRecorder(), chat)
				require.Equal(t, chatSpan.TraceID(), repo.workerSpan.TraceID())
			}
			poll := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/session-1/attachments/"+repo.document.ID, nil)
			poll.Header.Set("traceparent", tc.upstream)
			router.ServeHTTP(httptest.NewRecorder(), poll)
		})
	}
}
