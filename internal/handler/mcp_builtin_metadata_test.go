package handler

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestBuiltinMetadataSyncRefreshesOnlyUnsyncedSharedBuiltins(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var noDeadline bool
	done := make(chan struct{}, 8)
	release := make(chan struct{})
	s := &builtinMetadataSync{refresh: func(ctx context.Context, _ uint64, id string) (*types.MCPMetadata, error) {
		_, hasDeadline := ctx.Deadline()
		<-release
		mu.Lock()
		noDeadline = noDeadline || !hasDeadline || ctx.Err() != nil
		calls = append(calls, id)
		mu.Unlock()
		done <- struct{}{}
		return &types.MCPMetadata{}, nil
	}}
	services := []*types.MCPService{
		{ID: "shared", IsBuiltin: true, Enabled: true},
		{ID: "synced", IsBuiltin: true, Enabled: true},
		{ID: "oauth", IsBuiltin: true, Enabled: true, AuthConfig: &types.MCPAuthConfig{AuthType: types.MCPAuthOAuth}},
		{ID: "disabled", IsBuiltin: true},
		{ID: "own", Enabled: true},
	}
	resp := make([]*dto.MCPServiceResponse, len(services))
	for i := range resp {
		resp[i] = &dto.MCPServiceResponse{}
	}
	resp[1].Catalog = &dto.MCPCatalogSummary{}

	// The request context is cancelled as soon as the list returns.
	ctx, cancel := context.WithCancel(context.Background())
	s.start(ctx, 7, services, resp)
	cancel()
	s.start(context.Background(), 7, services, resp) // in flight: deduplicated
	s.start(context.Background(), 0, services, resp) // no workspace
	close(release)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("background sync did not run")
	}
	select {
	case <-done:
		t.Fatal("sync ran more than once")
	case <-time.After(100 * time.Millisecond):
	}
	mu.Lock()
	require.Equal(t, []string{"shared"}, calls)
	require.False(t, noDeadline, "sync must outlive the request but carry its own timeout")
	mu.Unlock()

	// Another workspace syncs its own directory.
	s.start(context.Background(), 8, services, resp)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("second workspace did not sync")
	}
}

func TestBuiltinMetadataSyncRetriesAfterWindow(t *testing.T) {
	runs := make(chan struct{}, 4)
	s := &builtinMetadataSync{refresh: func(context.Context, uint64, string) (*types.MCPMetadata, error) {
		runs <- struct{}{}
		return nil, context.DeadlineExceeded
	}}
	services := []*types.MCPService{{ID: "shared", IsBuiltin: true, Enabled: true}}
	resp := []*dto.MCPServiceResponse{{}}

	s.start(context.Background(), 1, services, resp)
	<-runs
	s.start(context.Background(), 1, services, resp)
	select {
	case <-runs:
		t.Fatal("retried inside the retry window")
	case <-time.After(100 * time.Millisecond):
	}

	s.started.Store("1/shared", time.Now().Add(-builtinMetadataSyncRetry))
	s.start(context.Background(), 1, services, resp)
	select {
	case <-runs:
	case <-time.After(5 * time.Second):
		t.Fatal("did not retry after the window")
	}
}

func TestBuiltinMetadataSyncNilSafe(t *testing.T) {
	var s *builtinMetadataSync
	require.NotPanics(t, func() {
		s.start(context.Background(), 1,
			[]*types.MCPService{{ID: "x", IsBuiltin: true, Enabled: true}}, []*dto.MCPServiceResponse{{}})
	})
}
