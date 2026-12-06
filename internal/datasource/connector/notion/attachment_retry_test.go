package notion

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

const attachmentPageEditTime = "2026-10-03T10:00:00Z"

const attachmentPageJSON = `{"id":"page","object":"page","url":"https://notion.so/page",` +
	`"last_edited_time":"` + attachmentPageEditTime + `","parent":{"type":"workspace"},` +
	`"properties":{"title":{"type":"title","title":[{"plain_text":"Attachment page"}]}}}`

// attachmentRetryFixture serves a single page whose whole content is one pdf
// block. The attachment URL keeps answering 500 until failing is cleared.
type attachmentRetryFixture struct {
	baseURL       string
	attachmentURL string
	failing       atomic.Bool
	blockFetches  atomic.Int32
	downloads     atomic.Int32
}

func (f *attachmentRetryFixture) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/search":
		_, _ = fmt.Fprint(w, `{"results":[`+attachmentPageJSON+`],"has_more":false}`)
	case "/v1/pages/page":
		_, _ = fmt.Fprint(w, attachmentPageJSON)
	case "/v1/blocks/page/children":
		f.blockFetches.Add(1)
		_, _ = fmt.Fprintf(w, `{"results":[{"id":"pdf-block","type":"pdf","pdf":{"type":"file",`+
			`"name":"reference.pdf","file":{"url":%q,"expiry_time":"2030-01-01T00:00:00Z"}}}],`+
			`"has_more":false}`, f.attachmentURL)
	case "/att.pdf":
		f.downloads.Add(1)
		if f.failing.Load() {
			http.Error(w, "storage unavailable", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("%PDF-1.4 recovered attachment"))
	default:
		http.NotFound(w, r)
	}
}

func newAttachmentRetryFixture(t *testing.T) (*attachmentRetryFixture, *types.DataSourceConfig) {
	t.Helper()
	allowNotionTestServer(t)
	fixture := &attachmentRetryFixture{}
	fixture.failing.Store(true)
	server := httptest.NewServer(http.HandlerFunc(fixture.serve))
	t.Cleanup(server.Close)
	fixture.baseURL = server.URL
	fixture.attachmentURL = server.URL + "/att.pdf"
	return fixture, makeNotionConfig(&Config{APIKey: "test-token"}, server.URL, []string{"page"})
}

// fileUploadRetryFixture serves a page whose only file block is a file_upload
// that the source refuses to resolve.
type fileUploadRetryFixture struct {
	blockFetches atomic.Int32
}

func (f *fileUploadRetryFixture) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/search":
		_, _ = fmt.Fprint(w, `{"results":[`+attachmentPageJSON+`],"has_more":false}`)
	case "/v1/pages/page":
		_, _ = fmt.Fprint(w, attachmentPageJSON)
	case "/v1/blocks/page/children":
		f.blockFetches.Add(1)
		_, _ = fmt.Fprint(w, `{"results":[{"id":"upload-block","type":"file","file":`+
			`{"type":"file_upload","name":"uploaded.pdf","file_upload":{"id":"upload-1"}}}],`+
			`"has_more":false}`)
	case "/v1/blocks/upload-block":
		http.Error(w, "block unavailable", http.StatusNotFound)
	default:
		http.NotFound(w, r)
	}
}

func newFileUploadRetryFixture(t *testing.T) (*fileUploadRetryFixture, *types.DataSourceConfig) {
	t.Helper()
	allowNotionTestServer(t)
	fixture := &fileUploadRetryFixture{}
	server := httptest.NewServer(http.HandlerFunc(fixture.serve))
	t.Cleanup(server.Close)
	return fixture, makeNotionConfig(&Config{APIKey: "test-token"}, server.URL, []string{"page"})
}

