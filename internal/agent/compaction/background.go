package compaction

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// Background holds one speculative summary per conversation. Only the summary
// and a fingerprint survive preparation. Replay still comes from the database.
type Background struct {
	mu      sync.Mutex
	jobs    map[conversation]*job
	running int
}

const (
	preparePercent = 65 // of the normal compaction threshold, not of the full window
	maxPreparing   = 4
	maxEntries     = 128
	prepareLimit   = 5 * time.Minute
	summaryTTL     = time.Hour
)

type conversation struct {
	caller                                    types.Caller
	tenant, sessionTenant, apiKey             uint64
	owner, principal, visitor, agent, session string
}

type selection struct {
	modelID, modelName string
	settings           Settings
}

func (c *Compactor) selection() selection {
	return selection{c.chatModel.GetModelID(), c.chatModel.GetModelName(), c.settings}
}

type job struct {
	selection selection
	cancel    context.CancelFunc
	expiry    *time.Timer
	ready     *candidate
}

type candidate struct {
	cut    int
	prefix [sha256.Size]byte
	result *Result
}

// BackgroundTurn belongs to the round driver. Only the store is shared with
// the worker. A failed precompute is not retried at every model boundary.
type BackgroundTurn struct {
	store  *Background
	key    conversation
	c      *Compactor
	job    *job
	tried  bool
	detach func() bool
}

// Begin joins an earlier turn's work only for the same model and budgets.
func (b *Background) Begin(ctx context.Context, c *Compactor, sessionID string) *BackgroundTurn {
	if b == nil || c == nil || !c.settings.Enabled || sessionID == "" {
		return nil
	}
	// Shared agents can execute in a different tenant. API keys and embed
	// visitors can share a user ID, so keep the authenticated scope as well.
	principal, _ := types.PrincipalFromContext(ctx)
	key := conversation{
		caller: types.CallerFromContext(ctx), owner: types.SessionOwnerIDFromContext(ctx),
		apiKey:    types.TaskInitiatorFromContext(ctx).APIKeyID,
		principal: principal.StorageID(), visitor: types.EmbedVisitorIDFromContext(ctx),
		agent: types.ModelActivityFromContext(ctx).AgentID, session: sessionID,
	}
	key.tenant, _ = types.TenantIDFromContext(ctx)
	key.sessionTenant, _ = types.SessionTenantIDFromContext(ctx)
	if key.caller.TenantID == 0 || key.tenant == 0 || key.sessionTenant == 0 || key.owner == "" || key.agent == "" {
		return nil
	}
	model := c.selection()
	b.mu.Lock()
	defer b.mu.Unlock()
	if j := b.jobs[key]; j != nil && j.selection != model {
		b.remove(key, j)
	}
	return &BackgroundTurn{store: b, key: key, c: c, job: b.jobs[key]}
}

// remove runs under b.mu. An expired or cancelled worker must never affect
// a replacement for the same conversation.
func (b *Background) remove(key conversation, j *job) *candidate {
	if j == nil || b.jobs[key] != j {
		return nil
	}
	delete(b.jobs, key)
	if j.cancel != nil {
		j.cancel()
	}
	if j.expiry != nil {
		j.expiry.Stop()
	}
	ready := j.ready
	j.ready = nil
	return ready
}

// Finish lets preparation outlive a successful HTTP request, never a stopped,
// suspended or failed turn.
func (t *BackgroundTurn) Finish(completed bool) {
	if t == nil {
		return
	}
	if t.detach != nil && !t.detach() {
		completed = false
	}
	if !completed {
		t.store.mu.Lock()
		t.store.remove(t.key, t.job)
		t.store.mu.Unlock()
	}
}

// MaybePrepare overlaps summarization with the live turn. Above the normal
// threshold the foreground already needs a result and must never wait here.
func (t *BackgroundTurn) MaybePrepare(ctx context.Context, messages []chat.Message, tokens int) {
	if t == nil || t.tried || t.job != nil || ctx.Err() != nil {
		return
	}
	threshold := t.c.settings.Threshold()
	if tokens*100 < threshold*preparePercent || tokens > threshold {
		return
	}
	t.tried = true
	b, key := t.store, t.key
	model := t.c.selection()
	b.mu.Lock()
	if b.jobs[key] != nil || b.running >= maxPreparing || len(b.jobs) >= maxEntries {
		b.mu.Unlock()
		return
	}
	if b.jobs == nil {
		b.jobs = make(map[conversation]*job)
	}
	work, cancel := context.WithTimeout(types.WithBackgroundTask(context.WithoutCancel(ctx)), prepareLimit)
	j := &job{selection: model, cancel: cancel}
	b.jobs[key] = j
	b.running++
	b.mu.Unlock()
	t.job = j
	t.detach = context.AfterFunc(ctx, cancel)
	worker := *t.c
	worker.speculative = true
	worker.estimator = t.c.estimator.Unscaled()
	worker.estimator.SetScale(t.c.estimator.Scale())
	snapshot := snapshotMessages(messages)
	go func() {
		defer cancel()
		ready := worker.precompute(work, snapshot)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.running--
		if b.jobs[key] != j {
			return
		}
		if ready == nil || work.Err() != nil {
			b.remove(key, j)
			return
		}
		j.cancel, j.ready = nil, ready
		j.expiry = time.AfterFunc(summaryTTL, func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.remove(key, j)
		})
	}()
}

