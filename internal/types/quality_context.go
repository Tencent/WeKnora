package types

import "context"

// PrivateEvaluationContextKey suppresses sensitive payload logging in isolated evaluations.
// PrivateEvaluation is a server-only opt-out from telemetry that can contain
// raw payloads. It must also survive detached generation and worker contexts.
const PrivateEvaluationContextKey ContextKey = "PrivateEvaluation"

// PrivateEvaluation reports whether evaluation-specific privacy restrictions apply.
func PrivateEvaluation(ctx context.Context) bool {
	return ctx != nil && ctx.Value(PrivateEvaluationContextKey) == true
}
