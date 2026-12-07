package tools

import (
	"context"
	"runtime/debug"

	"github.com/Tencent/WeKnora/internal/logger"
)

// GoRecovered runs fn on a new goroutine and contains a panic raised there.
//
// recover only covers the goroutine that calls it, so the barrier in
// executeRecovered (registry.go) protects the call to tool.Execute alone: a
// goroutine a tool starts for itself must install its own barrier, or one
// panic escapes every recover site and takes the process down.
//
// Deferred calls inside fn still run while a panic unwinds, so wait groups and
// cleanup are released. A caller that must also degrade the failed work into an
// error result uses RecoverGoroutine directly and records it in onPanic.
func GoRecovered(ctx context.Context, fn func()) {
	go func() {
		defer RecoverGoroutine(ctx, "", nil)
		fn()
	}()
}

// RecoverGoroutine is deferred by a goroutine that must not let a panic escape
// (either directly or through GoRecovered). It logs the panic with its stack,
// then calls onPanic — when set — on that same goroutine so the caller can mark
// the failed unit of work. label names that work in the log; an empty one
// leaves it unnamed.
//
// onPanic deliberately receives no panic value: a recovered value carries
// internals (paths, addresses) that must not reach the model or the user.
func RecoverGoroutine(ctx context.Context, label string, onPanic func()) {
	r := recover()
	if r == nil {
		return
	}
	where := "[ToolGoroutine]"
	if label != "" {
		where += " " + label
	}
	logger.Errorf(ctx, "%s panicked: %v\n%s", where, r, debug.Stack())
	if onPanic != nil {
		onPanic()
	}
}
