package sharepoint

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func batchRun(limit int, rt roundTrip) *syncRun {
	return &syncRun{
		client:  &client{http: &http.Client{Transport: rt}, drives: map[string]string{"d": "Documents"}},
		cursor:  &types.SyncCursor{ConnectorCursor: map[string]any{}},
		handler: &collector{}, seen: map[string]bool{}, pending: map[string][]string{},
		limit: limit, lastCheckpoint: time.Now(),
	}
}

func smallJob(i int) downloadJob {
	id := strconv.Itoa(i)
	return downloadJob{
		file: item{ID: id, Name: id + ".pdf", Size: 3, ETag: "1"}, version: "ok",
		doc: types.FetchedItem{ExternalID: id, SourceResourceID: "d"},
	}
}

func fileResponse(req *http.Request) *http.Response {
	if strings.HasSuffix(req.URL.Path, "/content") {
		return testResponse(200, "abc")
	}
	id := path.Base(req.URL.Path)
	return testResponse(200, fmt.Sprintf(`{"id":"%s","name":"%s.pdf","file":{},"eTag":"1","parentReference":{"driveId":"d"}}`, id, id))
}

func TestSharePointIsolatesDownloadFailures(t *testing.T) {
	for _, status := range []int{403, 404} {
		run := batchRun(2, func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/0/content") {
				return testResponse(status, "{}"), nil
			}
			return fileResponse(req), nil
		})
		job := smallJob(0)
		job.doc.URL = "https://example.sharepoint.com/file.pdf"
		require.NoError(t, run.add(t.Context(), job))
		require.NoError(t, run.add(t.Context(), smallJob(1)))
		items := run.handler.(*collector).items
		require.Len(t, items, 2)
		require.Empty(t, items[0].URL)
		require.Equal(t, "sharepoint_download_failed", items[0].Metadata["error_reason_code"])
		require.Equal(t, []string{"0"}, run.pending["d"])
		require.NotContains(t, run.cursor.ConnectorCursor, "0")
		require.Equal(t, "ok", run.cursor.ConnectorCursor["1"])
	}
}

func TestSharePointRefreshAfterThrottle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		run := batchRun(1, func(req *http.Request) (*http.Response, error) {
			calls++
			if calls <= 2 {
				return testResponse(429, "{}"), nil
			}
			if req.Header.Get("Authorization") != "Bearer new" {
				return testResponse(401, `{"error":{"code":"InvalidAuthenticationToken"}}`), nil
			}
			return fileResponse(req), nil
		})
		run.client.refresh = func(context.Context) error {
			run.client.token = "new"
			return nil
		}
		require.NoError(t, run.add(t.Context(), smallJob(0)))
		require.Equal(t, 5, calls)
	})
}

func TestSharePointSkippedOwnedFileStillTracksDeletion(t *testing.T) {
	run := batchRun(1, func(req *http.Request) (*http.Response, error) { return fileResponse(req), nil })
	run.handler = &deletionHandler{err: datasource.ErrSharePointItemOwned}
	job := smallJob(0)
	job.doc.ExternalID = digest(run.client.scope, "d", "0")
	require.NoError(t, run.add(t.Context(), job))
	require.NotEqual(t, job.version, run.cursor.ConnectorCursor[job.doc.ExternalID])
	h := &collector{}
	require.NoError(t, run.client.applyDeletions(t.Context(), "d", map[string]item{
		"0": {Deleted: &struct{}{}},
	}, run.cursor, h, true))
	require.Len(t, h.items, 1)
	require.True(t, h.items[0].IsDeleted)
	require.Equal(t, job.doc.ExternalID, h.items[0].ExternalID)
}

func TestSharePointDownloadConcurrency(t *testing.T) {
	for _, limit := range []int{1, 2, 4} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			t.Setenv("SHAREPOINT_SYNC_CONCURRENCY", strconv.Itoa(limit))
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				run := batchRun(syncConcurrency(), func(req *http.Request) (*http.Response, error) {
					// First file in each group finishes last.
					time.Sleep(10 * time.Millisecond)
					if strings.HasSuffix(req.URL.Path, "/0/content") {
						time.Sleep(time.Millisecond)
					}
					return fileResponse(req), nil
				})
				start := time.Now()
				for i := range 12 {
					require.NoError(t, run.add(ctx, smallJob(i)))
				}
				require.NoError(t, run.flush(ctx))
				require.Equal(t, time.Duration(12/limit)*20*time.Millisecond+time.Millisecond, time.Since(start))
				docs := run.handler.(*collector).items
				require.Len(t, docs, 12)
				for i, doc := range docs {
					require.Equal(t, strconv.Itoa(i), doc.ExternalID)
					require.Equal(t, "ok", run.cursor.ConnectorCursor[doc.ExternalID])
				}
			})
		})
	}
}

