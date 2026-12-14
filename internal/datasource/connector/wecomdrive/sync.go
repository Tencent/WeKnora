package wecomdrive

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

type syncRun struct {
	api           *client
	handler       datasource.StreamHandler
	limit         int64
	seen          map[string]bool
	listingFailed bool
	cursor        *types.SyncCursor
	pending       int
	lastSave      time.Time
}

// FetchStream starts only from explicit selections. Recent files and search
// are picker views, never sync scopes. No disappearance implies deletion.
func (c *Connector) FetchStream(
	ctx context.Context, cfg *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	if err := validateSelection(cfg); err != nil {
		return nil, err
	}
	api, err := c.connect(cfg)
	if err != nil {
		return nil, err
	}
	defer api.http.CloseIdleConnections()
	if err := api.authenticate(ctx); err != nil {
		return nil, err
	}

	next := &types.SyncCursor{
		ConnectorCursor: map[string]any{},
		LastSchemaHash:  fmt.Sprintf("%x", sha256.Sum256([]byte(api.botID))),
	}
	if old != nil && old.LastSchemaHash == next.LastSchemaHash {
		for key, value := range old.ConnectorCursor {
			next.ConnectorCursor[key] = value
		}
	}
	run := syncRun{
		api: api, handler: h, limit: utils.GetMaxFileSize(), seen: map[string]bool{},
		cursor: next, lastSave: time.Now(),
	}
	labels, _ := cfg.Settings["wecom_names"].(map[string]any)
	for _, key := range cfg.ResourceIDs {
		kind, id, _ := strings.Cut(key, ":")
		// Saved picker labels are for display and missing paths only. They
		// never determine what to read or replace a file metadata request.
		label, _ := labels[key].(map[string]any)
		name, _ := label["name"].(string)
		dir, _ := label["path"].(string)
		selected := diskItem{ID: id, Type: kind, Name: name, Path: dir}
		if err := run.visit(ctx, selected, key); err != nil {
			return nil, err
		}
	}
	// A directory we couldn't list may contain previously synced files.
	// Keep their fingerprints until a complete traversal establishes scope.
	if !run.listingFailed {
		for key := range next.ConnectorCursor {
			if !run.seen[key] {
				delete(next.ConnectorCursor, key)
			}
		}
	}
	next.LastSyncTime = time.Now().UTC()
	if err := run.checkpoint(ctx); err != nil {
		return nil, err
	}
	return next, ctx.Err()
}

func (r *syncRun) checkpoint(ctx context.Context) error {
	if r.pending == 0 {
		return nil
	}
	if err := r.handler.Checkpoint(ctx, r.cursor); err != nil {
		return err
	}
	r.pending, r.lastSave = 0, time.Now()
	return nil
}

