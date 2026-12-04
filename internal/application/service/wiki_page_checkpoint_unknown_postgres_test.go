package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type checkpointClientInterface interface{ chat.Chat }

type checkpointClientFailure struct {
	checkpointClientInterface
	fault *atomic.Bool
}

func (c checkpointClientFailure) Chat(
	ctx context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	result, err := c.checkpointClientInterface.Chat(ctx, messages, opts)
	if err == nil && c.fault.Load() {
		return nil, errors.New("synthetic client decoding timeout after successful generation")
	}
	return result, err
}

func TestWikiPageCheckpointPostgresUnknownPaidResults(t *testing.T) {
	for _, mode := range []string{
		"sent_timeout", "response_interrupted", "client_exception",
		"ledger_terminal_failed", "checkpoint_save_failed", "gateway_503",
	} {
		t.Run(mode, func(t *testing.T) {
			f := wikiCheckpointFixture(t)
			var calls atomic.Int64
			var fault atomic.Bool
			fault.Store(true)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				calls.Add(1)
				w.Header().Set("X-Request-ID", "unknown-paid-evidence")
				if fault.Load() && mode == "gateway_503" {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = io.WriteString(w, `{"error":"upstream result unknown"}`)
					return
				}
				if fault.Load() && mode == "sent_timeout" {
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
					return
				}
				if fault.Load() && mode == "response_interrupted" {
					w.Header().Set("Content-Length", "1000")
					_, _ = io.WriteString(w, `{"content":"partial`)
					return
				}
				_, _ = io.WriteString(w, checkpointPaidResponse)
			}))
			defer provider.Close()
			svc, model := checkpointTestComposition(f.DB, provider)
			recording := model.(*legacyGuardedChat).inner.(*usageRecordingChat)
			if mode == "sent_timeout" {
				recording.inner.(*checkpointProviderChat).client.Timeout = 150 * time.Millisecond
			}
			if mode == "client_exception" {
				recording.inner = checkpointClientFailure{checkpointClientInterface: recording.inner, fault: &fault}
			}
			if mode == "ledger_terminal_failed" {
				require.NoError(t, f.DB.Exec(`CREATE FUNCTION refuse_paid_terminal() RETURNS trigger
 LANGUAGE plpgsql AS $$
 BEGIN IF NEW.response_received_at IS NOT NULL AND NEW.metadata->>'wiki_page_slug'='concept/unknown-paid'
 THEN RAISE EXCEPTION 'synthetic terminal storage failure'; END IF; RETURN NEW; END $$;
 CREATE TRIGGER refuse_paid_terminal BEFORE UPDATE ON physical_model_calls
 FOR EACH ROW EXECUTE FUNCTION refuse_paid_terminal()`).Error)
			}
			if mode == "checkpoint_save_failed" {
				require.NoError(t, f.DB.Exec(`CREATE FUNCTION refuse_paid_checkpoint() RETURNS trigger
 LANGUAGE plpgsql AS $$
 BEGIN IF NEW.state='generated' AND NEW.page_slug='concept/unknown-paid'
 THEN RAISE EXCEPTION 'synthetic checkpoint storage failure'; END IF; RETURN NEW; END $$;
 CREATE TRIGGER refuse_paid_checkpoint BEFORE UPDATE ON wiki_generation_checkpoints
 FOR EACH ROW EXECUTE FUNCTION refuse_paid_checkpoint()`).Error)
			}
			repo := svc.wikiService.(*wikiPageService).repo
			err := checkpointReduce(checkpointSourceContext(t, repo), t, svc, model, "concept/unknown-paid")
			require.ErrorIs(t, err, physicalcall.ErrOutcomeUnknown)
			require.EqualValues(t, 1, calls.Load(), "internal retries must not replay a paid/unknown call")
			fault.Store(false)
			// New service/recorder owners model document recovery and worker retry.
			for range 3 {
				restarted, restartedModel := checkpointTestComposition(f.DB, provider)
				ctx := checkpointSourceContext(t, restarted.wikiService.(*wikiPageService).repo)
				require.ErrorIs(t, checkpointReduce(ctx, t, restarted, restartedModel, "concept/unknown-paid"),
					repository.ErrWikiCheckpointBusy)
			}
			require.NoError(t, f.DB.Exec(`UPDATE wiki_generation_checkpoints SET updated_at=now()-interval '1 hour'
 WHERE page_slug='concept/unknown-paid'`).Error)
			require.ErrorIs(t,
				checkpointReduce(checkpointSourceContext(t, repo), t, svc, model, "concept/unknown-paid"),
				repository.ErrWikiCheckpointBusy)
			require.EqualValues(t, 1, calls.Load(), "stale unknown work must not be reclaimed for paid replay")
			var retained struct{ State, LastErrorClass string }
			require.NoError(t, f.DB.Table("wiki_generation_checkpoints").
				Where("page_slug=?", "concept/unknown-paid").Take(&retained).Error)
			require.Equal(t, "generating", retained.State)
			require.Equal(t, "generation_result_unresolved", retained.LastErrorClass)
			// The barrier is per operation. Other pages continue normally.
			require.NoError(t, checkpointReduce(checkpointSourceContext(t, repo), t, svc, model, "concept/healthy"))
			require.EqualValues(t, 2, calls.Load())
			require.NoError(t, checkpointReduce(checkpointSourceContext(t, repo), t, svc, model, "concept/healthy"))
			require.EqualValues(t, 2, calls.Load(), "already committed pages must not regenerate")
		})
	}
}

