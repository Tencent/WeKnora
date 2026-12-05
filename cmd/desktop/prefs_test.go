package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func TestDesktopSigningKeyKeepsExistingAESHMAC(t *testing.T) {
	dir := t.TempDir()
	aes := "abcdefghijklmnopqrstuvwxyz123456"
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("JWT_SECRET", "weknora-jwt-secret")
	t.Setenv("SYSTEM_AES_KEY", aes)
	require.Equal(t, aes, string(utils.SystemHMACKey()))
	require.NoError(t, ensureDesktopSigningKeyInDir(dir))
	require.Equal(t, aes, string(utils.SystemHMACKey()))
	_, err := os.Stat(filepath.Join(dir, "signing.key"))
	require.True(t, os.IsNotExist(err), "the AES key must not be copied into signing.key")
	require.NotEqual(t, aes, os.Getenv("JWT_SECRET"))
	require.GreaterOrEqual(t, len(os.Getenv("JWT_SECRET")), 32)
}

func TestDesktopLocalFilesDir(t *testing.T) {
	require.Equal(t, filepath.Join("/Users/dev", ".weknora", "data", "files"), desktopLocalFilesDir("/Users/dev"))
}

func TestUseDesktopFilesDirReplacesDockerDefault(t *testing.T) {
	require.True(t, useDesktopFilesDir(""))
	require.True(t, useDesktopFilesDir("/data/files"))
	require.True(t, useDesktopFilesDir("./data/files"))
	require.False(t, useDesktopFilesDir(filepath.Join(t.TempDir(), "custom-files")))
}

// setTestHome relocates the home directory for this case and returns it. os.UserHomeDir reads HOME on POSIX and
// USERPROFILE on Windows, so a case that only sets HOME silently keeps the real one on Windows.
func setTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	return home
}

func TestConfigureDesktopFileStorageUsesHomeWeKnora(t *testing.T) {
	home := setTestHome(t)
	t.Setenv("LOCAL_STORAGE_BASE_DIR", "/data/files")
	configureDesktopFileStorage("")
	require.Equal(t, filepath.Join(home, ".weknora", "data", "files"), os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	info, err := os.Stat(os.Getenv("LOCAL_STORAGE_BASE_DIR"))
	require.NoError(t, err)
	require.True(t, info.IsDir())
}

func TestLegacyDesktopFilesDirFollowsTheOldResolution(t *testing.T) {
	appSupport := "/Users/dev/Library/Application Support/WeKnora"
	require.Equal(t, filepath.Join(appSupport, "data", "files"), legacyDesktopFilesDir("", appSupport))
	require.Equal(t, filepath.Join(appSupport, "data", "files"), legacyDesktopFilesDir("/data/files", appSupport))
	require.Equal(t, filepath.Join(appSupport, "custom", "files"), legacyDesktopFilesDir("custom/files", appSupport))
}

func TestConfigureDesktopFileStorageMigratesFromTheBundleDir(t *testing.T) {
	home := setTestHome(t)
	t.Setenv("LOCAL_STORAGE_BASE_DIR", "custom/files")
	old := filepath.Join(home, "Library", "Application Support", "WeKnora", "custom", "files")
	require.NoError(t, os.MkdirAll(filepath.Join(old, "1"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(old, "1", "a.txt"), []byte("a"), 0o600))

	configureDesktopFileStorage("/Applications/WeKnora.app/Contents/MacOS/WeKnora")

	require.FileExists(t, filepath.Join(home, ".weknora", "data", "files", "1", "a.txt"))
}

func TestEnsureDesktopLiteEditionOverridesDefaultStandard(t *testing.T) {
	old := handler.Edition
	t.Cleanup(func() { handler.Edition = old })
	handler.Edition = "standard"
	ensureDesktopLiteEdition()
	require.Equal(t, "lite", handler.Edition)
}

// setTestConfigHome points the preferences at a fresh directory: the product reads XDG_CONFIG_HOME on POSIX and
// os.UserConfigDir's AppData on Windows, so a case that only sets the first writes into the real profile there.
func setTestConfigHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
}

func TestApprovalModeDefaultsToAsk(t *testing.T) {
	setTestConfigHome(t)
	require.Equal(t, "ask", LoadApprovalMode())
}

func TestSaveApprovalModeRejectsUnknownValue(t *testing.T) {
	setTestConfigHome(t)
	require.Error(t, SaveApprovalMode("yolo"))
}

// "full" makes Build return ErrFullAccessHasNoPolicy, i.e. nothing runs at
// all, and it must never become a saved default.
func TestSaveApprovalModeRejectsFull(t *testing.T) {
	setTestConfigHome(t)
	require.Error(t, SaveApprovalMode("full"))
}

func TestSaveApprovalModeRoundTrips(t *testing.T) {
	setTestConfigHome(t)
	for _, mode := range []string{"auto", "ask"} {
		require.NoError(t, SaveApprovalMode(mode))
		require.Equal(t, mode, LoadApprovalMode())
	}
}

func TestProjectDirsRoundTrip(t *testing.T) {
	setTestConfigHome(t)
	root := t.TempDir()
	dirs := []string{filepath.Join(root, "My Project"), filepath.Join(root, "other")}
	require.NoError(t, SaveProjectDirs(dirs))
	require.Equal(t, dirs, LoadProjectDirs())
}

func TestSaveProjectDirsRejectsRelativePath(t *testing.T) {
	setTestConfigHome(t)
	require.Error(t, SaveProjectDirs([]string{"relative/dir"}))
}

func TestAppendApprovedProjectDirDedupes(t *testing.T) {
	setTestConfigHome(t)
	dir := t.TempDir()
	got, err := appendApprovedProjectDir(dir)
	require.NoError(t, err)
	require.Equal(t, filepath.Clean(dir), got)
	again, err := appendApprovedProjectDir(dir)
	require.NoError(t, err)
	require.Equal(t, filepath.Clean(dir), again)
	require.Equal(t, []string{filepath.Clean(dir)}, LoadProjectDirs())
}

func TestAppendApprovedProjectDirFromFileParent(t *testing.T) {
	setTestConfigHome(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.md")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o644))
	got, err := appendApprovedProjectDir(filepath.Dir(file))
	require.NoError(t, err)
	require.Equal(t, filepath.Clean(dir), got)
	require.Equal(t, []string{filepath.Clean(dir)}, LoadProjectDirs())
}

func TestRemoveApprovedProjectDirRemovesOnlyThatPath(t *testing.T) {
	setTestConfigHome(t)
	keep := t.TempDir()
	drop := t.TempDir()
	_, err := appendApprovedProjectDir(keep)
	require.NoError(t, err)
	_, err = appendApprovedProjectDir(drop)
	require.NoError(t, err)

	require.NoError(t, removeApprovedProjectDir(drop+"/"))
	require.Equal(t, []string{filepath.Clean(keep)}, LoadProjectDirs())
}

func TestRemoveApprovedProjectDirIsIdempotent(t *testing.T) {
	setTestConfigHome(t)
	dir := t.TempDir()
	require.NoError(t, removeApprovedProjectDir(dir))
	require.Empty(t, LoadProjectDirs())
}

func TestSetProjectDirsIsNotAWailsMethod(t *testing.T) {
	typ := reflect.TypeOf(&App{})
	_, ok := typ.MethodByName("SetProjectDirs")
	require.False(t, ok, "replacing the allowlist from the webview is not an authorization path")
	_, ok = typ.MethodByName("RemoveProjectDir")
	require.True(t, ok)
	_, ok = typ.MethodByName("PickProjectDir")
	require.True(t, ok)
}