func (r *syncRun) visit(ctx context.Context, f diskItem, root string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key := f.key()
	if r.seen[key] {
		return nil
	}
	r.seen[key] = true
	if f.directory() {
		cursors := map[string]bool{}
		for cursor := ""; ; {
			children, next, err := r.api.readFilesPage(ctx, key, cursor, maxDrivePageSize, cursors)
			if err != nil {
				r.listingFailed = true
				return r.failed(ctx, f, root, err)
			}
			for _, child := range children {
				if child.Path == "" && f.Name != "" {
					child.Path = f.folder() + "/" + datasource.SanitizeFileName(f.Name) + "/" + child.Name
				}
				if err := r.visit(ctx, child, root); err != nil {
					return err
				}
			}
			if next == "" {
				return nil
			}
			// A later page can fail independently. Persist the accepted files
			// before fetching it, even if the last batch was small.
			if err := r.checkpoint(ctx); err != nil {
				return err
			}
			cursor = next
		}
	}
	if key == root {
		// A directly selected leaf needs fresh metadata. Directory listings
		// already carry the same fields and require no per-child lookup.
		var result struct {
			File diskItem `json:"file"`
		}
		if err := r.api.call(ctx, "/disk/files/get", map[string]string{"file_id": f.ID}, &result); err != nil {
			return r.failed(ctx, f, root, err)
		}
		if !result.File.normalize() || result.File.key() != key {
			return r.failed(ctx, f, root, errors.New("WeCom file is missing or its type has changed"))
		}
		f = result.File
	}

	item := f.item(root)
	// Uploaded files have a size and modification time. Online document
	// metadata can lag edits, so compare the actual exported content instead.
	var fingerprint string
	if f.Type == "file" && !item.UpdatedAt.IsZero() {
		version := fmt.Sprintf("%s\n%s\n%d", item.FileName, f.Updated, f.Size)
		fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(version)))
		if r.cursor.ConnectorCursor[key] == fingerprint {
			datasource.RecordUnchangedItem(r.handler)
			return nil
		}
	}
	data, err := r.api.read(ctx, f, r.limit)
	if err != nil {
		return r.failed(ctx, f, root, err)
	}
	if len(data) == 0 {
		return r.failed(ctx, f, root, errors.New("empty WeCom file"))
	}
	if int64(len(data)) > r.limit {
		return r.failed(ctx, f, root, errTooLarge)
	}
	if fingerprint == "" {
		h := sha256.New()
		h.Write([]byte(item.FileName + "\x00"))
		h.Write(data)
		fingerprint = fmt.Sprintf("%x", h.Sum(nil))
		if r.cursor.ConnectorCursor[key] == fingerprint {
			datasource.RecordUnchangedItem(r.handler)
			return nil
		}
	}
	item.Content = data
	if err := r.handler.Emit(ctx, item); err != nil {
		if errors.Is(err, datasource.ErrItemIngestFailed) {
			return nil
		}
		return err
	}
	r.cursor.ConnectorCursor[key] = fingerprint
	r.pending++
	if r.pending >= 25 || time.Since(r.lastSave) >= 30*time.Second {
		return r.checkpoint(ctx)
	}
	return nil
}

func (r *syncRun) failed(ctx context.Context, f diskItem, root string, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	item := f.item(root)
	item.Metadata["error"] = cause.Error()
	if errors.Is(cause, errTooLarge) {
		item.Metadata["error_reason_code"] = "wecom_drive_file_too_large"
	}
	if err := r.handler.Emit(ctx, item); err != nil && !errors.Is(err, datasource.ErrItemIngestFailed) {
		return err
	}
	// Stop using this bot once the client exhausts its bounded retries.
	// Keep progress for the task retry.
	if errors.Is(cause, rateLimited) {
		return errors.Join(cause, r.checkpoint(ctx))
	}
	return nil
}

func (f diskItem) item(root string) types.FetchedItem {
	name := f.Name
	if name == "" {
		name = "WeCom Drive " + f.Type
	}
	ext := ".md"
	base := name
	if f.Type == "file" {
		ext = path.Ext(name)
		base = strings.TrimSuffix(name, ext)
	}
	filename := datasource.SanitizeFileName(base) + ext
	if dir := f.folder(); dir != "" {
		filename = dir + "/" + filename
	}
	item := types.FetchedItem{
		ExternalID: types.ConnectorTypeWecomDrive + ":" + f.ID, SourceResourceID: root,
		Title: name, FileName: filename, ContentType: mime.TypeByExtension(ext),
		CreatedAt: wecomTime(f.Created), UpdatedAt: wecomTime(f.Updated),
		Metadata: map[string]string{"channel": types.ChannelWecomDrive},
	}
	// Keep only the canonical document link, never a copied sharing grant.
	u, err := url.Parse(f.DocURL)
	if err == nil && u.Scheme == "https" && u.Host == "doc.weixin.qq.com" && u.User == nil && u.Path != "" {
		u.RawQuery, u.Fragment, u.ForceQuery = "", "", false
		item.Metadata["source_url"] = types.ValidSourceURL(u.String())
	}
	return item
}