func TestWikiPageCheckpointPostgresConfirmedPreSendRetry(t *testing.T) {
	f := wikiCheckpointFixture(t)
	var calls, dials atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		_, _ = io.WriteString(w, checkpointPaidResponse)
	}))
	defer provider.Close()
	svc, model := checkpointTestComposition(f.DB, provider)
	inner := model.(*legacyGuardedChat).inner.(*usageRecordingChat).inner.(*checkpointProviderChat)
	transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if dials.Add(1) == 1 {
			return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("synthetic connection refused")}
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	defer transport.CloseIdleConnections()
	inner.client.Transport = physicalcall.Transport{Base: transport}
	repo := svc.wikiService.(*wikiPageService).repo
	require.NoError(t, checkpointReduce(checkpointSourceContext(t, repo), t, svc, model, "concept/safe-retry"))
	require.EqualValues(t, 1, calls.Load())
	var unsent, successful int64
	require.NoError(t, f.DB.Table("physical_model_calls").Where("outcome='request_not_sent'").Count(&unsent).Error)
	require.NoError(t, f.DB.Table("physical_model_calls").Where("outcome='http_success'").Count(&successful).Error)
	require.EqualValues(t, 1, unsent)
	require.EqualValues(t, 1, successful)
}

func TestWikiPageCheckpointPostgresTransientPersistence(t *testing.T) {
	for _, store := range []string{"physical", "checkpoint"} {
		t.Run(store, func(t *testing.T) {
			f := wikiCheckpointFixture(t)
			var calls atomic.Int64
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				calls.Add(1)
				_, _ = io.WriteString(w, checkpointPaidResponse)
			}))
			defer provider.Close()
			table, condition := "physical_model_calls", "NEW.response_received_at IS NOT NULL"
			if store == "checkpoint" {
				table, condition = "wiki_generation_checkpoints", "NEW.state='generated'"
			}
			require.NoError(t, f.DB.Exec(`CREATE SEQUENCE transient_write_attempt;
 CREATE FUNCTION transient_write_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF `+condition+
				` AND nextval('transient_write_attempt')=1 THEN RAISE EXCEPTION 'synthetic transient storage failure';
 END IF; RETURN NEW; END $$; CREATE TRIGGER transient_write_failure BEFORE UPDATE ON `+table+
				` FOR EACH ROW EXECUTE FUNCTION transient_write_failure()`).Error)
			svc, model := checkpointTestComposition(f.DB, provider)
			repo := svc.wikiService.(*wikiPageService).repo
			require.NoError(t, checkpointReduce(checkpointSourceContext(t, repo), t, svc, model, "concept/transient"))
			require.EqualValues(t, 1, calls.Load(), "storage retry must reuse the same generated result")
			var known int64
			require.NoError(t, f.DB.Table("physical_model_calls").
				Where("input_tokens=10 AND output_tokens=3").Count(&known).Error)
			require.EqualValues(t, 1, known, "known provider usage must survive a transient terminal write failure")
			require.NoError(t, checkpointReduce(checkpointSourceContext(t, repo), t, svc, model, "concept/transient"))
			require.EqualValues(t, 1, calls.Load())
			// A real source update must remain eligible for normal generation.
			require.NoError(t, f.DB.Exec(`UPDATE chunks SET content_revision=content_revision+1,
 content='Synthetic genuinely updated source facts' WHERE knowledge_id='public-two-doc'`).Error)
			// Use the normal source-selection workflow, which excludes stale
			// page provenance before regenerating from verified current inputs.
			t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION", "true")
			t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
			t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_ACTIVE_FILE", "")
			require.True(t, repository.WikiDocumentSelectionForKB("public-two"))
			updated, selection, err := repository.BeginWikiDocumentGeneration(fixture.Web("A", 1), repo, "public-two")
			require.NoError(t, err)
			require.Equal(t, 1, selection.IsolatedPages)
			require.NoError(t,
				checkpointReduce(repository.WithWikiRecoveryBatch(updated), t, svc, model, "concept/transient"))
			require.EqualValues(t, 2, calls.Load())
		})
	}
}

