package feishusynccontrol

import (
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// AutomaticSourceWaitLimit bounds a retained pre-execution intent, not a business attempt.
const AutomaticSourceWaitLimit = 24 * time.Hour

// AutomaticSourceWait is a bounded deferred admission of the original task,
// not an execution attempt or outbound permission. Asynq preserves its ID and
// business retry count; SQL retains its original sync intent and cursor.
type AutomaticSourceWait struct {
	Cause error
	Delay time.Duration
}

func (e *AutomaticSourceWait) Error() string {
	return fmt.Sprintf("feishu admission waiting: %v", e.Cause)
}
func (e *AutomaticSourceWait) Unwrap() error { return e.Cause }

// AutomaticSourceWaitFor classifies controller availability without accepting source authority.
func AutomaticSourceWaitFor(cause error, age time.Duration, source string) *AutomaticSourceWait {
	if !errors.Is(cause, ErrNotReady) || errors.Is(cause, ErrRecoveryRejected) ||
		age < 0 || age >= AutomaticSourceWaitLimit {
		return nil
	}
	var reply redis.Error
	if errors.As(cause, &reply) && !errors.Is(cause, redis.Nil) {
		switch strings.TrimPrefix(reply.Error(), "ERR ") {
		case "SYSTEM_SOURCE_NOT_READY", "SYSTEM_SOURCE_NOT_READY_STATE", "SYSTEM_SOURCE_NOT_READY_TRIP",
			"SYSTEM_SOURCE_NOT_READY_PERMIT_EXPIRED", "SYSTEM_SOURCE_NOT_READY_PERMIT_MISMATCH",
			"SYSTEM_CANARY_OTHER_SOURCE", "SYSTEM_SOURCE_BACKOFF", "SYSTEM_SOURCE_RAMP_BACKOFF",
			"SYSTEM_SERVICE_CLOSED":
		default:
			return nil // Unknown bindings or protocol failures are not availability waits.
		}
	}
	delay := 30 * time.Second
	for delay < 5*time.Minute && age > delay {
		delay *= 2
	}
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(source))
	return &AutomaticSourceWait{Cause: cause, Delay: delay + time.Duration(h.Sum32()%5000)*time.Millisecond}
}
