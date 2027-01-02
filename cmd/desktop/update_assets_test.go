package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func testDesktopAsset(suffix string) githubAsset {
	name := "WeKnora-Lite-App_v1.2.3_" + suffix
	return githubAsset{
		Name: name, BrowserDownloadURL: updateReleasesURL + "/download/v1.2.3/" + name,
		Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("fixture"))),
	}
}

func TestDesktopUpdateTrustsOnlyOfficialPlatformPackages(t *testing.T) {
	for _, tt := range []struct{ os, arch, suffix, local string }{
		{"windows", "amd64", "windows_amd64_setup.exe", "setup.exe"},
		{"darwin", "arm64", "macOS_arm64.dmg", "update.dmg"},
		{"darwin", "amd64", "macOS_universal.dmg", "update.dmg"},
		{"linux", "amd64", "linux_amd64.tar.gz", "update.tar.gz"},
	} {
		asset := testDesktopAsset(tt.suffix)
		release := githubRelease{TagName: "v1.2.3", Assets: []githubAsset{asset}}
		update := findDesktopUpdate(release, tt.os, tt.arch)
		require.NotNil(t, update)
		require.Equal(t, tt.local, update.localName)
		require.Equal(t, asset.BrowserDownloadURL, update.url)
	}
	original := testDesktopAsset("windows_amd64_setup.exe")
	for _, change := range []func(*githubAsset){
		func(a *githubAsset) { a.Digest = "" },
		func(a *githubAsset) { a.Digest = "sha256:ff" },
		func(a *githubAsset) { a.Name = "../" + a.Name },
		func(a *githubAsset) { a.Name += ".sha256" },
		func(a *githubAsset) { a.BrowserDownloadURL = "https://example.org/file.exe" },
	} {
		asset := original
		change(&asset)
		release := githubRelease{TagName: "v1.2.3", Assets: []githubAsset{asset}}
		require.Nil(t, findDesktopUpdate(release, "windows", "amd64"))
	}
	for _, location := range []string{"http://release-assets.githubusercontent.com/file", "https://example.org/file"} {
		require.Error(t, checkUpdateRedirect(httptest.NewRequest(http.MethodGet, location, nil), nil))
	}
}

func TestDesktopUpdateAuthenticatesBeforeInstall(t *testing.T) {
	release := githubRelease{TagName: "v1.2.3", Assets: []githubAsset{testDesktopAsset("macOS_arm64.dmg")}}
	update := findDesktopUpdate(release, "darwin", "arm64")
	require.NotNil(t, update)
	bad, err := update.save(strings.NewReader("corrupt"))
	require.Error(t, err)
	require.Empty(t, bad)
	path, err := update.save(strings.NewReader("fixture"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(path)) })
	require.True(t, update.verified(path))
	require.NoError(t, os.WriteFile(path, []byte("changed"), 0o600))
	require.False(t, update.verified(path))
}
