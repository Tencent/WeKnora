package sharepoint

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"golang.org/x/sync/errgroup"
)

// Keep space for the multipart copies made by the ingest service. A single
// larger file is allowed through alone, subject to the normal upload limit.
const batchBytes = 32 << 20

func syncConcurrency() int {
	n, err := strconv.Atoi(os.Getenv("SHAREPOINT_SYNC_CONCURRENCY"))
	if err != nil || n < 1 {
		return 4
	}
	return min(n, 4)
}

// Each caller submits at most syncConcurrency jobs. Join every request
// before touching the handler: OAuth rotation can update its data source.
func fetchBatch(ctx context.Context, n int, fetch func(context.Context, int) error) error {
	if n == 1 {
		return fetch(ctx, 0)
	}
	group, work := errgroup.WithContext(ctx)
	for i := range n {
		group.Go(func() error { return fetch(work, i) })
	}
	return group.Wait()
}

type downloadJob struct {
	file    item
	version string
	doc     types.FetchedItem
	failure error
}

type syncRun struct {
	client         *client
	handler        datasource.StreamHandler
	cursor         *types.SyncCursor
	pending        map[string][]string
	seen           map[string]bool
	missingFolders map[string]bool
	lastCheckpoint time.Time
	changes        int
	limit          int
	jobs           []downloadJob
	bytes          int64
}

type directory struct {
	id      string
	dirs    []string
	depth   int
	pages   listing
	missing bool
}

// Fetch one page per independent directory. The coordinator alone checks
// scope, deduplicates overlapping selections and schedules the next pages.
func (b *syncRun) walk(ctx context.Context, drive string, root item, ancestors []string,
	file func(string, string, item, []string) error,
) error {
	var stack []directory
	visit := func(x item, dirs []string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > 256 || len(b.seen) >= 1000000 {
			return datasource.ErrInvalidConfig
		}
		key := digest(b.client.scope, drive, x.ID)
		if b.seen[key] {
			return nil
		}
		b.seen[key] = true
		if x.Folder == nil {
			return file(drive, key, x, dirs)
		}
		if seg := dirSegment(x.Name); seg != "" {
			dirs = append(dirs[:len(dirs):len(dirs)], seg)
		}
		path := childrenPath(drive, x.ID)
		stack = append(stack, directory{id: x.ID, dirs: dirs, depth: depth, pages: listing{endpoint: path, next: path}})
		return nil
	}
	if err := visit(root, ancestors, 0); err != nil {
		return err
	}
	for len(stack) > 0 {
		n := min(len(stack), b.limit)
		group := append([]directory(nil), stack[len(stack)-n:]...)
		clear(stack[len(stack)-n:])
		stack = stack[:len(stack)-n]
		pages := make([][]item, n)
		err := fetchBatch(ctx, n, func(work context.Context, i int) error {
			items, err := b.client.readPage(work, &group[i].pages)
			if errors.Is(err, errMissingResource) {
				// Let siblings finish before recording the missing folder.
				group[i].missing = true
				return nil
			}
			pages[i] = items
			return err
		})
		if err != nil {
			return err
		}
		for i, dir := range group {
			if dir.missing {
				if b.missingFolders == nil {
					b.missingFolders = make(map[string]bool)
				}
				b.missingFolders["folder:"+digest(b.client.scope, drive, dir.id)] = true
				if dir.depth == 0 {
					return errMissingResource
				}
				continue
			}
			if dir.pages.next != "" {
				stack = append(stack, dir)
			}
			for _, child := range pages[i] {
				if child.RemoteItem != nil || child.Folder == nil && child.File == nil {
					continue
				}
				if child.ParentReference.DriveID != drive || child.ParentReference.ID != dir.id {
					return datasource.ErrFetchFailed
				}
				if err := visit(child, dir.dirs, dir.depth+1); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (b *syncRun) checkpointInterval() int {
	return min(1000, max(50, len(b.cursor.ConnectorCursor)/20))
}

func (b *syncRun) add(ctx context.Context, job downloadJob) error {
	if len(b.jobs) > 0 && job.file.Size > batchBytes-b.bytes {
		if err := b.flush(ctx); err != nil {
			return err
		}
	}
	b.jobs = append(b.jobs, job)
	b.bytes += job.file.Size
	if len(b.jobs) == b.limit || b.bytes >= batchBytes || b.changes+len(b.jobs) >= b.checkpointInterval() {
		return b.flush(ctx)
	}
	return nil
}

func (b *syncRun) flush(ctx context.Context) error {
	if len(b.jobs) == 0 {
		return ctx.Err()
	}
	defer func() {
		clear(b.jobs)
		b.jobs = b.jobs[:0]
		b.bytes = 0
	}()
	err := fetchBatch(ctx, len(b.jobs), func(work context.Context, i int) error {
		job := &b.jobs[i]
		body, err := b.client.download(work, job.doc.SourceResourceID, job.file)
		if err != nil {
			// Only failures specific to one download can advance a drive delta.
			// Authentication, listing and transport failures must abort the run.
			if errors.Is(err, datasource.ErrResourceNotFound) || errors.Is(err, datasource.ErrPermissionDenied) ||
				errors.Is(err, errFileChanged) {
				job.failure = err
				return nil
			}
			return err
		}
		job.doc.Content = body
		job.doc.ContentType = http.DetectContentType(body)
		return nil
	})
	if err != nil {
		return err
	}
	for _, job := range b.jobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if job.failure != nil {
			// Never allow the ingestion service to fall back to importing a URL.
			job.doc.URL = ""
			job.doc.Metadata = map[string]string{
				"error": job.failure.Error(), "error_reason": job.failure.Error(),
				"error_reason_code": "sharepoint_download_failed",
			}
		}
		err := b.handler.Emit(ctx, job.doc)
		switch {
		case errors.Is(err, datasource.ErrSharePointItemOwned):
			// Preserve ownership for deletion and avoid re-downloading unchanged
			// files in folder-scope skip mode. Switching to overwrite replays them.
			b.cursor.ConnectorCursor[job.doc.ExternalID] = "owned:" + job.version
		case errors.Is(err, datasource.ErrItemSkipped):
			continue
		case errors.Is(err, datasource.ErrItemIngestFailed), err == nil && job.failure != nil:
			drive := job.doc.SourceResourceID
			b.pending[drive] = append(b.pending[drive], job.file.ID)
			continue
		case err != nil:
			return err
		default:
			b.cursor.ConnectorCursor[job.doc.ExternalID] = job.version
		}
		b.changes++
		if b.changes >= b.checkpointInterval() || time.Since(b.lastCheckpoint) >= time.Minute {
			if err := b.handler.Checkpoint(ctx, b.cursor); err != nil {
				return err
			}
			b.changes = 0
			b.lastCheckpoint = time.Now()
		}
	}
	return nil
}
