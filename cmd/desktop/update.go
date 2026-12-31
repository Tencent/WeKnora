package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/logger"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/mod/semver"
)

func checkUpdate(ctx context.Context, currentVersion string, showUpToDate bool, autoDownload bool) {
	go func() {
		if currentVersion == "unknown" || currentVersion == "" {
			if showUpToDate {
				wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{
					Type:          wailsruntime.InfoDialog,
					Title:         "Check for Updates",
					Message:       "Unable to determine the current version. Cannot check for updates.",
					Buttons:       []string{"OK"},
					DefaultButton: "OK",
				})
			}
			return
		}

		if !strings.HasPrefix(currentVersion, "v") {
			currentVersion = "v" + currentVersion
		}

		client := &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		req, err := http.NewRequest("GET", "https://api.github.com/repos/Tencent/WeKnora/releases/latest", nil)
		if err != nil {
			logger.Warnf(context.Background(), "Check update failed: %v", err)
			return
		}

		// Add User-Agent header which is required/recommended by GitHub API
		req.Header.Set("User-Agent", "WeKnora-Lite-Desktop-App")

		// Add Authorization header if GITHUB_TOKEN is present to increase rate limit
		if token := os.Getenv("GITHUB_TOKEN"); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}

		resp, err := client.Do(req)
		if err != nil {
			logger.Warnf(context.Background(), "Check update failed: %v", err)
			if showUpToDate {
				wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{
					Type:          wailsruntime.ErrorDialog,
					Title:         "Check Update Failed",
					Message:       fmt.Sprintf("Failed to connect to GitHub to check for updates:\n%v", err),
					Buttons:       []string{"OK"},
					DefaultButton: "OK",
				})
			}
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			logger.Warnf(context.Background(), "GitHub API returned status code: %d", resp.StatusCode)
			if showUpToDate {
				msg := fmt.Sprintf("GitHub API returned an unexpected status code: %d", resp.StatusCode)
				if resp.StatusCode == 403 {
					msg = "GitHub API rate limit exceeded. Please try again later."
				}
				wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{
					Type:          wailsruntime.ErrorDialog,
					Title:         "Check Update Failed",
					Message:       msg,
					Buttons:       []string{"OK"},
					DefaultButton: "OK",
				})
			}
			return
		}

		var release githubRelease
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&release); err != nil {
			logger.Warnf(context.Background(), "Failed to parse release info: %v", err)
			return
		}

		latestVersion := release.TagName
		if !strings.HasPrefix(latestVersion, "v") {
			latestVersion = "v" + latestVersion
		}

		if semver.IsValid(latestVersion) && semver.IsValid(currentVersion) {
			if semver.Compare(latestVersion, currentVersion) > 0 {
				update := findDesktopUpdate(release, runtime.GOOS, runtime.GOARCH)

				if autoDownload && update != nil {
					// Silent download in background
					downloadAndInstall(ctx, update, latestVersion, true)
					return
				}

				msg := fmt.Sprintf("A new version of WeKnora Lite is available!\n\nCurrent version: %s\nLatest version: %s\n\nWould you like to download it now?", currentVersion, latestVersion)
				choice, _ := wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{
					Type:          wailsruntime.InfoDialog,
					Title:         "Update Available",
					Message:       msg,
					Buttons:       []string{"Download", "Cancel"},
					DefaultButton: "Download",
				})
				if choice == "Download" {
					if update != nil {
						downloadAndInstall(ctx, update, latestVersion, false)
					} else {
						// Fallback to opening the release page if no specific asset is found
						wailsruntime.BrowserOpenURL(ctx, updateReleasesURL+"/latest")
					}
				}
				return
			}
		}

		if showUpToDate {
			wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{
				Type:          wailsruntime.InfoDialog,
				Title:         "Up to Date",
				Message:       fmt.Sprintf("You are using the latest version of WeKnora Lite.\n\nCurrent version: %s", currentVersion),
				Buttons:       []string{"OK"},
				DefaultButton: "OK",
			})
		}
	}()
}

