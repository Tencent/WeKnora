package messagecmd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
	sdk "github.com/Tencent/WeKnora/client"
)

// jsonOpts is the package-local FormatOptions shorthand (same pattern as
// chunk delete_test.go's inline construction).
func jsonOpts() *cmdutil.FormatOptions { return &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON} }

type fakeListSvc struct {
	items     []sdk.Message
	err       error
	gotSessID string
	gotLimit  int
	gotBefore *time.Time
}

func (s *fakeListSvc) LoadMessagesPage(_ context.Context, sessionID string, page sdk.MessagePageOptions,
	_ ...sdk.ResourceURLOptions,
) (*sdk.MessageListResponse, error) {
	s.gotSessID, s.gotLimit, s.gotBefore = sessionID, page.Limit, page.BeforeTime
	return &sdk.MessageListResponse{Success: true, Data: s.items}, s.err
}

func TestRunList_PassesArgsAndEmitsJSON(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	svc := &fakeListSvc{items: []sdk.Message{{ID: "m1", SessionID: "s1", Role: "assistant", Content: "hi"}}}
	opts := &ListOptions{SessionID: "s1", Limit: 20}
	require.NoError(t, runList(context.Background(), opts, jsonOpts(), svc))
	assert.Equal(t, "s1", svc.gotSessID)
	assert.Equal(t, 20, svc.gotLimit)
	assert.Nil(t, svc.gotBefore)
	assert.Contains(t, out.String(), `"id":"m1"`)
	assert.Contains(t, out.String(), `"count":1`)
	// Message list does not fabricate has_more from the server page length.
	assert.NotContains(t, out.String(), `"has_more"`)
}

func TestRunList_BeforeParsedAsRFC3339(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	svc := &fakeListSvc{}
	opts := &ListOptions{SessionID: "s1", Limit: 20, Before: "2026-06-01T00:00:00Z"}
	require.NoError(t, runList(context.Background(), opts, jsonOpts(), svc))
	require.NotNil(t, svc.gotBefore)
	assert.Equal(t, 2026, svc.gotBefore.Year())
}

func TestRunList_BadBeforeIsInvalidArgument(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	err := runList(context.Background(), &ListOptions{SessionID: "s1", Limit: 20, Before: "yesterday"}, jsonOpts(), &fakeListSvc{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RFC3339")
	var cliErr *cmdutil.Error
	require.True(t, errors.As(err, &cliErr))
	assert.Equal(t, cmdutil.CodeInputInvalidArgument, cliErr.Code)
}

func TestRunList_EmptyIsJSONArrayNotNull(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	require.NoError(t, runList(context.Background(), &ListOptions{SessionID: "s1", Limit: 20}, jsonOpts(), &fakeListSvc{}))
	assert.Contains(t, out.String(), `"data":[]`)
}

// TestRunList_TextMode_NewlineInContent asserts that a message whose Content
// contains embedded newlines is collapsed to a single tabwriter row (OneLine).
func TestRunList_TextMode_NewlineInContent(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	ts := time.Now().Add(-5 * time.Minute)
	svc := &fakeListSvc{items: []sdk.Message{
		{ID: "m1", Role: "user", Content: "first line\nsecond line\nthird line", CreatedAt: ts},
	}}
	opts := &ListOptions{SessionID: "s1", Limit: 20}
	fopts := &cmdutil.FormatOptions{Mode: cmdutil.FormatText}
	require.NoError(t, runList(context.Background(), opts, fopts, svc))
	got := out.String()
	// Header + 1 data row = exactly 2 lines. TrimRight removes the trailing
	// newline that tabwriter emits, so Split should produce exactly 2 tokens.
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	assert.Len(t, lines, 2, "newlines in content must be collapsed to a single row: got %q", got)
	// The data row must contain "m1" (id) and not a bare literal \n inside it.
	assert.Contains(t, lines[1], "m1")
}

// TestRunList_ServiceError_ReturnsError asserts that a service-level error
// propagates out of runList.
func TestRunList_ServiceError_ReturnsError(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	svc := &fakeListSvc{err: errors.New("HTTP error 503: service unavailable")}
	err := runList(context.Background(), &ListOptions{SessionID: "s1", Limit: 20}, jsonOpts(), svc)
	require.Error(t, err)
}

// TestRunList_NoHasMoreEvenWhenLimitFilled pins the contract that message
// list never fabricates has_more — even a limit-filled batch (the case a
// heuristic would flag) must not emit the key: has_more means client-side
// truncation, while server continuation is conveyed by next_cursor.
func TestRunList_NoHasMoreEvenWhenLimitFilled(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	items := []sdk.Message{
		{ID: "m1", Role: "user", Content: "a"},
		{ID: "m2", Role: "assistant", Content: "b"},
		{ID: "m3", Role: "user", Content: "c"},
	}
	opts := &ListOptions{SessionID: "s1", Limit: 3}
	svc := &fakeListSvc{items: items}
	require.NoError(t, runList(context.Background(), opts, jsonOpts(), svc))
	assert.NotContains(t, out.String(), `"has_more"`)
}

func TestMessageLimitsMatchServer(t *testing.T) {
	for _, limit := range []int{200, 201} {
		listErr := validateListOpts(&ListOptions{Limit: limit})
		searchErr := validateSearchOpts(&SearchOptions{Query: "return", Limit: limit})
		if (listErr != nil) != (limit > 200) || (searchErr != nil) != (limit > 200) {
			t.Errorf("limit %d: %v, %v", limit, listErr, searchErr)
		}
	}
}

func TestRunList_PreservesServerCursorMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, field string
	}{
		{"next page", `,"next_cursor":"opaque-next"`},
		{"end of history", `,"next_cursor":""`},
		{"legacy server", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, _ := iostreams.SetForTest(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/api/v1/messages/s1/load", r.URL.Path)
				assert.Equal(t, "20", r.URL.Query().Get("limit"))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":true,"data":[]` + tc.field + `}`))
			}))
			defer server.Close()
			require.NoError(t, runList(context.Background(), &ListOptions{SessionID: "s1", Limit: 20},
				jsonOpts(), sdk.NewClient(server.URL)))
			var result struct {
				Data []sdk.Message              `json:"data"`
				Meta map[string]json.RawMessage `json:"meta"`
			}
			require.NoError(t, json.Unmarshal(out.Bytes(), &result))
			assert.NotNil(t, result.Data)
			if tc.field == "" {
				assert.NotContains(t, result.Meta, "next_cursor")
			} else {
				var expected map[string]json.RawMessage
				require.NoError(t, json.Unmarshal([]byte("{"+tc.field[1:]+"}"), &expected))
				assert.Equal(t, expected["next_cursor"], result.Meta["next_cursor"])
			}
			assert.NotContains(t, result.Meta, "has_more")
		})
	}
}

