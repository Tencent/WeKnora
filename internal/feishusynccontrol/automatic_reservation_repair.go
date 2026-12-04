package feishusynccontrol

import "context"

// This is an upgrade of the old one-use-ticket retry defect, not general trip
// recovery. A new runtime/incarnation may retire precisely evidenced old code
// only. Current-version failures and operator/security/accounting stops stay shut.
func (s *automaticService) retiredReservationRepair(
	ctx context.Context, proof systemHealthProof, raw, trip string,
) bool {
	if trip != "embedding_budget_or_state_unavailable" {
		return false
	}
	prior, err := systemState(raw)
	if err != nil || prior.WireRetryOwnerVersion != 0 || prior.RuntimeSHA == s.c.Config.SourceSHA ||
		prior.WorkerValue == proof.WorkerValue || prior.GuardFingerprint != s.c.Guard.Fingerprint() ||
		(prior.Phase != "normal" && prior.Phase != "ramp") {
		return false
	}
	id, err := s.currentIncidentID(ctx, trip)
	if err != nil {
		return false
	}
	rows, err := s.c.Client.XRangeN(ctx, s.c.prefix+"audit", id, id, 1).Result()
	return err == nil && len(rows) == 1 && rows[0].Values["event"] == "trip" &&
		rows[0].Values["reason"] == trip && rows[0].Values["admission_code"] == "reservation_mismatch"
}
