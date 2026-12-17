package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

// Includes the first execution. Neither a new trigger nor a reclaimed lease
// refreshes this allowance. A manual resume starts a new bounded run.
const wikiDocumentAttempts = 3

// Keep a separate finite allowance for busy pages. The scheduled follow-up
// waits another 30 seconds, but other workers can pick up a released claim.
const wikiLockDeferrals = 18

var (
	errWikiModelStopped   = errors.New("wiki model request failed")
	errWikiAuthorization  = fmt.Errorf("%w: authorization denied", errWikiModelStopped)
	errWikiInputLimit     = errors.New("wiki rewrite exceeds configured input limit")
	errWikiRewriteQuality = errors.New("wiki rewrite failed quality checks")
)

type (
	wikiCorrectionKey struct{}
	wikiMeterKey      struct{}
	wikiMeter         struct {
		batch  *wikiProgressBatch
		claims []types.WikiProgressClaim
	}
)

func (b *wikiProgressBatch) meter(ctx context.Context, claims ...types.WikiProgressClaim) context.Context {
	if b == nil || len(claims) == 0 {
		return ctx
	}
	return context.WithValue(ctx, wikiMeterKey{}, wikiMeter{b, claims})
}

func (m wikiMeter) record(ctx context.Context, calls, tokens int) error {
	if m.batch == nil {
		return nil
	}
	return m.batch.repo.RecordWikiUsage(ctx, m.claims, calls, tokens)
}

// Provider SDKs use different HTTP error formats. Do not trip the whole
// batch on unrelated numbers (request IDs, token counts) or gateway throttling.
var wikiAuthStatus = regexp.MustCompile(
	`(?i)(?:^|\b(?:http(?:/\d(?:\.\d)?)?|status(?:[ _-]?code)?|code)[\s:=]+)(401|403)\b` +
		`|\b(?:401 unauthorized|403 forbidden)\b`,
)

func wikiProviderStatus(err error) int {
	if err == nil || errors.Is(err, api.ErrEmptyResponse) {
		return 0
	}
	var status interface{ StatusCode() int }
	if errors.As(err, &status) {
		if code := status.StatusCode(); code != 0 {
			return code
		}
	}
	match := wikiAuthStatus.FindString(err.Error())
	if match == "" {
		return 0
	}
	if strings.Contains(match, "401") {
		return http.StatusUnauthorized
	}
	return http.StatusForbidden
}

func wikiGatewayThrottled(err error) bool {
	msg := strings.ToLower(err.Error())
	for _, hint := range rateLimitErrorIndicators {
		if strings.Contains(msg, hint) {
			return true
		}
	}
	return false
}

func wikiRateLimitError(err error) bool {
	if err == nil || errors.Is(err, api.ErrEmptyResponse) {
		return false
	}
	return isLikelyRateLimitError(err) || wikiGatewayThrottled(err)
}

func wikiAuthorizationDenied(err error) bool {
	if errors.Is(err, errWikiAuthorization) {
		return true
	}
	status := wikiProviderStatus(err)
	return status == http.StatusUnauthorized || (status == http.StatusForbidden && !wikiGatewayThrottled(err))
}

func (m wikiMeter) checkAuthorization() error {
	if m.batch != nil && m.batch.authFailed.Load() {
		return errWikiAuthorization
	}
	return nil
}

func (m wikiMeter) observeAuthorization(err error) bool {
	if !wikiAuthorizationDenied(err) {
		return false
	}
	if m.batch != nil {
		m.batch.authFailed.Store(true)
	}
	return true
}