const checkpointPaidResponse = `{"content":"SUMMARY: Current source\n\nGenerated current source facts",` +
	`"finish_reason":"stop","usage":{"prompt_tokens":10,"completion_tokens":3}}`

func TestWikiPageCheckpointPostgresEnableAfterUnknownPhysicalCall(t *testing.T) {
	f := wikiCheckpointFixture(t)
	t.Setenv("KNOWHUB_WIKI_PAGE_RECOVERY", "0")
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer provider.Close()
	svc, model := checkpointTestComposition(f.DB, provider)
	model.(*legacyGuardedChat).inner.(*usageRecordingChat).inner.(*checkpointProviderChat).
		client.Timeout = 150 * time.Millisecond
	repo := svc.wikiService.(*wikiPageService).repo
	require.ErrorIs(t,
		checkpointReduce(checkpointSourceContext(t, repo), t, svc, model, "concept/staged-unknown"),
		physicalcall.ErrOutcomeUnknown)
	require.EqualValues(t, 1, calls.Load())
	t.Setenv("KNOWHUB_WIKI_PAGE_RECOVERY", "1")
	restarted, restartedModel := checkpointTestComposition(f.DB, provider)
	require.ErrorIs(t,
		checkpointReduce(checkpointSourceContext(t, repo), t, restarted, restartedModel, "concept/staged-unknown"),
		physicalcall.ErrOutcomeUnknown)
	var retained struct{ State, LastErrorClass string }
	require.NoError(t, f.DB.Table("wiki_generation_checkpoints").Take(&retained).Error)
	require.Equal(t, "generating", retained.State)
	require.Equal(t, "generation_result_unresolved", retained.LastErrorClass)
	require.NoError(t, f.DB.Exec(
		"UPDATE wiki_generation_checkpoints SET updated_at=now()-interval '1 hour'",
	).Error)
	require.ErrorIs(t,
		checkpointReduce(checkpointSourceContext(t, repo), t, restarted, restartedModel, "concept/staged-unknown"),
		repository.ErrWikiCheckpointBusy)
	require.EqualValues(t, 1, calls.Load(), "enabling recovery must not replay a physical-only unknown result")
}
