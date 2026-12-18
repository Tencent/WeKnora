package container

// recover_admission_hold.go — admission hold startup recovery wiring (dig).
//
// Pairs with router/recover_admission_hold.go. In Redis mode, after startup it
// calls (*router.TenantAdmissionController).RecoverOrphanedHeldTasks() to
// re-enqueue payloads from orphaned hold lists (scopes whose in-flight counter
// is zero) into asynq, preventing held tasks from silently waiting out holdTTL
// and being marked failed by housekeeping after an abnormal process exit.
//
// Lite mode / admission disabled → Ctrl is nil (optional), skip. If the asynq
// client is unbound (defensive — it should be bound during decorator
// construction in Redis mode), RecoverOrphanedHeldTasks has its own internal
// guard and skips.
//
// Timing: must run after RunAsynqServer (asynq client + handlers ready) and
// recoverPendingWikiTasks. The admission singleton is already populated at this
// point (the controller is built during KnowledgeService construction when the
// TaskEnqueuer decorator is wired), and Ctrl is injected by dig (same as
// registerHeldWorkProbe).

import (
	"github.com/Tencent/WeKnora/internal/router"
	"go.uber.org/dig"
)

// recoverAdmissionHoldParams: dig parameter set — admission controller (optional).
type recoverAdmissionHoldParams struct {
	dig.In
	Ctrl *router.TenantAdmissionController `optional:"true"`
}

// recoverAdmissionHold re-enqueues orphaned held tasks at startup (see
// router/recover_admission_hold.go for details).
func recoverAdmissionHold(p recoverAdmissionHoldParams) {
	if p.Ctrl == nil {
		return
	}
	p.Ctrl.RecoverOrphanedHeldTasks()
}
