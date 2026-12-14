package types

import "context"

// PrivateEvaluation is a server-only opt-out from telemetry that can contain
// raw payloads. It must also survive detached generation and worker contexts.
const PrivateEvaluationContextKey ContextKey = "PrivateEvaluation"

func PrivateEvaluation(ctx context.Context) bool {
	return ctx != nil && ctx.Value(PrivateEvaluationContextKey) == true
}
