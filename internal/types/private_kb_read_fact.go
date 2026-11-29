package types

import "context"

type privateKBOwnerFactKey struct{}

type privateKBOwnerFactLoader struct {
	read func(context.Context, any, string, func() (string, error)) (string, error)
}

// WithPrivateKBOwnerReadFactLoader installs a server-owned read-phase loader.
// It shares only persisted owner facts; CheckPrivateKBRead still checks the
// current caller on every invocation. A nil loader restores uncached reads.
func WithPrivateKBOwnerReadFactLoader(
	ctx context.Context,
	read func(context.Context, any, string, func() (string, error)) (string, error),
) context.Context {
	return context.WithValue(ctx, privateKBOwnerFactKey{}, privateKBOwnerFactLoader{read: read})
}

func readPrivateKBOwnerFact(
	ctx context.Context, store any, kb string, load func() (string, error),
) (string, error) {
	loader, _ := ctx.Value(privateKBOwnerFactKey{}).(privateKBOwnerFactLoader)
	if loader.read == nil {
		return load()
	}
	return loader.read(ctx, store, kb, load)
}
