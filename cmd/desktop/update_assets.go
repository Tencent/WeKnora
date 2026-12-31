package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/semver"
)

const (
	updateReleasesURL = "https://github.com/Tencent/WeKnora/releases"
	maxUpdateBytes    = 2 << 30
)

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
}

type githubRelease struct {
	TagName string        `json:"tag_name"`
	Assets  []githubAsset `json:"assets"`
}

type desktopUpdate struct {
	url, localName string
	digest         []byte
}

// Match the artifacts built by release-lite.yml. GitHub's release API supplies
// the expected digest over a separate HTTPS connection. Neither a download
// response nor an asset name can choose the local destination.
func findDesktopUpdate(release githubRelease, goos, arch string) *desktopUpdate {
	if !semver.IsValid("v"+strings.TrimPrefix(release.TagName, "v")) || (arch != "amd64" && arch != "arm64") {
		return nil
	}
	var suffixes []string
	var localName string
	switch goos {
	case "darwin":
		suffixes = []string{"macOS_" + arch + ".dmg", "macOS_universal.dmg"}
		localName = "update.dmg"
	case "windows":
		suffixes = []string{"windows_" + arch + "_setup.exe"}
		localName = "setup.exe"
	case "linux":
		suffixes = []string{"linux_" + arch + ".tar.gz"}
		localName = "update.tar.gz"
	default:
		return nil
	}
	for _, suffix := range suffixes {
		name := "WeKnora-Lite-App_" + release.TagName + "_" + suffix
		url := updateReleasesURL + "/download/" + release.TagName + "/" + name
		for _, asset := range release.Assets {
			if asset.Name != name || asset.BrowserDownloadURL != url {
				continue
			}
			raw, ok := strings.CutPrefix(asset.Digest, "sha256:")
			digest, err := hex.DecodeString(raw)
			if ok && err == nil && len(digest) == sha256.Size {
				return &desktopUpdate{url: url, localName: localName, digest: digest}
			}
		}
	}
	return nil
}

func checkUpdateRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 5 || req.URL.Scheme != "https" || req.URL.User != nil ||
		(req.URL.Host != "release-assets.githubusercontent.com" && req.URL.Host != "objects.githubusercontent.com") {
		return fmt.Errorf("untrusted update redirect")
	}
	return nil
}

func (u *desktopUpdate) save(body io.Reader) (string, error) {
	dir, err := os.MkdirTemp("", "weknora-lite-update-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, u.localName)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		hash := sha256.New()
		var n int64
		n, err = io.Copy(io.MultiWriter(out, hash), io.LimitReader(body, maxUpdateBytes+1))
		closeErr := out.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil && (n == 0 || n > maxUpdateBytes || !bytes.Equal(hash.Sum(nil), u.digest)) {
			err = fmt.Errorf("update failed SHA-256 or size verification")
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return path, nil
}

// The confirmation dialog can stay open indefinitely. Check the file again
// immediately before handing it to the platform installer.
func (u *desktopUpdate) verified(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxUpdateBytes {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	hash := sha256.New()
	_, err = io.Copy(hash, io.LimitReader(f, maxUpdateBytes+1))
	return err == nil && bytes.Equal(hash.Sum(nil), u.digest)
}
