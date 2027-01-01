package compaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	agenttoken "github.com/Tencent/WeKnora/internal/agent/token"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// maxSummarizationAttempts bounds the retries for one compaction. Each
	// attempt is a full LLM round-trip, and a compaction that keeps failing is
	// better served by the raw archive than by stalling the turn.
	maxSummarizationAttempts = 2

	// llmCallLabel identifies compaction traffic in tracing and usage
	// accounting, separating it from the agent's own reasoning rounds.
	llmCallLabel = "agent_context_compaction"
)

// Reason records what asked for a compaction, for logging and for the UI.
type Reason string

const (
	// ReasonThreshold is the routine case: context crossed the budget.
	ReasonThreshold Reason = "threshold"
	// ReasonOverflow is repair after the provider rejected or truncated a
	// request because the window was full.
	ReasonOverflow Reason = "overflow"
)

// ErrNothingToCompact means the context cannot be made smaller: everything
// outside the keep-recent budget is already gone. Callers must treat this as a
// stop signal rather than retrying, or they reproduce the every-round
// summarization loop this package exists to prevent.
var ErrNothingToCompact = errors.New("compaction: nothing outside the keep-recent budget")

// Result describes what one compaction did.
type Result struct {
	Messages       []chat.Message
	Summary        string
	Reason         Reason
	TokensBefore   int
	TokensAfter    int
	MessagesBefore int
	MessagesAfter  int
	// Degraded reports that at least one summary came from the raw archive
	// because the summarizer failed. The context still shrank; its memory is
	// just coarser.
	Degraded bool
	// SplitTurn reports that the cut divided a single turn, so a turn-prefix
	// summary was generated alongside the history summary.
	SplitTurn bool
	// Checkpoint is the part of this compaction a later turn can start from,
	// or nil when there is none (see Preparation.checkpoint).
	Checkpoint *Checkpoint
	// Omitted counts the oldest messages left out of the summarization
	// requests because they did not fit (see fitSummarizerInput).
	Omitted int
}

// Checkpoint is a summary that ends exactly on a stored turn. Persisted onto
// that turn, it lets the next turn load the summary in place of everything up
// to and including the turn, instead of summarizing the same history again.
type Checkpoint struct {
	// TurnID is the stored turn the summary covers through, inclusive.
	TurnID  string
	Summary string
	// Degraded reports that Summary holds a raw archive because the
	// summarizer failed. It is still a checkpoint: the next compaction
	// folds it in as the previous summary.
	Degraded bool
}

// Freed is how much room the compaction actually recovered. A non-positive
// value means the summary cost as much as the history it replaced.
func (r *Result) Freed() int {
	return r.TokensBefore - r.TokensAfter
}

// Compactor summarizes conversation history into a checkpoint.
type Compactor struct {
	chatModel   chat.Chat
	estimator   *agenttoken.Estimator
	settings    Settings
	speculative bool // private worker copy only
}

// New builds a compactor. It returns nil when compaction cannot run, so the
// caller can treat a nil compactor as "feature off" without a second flag.
func New(chatModel chat.Chat, estimator *agenttoken.Estimator, settings Settings) *Compactor {
	if chatModel == nil || estimator == nil || settings.MaxContextTokens <= 0 {
		return nil
	}
	return &Compactor{chatModel: chatModel, estimator: estimator, settings: settings.Normalize()}
}

// Settings returns the normalized settings, including the derived threshold.
func (c *Compactor) Settings() Settings {
	if c == nil {
		return Settings{}
	}
	return c.settings
}

