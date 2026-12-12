package browserskill

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRealExtension(t *testing.T) {
	extension := os.Getenv("BROWSERSKILL_TEST_EXTENSION")
	if extension == "" {
		t.Skip(
			"set BROWSERSKILL_TEST_EXTENSION, BROWSERSKILL_TEST_BINARY, " +
				"BROWSERSKILL_TEST_CHROMIUM and BROWSERSKILL_TEST_PLAYWRIGHT",
		)
	}
	m := NewManager(testStore(t))
	m.binary = os.Getenv("BROWSERSKILL_TEST_BINARY")
	server := httptest.NewServer(m)
	defer server.Close()
	t.Cleanup(m.Close)
	m.publicURL = "ws" + strings.TrimPrefix(server.URL, "http") + "/extension"
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			// A dropped connection shows Chrome's own unobservable error page.
			panic(http.ErrAbortHandler)
		}
		if r.URL.Path == "/slow-error-page" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "<!doctype html><title>Fixture slow error</title>"+
				"<p>Visible error while response is loading</p>")
			w.(http.Flusher).Flush()
			select {
			case <-time.After(time.Second):
			case <-r.Context().Done():
			}
			return
		}
		if r.URL.Path == "/error-page" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "<!doctype html><title>Fixture error</title><p>Requested page does not exist</p>")
			return
		}
		if r.URL.Path == "/redirect-error" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><script>location.replace('/error-page')</script>`)
			return
		}
		if r.URL.Path == "/login" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><title>Fixture login</title>
<button>看过</button>
<form action="/login-complete" method="post">
<label>Account <input id="login-account" name="account"></label>
<label>Password <input id="login-password" type="password" name="password"></label>
<button id="login-submit" type="submit">Sign in</button></form>`)
			return
		}
		if r.URL.Path == "/login-complete" {
			if r.Method != http.MethodPost || r.FormValue("account") != "fixture-user" ||
				r.FormValue("password") != "fixture-password" {
				http.Error(w, "Fixture login failed", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<!doctype html><title>Fixture signed in</title><p>Fixture login complete</p>")
			return
		}
		if r.URL.Path == "/large-page" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<!doctype html><title>Large task fixture</title><p>Ready</p>"+
				strings.Repeat(
					"<section><h2>Entry</h2><button>Open</button><p>Sample page content</p></section>", 2000))
			return
		}
		if r.URL.Path == "/slow-resource" {
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/slow-page" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w,
				`<title>Slow resource fixture</title><p>Content is ready</p><img src="/slow-resource">`)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(
			w,
			`<!doctype html><title>BrowserSkill integration</title>
<label>Name <input id="name"></label>
<button id="save"
 onclick="document.querySelector('#result').textContent='你好 '+document.querySelector('#name').value">Save</button>
<p id="result"></p>
<a id="new-tab" href="/linked" target="_blank" rel="noopener">Open linked page</a>
<a id="broken-link" href="/broken">Broken link</a>
<button id="popup" onclick="window.open('/popup', '_blank', 'width=480,height=320')">Open popup</button>
<p id="scroll-target" style="margin-top:2400px">Scroll destination</p>`,
		)
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	scope := Scope{1, "real-extension-test"}
	type agentTab struct {
		ID  int    `json:"tab_id"`
		URL string `json:"url"`
	}
	agentTabs := func(ctx context.Context, scope Scope, session string) ([]agentTab, error) {
		listed, err := m.Call(ctx, scope, session, "tab_list", map[string]any{"scope": "agent"})
		if err != nil {
			return nil, err
		}
		var result struct {
			Tabs []agentTab `json:"tabs"`
		}
		err = json.Unmarshal(listed, &result)
		return result.Tabs, err
	}
	call := func(
		ctx context.Context, scope Scope, session, method string, params map[string]any,
	) (json.RawMessage, error) {
		started := time.Now()
		// This fixture client reads a fresh sync before each guarded operation.
		// Production callers must choose their action from the returned evidence;
		// the gateway never manufactures or refreshes their receipts.
		switch method {
		case "navigate", "navigate_back", "navigate_forward", "reload", "click", "fill", "press",
			"hover", "wheel", "scroll_to", "focus", "blur", "select", "evaluate", "tab_close":
			if status := m.Status(scope, session); status.SessionID != "" && !status.Paused {
				synced, err := m.Call(ctx, scope, session, "cooperate", map[string]any{
					"action": "sync", "tab_id": params["tab_id"],
				})
				if err != nil {
					return nil, err
				}
				var receipt struct {
					Context     string `json:"context_id"`
					Observation string `json:"observation_id"`
				}
				if err := json.Unmarshal(synced, &receipt); err != nil ||
					receipt.Context == "" || receipt.Observation == "" {
					return nil, fmt.Errorf("missing shared-control receipt: %s", synced)
				}
				params = maps.Clone(params)
				if params == nil {
					params = map[string]any{}
				}
				params["context_id"], params["observation_id"] = receipt.Context, receipt.Observation
			} else if method == "navigate" && !status.Paused {
				// Chrome can still be committing the initial about:blank when
				// session.start returns. Verify the new window before navigating.
				tabs, err := agentTabs(ctx, scope, session)
				deadline := time.Now().Add(3 * time.Second)
				for err == nil && len(tabs) == 1 && tabs[0].URL == "" && time.Now().Before(deadline) {
					time.Sleep(20 * time.Millisecond)
					tabs, err = agentTabs(ctx, scope, session)
				}
				if err != nil {
					return nil, err
				}
				if len(tabs) != 1 || tabs[0].URL != "about:blank" {
					return nil, fmt.Errorf("unexpected initial task tabs: %v", tabs)
				}
				params = maps.Clone(params)
				params["tab_id"] = tabs[0].ID
			}
		}
		result, err := m.Call(ctx, scope, session, method, params)
		t.Logf("browser RPC %s: %s (error=%v)", method, time.Since(started).Round(time.Millisecond), err)
		return result, err
	}
	link, err := m.Pair(ctx, scope, "")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := filepath.Abs("../../scripts/test_browserskill_extension.mjs")
	cmd := exec.CommandContext(ctx, "node", script)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	hostLines := make(chan string, 8)
	go func() {
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			hostLines <- scanner.Text()
		}
		close(hostLines)
	}()
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	browserDone := make(chan error, 1)
	go func() { browserDone <- cmd.Wait() }()
	defer func() {
		_, _ = io.WriteString(input, "close\n")
		_ = input.Close()
		select {
		case <-browserDone:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
		}
	}()
	if err = json.NewEncoder(input).Encode(map[string]string{
		"pairing": link, "extension": extension, "fixture": fixture.URL,
		"chromium":   os.Getenv("BROWSERSKILL_TEST_CHROMIUM"),
		"playwright": os.Getenv("BROWSERSKILL_TEST_PLAYWRIGHT"),
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-hostLines:
		if line != "ready" {
			t.Fatalf("extension host not ready: %s", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkBackground := func() {
		t.Helper()
		_, err := io.WriteString(input, "check-background\n")
		if err != nil {
			t.Fatal(err)
		}
		select {
		case line := <-hostLines:
			if line != `{"background":true}` {
				t.Fatalf("browser stole focus: %s", line)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for !m.Status(scope, "chat").Connected {
		select {
		case err := <-browserDone:
			t.Fatalf("extension host exited: %v", err)
		case <-ctx.Done():
			t.Fatal("extension did not connect")
		case <-tick.C:
		}
	}
	if err = m.Control(ctx, scope, "chat", "select"); err != nil {
		t.Fatal(err)
	}
	if m.Status(scope, "chat").SessionID != "" {
		t.Fatal("source selection opened a task before the first browser call")
	}
	if _, err = call(ctx, scope, "chat", "navigate", map[string]any{
		"url": fixture.URL, "wait_until": "domcontentloaded",
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := call(ctx, scope, "chat", "snapshot", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(snap), "Save") {
		t.Fatalf("page missing: %s", snap)
	}
	// Upgrading only the binary connects successfully but rejects existing
	// interactions. Exercise the actual extension's control/observation contract.
	_, err = m.Call(ctx, scope, "chat", "fill", map[string]any{"selector": "#name", "value": "blocked"})
	var controlErr *RPCError
	require.ErrorAs(t, err, &controlErr)
	require.Contains(t, string(controlErr.Data), "cooperation_sync_required")
	synced, err := m.Call(ctx, scope, "chat", "cooperate", map[string]any{"action": "sync"})
	require.NoError(t, err)
	var receipt struct {
		Context     string `json:"context_id"`
		Observation string `json:"observation_id"`
		Policy      string `json:"control_policy"`
	}
	require.NoError(t, json.Unmarshal(synced, &receipt))
	require.Equal(t, "target", receipt.Policy)
	require.NotEmpty(t, receipt.Context)
	require.NotEmpty(t, receipt.Observation)
	require.Contains(t, string(synced), "Save")
	waited, err := m.Call(ctx, scope, "chat", "wait_ms", map[string]any{"duration_ms": 20})
	require.NoError(t, err)
	require.JSONEq(t, `{"waited_ms":20}`, string(waited))
	_, err = m.Call(ctx, scope, "chat", "fill", map[string]any{"selector": "#name", "value": "implicit"})
	require.ErrorAs(t, err, &controlErr)
	require.Contains(t, string(controlErr.Data), "cooperation_sync_required")
	unchanged, err := m.Call(ctx, scope, "chat", "snapshot", nil)
	require.NoError(t, err)
	require.NotContains(t, string(unchanged), "implicit")
	// The daemon can supply a cached context, but never an observation.
	// On a live page neither an observation alone nor a bare navigation works.
	for _, params := range []map[string]any{
		{"url": fixture.URL + "/linked", "observation_id": receipt.Observation},
		{"url": fixture.URL + "/linked"},
	} {
		_, err = m.Call(ctx, scope, "chat", "navigate", params)
		require.ErrorAs(t, err, &controlErr)
		require.Equal(t, "permission_denied", controlErr.Code)
	}
	_, err = m.Call(ctx, scope, "chat", "fill", map[string]any{
		"selector": "#name", "value": "shared control", "context_id": receipt.Context,
	})
	require.NoError(t, err)
	_, err = m.Call(ctx, scope, "chat", "snapshot", nil)
	require.NoError(t, err)
	click := map[string]any{
		"selector": "#save", "context_id": receipt.Context,
		"expect": []map[string]any{{"target": "#name", "field": "value", "equals": "different"}},
	}
	_, err = m.Call(ctx, scope, "chat", "click", click)
	require.ErrorAs(t, err, &controlErr)
	require.Contains(t, string(controlErr.Data), "precondition_failed")
	click["expect"] = []map[string]any{{"target": "#name", "field": "value", "equals": "shared control"}}
	_, err = m.Call(ctx, scope, "chat", "click", click)
	require.NoError(t, err, "target context survives actions, reads and a rejected condition")
	verified, err := m.Call(ctx, scope, "chat", "snapshot", nil)
	require.NoError(t, err)
	require.Contains(t, string(verified), "你好 shared control")
	_, err = m.Call(ctx, scope, "chat", "evaluate", map[string]any{
		"expression": "document.title", "context_id": receipt.Context,
	})
	require.ErrorAs(t, err, &controlErr)
	require.Contains(t, string(controlErr.Data), "observation_required")
	require.False(t, m.Status(scope, "chat").Paused, "coordination refusals still allow synchronization")
	snap = verified // The first sync replaces pre-policy refs; crop with current refs.
	var snapshot struct {
		Text  string `json:"text"`
		TabID int    `json:"tab_id"`
	}
	if err = json.Unmarshal(snap, &snapshot); err != nil {
		t.Fatal(err)
	}
	ref := regexp.MustCompile(`@(e[0-9]+)\b`).FindStringSubmatch(snapshot.Text)
	if len(ref) != 2 {
		t.Fatalf("fixture has no screenshot crop ref: %s", snapshot.Text)
	}
	viewportWidth := 0
	for _, crop := range []string{"", ref[1]} {
		params := map[string]any{}
		if crop != "" {
			params["ref"] = crop
		}
		capture, captureErr := call(ctx, scope, "chat", "screenshot", params)
		if captureErr != nil {
			t.Fatal(captureErr)
		}
		var shot struct {
			Image string `json:"image_base64"`
		}
		if err = json.Unmarshal(capture, &shot); err != nil {
			t.Fatal(err)
		}
		data, decodeErr := base64.StdEncoding.DecodeString(shot.Image)
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		img, decodeErr := png.Decode(bytes.NewReader(data))
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		if crop == "" {
			viewportWidth = img.Bounds().Dx()
		} else if img.Bounds().Dx() >= viewportWidth {
			t.Fatal("element screenshot was not cropped")
		}
	}
	if _, err = call(ctx, scope, "chat", "scroll_to", map[string]any{"selector": "#scroll-target"}); err != nil {
		t.Fatal(err)
	}
	position, err := call(ctx, scope, "chat", "evaluate", map[string]any{"expression": "window.scrollY"})
	var scroll struct {
		Value float64 `json:"value"`
	}
	if err != nil || json.Unmarshal(position, &scroll) != nil || scroll.Value < 1000 {
		t.Fatalf("scroll_to did not move viewport: %s, %v", position, err)
	}
	if _, err = call(ctx, scope, "chat", "wheel", map[string]any{"delta_y": -600}); err != nil {
		t.Fatal(err)
	}
	startY := scroll.Value
	scrollDeadline := time.Now().Add(3 * time.Second)
	for {
		position, err = call(ctx, scope, "chat", "evaluate",
			map[string]any{"expression": "(() => { return window.scrollY; })()"})
		if err != nil || json.Unmarshal(position, &scroll) != nil {
			t.Fatalf("scroll position unavailable: %s, %v", position, err)
		}
		if scroll.Value < startY {
			break
		}
		if time.Now().After(scrollDeadline) {
			t.Fatal("wheel did not move viewport")
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, method := range []string{"scroll_to", "focus", "blur"} {
		if _, err = call(ctx, scope, "chat", method, map[string]any{"selector": "#name"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = call(ctx, scope, "chat", "fill", map[string]any{"selector": "#name", "value": "世界"}); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, scope, "chat", "click", map[string]any{"selector": "#save"}); err != nil {
		t.Fatal(err)
	}
	snap, err = call(ctx, scope, "chat", "snapshot", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(snap), "你好 世界") {
		t.Fatalf("action result missing: %s", snap)
	}
	checkBackground()
	hostAck := func(command, expected string) {
		t.Helper()
		if _, err := fmt.Fprintln(input, command); err != nil {
			t.Fatal(err)
		}
		select {
		case line := <-hostLines:
			if line != expected {
				t.Fatalf("browser host %s: %s", command, line)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	assertDenied := func(tabID int) {
		t.Helper()
		for _, method := range []string{"tab_select", "snapshot", "tab_close"} {
			_, err := call(ctx, scope, "chat", method, map[string]any{"tab_id": tabID})
			if err == nil || !strings.Contains(err.Error(), "permission_denied") {
				t.Fatalf("unauthorized tab %d accepted %s: %v", tabID, method, err)
			}
		}
	}
	borrowTab := func(tabID int) {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			_, err := call(ctx, scope, "chat", "tab_borrow", map[string]any{"tab_id": tabID})
			done <- err
		}()
		for !m.Status(scope, "chat").NeedsHelp {
			select {
			case err := <-done:
				t.Fatalf("borrow finished without browser confirmation: %v", err)
			case <-tick.C:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if m.Status(scope, "chat").Action != "tab_borrow" {
			t.Fatal("borrow confirmation must identify its handoff separately from login help")
		}
		hostAck("approve-borrow", "approve-borrow-done")
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	returnTab := func(tabID int) {
		t.Helper()
		hostAck(fmt.Sprintf("before-tab-return %d", tabID), "return-recorded")
		result, err := call(ctx, scope, "chat", "tab_return", map[string]any{"tab_id": tabID})
		if err != nil {
			t.Fatal(err)
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, result); err != nil {
			t.Fatal(err)
		}
		hostAck("expect-returned-tab "+compact.String(), "returned-tab-preserved")
		assertDenied(tabID)
	}
	// Same-window navigation targets are observed; independent popup windows
	// require the official borrow/return flow, even when opened by native input.
	for _, target := range []struct {
		selector string
		path     string
		borrow   bool
	}{
		{"#new-tab", "/linked", false},
		{"#popup", "/popup", true},
	} {
		t.Logf("navigation target %s (borrow=%t)", target.selector, target.borrow)
		_, err = call(ctx, scope, "chat", "tab_select", map[string]any{"tab_id": snapshot.TabID})
		require.NoError(t, err, "closing/returning a task tab requires explicitly selecting the next target")
		if _, err = call(ctx, scope, "chat", "click", map[string]any{"selector": target.selector}); err != nil {
			t.Fatal(err)
		}
		popupID := 0
		deadline := time.After(3 * time.Second)
		for popupID == 0 {
			listed, err := call(ctx, scope, "chat", "tab_list", map[string]any{"scope": "all"})
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Tabs []struct {
					ID  int    `json:"tab_id"`
					URL string `json:"url"`
				} `json:"tabs"`
			}
			if err := json.Unmarshal(listed, &result); err != nil {
				t.Fatal(err)
			}
			for _, tab := range result.Tabs {
				if tab.URL == fixture.URL+target.path {
					popupID = tab.ID
				}
			}
			if popupID != 0 {
				break
			}
			select {
			case <-tick.C:
			case <-deadline:
				t.Fatalf("fixture popup missing: %s", listed)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if target.borrow {
			assertDenied(popupID)
			borrowTab(popupID)
		}
		if _, err = call(ctx, scope, "chat", "tab_select", map[string]any{"tab_id": popupID}); err != nil {
			t.Fatal(err)
		}
		if _, err = call(ctx, scope, "chat", "snapshot", map[string]any{"tab_id": popupID}); err != nil {
			t.Fatal(err)
		}
		if target.borrow {
			if _, err = call(ctx, scope, "chat", "tab_close", map[string]any{"tab_id": popupID}); err == nil ||
				!strings.Contains(err.Error(), "invalid_params") {
				t.Fatalf("borrowed popup was closable: %v", err)
			}
			returnTab(popupID)
			// Keep the returned page: later cleanup checks must prove that
			// task stop preserves it and releases its debugger attachment.
		} else if _, err = call(ctx, scope, "chat", "tab_close", map[string]any{"tab_id": popupID}); err != nil {
			t.Fatal(err)
		} else {
			tabs, err := agentTabs(ctx, scope, "chat")
			require.NoError(t, err)
			require.Len(t, tabs, 1)
			require.Equal(t, snapshot.TabID, tabs[0].ID)
		}
	}
	// An unrelated user-created tab is routed out of the Agent Window. It
	// remains unauthorized until borrowed with actual browser confirmation.
	_, _ = io.WriteString(input, "create-unowned-tab\n")
	var userTab struct {
		ID int `json:"tab_id"`
	}
	select {
	case line := <-hostLines:
		if err = json.Unmarshal([]byte(line), &userTab); err != nil || userTab.ID == 0 {
			t.Fatalf("create fixture tab: %s", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, method := range []string{"snapshot", "tab_select", "tab_close"} {
		if _, err = call(ctx, scope, "chat", method, map[string]any{"tab_id": userTab.ID}); err == nil ||
			!strings.Contains(err.Error(), "permission_denied") {
			t.Fatalf("unowned user tab accepted %s: %v", method, err)
		}
	}
	borrowTab(userTab.ID)
	if _, err = call(ctx, scope, "chat", "snapshot", map[string]any{"tab_id": userTab.ID}); err != nil {
		t.Fatal(err)
	}
	returnTab(userTab.ID)
	_, _ = fmt.Fprintf(input, "remove-fixture-tab %d\n", userTab.ID)
	select {
	case line := <-hostLines:
		if line != "fixture-tab-removed" {
			t.Fatalf("fixture cleanup: %s", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err = call(ctx, scope, "chat", "tab_create", map[string]any{"url": fixture.URL}); err != nil {
		t.Fatal(err)
	}
	checkBackground()
	if _, err = m.Preview(ctx, scope, "chat"); err != nil {
		t.Fatal(err)
	}
	checkBackground()
	// A human-help command stays pending while independent UI capture keeps working.
	helpDone := make(chan error, 1)
	go func() {
		_, e := call(
			ctx,
			scope,
			"chat",
			"request_help",
			map[string]any{"prompt": "Integration test: no action required", "timeout_ms": 1500},
		)
		helpDone <- e
	}()
	for !m.Status(scope, "chat").NeedsHelp {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
	if m.Status(scope, "chat").HelpPrompt != "Integration test: no action required" {
		t.Fatal("human-help prompt missing from preview status")
	}
	checkBackground()
	if _, err = m.Preview(ctx, scope, "chat"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-helpDone:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !m.Status(scope, "chat").Paused {
		t.Fatal("timed-out human help must retain a paused task")
	}
	if err = m.Control(ctx, scope, "chat", "resume"); err != nil {
		t.Fatal(err)
	}
	// A fully loaded HTTP error is still a completed navigation. Inline redirects
	// may replace the initial loader before its DOMContentLoaded event.
	for _, path := range []string{"/error-page", "/redirect-error"} {
		result, navErr := call(ctx, scope, "chat", "navigate", map[string]any{
			"url": fixture.URL + path, "timeout_ms": 2000,
		})
		if navErr != nil || !strings.Contains(string(result), `"reached":"domcontentloaded"`) {
			t.Fatalf("loaded error-page navigation %s: %s, %v", path, result, navErr)
		}
		observed, observeErr := call(ctx, scope, "chat", "snapshot", nil)
		if observeErr != nil || !strings.Contains(string(observed), "Requested page does not exist") {
			t.Fatalf("error page must remain readable: %s, %v", observed, observeErr)
		}
	}
	// Rendering an error message does not imply DOMContentLoaded. The extension
	// must report its own lifecycle timeout before the outer RPC deadline, leaving
	// observation available to inspect the displayed error instead of pausing.
	slowError, navErr := call(ctx, scope, "chat", "navigate", map[string]any{
		"url": fixture.URL + "/slow-error-page", "timeout_ms": 200,
	})
	if navErr != nil || !NavigationIncomplete("navigate", slowError) {
		t.Fatalf("expected inspectable navigation timeout, got %s, %v", slowError, navErr)
	}
	if m.Status(scope, "chat").Paused {
		t.Fatal("a reported navigation wait timeout must not block page observation")
	}
	errorPage, observeErr := call(ctx, scope, "chat", "snapshot", nil)
	if observeErr != nil || !strings.Contains(string(errorPage), "Visible error while response is loading") {
		t.Fatalf("cannot inspect error page after navigation timeout: %s, %v", errorPage, observeErr)
	}
	// The human can fill a login form and navigate; help reappears in the new
	// document and its completion releases the same pending RPC.
	if _, err = call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL + "/login"}); err != nil {
		t.Fatal(err)
	}
	go func() {
		result, e := call(ctx, scope, "chat", "request_help", map[string]any{
			"prompt": "Confirm this fixture step", "timeout_ms": 10000,
			// This text exists before login. Legacy criteria must not complete
			// the help RPC before the human confirms the actual login.
			"completion_criteria": map[string]any{"any": []map[string]string{{"text_exists": "看过"}}},
		})
		if e == nil && !strings.Contains(string(result), `"continued"`) {
			e = fmt.Errorf("unexpected help outcome: %s", result)
		}
		helpDone <- e
	}()
	for !m.Status(scope, "chat").NeedsHelp {
		select {
		case err := <-helpDone:
			t.Fatalf("help completed before handoff: %v", err)
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	// Give the upstream automatic detector time to run. No human has acted.
	select {
	case err := <-helpDone:
		t.Fatalf("help completed without manual confirmation: %v", err)
	case <-time.After(2500 * time.Millisecond):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !m.Status(scope, "chat").NeedsHelp {
		t.Fatal("help prompt disappeared before the user completed login")
	}
	_, _ = io.WriteString(input, "complete-login\n")
	select {
	case line := <-hostLines:
		if line != "complete-login-done" {
			t.Fatalf("complete help: %s", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case e := <-helpDone:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if m.Status(scope, "chat").Paused || m.Status(scope, "chat").NeedsHelp {
		t.Fatal("completed help did not release automation")
	}
	loggedIn, err := call(ctx, scope, "chat", "snapshot", nil)
	if err != nil || !strings.Contains(string(loggedIn), "Fixture login complete") {
		t.Fatalf("agent could not resume after manual login: %s, %v", loggedIn, err)
	}
	if _, err = call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL}); err != nil {
		t.Fatal(err)
	}
	checkBackground()
	if err = m.Focus(ctx, scope, "chat"); err != nil {
		t.Fatal(err)
	}
	frame, err := m.Preview(ctx, scope, "chat")
	if err != nil {
		t.Fatal(err)
	}
	var shot struct {
		Image  string `json:"image_base64"`
		Format string `json:"format"`
	}
	if json.Unmarshal(frame, &shot) != nil || shot.Format != "jpeg" {
		t.Fatal("invalid preview format")
	}
	raw, e := base64.StdEncoding.DecodeString(shot.Image)
	if e != nil {
		t.Fatal(e)
	}
	image, e := jpeg.Decode(bytes.NewReader(raw))
	if e != nil {
		t.Fatal(e)
	}
	if image.Bounds().Dx() > 640 || image.Bounds().Dx() < 1 {
		t.Fatal("preview size is not bounded")
	}
	if out := os.Getenv("BROWSERSKILL_TEST_PREVIEW_FILE"); out != "" {
		if e = os.WriteFile(out, raw, 0o600); e != nil {
			t.Fatal(e)
		}
	}
	for _, waitUntil := range []string{"load", "default"} {
		t.Logf("navigation wait condition: %s", waitUntil)
		params := map[string]any{"url": fixture.URL + "/slow-page?" + waitUntil}
		if waitUntil != "default" {
			params["wait_until"] = waitUntil
		}
		result, navErr := call(ctx, scope, "chat", "navigate", params)
		if navErr != nil {
			t.Fatal(navErr)
		}
		if waitUntil == "default" && !strings.Contains(string(result), `"reached":"domcontentloaded"`) {
			t.Fatalf("default navigation did not stop at document ready: %s", result)
		}
	}
	taskID := m.Status(scope, "chat").SessionID
	if err = m.FinishTurn(ctx, scope, "chat", true); err != nil {
		t.Fatal(err)
	}
	if status := m.Status(scope, "chat"); !status.Idle || status.SessionID != taskID {
		t.Fatalf("turn completion lost retained task: %+v", status)
	}
	checkDetached := func() {
		t.Helper()
		_, _ = io.WriteString(input, "check-detached\n")
		select {
		case line := <-hostLines:
			if line != `{"detached":true}` {
				t.Fatalf("debugger still attached: %s", line)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	_, _ = io.WriteString(input, "check-detached\n")
	select {
	case line := <-hostLines:
		if line != `{"detached":false}` {
			t.Fatalf("retained official session unexpectedly detached: %s", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err = m.Preview(ctx, scope, "chat"); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, scope, "chat", "snapshot", nil); err != nil {
		t.Fatal(err)
	}
	if m.Status(scope, "chat").Idle {
		t.Fatal("next operation did not resume preview polling")
	}
	if err = m.Control(ctx, scope, "chat", "pause"); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, scope, "chat", "click", map[string]any{"selector": "#save"}); err == nil {
		t.Fatal("paused click accepted")
	}
	if err = m.Control(ctx, scope, "chat", "resume"); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(input, "interrupt-window\n")
	select {
	case line := <-hostLines:
		if line != "interrupt-window-done" {
			t.Fatalf("window interruption: %s", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for !m.Status(scope, "chat").Paused {
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	require.ErrorContains(t, m.Control(ctx, scope, "chat", "resume"), "BrowserSkill browser overlay")
	require.True(t, m.Status(scope, "chat").Paused)
	hostAck("resume-browser-control", "browser-control-resumed")
	if err = m.Control(ctx, scope, "chat", "resume"); err != nil {
		t.Fatal(err)
	}
	if m.Status(scope, "chat").SessionID != taskID {
		t.Fatal("resume replaced the original session")
	}
	if _, err = call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL}); err != nil {
		t.Fatal(err)
	}
	// Focus above intentionally changes the foreground. Compare subsequent
	// background work with that user-selected tab, not the startup popup.
	_, _ = io.WriteString(input, "remember-foreground\n")
	select {
	case line := <-hostLines:
		if line != "remembered" {
			t.Fatalf("record foreground: %s", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Both observations share the extension worker. A quadratic text renderer
	// can block the other conversation and the independent preview channel.
	for _, session := range []string{"chat", "parallel"} {
		if err = m.Control(ctx, scope, session, "select"); err != nil {
			t.Fatal(err)
		}
		if _, err = call(ctx, scope, session, "navigate",
			map[string]any{"url": fixture.URL + "/large-page"}); err != nil {
			t.Fatal(err)
		}
	}
	results := make(chan error, 3)
	for _, session := range []string{"chat", "parallel"} {
		go func(session string) {
			data, callErr := call(ctx, scope, session, "observe", nil)
			if callErr == nil && !strings.Contains(string(data), "Sample page content") {
				callErr = fmt.Errorf("large page observation is missing content")
			}
			results <- callErr
		}(session)
	}
	go func() { _, previewErr := m.Preview(ctx, scope, "chat"); results <- previewErr }()
	for range 3 {
		select {
		case err = <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	checkBackground()
	if err = m.FinishTurn(ctx, scope, "parallel", false); err != nil {
		t.Fatal(err)
	}
	if err = m.FinishTurn(ctx, scope, "chat", false); err != nil {
		t.Fatal(err)
	}
	checkDetached()
	checkCleanup := func() {
		t.Helper()
		_, _ = io.WriteString(input, "check-cleanup\n")
		select {
		case line := <-hostLines:
			if line != `{"cleaned":true}` {
				t.Fatalf("browser cleanup changed user tabs or leaked task tabs: %s", line)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	checkCleanup()
	// Closing the final page through the agent is normal cleanup, not a user
	// interrupt. The following turn must start without a manual Resume click.
	if err = m.Control(ctx, scope, "chat", "select"); err != nil {
		t.Fatal(err)
	}
	lastPage, err := call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL})
	var lastTab struct {
		ID int `json:"tab_id"`
	}
	if err != nil || json.Unmarshal(lastPage, &lastTab) != nil || lastTab.ID == 0 {
		t.Fatalf("last tab fixture: %s, %v", lastPage, err)
	}
	_, err = call(ctx, scope, "chat", "tab_close", map[string]any{"tab_id": lastTab.ID})
	require.ErrorContains(t, err, "Before closing the last tab")
	blank, err := call(ctx, scope, "chat", "tab_create", map[string]any{"url": "about:blank", "active": false})
	require.NoError(t, err)
	var next agentTab
	require.NoError(t, json.Unmarshal(blank, &next))
	require.Positive(t, next.ID)
	if _, err = call(ctx, scope, "chat", "tab_close", map[string]any{"tab_id": lastTab.ID}); err != nil {
		t.Fatal(err)
	}
	// The model streams its answer before turn cleanup. Let Chrome's queued
	// window-removal event arrive instead of racing it with session.stop.
	time.Sleep(250 * time.Millisecond)
	if m.Status(scope, "chat").Paused {
		t.Fatal("agent tab_close was reported as a user interrupt")
	}
	// The new blank tab has no receipt even though the first tab was synced.
	_, err = m.Call(ctx, scope, "chat", "navigate", map[string]any{"tab_id": next.ID, "url": fixture.URL})
	require.NoError(t, err)
	_, err = call(ctx, scope, "chat", "click", map[string]any{"tab_id": next.ID, "selector": "#broken-link"})
	require.NoError(t, err)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		_, err := m.Call(ctx, scope, "chat", "cooperate", map[string]any{"tab_id": next.ID, "action": "sync"})
		var loadErr *RPCError
		require.ErrorAs(c, err, &loadErr)
		require.Contains(c, string(loadErr.Data), "page_load_failed", "%s", loadErr.Message)
	}, 5*time.Second, 200*time.Millisecond)
	require.NoError(t, m.Control(ctx, scope, "chat", "pause"))
	require.NoError(t, m.Control(ctx, scope, "chat", "resume"))
	_, err = m.Call(ctx, scope, "chat", "navigate_back", map[string]any{"tab_id": next.ID})
	require.NoError(t, err)
	recovered, err := m.Call(ctx, scope, "chat", "snapshot", map[string]any{"tab_id": next.ID})
	require.NoError(t, err)
	require.Contains(t, string(recovered), "Save")
	if err = m.FinishTurn(ctx, scope, "chat", false); err != nil {
		t.Fatal(err)
	}
	if m.Status(scope, "chat").Paused {
		t.Fatal("agent closing the final tab incorrectly paused the task")
	}
	checkCleanup()
	// Closing a window outside the agent command must still pause the task.
	if err = m.Control(ctx, scope, "chat", "select"); err != nil {
		t.Fatal(err)
	}
	lastPage, err = call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL})
	if err != nil || json.Unmarshal(lastPage, &lastTab) != nil || lastTab.ID == 0 {
		t.Fatalf("manual close fixture: %s, %v", lastPage, err)
	}
	_, _ = fmt.Fprintf(input, "close-fixture-window %d\n", lastTab.ID)
	select {
	case line := <-hostLines:
		if line != "fixture-window-closed" {
			t.Fatalf("manual window closure: %s", line)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	closeDeadline := time.After(5 * time.Second)
	for !m.Status(scope, "chat").Paused {
		select {
		case <-tick.C:
		case <-closeDeadline:
			t.Fatal("manual window closure did not pause task")
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if _, err = call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL}); err == nil ||
		!strings.Contains(err.Error(), "task_paused") {
		t.Fatalf("manual window closure did not block automation: %v", err)
	}
	if err = m.Control(ctx, scope, "chat", "resume"); err != nil {
		t.Fatal(err)
	}
	if err = m.FinishTurn(ctx, scope, "chat", false); err != nil {
		t.Fatal(err)
	}
	checkCleanup()
	// A moved controlled tab ends its upstream session. Resume must create a
	// new session rather than getting stuck on the daemon's terminal tombstone.
	require.NoError(t, m.Control(ctx, scope, "chat", "select"))
	lastPage, err = call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(lastPage, &lastTab))
	movedSession := m.Status(scope, "chat").SessionID
	hostAck(fmt.Sprintf("move-controlled-tab-out %d", lastTab.ID), "controlled-tab-moved")
	require.Eventually(t, func() bool {
		status := m.Status(scope, "chat")
		return status.Paused && status.SessionID == ""
	}, 5*time.Second, 10*time.Millisecond)
	_, err = m.Call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL})
	require.ErrorContains(t, err, "task_paused")
	require.NoError(t, m.Control(ctx, scope, "chat", "resume"))
	require.NotEqual(t, movedSession, m.Status(scope, "chat").SessionID)
	require.NoError(t, m.FinishTurn(ctx, scope, "chat", false))
	checkCleanup()
	// Repeated successful turns preserve the original and returned user tabs,
	// with no agent-created tabs left over. The next turn needs no Resume.
	for round := range 3 {
		t.Logf("automatic cleanup round %d", round+1)
		if err = m.Control(ctx, scope, "chat", "select"); err != nil {
			t.Fatal(err)
		}
		if _, err = call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL}); err != nil {
			t.Fatal(err)
		}
		if _, err = call(ctx, scope, "chat", "tab_create", map[string]any{"url": fixture.URL}); err != nil {
			t.Fatal(err)
		}
		if err = m.FinishTurn(ctx, scope, "chat", false); err != nil {
			t.Fatal(err)
		}
		checkCleanup()
	}
	// Stop must cancel a real pending extension command and clean its tabs,
	// rather than rejecting the control while the automation queue is busy.
	if err = m.Control(ctx, scope, "chat", "select"); err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx, scope, "chat", "navigate", map[string]any{"url": fixture.URL}); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, callErr := call(ctx, scope, "chat", "request_help", map[string]any{
			"prompt": "This pending test will be cancelled by Stop", "timeout_ms": 30000,
		})
		helpDone <- callErr
	}()
	for !m.Status(scope, "chat").NeedsHelp {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
	if err = m.Control(ctx, scope, "chat", "stop"); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-helpDone:
		if err == nil {
			t.Fatal("Stop did not cancel pending help")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if m.Status(scope, "chat").Selected {
		t.Fatal("stopped task is still selected")
	}
	checkCleanup()
}