// A page that cannot store one of its attachments must not be reported as a
// complete fetch: the caller would otherwise persist the page edit time and the
// attachment would stay missing until a full re-sync.
func TestNotionAttachmentDownloadFailureFailsPageFetch(t *testing.T) {
	fixture, _ := newAttachmentRetryFixture(t)
	client := mustTestClient(t, "test-token", fixture.baseURL)
	page, err := client.GetPage(context.Background(), "page")
	require.NoError(t, err)
	items, truncated, err := NewConnector().fetchPage(
		context.Background(), client, page, map[string]bool{})
	if err == nil && !truncated {
		t.Fatalf("fetchPage reported a complete fetch (truncated=false, err=nil) after the attachment download failed")
	}
	require.Error(t, err, "a failed attachment download must abort the page fetch")
	require.Nil(t, items)
	require.Positive(t, fixture.downloads.Load())
}

// The sync loop persists the cursor of a round that reported success, so an
// attachment failure must leave the page edit time unacknowledged and the next
// round must fetch the unchanged page again.
func TestNotionAttachmentFailurePreservesRetry(t *testing.T) {
	fixture, config := newAttachmentRetryFixture(t)
	connector := NewConnector()
	previous := buildCursor(map[string]time.Time{"page": time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC)})

	items, next, err := connector.FetchIncremental(context.Background(), config, previous)
	require.Error(t, err, "a failed attachment download must fail the round")
	require.Nil(t, items, "a failed download must not emit a partial page")
	require.Nil(t, next, "a failed download must not acknowledge the page edit time")

	cursor := previous
	if next != nil {
		cursor = next
	}
	items, next, err = connector.FetchIncremental(context.Background(), config, cursor)
	require.Error(t, err, "the second round must retry the page whose attachment is still missing")
	require.Nil(t, items)
	require.Nil(t, next)
	require.GreaterOrEqual(t, fixture.blockFetches.Load(), int32(2),
		"the unchanged page must be fetched again until its attachment is stored")
}

// Once the source serves the attachment, the retried page must be ingested with
// its attachment and only then acknowledged.
func TestNotionAttachmentStoredAfterDownloadRecovers(t *testing.T) {
	fixture, config := newAttachmentRetryFixture(t)
	connector := NewConnector()
	previous := buildCursor(map[string]time.Time{"page": time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC)})

	_, next, err := connector.FetchIncremental(context.Background(), config, previous)
	require.Error(t, err)
	require.Nil(t, next)

	fixture.failing.Store(false)
	items, next, err := connector.FetchIncremental(context.Background(), config, previous)
	require.NoError(t, err)
	require.NotNil(t, next)

	var foundPage, foundAttachment bool
	for _, item := range items {
		if item.ExternalID == "page" && !item.IsDeleted {
			foundPage = true
		}
		if item.Metadata["object_type"] == objectTypeAttachment {
			foundAttachment = true
			require.Equal(t, "reference.pdf", item.FileName)
			require.Contains(t, string(item.Content), "recovered attachment")
		}
	}
	require.True(t, foundPage, "the page markdown must be emitted once the round succeeds")
	require.True(t, foundAttachment, "the recovered attachment must be emitted")

	items, _, err = connector.FetchIncremental(context.Background(), config, next)
	require.NoError(t, err)
	require.Empty(t, items, "an acknowledged page must not be fetched again")
	require.Equal(t, int32(2), fixture.blockFetches.Load())
}

// An unresolved file_upload leaves the file URL empty, which silently drops the
// attachment the same way a failed download does.
func TestNotionFileUploadResolutionFailurePreservesRetry(t *testing.T) {
	fixture, config := newFileUploadRetryFixture(t)
	connector := NewConnector()
	previous := buildCursor(map[string]time.Time{"page": time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC)})

	items, next, err := connector.FetchIncremental(context.Background(), config, previous)
	require.Error(t, err, "an unresolved file_upload must fail the round")
	require.Nil(t, items)
	require.Nil(t, next)

	items, next, err = connector.FetchIncremental(context.Background(), config, previous)
	require.Error(t, err, "the second round must retry the page whose file_upload is unresolved")
	require.Nil(t, items)
	require.Nil(t, next)
	require.GreaterOrEqual(t, fixture.blockFetches.Load(), int32(2))
}

// identityPageFixture serves immutable block rounds behind one ordinary page.
// Atomics let the test change the source only between completed public fetches.
type identityPageFixture struct {
	phase        atomic.Int32
	downloads    atomic.Int32
	blockFetches atomic.Int32
	baseURL      string
	blocks       func(int, string) []map[string]any
}

