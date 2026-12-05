package types

import "context"

// KnowledgeBaseTypeEvaluation is reserved for server-created evaluation data.
// It is never a normal workspace document library, even after a failed run.
const KnowledgeBaseTypeEvaluation = "evaluation"

type (
	evaluationCorpusScopeKey    struct{}
	evaluationCorpusCreationKey struct{}
)

type evaluationCorpusScope struct {
	tenant uint64
	kb     string
}

// WithEvaluationCorpusAccess grants only the server-resolved isolated KB.
// HTTP parameters, caller roles and resource ownership cannot mint this scope.
func WithEvaluationCorpusAccess(ctx context.Context, tenant uint64, kb string) context.Context {
	return context.WithValue(ctx, evaluationCorpusScopeKey{}, evaluationCorpusScope{tenant: tenant, kb: kb})
}

// EvaluationCorpusAccess returns an exact scope only in its execution tenant.
func EvaluationCorpusAccess(ctx context.Context) (uint64, string) {
	if ctx == nil {
		return 0, ""
	}
	scope, _ := ctx.Value(evaluationCorpusScopeKey{}).(evaluationCorpusScope)
	tenant, ok := TenantIDFromContext(ctx)
	if !ok || tenant == 0 || scope.tenant != tenant || scope.kb == "" {
		return 0, ""
	}
	return tenant, scope.kb
}

// WithEvaluationCorpusCreation permits only the evaluator's reserved KB type.
// The created row is private atomically; this does not grant any existing KB.
func WithEvaluationCorpusCreation(ctx context.Context, tenant uint64) context.Context {
	return context.WithValue(ctx, evaluationCorpusCreationKey{}, tenant)
}

// EvaluationCorpusCreationAllowed checks the reserved creation grant's tenant.
func EvaluationCorpusCreationAllowed(ctx context.Context) bool {
	tenant, ok := TenantIDFromContext(ctx)
	requested, _ := ctx.Value(evaluationCorpusCreationKey{}).(uint64)
	return ok && tenant != 0 && requested == tenant
}

// CanReadEvaluationCorpus checks an exact tenant and corpus against the scope.
func CanReadEvaluationCorpus(ctx context.Context, tenant uint64, kb string) bool {
	allowedTenant, allowedKB := EvaluationCorpusAccess(ctx)
	return tenant != 0 && kb != "" && allowedTenant == tenant && allowedKB == kb
}

// CarryEvaluationCorpusAccess preserves the opaque scope in background clones.
func CarryEvaluationCorpusAccess(target, source context.Context) context.Context {
	if scope, ok := source.Value(evaluationCorpusScopeKey{}).(evaluationCorpusScope); ok {
		return context.WithValue(target, evaluationCorpusScopeKey{}, scope)
	}
	return target
}
