package limiter

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
)

type requiredAdmissionKey struct{}

// ErrAdmissionUnavailable means capacity could not be verified before a provider call.
// It deliberately excludes backend addresses, credentials and Redis error text.
var ErrAdmissionUnavailable = errors.New("model concurrency admission unavailable")

// WithRequiredAdmission makes model wrappers reject unverified capacity. It is
// intended for bounded evaluation work; ordinary interactive and worker policies
// remain unchanged. The caller's context is not mutated.
func WithRequiredAdmission(ctx context.Context) context.Context {
	return context.WithValue(types.WithBackgroundTask(ctx), requiredAdmissionKey{}, true)
}

func requiresAdmission(ctx context.Context) bool {
	required, _ := ctx.Value(requiredAdmissionKey{}).(bool)
	return required
}

func admissionFailure(ctx context.Context) (func(), error) {
	if requiresAdmission(ctx) {
		if err := ctx.Err(); err != nil {
			return noop, err
		}
		return noop, ErrAdmissionUnavailable
	}
	return noop, nil
}

// AcquireNamedN returns an error that model wrappers must check before invoking
// a provider. Required-admission contexts fail closed; other contexts retain the
// existing fail-open policy. The release function is always safe to call.
func AcquireNamedN(ctx context.Context, modelID, modelName string, modelLimit int) (func(), error) {
	governorMu.RLock()
	l, defaultLimit := governor, governorN
	governorMu.RUnlock()
	if requiresAdmission(ctx) && ctx.Err() != nil {
		return noop, ctx.Err()
	}
	limit := modelLimit
	if limit <= 0 {
		limit = defaultLimit
	}
	if l == nil || limit <= 0 || modelID == "" {
		return admissionFailure(ctx)
	}
	if !types.IsBackgroundTask(ctx) {
		return noop, nil
	}
	if named, ok := l.(interface{ SetModelName(string, string) }); ok {
		named.SetModelName(modelID, modelName)
	}
	release, err := l.Acquire(ctx, modelID, limit)
	if err != nil || release == nil {
		if release != nil {
			release()
		}
		return admissionFailure(ctx)
	}
	if requiresAdmission(ctx) && ctx.Err() != nil {
		release()
		return noop, ctx.Err()
	}
	return release, nil
}
