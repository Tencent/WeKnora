package feishusafety

import (
	"context"
	"errors"
	"strings"

	"github.com/redis/go-redis/v9"
)

func automaticConsumerReadConflict(err error) bool {
	var reply redis.Error
	return errors.As(err, &reply) && strings.TrimPrefix(reply.Error(), "ERR ") == "SYSTEM_CONSUMER_READ_CONFLICT"
}

// One fresh semantic read may resolve a heartbeat byte race before the atomic
// operation grants anything. Both attempts retain the caller's deadline and
// repeat the supplied validation (including source validation for outbound
// admission; runtime-only diagnostic checks remain runtime-only). Missing
// state, unknown errors and an exhausted check
// never qualify. The full serialized controller root must remain identical.
func (g *Guard) withConsumerReadBoundary(
	ctx context.Context,
	validate func() (bool, error),
	operation func(bool, string) error,
	classify func(error) error,
) error {
	var firstRoot string
	for attempt := 0; attempt < 2; attempt++ {
		if g == nil || g.localClosed.Load() {
			return ErrClosed
		}
		if g.DependencySuspended() {
			return ErrControlTemporarilyUnavailable
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		validated, err := validate()
		if err != nil {
			return err
		}
		var root string
		metadata, err := g.automaticConsumerDigestForRead(ctx, &root)
		if err != nil {
			return err
		}
		if attempt == 1 && (root == "" || root != firstRoot) {
			return errors.Join(ErrClosed, ErrControlTemporarilyUnavailable)
		}
		err = operation(validated, metadata)
		if err == nil {
			return nil
		}
		if attempt != 0 || ctx.Err() != nil || !automaticConsumerReadConflict(err) {
			return classify(err)
		}
		firstRoot = root
	}
	return ErrClosed
}