func (c *Compactor) precompute(ctx context.Context, messages []chat.Message) *candidate {
	// This goroutine runs outside the request's recovery handler. Let the
	// store release its slot even if a provider panics while opening a stream.
	defer func() {
		if recover() != nil {
			logger.Errorf(ctx, "[Agent] Background compaction panicked\n%s", debug.Stack())
		}
	}()
	prep := Prepare(messages, c.settings, c.estimator)
	if prep == nil || prep.OmittedHistory+prep.OmittedTurnPrefix != 0 || ctx.Err() != nil {
		return nil
	}
	// Schemas, the system prompt or a single oversized tool result can put a
	// short history over the trigger. Avoid paying to rephrase a few messages.
	remaining := c.estimator.EstimateMessages(Apply(messages, prep, prep.PreviousSummary))
	if prep.TokensBefore-remaining < min(c.settings.KeepRecentTokens, c.settings.Threshold()/10) {
		return nil
	}
	cut := prep.FirstKeptIdx
	prefix, ok := historyFingerprint(messages, cut)
	if !ok || ctx.Err() != nil {
		return nil
	}
	result, err := c.compactPrepared(ctx, messages, ReasonThreshold, prep)
	if err != nil || result.Degraded || result.Freed() <= 0 || ctx.Err() != nil {
		return nil
	}
	logger.Debugf(ctx, "[Agent] Background compaction ready: cut=%d, tokens=%d -> %d",
		cut, result.TokensBefore, result.TokensAfter)
	result.Messages = nil
	return &candidate{cut: cut, prefix: prefix, result: result}
}

// Take consumes at most once. A foreground compaction supersedes any unfinished
// work. Reprice the current tail with the current estimator, including messages
// that arrived while the summary was being written.
func (t *BackgroundTurn) Take(ctx context.Context, messages []chat.Message, reason Reason) *Result {
	if t == nil {
		return nil
	}
	if t.detach != nil {
		t.detach()
		t.detach = nil
	}
	t.store.mu.Lock()
	ready := t.store.remove(t.key, t.job)
	t.store.mu.Unlock()
	j := t.job
	t.job, t.tried = nil, false
	if ready == nil || ctx.Err() != nil || reason != ReasonThreshold || j.selection != t.c.selection() {
		return nil
	}
	prefix, ok := historyFingerprint(messages, ready.cut)
	if !ok || prefix != ready.prefix {
		return nil
	}
	r := ready.result
	if r.Checkpoint != nil && r.Checkpoint.TurnID == messages[ready.cut].TurnID {
		return nil
	}
	r.Messages = Apply(messages, &Preparation{FirstKeptIdx: ready.cut}, r.Summary)
	r.TokensAfter = t.c.estimator.EstimateMessages(r.Messages)
	if t.c.settings.ShouldCompact(r.TokensAfter) {
		return nil
	}
	r.MessagesBefore, r.MessagesAfter = len(messages), len(r.Messages)
	r.TokensBefore = t.c.estimator.EstimateMessages(messages)
	if ctx.Err() != nil {
		return nil
	}
	return r
}

// The replay fields are absent from provider JSON. Identical text can be
// a live instruction, an older checkpoint or a signed backup response.
func historyFingerprint(messages []chat.Message, cut int) ([sha256.Size]byte, bool) {
	var sum [sha256.Size]byte
	if cut <= historyStart(messages) || cut >= len(messages) || !isCutPointMessage(&messages[cut]) {
		return sum, false
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, m := range messages[historyStart(messages):cut] {
		if err := enc.Encode(struct {
			chat.Message
			Kind              chat.MessageKind
			Turn, ReplayModel string
		}{m, m.Kind, m.TurnID, m.ReplayModelKey}); err != nil {
			return sum, false
		}
	}
	h.Sum(sum[:0])
	return sum, true
}

// The round driver and provider adapters can keep using the original slices.
func snapshotMessages(messages []chat.Message) []chat.Message {
	out := slices.Clone(messages)
	for i := range out {
		m := &out[i]
		m.MultiContent = slices.Clone(m.MultiContent)
		for k, part := range m.MultiContent {
			if part.ImageURL != nil {
				image := *part.ImageURL
				m.MultiContent[k].ImageURL = &image
			}
		}
		m.Images = slices.Clone(m.Images)
		m.ReasoningMetadata = cloneMetadata(m.ReasoningMetadata)
		m.ToolCalls = slices.Clone(m.ToolCalls)
		for k, call := range m.ToolCalls {
			m.ToolCalls[k].ProviderMetadata = cloneMetadata(call.ProviderMetadata)
		}
	}
	return out
}

func cloneMetadata[M ~map[string]json.RawMessage](m M) M {
	if m == nil {
		return nil
	}
	out := make(M, len(m))
	for k, v := range m {
		out[k] = slices.Clone(v)
	}
	return out
}
