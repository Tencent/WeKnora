package tools

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSandboxMutationWaitCancellation(t *testing.T) {
	for _, mode := range []string{"write", "edit"} {
		t.Run(mode, func(t *testing.T) {
			const path = "/workspace/output/cancel.txt"
			sink := &fakeSandboxFileEditor{files: map[string][]byte{path: []byte("original")}}
			release, err := lockSandboxFile(context.Background(), "session-1", path)
			require.NoError(t, err)
			unlock := release
			var once sync.Once
			release = func() { once.Do(unlock) }
			t.Cleanup(release)
			ctx, cancel := context.WithCancel(sandboxFileTestContext())
			defer cancel()
			done := make(chan *types.ToolResult, 1)
			go func() {
				var result *types.ToolResult
				if mode == "write" {
					result, _ = NewWriteSandboxFileTool(sink, 0).Execute(ctx, mustWriteSandboxArgs(path, "replacement"))
				} else {
					result, _ = NewEditSandboxFileTool(sink).Execute(ctx,
						mustEditSandboxArgs(path, "original", "replacement", false))
				}
				done <- result
			}()
			require.Eventually(t, func() bool {
				sandboxFileMutations.mu.Lock()
				defer sandboxFileMutations.mu.Unlock()
				entry := sandboxFileMutations.locks["session-1\x00"+path]
				return entry != nil && entry.refs == 2
			}, time.Second, time.Millisecond, "second mutation must be queued before cancel")
			cancel()
			select {
			case result := <-done:
				release()
				require.NotNil(t, result)
				require.False(t, result.Success)
				require.Contains(t, result.Error, "context canceled")
			case <-time.After(time.Second):
				release()
				<-done
				t.Error("canceled file mutation remained blocked on another tool's lock")
			}
			require.Equal(t, "original", string(sink.files[path]))
			require.Zero(t, sink.writes, "canceled queued work must not reach the backend")
		})
	}
}
