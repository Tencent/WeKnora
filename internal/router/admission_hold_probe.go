package router

// admission_hold_probe.go — admission hold store probe.
//
// Background: with admission control enabled, over-quota document:process tasks
// are RPUSH'd onto a Redis hold list (weknora:adm:hold:<scope>) instead of being
// dispatched to the asynq queue. HousekeepingService.QueuedWork only inspects
// the asynq queue and durable wiki ops, not the hold list — so held tasks were
// misclassified as stalled, showing "possibly stuck" instead of "queued" in the
// UI.
//
// This file adds a HeldKnowledgeIDs method to TenantAdmissionController that
// scans every scope's hold list, parses the knowledge_id from each payload, and
// returns the set of document IDs currently held by admission.
// HousekeepingService consumes this via the HeldWorkProbe interface (see the
// service package).
//
// Non-invasive: no existing TenantAdmissionController method signature or
// constructor is changed; only a new public method is added. QueuedWork merges
// the result at the end to correctly classify held tasks.
//
// Key consistency: each scope's hold key = holdKeyPrefix + label.
//   tenant granularity → label = strconv.FormatUint(tid, 10)   (see holdKey/resolveScope)
//   user   granularity → label = userKeyTag + uid              (see userHoldKey/resolveScope)
// Both label forms are stored in the active set (activeSetKey); SMEMBERS yields
// the labels, from which the hold keys are derived — regardless of granularity.

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// The HeldWorkProbe interface is defined in the service package (consumer side);
// see internal/application/service/housekeeping_held_probe.go. This file only
// adds a method to TenantAdmissionController that structurally satisfies that
// interface; the interface is not re-declared in the router package to avoid
// confusion from two packages declaring identically-named interfaces.
//
// HeldKnowledgeIDs implementation on TenantAdmissionController.
//
// It iterates every scope label in the active set (weknora:adm:active), LRANGEs
// the corresponding hold list, parses the knowledge_id field from each payload,
// and aggregates the results. Entirely fail-open:
//   - Controller disabled / rdb nil → returns an empty set (QueuedWork unaffected)
//   - Any Redis read failure → skips that key, continues with the rest
//   - Payload parse failure → skips that entry (should not happen, but dirty
//     data must not crash the whole probe)
//
// Performance: hold list depth is normally ≤ maxInflight magnitude (single-digit
// to tens), and the active set size is small. Each probe is N LRANGE calls
// (N = active scope count), tolerating the stallVerdicts per-page polling rate.
func (c *TenantAdmissionController) HeldKnowledgeIDs(ctx context.Context) (map[string]bool, error) {
	out := make(map[string]bool)
	if c == nil || !c.enabled || c.rdb == nil {
		return out, nil
	}

	// The active set stores scope labels (tenant tid strings, or user:<uid>).
	labels, err := c.rdb.SMembers(ctx, activeSetKey).Result()
	if err != nil {
		logger.Warnf(ctx, "[TenantAdmission] HeldKnowledgeIDs: SMEMBERS %s failed: %v", activeSetKey, err)
		return out, nil // fail-open: do not escalate Redis jitter into a QueuedWork error
	}

	for _, label := range labels {
		hk := holdKeyPrefix + label // same key as holdKey()/userHoldKey()
		items, err := c.rdb.LRange(ctx, hk, 0, -1).Result()
		if err != nil {
			logger.Warnf(ctx, "[TenantAdmission] HeldKnowledgeIDs: LRANGE %s failed: %v", hk, err)
			continue
		}
		for _, raw := range items {
			kid := decodeKnowledgeIDFromPayload([]byte(raw))
			if kid != "" {
				out[kid] = true
			}
		}
	}
	return out, nil
}

// decodeKnowledgeIDFromPayload extracts knowledge_id from an asynq task payload
// stored in the admission hold list. The payload is a JSON DocumentProcessPayload
// (types/task.go:300); knowledge_id is required for document:process tasks.
// Returns "" on parse failure (dirty entry — skipped, not fatal).
func decodeKnowledgeIDFromPayload(payload []byte) string {
	var p types.DocumentProcessPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return ""
	}
	return p.KnowledgeID
}

// Note: the HeldWorkProbe interface is defined in the service package; no var _
// assertion is repeated here. Structural conformance is validated on the
// consumer side during injection (see housekeeping_held_probe.go).