func TestListCursorFlagForwardsOpaqueBookmark(t *testing.T) {
	t.Setenv("WEKNORA_FORMAT", "json")
	out, _ := iostreams.SetForTest(t)
	const cursor = "opaque+/=?&"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, cursor, r.URL.Query().Get("cursor"))
		assert.Empty(t, r.URL.Query().Get("before_time"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":[],"next_cursor":""}`))
	}))
	defer server.Close()
	cmd := NewCmdList(&cmdutil.Factory{Client: func() (*sdk.Client, error) {
		return sdk.NewClient(server.URL), nil
	}})
	cmd.SetArgs([]string{"--session", "s1", "--cursor", cursor})
	require.NoError(t, cmd.ExecuteContext(context.Background()))
	assert.Contains(t, out.String(), `"next_cursor":""`)
}

func TestRunList_CursorAndBeforeAreMutuallyExclusive(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	err := runList(context.Background(), &ListOptions{
		SessionID: "s1", Limit: 20, Cursor: "position", Before: "2026-12-02T00:00:00Z",
	}, jsonOpts(), &fakeListSvc{})
	var inputError *cmdutil.Error
	require.ErrorAs(t, err, &inputError)
	assert.Equal(t, cmdutil.CodeInputInvalidArgument, inputError.Code)

	clientCalled := false
	cmd := NewCmdList(&cmdutil.Factory{Client: func() (*sdk.Client, error) {
		clientCalled = true
		return nil, errors.New("must validate before authentication")
	}})
	cmd.SetArgs([]string{"--session", "s1", "--cursor", "position", "--before", "2026-12-02T00:00:00Z"})
	require.Error(t, cmd.ExecuteContext(context.Background()))
	assert.False(t, clientCalled)
}

func TestRunList_TextShowsNextCursor(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := `{"success":true,"data":[{"id":"m1","role":"user","content":"Hello"}],` +
			`"next_cursor":"opaque-next"}`
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	require.NoError(t, runList(context.Background(), &ListOptions{SessionID: "s1", Limit: 20},
		&cmdutil.FormatOptions{Mode: cmdutil.FormatText}, sdk.NewClient(server.URL)))
	assert.Contains(t, out.String(), "Next cursor: opaque-next")
	assert.Contains(t, out.String(), "m1")
}

func TestRunList_RequestedCursorRequiresResponseMetadata(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "position", r.URL.Query().Get("cursor"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":[{"id":"partial"}]}`))
	}))
	defer server.Close()
	err := runList(context.Background(), &ListOptions{SessionID: "s1", Limit: 20, Cursor: "position"},
		jsonOpts(), sdk.NewClient(server.URL))
	require.ErrorContains(t, err, "next_cursor")
	assert.Empty(t, out.String(), "a protocol failure must not emit a partial page as success")
}