func TestSharePointBatchByteBudgetAndCancellation(t *testing.T) {
	run := batchRun(4, func(req *http.Request) (*http.Response, error) { return fileResponse(req), nil })
	require.NoError(t, run.add(t.Context(), smallJob(1)))
	large := smallJob(2)
	large.file.Size = batchBytes - 1
	require.NoError(t, run.add(t.Context(), large))
	require.Len(t, run.handler.(*collector).items, 1)
	require.Equal(t, large.file.Size, run.bytes)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, run.flush(ctx), context.Canceled)
	require.Empty(t, run.jobs)
	require.Zero(t, run.bytes)
	require.NotContains(t, run.cursor.ConnectorCursor, "2")
}

func TestSharePointFailedBatchCancelsAndJoins(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	done := make(chan struct{})
	run := batchRun(2, func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/0/content") {
			close(started)
			<-req.Context().Done()
			close(done)
			return nil, req.Context().Err()
		}
		<-started
		res := testResponse(503, "")
		res.Header.Set("Retry-After", "60")
		return res, nil
	})
	require.NoError(t, run.add(ctx, smallJob(0)))
	require.ErrorIs(t, run.add(ctx, smallJob(1)), datasource.ErrRateLimited)
	select {
	case <-done:
	default:
		t.Fatal("download worker not joined")
	}
	require.Empty(t, run.cursor.ConnectorCursor)
	require.Empty(t, run.handler.(*collector).items)
}

func TestSharePointConcurrentTokenRefresh(t *testing.T) {
	var refreshes atomic.Int32
	synctest.Test(t, func(t *testing.T) {
		run := batchRun(4, func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Authorization") == "Bearer old" {
				time.Sleep(time.Millisecond)
				return testResponse(401, `{"error":{"code":"InvalidAuthenticationToken"}}`), nil
			}
			return fileResponse(req), nil
		})
		run.client.token = "old"
		run.client.refresh = func(context.Context) error {
			refreshes.Add(1)
			run.client.token = "new"
			return nil
		}
		for i := range 4 {
			require.NoError(t, run.add(t.Context(), smallJob(i)))
		}
		require.Len(t, run.handler.(*collector).items, 4)
		require.Equal(t, int32(1), refreshes.Load())
	})
}

func TestSharePointSharedRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		start := time.Now()
		run := batchRun(2, func(req *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				r := testResponse(429, "")
				r.Header.Set("Retry-After", "3")
				return r, nil
			}
			if time.Since(start) < 3*time.Second {
				t.Error("request bypassed shared backoff")
			}
			return testResponse(200, "ok"), nil
		})
		get := func() error { _, err := run.client.request(t.Context(), graph+"/example", nil, 100); return err }
		done := make(chan error, 1)
		go func() { done <- get() }()
		synctest.Wait()
		require.NoError(t, get())
		require.NoError(t, <-done)
		require.Equal(t, 3*time.Second, time.Since(start))
	})
}

func TestSharePointDirectoryBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := batchRun(2, func(req *http.Request) (*http.Response, error) {
			time.Sleep(time.Second)
			dir := path.Base(path.Dir(req.URL.Path))
			if dir == "root" {
				return testResponse(200, `{"value":[
					{"id":"one","name":"one","folder":{},"parentReference":{"id":"root","driveId":"d"}},
					{"id":"two","name":"two","folder":{},"parentReference":{"id":"root","driveId":"d"}}
				]}`), nil
			}
			next, pageID := "", "2"
			if req.URL.RawQuery == "" {
				next = `,"@odata.nextLink":"` + graph + childrenPath("d", dir) + `?page=2"`
				pageID = "1"
			}
			return testResponse(200, fmt.Sprintf(`{"value":[{"id":"%s","name":"%s.pdf","file":{},
				"parentReference":{"id":"%s","driveId":"d"}}]%s}`, dir+pageID, pageID, dir, next)), nil
		})
		var names []string
		visit := func(_, _ string, x item, dirs []string) error {
			names = append(names, knowledgeFileName(dirs, x.Name))
			return nil
		}
		start := time.Now()
		root := item{ID: "root", Name: "archive", Folder: &struct{}{}}
		require.NoError(t, run.walk(t.Context(), "d", root, nil, visit))
		require.NoError(t, run.walk(t.Context(), "d", root, nil, visit))
		require.Equal(t, 3*time.Second, time.Since(start))
		require.Equal(t, []string{"archive/one/1.pdf", "archive/two/1.pdf", "archive/one/2.pdf", "archive/two/2.pdf"}, names)
	})
}

