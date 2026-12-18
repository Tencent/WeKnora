package container

// container_admission_probe.go — admission hold probe wiring (dig).
//
// In Redis mode, *router.TenantAdmissionController is provided to the container
// by ProvideTenantAdmissionWiring. This Invoke injects it into
// HousekeepingService.SetHeldWorkProbe so QueuedWork can probe the admission
// hold store.
//
// Lite mode does not register admission wiring, so TenantAdmissionController is
// absent from the container. The optional:"true" tag lets dig pass nil in that
// case, and SetHeldWorkProbe(nil) safely disables the probe — QueuedWork falls
// back to its original logic. This lets Redis and Lite share the same Invoke
// without a branch.

import (
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/router"
	"go.uber.org/dig"
)

// heldProbeParams: dig parameter set — housekeeping + admission controller (optional).
type heldProbeParams struct {
	dig.In
	HK   *service.HousekeepingService
	Ctrl *router.TenantAdmissionController `optional:"true"`
}

// registerHeldWorkProbe injects the admission controller as a HeldWorkProbe
// into housekeeping. When Ctrl is nil (Lite mode / admission off),
// SetHeldWorkProbe(nil) safely disables the probe; QueuedWork is unchanged.
func registerHeldWorkProbe(p heldProbeParams) {
	if p.HK == nil {
		return
	}
	// *router.TenantAdmissionController structurally satisfies HeldWorkProbe
	// (its HeldKnowledgeIDs signature matches). A nil controller's
	// HeldKnowledgeIDs has an internal nil-guard and returns an empty set.
	p.HK.SetHeldWorkProbe(p.Ctrl)
}