// Compact replaces history older than the keep-recent budget with a summary.
// It returns ErrNothingToCompact when no such history exists.
func (c *Compactor) Compact(
	ctx context.Context, messages []chat.Message, reason Reason,
) (*Result, error) {
	if c == nil {
		return nil, ErrNothingToCompact
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	prep := Prepare(messages, c.settings, c.estimator)
	if prep == nil {
		return nil, ErrNothingToCompact
	}
	return c.compactPrepared(ctx, messages, reason, prep)
}

func (c *Compactor) compactPrepared(
	ctx context.Context, messages []chat.Message, reason Reason, prep *Preparation,
) (*Result, error) {
	history, historyDegraded := c.summarizeHistory(ctx, prep)
	// An interrupted turn must not advance the stored history checkpoint.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A failed draft will be discarded. Don't pay for its second range.
	if c.speculative && historyDegraded {
		return nil, errors.New("compaction: background history summarization failed")
	}
	summary, prefixDegraded := c.appendTurnPrefix(ctx, prep, history)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	summary += prep.fileOps.format()
	compacted := Apply(messages, prep, summary)

	return &Result{
		Messages:       compacted,
		Summary:        summary,
		Reason:         reason,
		TokensBefore:   prep.TokensBefore,
		TokensAfter:    c.estimator.EstimateMessages(compacted),
		MessagesBefore: len(messages),
		MessagesAfter:  len(compacted),
		Degraded:       historyDegraded || prefixDegraded,
		SplitTurn:      prep.IsSplitTurn,
		Checkpoint:     prep.checkpoint(history, historyDegraded),
		Omitted:        prep.OmittedHistory + prep.OmittedTurnPrefix,
	}, nil
}

// summarizeHistory folds the complete turns being dropped into the previous
// summary, falling back to a raw archive when the summarizer fails.
func (c *Compactor) summarizeHistory(ctx context.Context, p *Preparation) (string, bool) {
	if len(p.MessagesToSummarize) == 0 {
		return p.PreviousSummary, false
	}
	instructions := initialSummarizationInstructions
	if p.PreviousSummary != "" {
		instructions = updateSummarizationInstructions
	}
	budget := c.settings.summaryBudget()
	text, err := c.summarize(
		ctx, p.MessagesToSummarize, p.OmittedHistory, p.PreviousSummary, instructions, budget,
	)
	if err != nil {
		if ctx.Err() != nil || c.speculative {
			return "", true
		}
		return c.fallbackSummary(p.PreviousSummary, p.MessagesToSummarize, budget), true
	}
	return text, false
}

// appendTurnPrefix adds the summary of a split turn's discarded head, so the
// retained tail still has its originating request.
func (c *Compactor) appendTurnPrefix(ctx context.Context, p *Preparation, history string) (string, bool) {
	if !p.IsSplitTurn || len(p.TurnPrefixMessages) == 0 {
		return history, false
	}
	budget := c.settings.turnPrefixBudget()
	degraded := false
	prefix, err := c.summarize(
		ctx, p.TurnPrefixMessages, p.OmittedTurnPrefix, "", turnPrefixInstructions, budget,
	)
	if err != nil {
		if ctx.Err() != nil || c.speculative {
			return "", true
		}
		degraded = true
		prefix = c.fallbackSummary("", p.TurnPrefixMessages, budget)
	}
	if history == "" {
		history = "No prior history."
	}
	return history + splitTurnSeparator + prefix, degraded
}

// summarize runs one summarization call with retries.
//
// The call streams and is cancelled only when it stops producing output for
// the stall timeout, the rule the engine applies to its own rounds. A fixed
// total budget was wrong for exactly the calls that matter: the history being
// summarized can be most of the window, and a request that was prefilling and
// writing normally was cut off at 60 seconds, degraded, and started over on
// the next turn. The overall ceiling belongs to the provider transport.
func (c *Compactor) summarize(
	ctx context.Context,
	messages []chat.Message,
	omitted int,
	previousSummary, instructions string,
	maxTokens int,
) (string, error) {
	request := []chat.Message{
		{Role: "system", Content: summarizationSystemPrompt},
		{Role: "user", Content: buildSummarizationPrompt(messages, omitted, previousSummary, instructions)},
	}
	opts := &chat.ChatOptions{
		Temperature:    0.3, // low temperature for factual summarization
		MaxTokens:      maxTokens,
		CacheRetention: chat.CacheRetentionNone,
	}
	var lastErr error

	limit := maxSummarizationAttempts
	if c.speculative {
		limit = 1
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	for attempt := 1; attempt <= limit; attempt++ {
		content, finishReason, err := c.streamSummary(ctx, request, opts)
		if err == nil {
			err = validateSummary(content, finishReason)
		}
		if err == nil {
			return strings.TrimSpace(content), nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break // the turn itself was stopped; another attempt cannot help
		}
	}

	return "", fmt.Errorf("summarization failed after %d attempts: %w",
		limit, lastErr)
}

// streamSummary collects one summarization stream. Output of any kind, the
// model's reasoning included, counts as progress and resets the stall timer.
func (c *Compactor) streamSummary(
	ctx context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (content, finishReason string, err error) {
	label := llmCallLabel
	if c.speculative {
		label += "_background"
	}
	callCtx, cancel := context.WithCancelCause(types.WithLLMCallMetadata(ctx, label, ""))
	defer cancel(nil)
	// Arm before ChatStream: opening the connection and waiting for headers
	// must not bypass the time-to-first-output budget.
	timeout := c.settings.stallTimeout()
	stall := time.AfterFunc(timeout, func() {
		cancel(fmt.Errorf("summarization stalled: no output for %s", timeout))
	})
	defer stall.Stop()
	callError := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return context.Cause(callCtx)
	}
	stream, err := c.chatModel.ChatStream(callCtx, messages, opts)
	if err != nil {
		if callCtx.Err() != nil {
			return "", "", callError()
		}
		return "", "", err
	}
	if stream == nil {
		return "", "", errors.New("summarization stream was not opened")
	}
	// Anything the provider still sends after this returns is discarded, so
	// its goroutine can finish once the cancelled context closes the stream.
	defer func() {
		go func() {
			for {
				if _, ok := <-stream; !ok {
					return
				}
			}
		}()
	}()

	var sb strings.Builder
	streamErr := ""
	for {
		// select picks at random among ready cases, and a provider closes its
		// stream once the turn's context is cancelled, so a stopped turn could
		// otherwise read as a completed (partial) summary.
		if err := callError(); err != nil {
			return "", "", err
		}
		select {
		case <-callCtx.Done():
			return "", "", callError()
		case chunk, ok := <-stream:
			if !ok {
				if err := callError(); err != nil {
					return "", "", err
				}
				if streamErr != "" {
					return "", finishReason, fmt.Errorf("summarization stream error: %s", streamErr)
				}
				// A stream that closes because the call was cancelled is a
				// cancelled call, not an empty successful summary. Checking the
				// context here, and not only in the ctx.Done() arm above, also
				// settles the race where a cancellation closes the stream while
				// both arms are ready and select picks between them at random.
				if err := callError(); err != nil {
					return "", finishReason, err
				}
				return sb.String(), finishReason, nil
			}
			stall.Reset(timeout)
			if chunk.FinishReason != "" {
				finishReason = chunk.FinishReason
			}
			switch chunk.ResponseType {
			case types.ResponseTypeError:
				streamErr = chunk.Content
			case types.ResponseTypeThinking:
				// progress, but not part of the summary
			default:
				sb.WriteString(chunk.Content)
			}
		}
	}
}

// validateSummary rejects responses that cannot serve as a checkpoint.
//
// The length stop is the one worth spelling out: a summary cut off by the token
// cap reads like a valid summary but silently ends mid-section, and every later
// round inherits that truncation as its only memory of the dropped history.
// A partial summary is a failure: it cannot serve as a checkpoint.
func validateSummary(content, finishReason string) error {
	if strings.TrimSpace(content) == "" {
		return errors.New("empty response from LLM")
	}
	switch strings.ToLower(strings.TrimSpace(finishReason)) {
	case types.FinishReasonIncomplete, "network_error":
		return errors.New(types.StreamEndedEarlyError)
	case "content_filter", "sensitive":
		return errors.New("summary stopped by the provider's content filter")
	// model_context_window_exceeded is z.ai's length stop; #4589 normalized it
	// for the engine and the Anthropic adapter, and a truncated summary is
	// exactly as unusable here.
	case "length", "max_tokens", "max_output_tokens", "model_context_window_exceeded":
		return errors.New("generation hit the token cap and the summary is incomplete")
	}
	return nil
}

// buildSummarizationPrompt wraps the transcript in a tag and puts the
// instructions last, so the summarizer cannot mistake conversation text for
// its own instructions.
func buildSummarizationPrompt(messages []chat.Message, omitted int, previousSummary, instructions string) string {
	var sb strings.Builder
	sb.WriteString("<conversation>\n")
	if omitted > 0 {
		fmt.Fprintf(&sb, "[%d earlier messages are not shown: they did not fit in one summarization "+
			"request, and no previous summary covers them. Do not guess at what they said.]\n\n", omitted)
	}
	sb.WriteString(serializeConversation(messages))
	sb.WriteString("\n</conversation>\n\n")
	if previousSummary != "" {
		sb.WriteString("<previous-summary>\n")
		sb.WriteString(previousSummary)
		sb.WriteString("\n</previous-summary>\n\n")
	}
	sb.WriteString(instructions)
	return sb.String()
}

func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}
