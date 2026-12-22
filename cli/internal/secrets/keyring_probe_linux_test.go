package secrets

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/require"
)

func TestKeyringProbeHelper(t *testing.T) {
	if os.Getenv("WEKNORA_TEST_PROBE") != "1" {
		return
	}
	var store Store
	var err error
	if os.Getenv("WEKNORA_TEST_EXPECT_UNLOCK") == "1" {
		store, err = NewBestEffortStore()
	} else {
		store, err = ProbeStore(NewBestEffortStore)
	}
	if os.Getenv("WEKNORA_TEST_EXPECT_UNLOCK") == "1" {
		require.NoError(t, err)
		_, ok := store.(*KeyringStore)
		require.True(t, ok)
		return
	}
	if os.Getenv("WEKNORA_TEST_EXPECT_TIMEOUT") == "1" {
		require.Nil(t, store)
		require.EqualError(t, err, "keyring availability probe timed out")
	} else {
		require.NoError(t, err)
		_, ok := store.(*FileStore)
		require.True(t, ok)
	}
}

type unlockPromptFixture struct {
	conn *dbus.Conn
}

func (*unlockPromptFixture) Get(string, string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant([]dbus.ObjectPath{"/org/freedesktop/secrets/collection/login"}), nil
}

func (*unlockPromptFixture) Unlock([]dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	return []dbus.ObjectPath{}, "/org/freedesktop/secrets/prompt/unlock", nil
}

func (s *unlockPromptFixture) Prompt(string) *dbus.Error {
	go func() {
		time.Sleep(3 * time.Second)
		_ = s.conn.Emit("/org/freedesktop/secrets/prompt/unlock", "org.freedesktop.Secret.Prompt.Completed",
			false, dbus.MakeVariant([]dbus.ObjectPath{"/org/freedesktop/secrets/collection/login"}))
	}()
	return nil
}

func (*unlockPromptFixture) SearchItems(map[string]string) ([]dbus.ObjectPath, *dbus.Error) {
	return []dbus.ObjectPath{}, nil
}

func TestNormalKeyringProbeWaitsForUnlockPrompt(t *testing.T) {
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	daemon := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	stdout, err := daemon.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, daemon.Start())
	t.Cleanup(func() { _ = daemon.Process.Kill(); _ = daemon.Wait() })
	scanner := bufio.NewScanner(stdout)
	require.True(t, scanner.Scan())
	address := scanner.Text()
	conn, err := dbus.Connect(address)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = conn.RequestName("org.freedesktop.secrets", dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	fixture := &unlockPromptFixture{conn: conn}
	require.NoError(t, conn.Export(fixture, "/org/freedesktop/secrets", "org.freedesktop.Secret.Service"))
	require.NoError(t, conn.Export(fixture, "/org/freedesktop/secrets", "org.freedesktop.DBus.Properties"))
	require.NoError(t, conn.Export(fixture, "/org/freedesktop/secrets/prompt/unlock", "org.freedesktop.Secret.Prompt"))
	require.NoError(t, conn.Export(fixture,
		"/org/freedesktop/secrets/collection/login", "org.freedesktop.Secret.Collection"))
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestKeyringProbeHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "WEKNORA_TEST_PROBE=1", "WEKNORA_TEST_EXPECT_UNLOCK=1",
		"DBUS_SESSION_BUS_ADDRESS="+address)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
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
