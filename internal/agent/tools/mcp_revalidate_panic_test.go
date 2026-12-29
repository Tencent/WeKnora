package tools

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRevalidatorPanicIsNotSharedAsSuccessfulEmptyDirectory(t *testing.T) {
	for _, wait := range []bool{false, true} {
		name := "background_owner"
		if wait {
			name = "waiting_owner"
		}
		t.Run(name, func(t *testing.T) {
			r := NewMCPDirectoryRevalidator(time.Hour)
			clock := time.Unix(1_700_000_000, 0)
			r.now = func() time.Time { return clock }
			started, release := make(chan struct{}), make(chan struct{})
			joined := make(chan struct{}, 2)
			r.joined = func(string) { joined <- struct{}{} }
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			relist := func(ctx context.Context) ([]*types.MCPTool, error) {
				close(started)
				select {
				case <-release:
					panic("simulated directory provider failure")
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			type result struct {
				tools    []*types.MCPTool
				ok       bool
				panicked bool
			}
			owner := make(chan result, 1)
			go func() {
				var got result
				defer func() {
					got.panicked = recover() != nil
					owner <- got
				}()
				got.tools, got.ok = r.trigger(t.Context(), "directory", "test", wait, relist)
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("directory refresh did not start")
			}
			waitCtx, cancelWait := context.WithCancel(t.Context())
			defer cancelWait()
			canceled := make(chan result, 1)
			go func() {
				tools, ok := r.trigger(waitCtx, "directory", "test", true, relist)
				canceled <- result{tools: tools, ok: ok}
			}()
			select {
			case <-joined:
			case <-time.After(5 * time.Second):
				t.Fatal("cancelable caller did not join the directory refresh")
			}
			cancelWait()
			select {
			case got := <-canceled:
				require.False(t, got.ok)
			case <-time.After(5 * time.Second):
				t.Fatal("canceled caller remained blocked on the directory refresh")
			}
			follower := make(chan result, 1)
			go func() {
				tools, ok := r.trigger(t.Context(), "directory", "test", true, relist)
				follower <- result{tools: tools, ok: ok}
			}()
			select {
			case <-joined:
			case <-time.After(5 * time.Second):
				t.Fatal("waiting caller did not join the directory refresh")
			}
			close(release)
			select {
			case got := <-follower:
				require.False(t, got.ok, "a failed refresh must not be advertised as a successful empty directory")
				require.Empty(t, got.tools)
			case <-time.After(5 * time.Second):
				t.Fatal("waiting caller remained blocked after the provider panicked")
			}
			select {
			case got := <-owner:
				require.False(t, got.panicked, "the refresh must contain provider panics for synchronous callers too")
				require.False(t, got.ok)
			case <-time.After(5 * time.Second):
				t.Fatal("directory refresh owner did not finish")
			}

			clock = clock.Add(mcpRevalidateCooldown + time.Second)
			listed := []*types.MCPTool{{Name: "available_tool"}}
			tools, ok := r.trigger(
				t.Context(), "directory", "test", true,
				func(context.Context) ([]*types.MCPTool, error) { return listed, nil },
			)
			require.True(t, ok, "a subsequent successful refresh must not be blocked by the failed attempt")
			require.Equal(t, listed, tools)
		})
	}
}

func TestRevalidatorSuccessfulEmptyDirectoryRemainsSuccessful(t *testing.T) {
	r := NewMCPDirectoryRevalidator(time.Hour)
	tools, ok := r.trigger(t.Context(), "directory", "test", true, func(context.Context) ([]*types.MCPTool, error) {
		return nil, nil
	})
	require.True(t, ok)
	require.Empty(t, tools)
}
