package service

// housekeeping_held_probe.go — admission hold store probe (consumer side).
//
// Pairs with router/admission_hold_probe.go:
//   - The router package adds HeldKnowledgeIDs to TenantAdmissionController.
//   - This package (service) defines the HeldWorkProbe interface (consumer-side
//     definition, so service never imports router).
//   - HousekeepingService receives the probe via a setter (constructor signature
//     is unchanged).
//   - QueuedWork merges the held IDs from the probe so tasks parked by admission
//     are shown as "queued" rather than "stalled".
//
// Non-invasive design:
//  1. NewHousekeepingService constructor signature is unchanged (4 params);
//     heldProbe is injected post-construction via SetHeldWorkProbe.
//  2. Wiring is a dig Invoke in container.go; no Provide signature changes.
//  3. HeldWorkProbe lives in the service package; the router package only
//     provides a structurally matching method (Go structural typing), so no
//     service-to-router import dependency is introduced.

import "context"

// HeldWorkProbe returns the knowledge IDs currently held in the admission hold
// store — tasks that were over-quota and parked by the admission controller,
// waiting for an in-flight slot. HousekeepingService merges these into
// QueuedWork so the batch list shows them as queued instead of stalled.
//
// The implementor is *router.TenantAdmissionController (via its HeldKnowledgeIDs
// method). The interface lives here in the consumer package so service never
// imports router, keeping the dependency graph clean.
type HeldWorkProbe interface {
	HeldKnowledgeIDs(ctx context.Context) (map[string]bool, error)
}

// SetHeldWorkProbe injects the admission hold probe after construction.
// Called from a dig Invoke in container.go (see registerHeldWorkProbe).
// Passing nil disables the hold probe (Lite mode / admission off) — QueuedWork
// then behaves exactly as before, with no behavioral change.
func (h *HousekeepingService) SetHeldWorkProbe(p HeldWorkProbe) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.heldProbe = p
}
