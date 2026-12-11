package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/runtime"
)

// sessionSecretPurger is the part of SessionSecretService the runner needs.
type sessionSecretPurger interface {
	Purge(ctx context.Context) (int64, error)
}

// SessionSecretRetentionRunner periodically deletes session secrets that
// expired or whose session was deleted. Reads already ignore such rows, so
// the sweep only reclaims storage and keeps no ciphertext longer than needed.
// It follows AuditLogRetentionRunner: a bare ticker, started once, stopped
// from the resource cleaner.
type SessionSecretRetentionRunner struct {
	purger       sessionSecretPurger
	interval     time.Duration
	startupDelay time.Duration

	startOnce sync.Once
	stopOnce  sync.Once
	stopCh    chan struct{}
	doneCh    chan struct{}
	// started lets Stop return at once for a runner that never started,
	// instead of waiting on a doneCh no goroutine will close.
	started atomic.Bool
}

const (
	sessionSecretPurgeInterval     = time.Hour
	sessionSecretPurgeStartupDelay = 5 * time.Minute
	sessionSecretPurgeTimeout      = 30 * time.Second
)

// NewSessionSecretRetentionRunner constructs the runner. Nothing runs until Start.
func NewSessionSecretRetentionRunner(secrets *SessionSecretService) *SessionSecretRetentionRunner {
	runner := &SessionSecretRetentionRunner{
		interval:     sessionSecretPurgeInterval,
		startupDelay: sessionSecretPurgeStartupDelay,
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
	}
	if secrets != nil {
		runner.purger = secrets
	}
	return runner
}

// Start launches the sweep loop. Calling it again is a no-op.
func (r *SessionSecretRetentionRunner) Start() {
	if r == nil || r.purger == nil {
		return
	}
	r.startOnce.Do(func() {
		r.started.Store(true)
		go r.loop()
	})
}

// StopWithin signals the loop to exit and waits up to timeout for it;
// timeout <= 0 waits until it returns. Idempotent.
func (r *SessionSecretRetentionRunner) StopWithin(timeout time.Duration) {
	if r == nil || !r.started.Load() {
		return
	}
	r.stopOnce.Do(func() { close(r.stopCh) })
	if runtime.WaitFor(r.doneCh, timeout) {
		return
	}
	logger.Warnf(context.Background(), "[session-secrets] sweep still running after %s; continuing shutdown", timeout)
}

func (r *SessionSecretRetentionRunner) loop() {
	defer close(r.doneCh)
	timer := time.NewTimer(r.startupDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-r.stopCh:
		return
	}
	r.runOnce()
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			r.runOnce()
		case <-r.stopCh:
			return
		}
	}
}

func (r *SessionSecretRetentionRunner) runOnce() {
	ctx, cancel := context.WithTimeout(context.Background(), sessionSecretPurgeTimeout)
	defer cancel()
	deleted, err := r.purger.Purge(ctx)
	if err != nil {
		logger.Warnf(ctx, "[session-secrets] sweep failed: %v", err)
		return
	}
	if deleted > 0 {
		logger.Infof(ctx, "[session-secrets] sweep deleted %d secrets", deleted)
	}
}