func newIdentityPageFixture(t *testing.T, blocks func(int, string) []map[string]any,
) (*identityPageFixture, *types.DataSourceConfig) {
	t.Helper()
	allowNotionTestServer(t)
	f := &identityPageFixture{blocks: blocks}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		phase := int(f.phase.Load())
		page := fmt.Sprintf(`{"id":"page","object":"page","last_edited_time":"2026-10-03T10:00:%02dZ",`+
			`"parent":{"type":"workspace"},"properties":{"title":{"type":"title",`+
			`"title":[{"plain_text":"Page"}]}}}`, phase)
		switch r.URL.Path {
		case "/v1/pages/page":
			_, _ = fmt.Fprint(w, page)
		case "/v1/search":
			_, _ = fmt.Fprint(w, `{"results":[`+page+`],"has_more":false}`)
		case "/v1/blocks/page/children":
			f.blockFetches.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"results": f.blocks(phase, f.baseURL), "has_more": false})
		case "/v1/blocks/repeat-left/children", "/v1/blocks/repeat-right/children":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results":  []map[string]any{identityFileBlock("shared-nested", "same.pdf", f.baseURL+"/shared.pdf")},
				"has_more": false,
			})
		case "/v1/blocks/upload-a", "/v1/blocks/upload-b":
			id := strings.TrimPrefix(r.URL.Path, "/v1/blocks/")
			_ = json.NewEncoder(w).Encode(identityFileBlock(id, "same.pdf", f.baseURL+"/shared.pdf"))
		case "/a.pdf", "/b.pdf", "/shared.pdf":
			f.downloads.Add(1)
			_, _ = fmt.Fprint(w, "%PDF-1.4 synthetic "+r.URL.Path)
		case "/missing.pdf":
			f.downloads.Add(1)
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	f.baseURL = server.URL
	return f, makeNotionConfig(&Config{APIKey: "test-token"}, server.URL, []string{"page"})
}

func identityFileBlock(id, name, url string) map[string]any {
	return map[string]any{"id": id, "type": "file", "file": map[string]any{
		"type": "external", "name": name, "external": map[string]string{"url": url},
	}}
}

func identityAttachments(items []types.FetchedItem) map[string]types.FetchedItem {
	out := map[string]types.FetchedItem{}
	for _, item := range items {
		if item.Metadata["object_type"] == objectTypeAttachment {
			out[item.ExternalID] = item
		}
	}
	return out
}

func TestNotionAttachmentIdentitySurvivesRenameReorderAndFullReset(t *testing.T) {
	f, config := newIdentityPageFixture(t, func(phase int, base string) []map[string]any {
		a := identityFileBlock("block-a", "same.pdf", base+"/a.pdf?grant=original")
		b := identityFileBlock("block-b", "same.pdf", base+"/b.pdf")
		if phase > 0 {
			a = identityFileBlock("block-a", "renamed.pdf", base+"/a.pdf?grant=refreshed")
			return []map[string]any{b, a}
		}
		return []map[string]any{a, b}
	})
	connector := NewConnector()
	first, cursor, err := connector.FetchIncremental(context.Background(), config, nil)
	require.NoError(t, err)
	require.Len(t, first, 3)
	require.Equal(t, "page", first[0].Metadata[types.MetaKeyNotionPageID])
	firstAttachments := identityAttachments(first)
	require.Len(t, firstAttachments, 2, "same filenames must not merge different source blocks")
	aID, bID := types.SubtreeChildID("page", "file", "block-a"), types.SubtreeChildID("page", "file", "block-b")
	require.Equal(t, "same.pdf", firstAttachments[aID].FileName)
	require.Equal(t, "block-a", firstAttachments[aID].Metadata[types.MetaKeyNotionBlockID])
	require.Equal(t, "page", firstAttachments[aID].Metadata[types.MetaKeyNotionPageID])
	require.Nil(t, firstAttachments[aID].IdentityMigration, "only the service may plan legacy adoption")
	require.False(t, first[0].ReplacesSubtree, "identity changes do not enable deletion sweeps")
	f.phase.Store(1)
	changed, next, err := connector.FetchIncremental(context.Background(), config, cursor)
	require.NoError(t, err)
	changedAttachments := identityAttachments(changed)
	require.Len(t, changedAttachments, 2)
	require.Equal(t, "renamed.pdf", changedAttachments[aID].FileName)
	require.Equal(t, firstAttachments[aID].Content, changedAttachments[aID].Content)
	require.Equal(t, firstAttachments[bID].Content, changedAttachments[bID].Content)
	require.Equal(t, float64(1), next.ConnectorCursor["attachment_identity_version"])
	before := f.downloads.Load()
	unchanged, _, err := connector.FetchIncremental(context.Background(), config, next)
	require.NoError(t, err)
	require.Empty(t, unchanged)
	require.Equal(t, before, f.downloads.Load(), "current cursors retain the unchanged-page fast path")
	full, err := connector.FetchAll(context.Background(), config, config.ResourceIDs)
	require.NoError(t, err)
	reset, _, err := connector.FetchIncremental(context.Background(), config, nil)
	require.NoError(t, err)
	require.Equal(t, changedAttachments, identityAttachments(full))
	require.Equal(t, changedAttachments, identityAttachments(reset))
}