func TestSharePointDeltaWaitsForLastBatch(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	const feed = `{"value":[
		{"id":"root","name":"root","folder":{},"parentReference":{"driveId":"d"}},
		{"id":"folder","name":"Folder","folder":{},"parentReference":{"driveId":"d","id":"root"}},
		{"id":"1","name":"1.pdf","file":{},"parentReference":{"driveId":"d","id":"folder"}}
	],"@odata.deltaLink":"https://graph.microsoft.com/v1.0/drives/d/root/delta?token=new"}`
	run := batchRun(4, func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/delta") {
			return testResponse(200, feed), nil
		}
		res := testResponse(429, "")
		res.Header.Set("Retry-After", "60")
		return res, nil
	})
	visit := func(item, []string) error { return run.add(t.Context(), smallJob(1)) }
	require.ErrorIs(t, run.client.delta(t.Context(), "d", &types.DataSourceConfig{}, run, visit), datasource.ErrRateLimited)
	require.Empty(t, run.cursor.ConnectorCursor)
	require.Empty(t, run.handler.(*collector).items)
}

func TestSharePointDeltaFiltersBeforeEntryLimit(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	const base = graph + "/drives/d/root/delta"
	const file = `{"id":"%s","name":"%s","file":{},"parentReference":{"id":"root","driveId":"d"}}`
	pages := 0
	run := batchRun(4, func(req *http.Request) (*http.Response, error) {
		var buf strings.Builder
		buf.WriteString(`{"value":[`)
		switch pages {
		case 0:
			fmt.Fprintf(&buf, file, "renamed", "old.pdf")
			fmt.Fprintf(&buf, `],"@odata.nextLink":"%s?page=1"}`, base)
		case 101:
			buf.WriteString(`{"id":"root","name":"root","folder":{},"parentReference":{"driveId":"d"}},`)
			fmt.Fprintf(&buf, file, "kept", "kept.pdf")
			fmt.Fprintf(&buf, `],"@odata.deltaLink":"%s?token=end"}`, base)
		default:
			fmt.Fprintf(&buf, file, "renamed", "new.txt")
			for i := range 1000 {
				buf.WriteByte(',')
				fmt.Fprintf(&buf, file, strconv.Itoa(pages*1000+i), "excluded.txt")
			}
			fmt.Fprintf(&buf, `],"@odata.nextLink":"%s?page=%d"}`, base, pages+1)
		}
		pages++
		return testResponse(200, buf.String()), nil
	})
	f, err := parseFilter(map[string]any{"include_extensions": "pdf"})
	require.NoError(t, err)
	run.client.filter = f
	var visited []string
	err = run.client.delta(t.Context(), "d", &types.DataSourceConfig{}, run, func(x item, _ []string) error {
		visited = append(visited, x.ID)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 102, pages)
	require.Equal(t, []string{"kept"}, visited)
}

func TestSharePointTruncatedDownloadWithoutMatchingLengthAborts(t *testing.T) {
	run := batchRun(1, func(req *http.Request) (*http.Response, error) {
		res := testResponse(200, "a")
		res.ContentLength = -1 // unknown length simulates a mid-stream TCP drop
		return res, nil
	})
	err := run.add(t.Context(), smallJob(1))
	require.ErrorIs(t, err, datasource.ErrFetchFailed)
	require.NotErrorIs(t, err, errFileChanged)
	require.Empty(t, run.cursor.ConnectorCursor)
}

func TestSharePointContentLengthMismatchIsolatesAsChanged(t *testing.T) {
	run := batchRun(1, func(req *http.Request) (*http.Response, error) {
		res := testResponse(200, "a")
		res.ContentLength = 1
		return res, nil
	})
	require.NoError(t, run.add(t.Context(), smallJob(1)))
	require.Empty(t, run.cursor.ConnectorCursor)
	require.Equal(t, []string{"1"}, run.pending["d"])
}