// Do not send provider response bodies, source text, credentials or SQL to the UI.
func wikiStopReason(err error) string {
	switch {
	case errors.Is(err, repository.ErrWikiPageConflict):
		return "Page version conflicts persisted after three attempts"
	case errors.Is(err, types.ErrWikiPageBudget):
		return "Page retry limit reached"
	case errors.Is(err, ErrWikiWriteDroppedTableRows):
		return "Rewrite still removed table rows. Original page preserved"
	case errors.Is(err, errWikiRewriteQuality):
		return "Rewrite still failed quality checks. Original page preserved"
	case errors.Is(err, errWikiPageRewriteTruncated):
		return "Rewrite exceeded the model output limit"
	case errors.Is(err, errWikiModelWindow):
		return "Wiki request exceeds model context. Check the model context window and output limit"
	case errors.Is(err, errWikiInputLimit):
		return "Rewrite exceeds WEKNORA_WIKI_REWRITE_MAX_INPUT_BYTES"
	case errors.Is(err, errWikiModelStopped):
		if wikiAuthorizationDenied(err) {
			return "Model authorization failed. Check credentials and permissions"
		}
		if wikiRateLimitError(err) {
			return "Model rate limit persisted after retries"
		}
		return "Model request failed. Check provider availability and configuration"
	}
	return ""
}

func (b *wikiProgressBatch) stop(id int64, reason string) {
	if reason != "" {
		b.stopped.LoadOrStore(id, reason)
	}
}

// A failed terminal transaction leaves the original op and receipts intact.
// On the next delivery an exhausted op goes straight to archival, never Map.
func (b *wikiProgressBatch) fail(ctx context.Context, c types.WikiProgressClaim, reason string) error {
	for id, other := range b.claims {
		if id != c.PendingOpID && other.KnowledgeID == c.KnowledgeID {
			if _, err := b.repo.SettleWikiIngestClaim(ctx, other, false, true); err != nil {
				return err
			}
		}
	}
	_, err := b.repo.FailWikiIngestClaim(ctx, c, reason, b.unsaved[c.PendingOpID])
	return err
}

func (b *wikiProgressBatch) retry(ctx context.Context, ops []WikiPendingOp) error {
	var errs []error
	for _, op := range ops {
		if b.settlement.isSettled(op.dbID) {
			continue
		}
		claim := b.claims[op.dbID]
		reason, stop := b.stopped.Load(op.dbID)
		_, busy := b.busy.Load(op.dbID)
		_, other := b.otherFailure.Load(op.dbID)
		if !stop && busy && !other {
			deferred, err := b.repo.DeferWikiLock(ctx, claim, wikiLockDeferrals)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if deferred {
				b.lockDeferred = true
				continue
			}
			reason = "Page lock remained busy after repeated waits"
			stop = true
		}
		if !stop && b.attempts[op.dbID] >= wikiDocumentAttempts {
			reason = "Wiki retry limit reached during " + b.stage
			stop = true
		}
		if stop {
			errs = append(errs, b.fail(ctx, claim, reason.(string)))
		} else {
			errs = append(errs, b.repo.ReleaseWikiIngestClaims(ctx, []types.WikiProgressClaim{claim}))
		}
	}
	return errors.Join(errs...)
}

// A failed plan insert has no receipts. Retain the generated plan for manual
// recovery in the separate result row. A committed plan always wins.
func (b *wikiProgressBatch) keepUnsavedPlan(c types.WikiProgressClaim, raw []byte, slugs []string) {
	if b.unsaved == nil {
		b.unsaved = make(map[int64]*types.WikiIngestPlanState)
	}
	state := &types.WikiIngestPlanState{SourceAttempt: c.SourceAttempt, Plan: &types.WikiIngestPlan{
		PendingOpID: c.PendingOpID, TenantID: c.TenantID, KnowledgeBaseID: c.KnowledgeBaseID,
		KnowledgeID: c.KnowledgeID, Op: c.Op, Attempt: c.Attempt, SourceAttempt: c.SourceAttempt, Payload: raw,
	}}
	for _, slug := range slugs {
		state.Pages = append(
			state.Pages,
			types.WikiIngestPageProgress{
				PendingOpID: c.PendingOpID,
				Slug:        slug,
				OldOutLinks: types.StringArray{},
				NewOutLinks: types.StringArray{},
			},
		)
	}
	b.unsaved[c.PendingOpID] = state
}
