package secrets

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestKeyringProbeHelper(t *testing.T) {
	if os.Getenv("WEKNORA_TEST_PROBE") != "1" {
		return
	}
	store, err := NewBestEffortStore()
	if os.Getenv("WEKNORA_TEST_EXPECT_TIMEOUT") == "1" {
		require.Nil(t, store)
		require.EqualError(t, err, "keyring availability probe timed out")
	} else {
		require.NoError(t, err)
		_, ok := store.(*FileStore)
		require.True(t, ok)
	}
}

func TestKeyringProbeDoesNotSwitchStoresWhenBusIsUnresponsive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bus.sock")
	listener, err := net.Listen("unix", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan struct{})
	done := make(chan struct{})
	release := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		close(accepted)
		defer func() { _ = conn.Close() }()
		<-release
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestKeyringProbeHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "WEKNORA_TEST_PROBE=1", "WEKNORA_TEST_EXPECT_TIMEOUT=1",
		"XDG_CONFIG_HOME="+dir, "DBUS_SESSION_BUS_ADDRESS=unix:path="+path)
	output, err := cmd.CombinedOutput()
	close(release)
	_ = listener.Close()
	<-done
	require.NoError(t, ctx.Err(), "probe did not return while the bus was stalled")
	require.NoError(t, err, string(output))
	require.NotContains(t, strings.ToLower(string(output)), "race detected")
	select {
	case <-accepted:
	default:
		t.Fatal("probe never connected to the fixture bus")
	}
}

func TestKeyringProbeKeepsFileFallbackWhenBusIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestKeyringProbeHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "WEKNORA_TEST_PROBE=1", "WEKNORA_TEST_EXPECT_TIMEOUT=0",
		"XDG_CONFIG_HOME="+dir, "DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(dir, "absent.sock"))
	output, err := cmd.CombinedOutput()
	require.False(t, errors.Is(ctx.Err(), context.DeadlineExceeded))
	require.NoError(t, err, string(output))
}