func TestNotionAttachmentIdentityDoesNotMergeEqualBodiesURLsOrUploads(t *testing.T) {
	for _, upload := range []bool{false, true} {
		t.Run(fmt.Sprint("upload=", upload), func(t *testing.T) {
			_, config := newIdentityPageFixture(t, func(_ int, base string) []map[string]any {
				out := []map[string]any{}
				for _, id := range []string{"upload-a", "upload-b"} {
					block := identityFileBlock(id, "same.pdf", base+"/shared.pdf")
					if upload {
						block["file"] = map[string]any{
							"type": "file_upload", "name": "same.pdf",
							"file_upload": map[string]string{"id": "shared-upload-object"},
						}
					}
					out = append(out, block)
				}
				return out
			})
			items, err := NewConnector().FetchAll(context.Background(), config, config.ResourceIDs)
			require.NoError(t, err)
			attachments := identityAttachments(items)
			require.Len(t, attachments, 2)
			require.Equal(t, attachments[types.SubtreeChildID("page", "file", "upload-a")].Content,
				attachments[types.SubtreeChildID("page", "file", "upload-b")].Content)
		})
	}
}

func TestNotionLegacyCursorBootstrapsUnchangedAttachmentIdentity(t *testing.T) {
	f, config := newIdentityPageFixture(t, func(_ int, base string) []map[string]any {
		return []map[string]any{identityFileBlock("block-a", "same.pdf", base+"/a.pdf")}
	})
	old := &types.SyncCursor{ConnectorCursor: map[string]interface{}{
		"page_edit_times": map[string]interface{}{"page": "2026-10-03T10:00:00Z"},
	}}
	items, next, err := NewConnector().FetchIncremental(context.Background(), config, old)
	require.NoError(t, err)
	require.Len(t, items, 2, "unchanged pages with legacy cursors still need identity migration")
	require.Equal(t, float64(1), next.ConnectorCursor["attachment_identity_version"])
	again, _, err := NewConnector().FetchIncremental(context.Background(), config, next)
	require.NoError(t, err)
	require.Empty(t, again)
	require.Equal(t, int32(1), f.downloads.Load(), "bootstrap runs only once")
}

func TestNotionLegacyIdentityFailureDoesNotAcknowledgeBootstrap(t *testing.T) {
	var healthy atomic.Bool
	_, config := newIdentityPageFixture(t, func(_ int, base string) []map[string]any {
		path := "/missing.pdf"
		if healthy.Load() {
			path = "/a.pdf"
		}
		return []map[string]any{identityFileBlock("block-a", "same.pdf", base+path)}
	})
	old := &types.SyncCursor{ConnectorCursor: map[string]interface{}{
		"page_edit_times": map[string]interface{}{"page": "2026-10-03T10:00:00Z"},
	}}
	items, next, err := NewConnector().FetchIncremental(context.Background(), config, old)
	require.Error(t, err)
	require.Nil(t, items)
	require.Nil(t, next)
	// Keep the source edit time unchanged while only the download recovers.
	healthy.Store(true)
	items, next, err = NewConnector().FetchIncremental(context.Background(), config, old)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, float64(1), next.ConnectorCursor["attachment_identity_version"])
}