func downloadAndInstall(ctx context.Context, update *desktopUpdate, latestVersion string, silent bool) {
	client := &http.Client{Timeout: 15 * time.Minute, CheckRedirect: checkUpdateRedirect}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, update.url, nil)
	if err != nil {
		return
	}
	var savePath string
	resp, err := client.Do(req)
	if err == nil {
		if resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("unexpected update status %d", resp.StatusCode)
		} else {
			savePath, err = update.save(resp.Body)
		}
		_ = resp.Body.Close()
	}
	if err != nil {
		logger.Warnf(ctx, "Update download or verification failed: %v", err)
		if !silent {
			_, _ = wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{
				Type: wailsruntime.ErrorDialog, Title: "Download Failed",
				Message: "Could not download and verify the update. No changes were made.",
				Buttons: []string{"OK"}, DefaultButton: "OK",
			})
		}
		return
	}
	choice, _ := wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{
		Type: wailsruntime.InfoDialog, Title: "Update Ready",
		Message: fmt.Sprintf("WeKnora Lite %s has been verified. Restart and install now?", latestVersion),
		Buttons: []string{"Restart Now", "Later"}, DefaultButton: "Restart Now",
	})
	if choice != "Restart Now" || !update.verified(savePath) {
		_ = os.RemoveAll(filepath.Dir(savePath))
		return
	}
	applyUpdateAndRestart(ctx, savePath)
}

// desktopAboutVersion 优先使用构建脚本注入的 handler.Version，否则尝试读取仓库根目录 VERSION（本地 wails dev 等未带 ldflags 时）。
func desktopAboutVersion() string {
	if v := strings.TrimSpace(handler.Version); v != "" && v != "unknown" {
		return v
	}
	for _, p := range []string{
		"VERSION",
		filepath.Join("..", "..", "VERSION"),
		filepath.Join("..", "..", "..", "VERSION"),
	} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if v := strings.TrimSpace(string(b)); v != "" {
			return v
		}
	}
	return "unknown"
}

// Installer paths and arguments stay in a private directory and never
// incorporate filenames supplied by the release.
func applyUpdateAndRestart(ctx context.Context, savePath string) {
	dir := filepath.Dir(savePath)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		executable, err := os.Executable()
		if err != nil {
			return
		}
		const script = `@echo off
setlocal DisableDelayedExpansion
timeout /t 2 /nobreak
start /wait "" "%~dp0setup.exe" /S
start "" "%WK_RESTART%"
del "%~f0"
`
		if err := os.WriteFile(filepath.Join(dir, "install.bat"), []byte(script), 0o600); err != nil {
			logger.Warnf(ctx, "Failed to prepare installer: %v", err)
			return
		}
		cmd = exec.Command("cmd.exe", "/D", "/C", "install.bat")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "WK_RESTART="+executable)
	case "darwin":
		executable, err := os.Executable()
		if err != nil {
			return
		}
		bundle := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
		if filepath.Base(bundle) != "WeKnora Lite.app" {
			cmd = exec.Command("/usr/bin/open", savePath)
			break
		}
		// Keep paths out of the script. If the installed application is
		// read-only, let Finder handle installation instead of elevating.
		const script = `set -eu
sleep 2
mount="$1/mount"
mkdir "$mount"
/usr/bin/hdiutil attach "$2" -mountpoint "$mount" -nobrowse -readonly -quiet
trap '/usr/bin/hdiutil detach "$mount" -force' EXIT
app="$mount/WeKnora Lite.app"
test -d "$app" && test ! -L "$app" || exit 1
if ! stage=$(/usr/bin/mktemp -d "${3%/*}/.weknora-update.XXXXXXXX"); then
    /usr/bin/open "$2"
    exit 1
fi
/usr/bin/ditto "$app" "$stage/new.app"
/bin/mv "$3" "$stage/previous.app"
if ! /bin/mv "$stage/new.app" "$3"; then
    /bin/mv "$stage/previous.app" "$3"
    exit 1
fi
/bin/rm -rf "$stage"
/usr/bin/open "$3"
`
		cmd = exec.Command("/bin/bash", "-c", script, "--", dir, savePath, bundle)
	default:
		cmd = exec.Command("xdg-open", savePath)
	}
	if err := cmd.Start(); err != nil {
		logger.Warnf(ctx, "Failed to start update: %v", err)
		return
	}
	wailsruntime.Quit(ctx)
}