func TestNotionDownloadableAttachmentNeedsBlockIdentity(t *testing.T) {
	for _, id := range []string{"", "   "} {
		t.Run(fmt.Sprintf("id=%q", id), func(t *testing.T) {
			_, config := newIdentityPageFixture(t, func(_ int, base string) []map[string]any {
				return []map[string]any{identityFileBlock(id, "same.pdf", base+"/a.pdf")}
			})
			items, next, err := NewConnector().FetchIncremental(context.Background(), config, nil)
			require.Error(t, err)
			require.Nil(t, items)
			require.Nil(t, next)
		})
	}
}

func TestNotionAttachmentIdentityDeduplicatesMirroredNestedBlocks(t *testing.T) {
	f, config := newIdentityPageFixture(t, func(_ int, base string) []map[string]any {
		return []map[string]any{
			{"id": "repeat-left", "type": "synced_block", "has_children": true, "synced_block": map[string]any{}},
			{"id": "repeat-right", "type": "synced_block", "has_children": true, "synced_block": map[string]any{}},
			identityFileBlock("different-nested", "same.pdf", base+"/shared.pdf"),
		}
	})
	items, err := NewConnector().FetchAll(context.Background(), config, config.ResourceIDs)
	require.NoError(t, err)
	require.Len(t, items, 3, "one page and two distinct source blocks")
	require.Equal(t, int32(2), f.downloads.Load(), "mirrored representations download only once per block")
	require.Equal(t, 3, strings.Count(string(items[0].Content), "[same.pdf]"), "Markdown keeps source repetitions")
	require.Len(t, identityAttachments(items), 2)
}

func TestNotionInitialCursorDoesNotTurnLiveAttachmentsIntoPageDeletions(t *testing.T) {
	f, config := newIdentityPageFixture(t, func(_ int, base string) []map[string]any {
		return []map[string]any{identityFileBlock("block-a", "same.pdf", base+"/a.pdf")}
	})
	first, cursor, err := NewConnector().FetchIncremental(context.Background(), config, nil)
	require.NoError(t, err)
	require.Len(t, first, 2)
	var decoded notionCursor
	raw, err := json.Marshal(cursor.ConnectorCursor)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, map[string]time.Time{"page": time.Date(2026, 10, 3, 10, 0, 0, 0, time.UTC)}, decoded.PageEditTimes)
	unchanged, _, err := NewConnector().FetchIncremental(context.Background(), config, cursor)
	require.NoError(t, err)
	require.Empty(t, unchanged)
	require.Equal(t, int32(1), f.downloads.Load())
}

func TestNotionLegacyAttachmentCursorKeysAreNotPageTombstones(t *testing.T) {
	_, config := newIdentityPageFixture(t, func(_ int, base string) []map[string]any {
		return []map[string]any{identityFileBlock("block-a", "same.pdf", base+"/a.pdf")}
	})
	previous := &types.SyncCursor{ConnectorCursor: map[string]interface{}{
		"page_edit_times": map[string]interface{}{
			"page": "2026-10-03T10:00:00Z", "page:same.pdf": "0001-01-01T00:00:00Z",
			"page#file#block-a": "0001-01-01T00:00:00Z", "removed-page": "2026-10-02T10:00:00Z",
		},
	}}
	items, next, err := NewConnector().FetchIncremental(context.Background(), config, previous)
	require.NoError(t, err)
	var deleted []string
	for _, item := range items {
		if item.IsDeleted {
			deleted = append(deleted, item.ExternalID)
		}
	}
	require.Equal(t, []string{"removed-page"}, deleted, "attachment keys cannot request deletion of live files")
	raw, err := json.Marshal(next.ConnectorCursor)
	require.NoError(t, err)
	var decoded notionCursor
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Len(t, decoded.PageEditTimes, 1, "old attachment-shaped keys are no longer page positions")
}
