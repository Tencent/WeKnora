package tapd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	checkpointEveryItems = 50
	checkpointInterval   = 30 * time.Second
	modifiedOverlap      = 10 * time.Minute
)

// workspaceSelection is the parsed form of the user's resource picks.
type workspaceSelection struct {
	id        string
	wikiAll   bool
	wikiRoots []string
	stories   bool
	bugs      bool
	tasks     bool
	documents bool
}

func (w *workspaceSelection) wikiSelected() bool { return w.wikiAll || len(w.wikiRoots) > 0 }

func (w *workspaceSelection) workItemSelected(kind string) bool {
	switch kind {
	case kindStories:
		return w.stories
	case kindBugs:
		return w.bugs
	case kindTasks:
		return w.tasks
	}
	return false
}

type selection struct {
	workspaces map[string]*workspaceSelection
	order      []string
}

func parseSelection(ids []string) (*selection, error) {
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: select at least one TAPD project, module, or wiki node", datasource.ErrInvalidConfig)
	}
	sel := &selection{workspaces: map[string]*workspaceSelection{}}
	for _, raw := range ids {
		ref, err := parseResourceRef(raw)
		if err != nil {
			return nil, err
		}
		current := sel.workspaces[ref.WorkspaceID]
		if current == nil {
			current = &workspaceSelection{id: ref.WorkspaceID}
			sel.workspaces[ref.WorkspaceID] = current
			sel.order = append(sel.order, ref.WorkspaceID)
		}
		switch ref.Kind {
		case kindProject:
			current.wikiAll = true
			current.stories = true
			current.bugs = true
			current.tasks = true
			current.documents = true
		case kindWiki:
			if ref.WikiID == "" {
				current.wikiAll = true
			} else {
				current.wikiRoots = append(current.wikiRoots, ref.WikiID)
			}
		case kindStories:
			current.stories = true
		case kindBugs:
			current.bugs = true
		case kindTasks:
			current.tasks = true
		case kindDocuments:
			current.documents = true
		}
	}
	for _, ws := range sel.workspaces {
		if ws.wikiAll {
			ws.wikiRoots = nil
		}
	}
	return sel, nil
}

type syncRun struct {
	ctx    context.Context
	client *client
	cfg    config
	h      datasource.StreamHandler

	cur      cursor
	full     bool
	lastSync time.Time

	seen           map[string]bool
	unsaved        int
	lastCheckpoint time.Time

	workspaceNames map[string]string
	trees          map[string]map[string]wiki
	metaCache      map[string]wiki
	// rootByID maps "<workspace>:<wiki id>" to the selected wiki root that
	// covered it during a full traversal. ID-based scope survives renames.
	rootByID map[string]string
	// scopeUpgrade records selected wiki roots whose logical tree path changed
	// since the last incremental run. TAPD's modified-time filter only returns
	// pages that were edited in TAPD, so a newly selected root (or a root whose
	// subtree was reorganized) would otherwise be skipped until every page in
	// it is touched. Each changed root is traversed in full once.
	scopeUpgrade map[string]bool
}

func (c *Connector) runSync(
	ctx context.Context, ds *types.DataSourceConfig, old *types.SyncCursor,
	h datasource.StreamHandler, full bool,
) (*types.SyncCursor, error) {
	cfg, err := parseConfig(ds)
	if err != nil {
		return nil, err
	}
	sel, err := parseSelection(ds.ResourceIDs)
	if err != nil {
		return nil, err
	}
	cur, err := prepareCursor(old, cfg.scope(), full)
	if err != nil {
		return nil, err
	}
	// A full sync that was interrupted mid-way (all Asynq retries exhausted)
	// leaves a partial inventory. Resume it as a full traversal rather than
	// dropping the baseline and the items not yet re-fetched.
	resumeFull := !full && cur.FullSync
	c2 := newClient(cfg)
	defer c2.close()

	r := &syncRun{
		ctx:            ctx,
		client:         c2,
		cfg:            cfg,
		h:              h,
		cur:            cur,
		full:           full || resumeFull,
		seen:           map[string]bool{},
		lastCheckpoint: time.Now(),
		workspaceNames: map[string]string{},
		trees:          map[string]map[string]wiki{},
		metaCache:      map[string]wiki{},
		rootByID:       map[string]string{},
		scopeUpgrade:   map[string]bool{},
	}
	if old != nil {
		r.lastSync = old.LastSyncTime
	}
	// Project names make knowledge folders readable. Failing to list them is
	// not fatal: sync falls back to the numeric project ID.
	if projects, listErr := c2.listWorkspaces(ctx); listErr == nil {
		for _, project := range projects {
			r.workspaceNames[project.ID] = project.Name
		}
	}

	for _, workspaceID := range sel.order {
		if err := r.syncWorkspace(sel.workspaces[workspaceID]); err != nil {
			return nil, r.abort(err)
		}
	}
	if err := r.reconcile(sel); err != nil {
		return nil, r.abort(err)
	}
	if r.full {
		r.cur.FullSync = false
		r.cur.FullSyncBaseline = nil
	}
	// The run completed: only now may the incremental anchor move forward.
	r.lastSync = time.Now().UTC()
	if err := r.checkpoint(); err != nil {
		return nil, err
	}
	return r.cur.toSyncCursor(r.lastSync), nil
}

func (r *syncRun) syncWorkspace(ws *workspaceSelection) error {
	if err := r.retryFailures(ws); err != nil {
		return err
	}
	if ws.wikiSelected() {
		if r.full || r.scopeChangedForWorkspace(ws) {
			if err := r.syncWikiFull(ws); err != nil {
				return err
			}
		} else if err := r.syncWikiIncremental(ws); err != nil {
			return err
		}
	}
	for _, resourceKind := range []string{kindStories, kindBugs, kindTasks} {
		if !ws.workItemSelected(resourceKind) {
			continue
		}
		kind, ok := workItemKindFor(resourceKind)
		if !ok {
			continue
		}
		if err := r.syncWorkItems(ws, kind); err != nil {
			return err
		}
	}
	if ws.documents {
		if err := r.syncDocuments(ws); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Wiki
// ---------------------------------------------------------------------------

// scopeChangedForWorkspace reports whether a selected wiki root is new or its
// logical tree path moved since the last run (rename, reparent, or subtree
// reorganization). When that happens, incremental would miss the pages under
// the changed root because TAPD's modified filter only returns edited pages, so
// the root must be traversed in full once.
func (r *syncRun) scopeChangedForWorkspace(ws *workspaceSelection) bool {
	if ws.wikiAll || len(ws.wikiRoots) == 0 {
		return false
	}
	tree, err := r.loadWikiTree(ws)
	if err != nil {
		// Cannot verify cheaply; leave the decision to incremental sync.
		return false
	}
	changed := false
	for _, root := range ws.wikiRoots {
		if _, exists := tree[root]; !exists {
			continue
		}
		path := wikiNodePath(tree, root)
		previous, known := r.cur.WikiRoots[wikiRootKey(ws.id, root)]
		if path == "" || previous == "" {
			// First time this root is seen (new selection) or the path cannot be
			// derived: walk it in full to be safe.
			if !known || path != previous {
				changed = true
				r.scopeUpgrade[root] = true
			}
			continue
		}
		if previous != path {
			changed = true
			r.scopeUpgrade[root] = true
		}
	}
	return changed
}

func (r *syncRun) syncWikiFull(ws *workspaceSelection) error {
	tree, err := r.loadWikiTree(ws)
	if err != nil {
		return err
	}
	if len(tree) == 0 {
		return nil
	}
	scope := r.computeWikiScope(ws, tree)
	if len(scope) == 0 {
		return nil
	}
	for id := range scope {
		r.seen[wikiExternalID(ws.id, id)] = true
	}

	// Fetching each selected page costs one request; fetching the whole
	// workspace costs one request per 200 pages. Use whichever is cheaper.
	totalPages := (len(tree) + maxPageSize - 1) / maxPageSize
	if len(scope) <= totalPages+1 {
		for _, id := range sortedKeys(scope) {
			node, err := r.client.getWiki(r.ctx, ws.id, id, wikiContentFields)
			if err != nil {
				if r.isFatal(err) {
					return r.abort(err)
				}
				if errors.Is(err, datasource.ErrResourceNotFound) {
					continue
				}
				if err := r.recordItemFailure(ws.id, wikiExternalID(ws.id, id), tree[id].Name,
					moduleResourceID(ws.id, kindWiki), err); err != nil {
					return err
				}
				continue
			}
			if err := r.emitWiki(ws, node, r.rootByID[ws.id+":"+node.ID]); err != nil {
				return err
			}
		}
		return nil
	}

	return r.client.listWikis(r.ctx, ws.id, "", time.Time{}, wikiContentFields, func(node wiki) error {
		if !scope[node.ID] {
			return nil
		}
		return r.emitWiki(ws, node, r.rootByID[ws.id+":"+node.ID])
	})
}

// syncWikiIncremental enumerates the wiki tree without content (cheap, one
// request per 200 pages) to make deletion detection possible on scheduled
// runs, then fetches content only for changed pages.
func (r *syncRun) syncWikiIncremental(ws *workspaceSelection) error {
	tree, err := r.loadWikiTree(ws)
	if err != nil {
		return err
	}
	if len(tree) == 0 {
		// An empty listing is not proof that every page vanished.
		return nil
	}
	scope := r.computeWikiScope(ws, tree)
	if len(scope) == 0 {
		return nil
	}
	for id := range scope {
		r.seen[wikiExternalID(ws.id, id)] = true
	}

	if err := r.client.listWikis(r.ctx, ws.id, "", r.sinceTime(), wikiContentFields, func(node wiki) error {
		if !scope[node.ID] {
			return nil
		}
		return r.emitWiki(ws, node, r.rootByID[ws.id+":"+node.ID])
	}); err != nil {
		return err
	}
	return r.reconcileIncrementalWiki(ws)
}

func (r *syncRun) loadWikiTree(ws *workspaceSelection) (map[string]wiki, error) {
	tree := map[string]wiki{}
	if err := r.client.listWikis(r.ctx, ws.id, "", time.Time{}, wikiMetaFields, func(node wiki) error {
		if node.ID != "" {
			tree[node.ID] = node
		}
		return nil
	}); err != nil {
		return nil, err
	}
	r.trees[ws.id] = tree
	return tree, nil
}

func (r *syncRun) computeWikiScope(ws *workspaceSelection, tree map[string]wiki) map[string]bool {
	scope := map[string]bool{}
	if ws.wikiAll {
		for id := range tree {
			scope[id] = true
		}
		return scope
	}
	children := map[string][]string{}
	for id, node := range tree {
		children[node.ParentWikiID] = append(children[node.ParentWikiID], id)
	}
	for _, root := range ws.wikiRoots {
		if _, exists := tree[root]; !exists {
			continue
		}
		var walk func(rootID, id string)
		walk = func(rootID, id string) {
			if scope[id] {
				return
			}
			scope[id] = true
			r.rootByID[ws.id+":"+id] = rootID
			for _, child := range children[id] {
				walk(rootID, child)
			}
		}
		walk(root, root)
	}
	for _, root := range ws.wikiRoots {
		if nodePath := wikiNodePath(tree, root); nodePath != "" {
			r.cur.WikiRoots[wikiRootKey(ws.id, root)] = nodePath
		}
	}
	return scope
}

// reconcileIncrementalWiki tombstones pages that a complete metadata listing no
// longer contains. It runs on scheduled (incremental) syncs as well, so wiki
// deletions do not wait for a manual full sync.
func (r *syncRun) reconcileIncrementalWiki(ws *workspaceSelection) error {
	prefix := "tapd:" + ws.id + ":" + extKindWiki + ":"
	var missing []string
	for externalID, known := range r.cur.Items {
		if !strings.HasPrefix(externalID, prefix) || r.seen[externalID] {
			continue
		}
		if !ws.wikiAll && !r.deletedWikiInScope(ws.id, known, ws) {
			continue
		}
		missing = append(missing, externalID)
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	for _, externalID := range missing {
		if err := r.emitDeletion(externalID); err != nil {
			return err
		}
	}
	return nil
}

func (r *syncRun) emitWiki(ws *workspaceSelection, node wiki, root string) error {
	externalID := wikiExternalID(ws.id, node.ID)
	r.seen[externalID] = true

	content := wikiMarkdown(node)
	fingerprint := strings.TrimSpace(node.Modified)
	if fingerprint == "" {
		fingerprint = "sha256:" + hashBytes(content)
	}
	if r.unchanged(externalID, fingerprint) {
		return nil
	}

	folder, nodePath := r.wikiLocation(ws.id, node)
	fileName := joinKnowledgePath(r.workspaceName(ws.id), folder, markdownFileName(node.Name))
	item := types.FetchedItem{
		ExternalID:       externalID,
		Title:            fallbackTitle(node.Name, node.ID),
		Content:          content,
		ContentType:      "text/markdown",
		FileName:         fileName,
		URL:              wikiWebURL(r.cfg.baseURL, ws.id, node.ID),
		UpdatedAt:        parseTAPDTime(node.Modified),
		CreatedAt:        parseTAPDTime(node.Created),
		SourceResourceID: moduleResourceID(ws.id, kindWiki),
		Metadata: map[string]string{
			"channel":             types.ChannelTAPD,
			"tapd_type":           "wiki",
			"tapd_workspace_id":   ws.id,
			"tapd_wiki_id":        node.ID,
			"tapd_parent_wiki_id": node.ParentWikiID,
			"tapd_creator":        node.Creator,
		},
	}
	if err := r.emit(item); err != nil {
		if errors.Is(err, datasource.ErrItemIngestFailed) {
			r.cur.Retry[externalID] = true
			return nil
		}
		return err
	}
	r.cur.Items[externalID] = cursorItem{FP: fingerprint, Path: nodePath, Root: root}
	delete(r.cur.Retry, externalID)
	return r.mutated()
}

// wikiLocation returns the containing folder ("Wiki/<ancestors…>") and the full
// logical page path used for deletion-scope checks.
func (r *syncRun) wikiLocation(workspaceID string, node wiki) (folder, nodePath string) {
	if tree := r.trees[workspaceID]; tree != nil {
		if _, exists := tree[node.ID]; exists {
			folder = wikiFolderPath(tree, node.ID)
			nodePath = wikiNodePath(tree, node.ID)
			if nodePath != "" {
				return folder, nodePath
			}
		}
	}
	segments := []string{}
	parent := node.ParentWikiID
	for depth := 0; parent != "" && parent != "0" && depth < wikiMaxAncestors; depth++ {
		if cached, ok := r.metaCache[workspaceID+":"+parent]; ok {
			segments = append(segments, safeSegment(cached.Name))
			parent = cached.ParentWikiID
			continue
		}
		meta, err := r.client.getWiki(r.ctx, workspaceID, parent, wikiNameFields)
		if err != nil {
			break
		}
		r.metaCache[workspaceID+":"+parent] = meta
		segments = append(segments, safeSegment(meta.Name))
		parent = meta.ParentWikiID
	}
	for i, j := 0, len(segments)-1; i < j; i, j = i+1, j-1 {
		segments[i], segments[j] = segments[j], segments[i]
	}
	folder = path.Join(append([]string{"Wiki"}, segments...)...)
	nodePath = path.Join(folder, safeSegment(node.Name))
	return folder, nodePath
}

// wikiInScope walks the ancestor chain for an incremental update so changes
// outside the selected subtrees are ignored. It returns the selected root that
// covers the page and a resolution error (so a transient failure can be
// retried instead of silently dropping the update).
func (r *syncRun) wikiInScope(ws *workspaceSelection, wikiID string) (bool, string, error) {
	if ws.wikiAll {
		return true, "", nil
	}
	if len(ws.wikiRoots) == 0 {
		return false, "", nil
	}
	roots := make(map[string]bool, len(ws.wikiRoots))
	for _, root := range ws.wikiRoots {
		roots[root] = true
	}
	current := wikiID
	for depth := 0; depth < 64; depth++ {
		if roots[current] {
			return true, current, nil
		}
		if current == "" || current == "0" {
			return false, "", nil
		}
		var parent string
		if cached, ok := r.metaCache[ws.id+":"+current]; ok {
			parent = cached.ParentWikiID
		} else {
			meta, err := r.client.getWiki(r.ctx, ws.id, current, wikiNameFields)
			if err != nil {
				if errors.Is(err, datasource.ErrResourceNotFound) {
					return false, "", nil
				}
				return false, "", err
			}
			r.metaCache[ws.id+":"+current] = meta
			parent = meta.ParentWikiID
		}
		current = parent
	}
	return false, "", nil
}

// ---------------------------------------------------------------------------
// Work items
// ---------------------------------------------------------------------------

func (r *syncRun) syncWorkItems(ws *workspaceSelection, kind workItemKind) error {
	since := time.Time{}
	if !r.full {
		since = r.sinceTime()
	}
	if err := r.client.listWorkItems(r.ctx, ws.id, kind, since, func(item workItem) error {
		return r.emitWorkItem(ws, kind, item)
	}); err != nil {
		return err
	}
	if r.full || r.lastSync.IsZero() {
		return nil
	}
	return r.client.listRemoved(r.ctx, ws.id, kind.resourceKind, r.sinceTime(), func(removed removedItem) error {
		if strings.TrimSpace(removed.IsArchive) == "1" {
			return nil
		}
		externalID := workItemExternalID(ws.id, kind.externalKind, removed.ID)
		if _, known := r.cur.Items[externalID]; !known {
			return nil
		}
		return r.emitDeletion(externalID)
	})
}

func (r *syncRun) emitWorkItem(ws *workspaceSelection, kind workItemKind, item workItem) error {
	externalID := workItemExternalID(ws.id, kind.externalKind, item.ID)
	r.seen[externalID] = true

	title := fallbackTitle(item.Name, item.Title)
	content := workItemMarkdown(kind.resourceKind, ws.id, r.cfg.baseURL, item)
	fingerprint := strings.TrimSpace(item.Modified)
	if fingerprint == "" {
		fingerprint = "sha256:" + hashBytes(content)
	}
	if r.unchanged(externalID, fingerprint) {
		return nil
	}

	fileName := joinKnowledgePath(
		r.workspaceName(ws.id),
		workItemKindLabel(kind.resourceKind),
		markdownFileName(title+"-"+shortID(item.ID)),
	)
	fetched := types.FetchedItem{
		ExternalID:       externalID,
		Title:            fallbackTitle(item.Name, item.Title),
		Content:          content,
		ContentType:      "text/markdown",
		FileName:         fileName,
		URL:              workItemWebURL(r.cfg.baseURL, ws.id, kind, item.ID),
		UpdatedAt:        parseTAPDTime(item.Modified),
		CreatedAt:        parseTAPDTime(item.Created),
		SourceResourceID: moduleResourceID(ws.id, kind.resourceKind),
		Metadata: map[string]string{
			"channel":           types.ChannelTAPD,
			"tapd_type":         kind.externalKind,
			"tapd_workspace_id": ws.id,
			"tapd_id":           item.ID,
			"tapd_status":       item.Status,
			"tapd_creator":      item.Creator,
		},
	}
	if err := r.emit(fetched); err != nil {
		if errors.Is(err, datasource.ErrItemIngestFailed) {
			r.cur.Retry[externalID] = true
			return nil
		}
		return err
	}
	r.cur.Items[externalID] = cursorItem{FP: fingerprint}
	delete(r.cur.Retry, externalID)
	return r.mutated()
}

func workItemWebURL(baseURL, workspaceID string, kind workItemKind, id string) string {
	switch kind.resourceKind {
	case kindStories:
		return storyWebURL(baseURL, workspaceID, id)
	case kindBugs:
		return bugWebURL(baseURL, workspaceID, id)
	case kindTasks:
		return taskWebURL(baseURL, workspaceID, id)
	}
	return ""
}

// ---------------------------------------------------------------------------
// Project documents
// ---------------------------------------------------------------------------

func (r *syncRun) syncDocuments(ws *workspaceSelection) error {
	seenDocs := map[string]bool{}
	maxBytes := utils.GetMaxFileSize()
	if maxBytes <= 0 || maxBytes > maxDownloadBytes {
		maxBytes = maxDownloadBytes
	}

	err := r.client.listDocuments(r.ctx, ws.id, func(doc document) error {
		externalID := documentExternalID(ws.id, doc.ID)
		seenDocs[externalID] = true
		r.seen[externalID] = true

		fingerprint := strings.Join([]string{doc.Modified, doc.Name, doc.Type, doc.FolderID}, "|")
		if r.unchanged(externalID, fingerprint) {
			return nil
		}
		if prev, known := r.cur.Items[externalID]; known &&
			(prev.FP == "unsupported:"+fingerprint || prev.FP == "too_large:"+fingerprint) {
			return nil
		}

		downloadURL, err := r.client.documentDownloadURL(r.ctx, ws.id, doc.ID)
		if err != nil {
			if r.isFatal(err) {
				return r.abort(err)
			}
			return r.recordItemFailure(ws.id, externalID, doc.Name, moduleResourceID(ws.id, kindDocuments), err)
		}
		body, disposition, contentType, err := r.client.download(r.ctx, downloadURL, maxBytes)
		if err != nil {
			if r.isFatal(err) {
				return r.abort(err)
			}
			if errors.Is(err, errFileTooLarge) {
				// Permanent until the document metadata changes; remember it so
				// every scheduled run does not re-download the oversized file.
				r.cur.Items[externalID] = cursorItem{FP: "too_large:" + fingerprint}
				delete(r.cur.Retry, externalID)
				return r.mutated()
			}
			return r.recordItemFailure(ws.id, externalID, doc.Name, moduleResourceID(ws.id, kindDocuments), err)
		}
		fileName := resolveDocumentName(doc.Name, disposition, contentType, doc.Type)
		if fileName == "" {
			r.cur.Items[externalID] = cursorItem{FP: "unsupported:" + fingerprint}
			delete(r.cur.Retry, externalID)
			return r.mutated()
		}
		fetched := types.FetchedItem{
			ExternalID:       externalID,
			Title:            fallbackTitle(doc.Name, doc.ID),
			Content:          body,
			ContentType:      contentType,
			FileName:         joinKnowledgePath(r.workspaceName(ws.id), "项目文档", fileName),
			UpdatedAt:        parseTAPDTime(doc.Modified),
			CreatedAt:        parseTAPDTime(doc.Created),
			SourceResourceID: moduleResourceID(ws.id, kindDocuments),
			Metadata: map[string]string{
				"channel":           types.ChannelTAPD,
				"tapd_type":         "document",
				"tapd_workspace_id": ws.id,
				"tapd_document_id":  doc.ID,
				"tapd_folder_id":    doc.FolderID,
				"tapd_file_type":    doc.Type,
				"tapd_creator":      doc.Creator,
			},
		}
		if err := r.emit(fetched); err != nil {
			if errors.Is(err, datasource.ErrItemIngestFailed) {
				r.cur.Retry[externalID] = true
				return nil
			}
			return err
		}
		r.cur.Items[externalID] = cursorItem{FP: fingerprint}
		delete(r.cur.Retry, externalID)
		return r.mutated()
	})
	if err != nil {
		return err
	}

	// The document list is complete on every run, so absence is authoritative —
	// unless the listing came back empty while documents were previously known,
	// which indicates a permission/API problem rather than mass deletion.
	known := map[string]bool{}
	for ext := range r.cur.Items {
		known[ext] = true
	}
	for ext := range r.cur.FullSyncBaseline {
		known[ext] = true
	}
	prefix := "tapd:" + ws.id + ":" + extKindDoc + ":"
	knownDocs := 0
	for ext := range known {
		if strings.HasPrefix(ext, prefix) {
			knownDocs++
		}
	}
	if len(seenDocs) == 0 && knownDocs > 0 {
		return nil
	}
	for _, externalID := range sortedKeys(known) {
		if !strings.HasPrefix(externalID, prefix) || seenDocs[externalID] {
			continue
		}
		if err := r.emitDeletion(externalID); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Retries and deletions
// ---------------------------------------------------------------------------

// retryFailures re-fetches items whose previous content fetch or ingest failed.
// TAPD's modified filter would not return them again because the source page
// itself did not change.
func (r *syncRun) retryFailures(ws *workspaceSelection) error {
	if r.full || len(r.cur.Retry) == 0 {
		return nil
	}
	for _, externalID := range sortedKeys(r.cur.Retry) {
		workspaceID, kind, id, ok := parseExternalID(externalID)
		if !ok || workspaceID != ws.id {
			continue
		}
		switch kind {
		case extKindWiki:
			if !ws.wikiSelected() {
				continue
			}
			node, err := r.client.getWiki(r.ctx, ws.id, id, wikiContentFields)
			if err != nil {
				if errors.Is(err, datasource.ErrResourceNotFound) {
					delete(r.cur.Retry, externalID)
					continue
				}
				if r.isFatal(err) {
					return r.abort(err)
				}
				continue
			}
			inScope, root, scopeErr := r.wikiInScope(ws, id)
			if scopeErr != nil {
				if r.isFatal(scopeErr) {
					return r.abort(scopeErr)
				}
				continue
			}
			if !inScope {
				continue
			}
			if err := r.emitWiki(ws, node, root); err != nil {
				return err
			}
		case extKindStory, extKindBug, extKindTask:
			resourceKind := externalKindToResourceKind(kind)
			if !ws.workItemSelected(resourceKind) {
				continue
			}
			info, ok := workItemKindFor(resourceKind)
			if !ok {
				continue
			}
			item, err := r.client.getWorkItem(r.ctx, ws.id, info, id)
			if err != nil {
				if errors.Is(err, datasource.ErrResourceNotFound) {
					delete(r.cur.Retry, externalID)
					continue
				}
				if r.isFatal(err) {
					return r.abort(err)
				}
				continue
			}
			if err := r.emitWorkItem(ws, info, item); err != nil {
				return err
			}
		case extKindDoc:
			// Documents are listed in full on every run.
		}
	}
	return nil
}

func externalKindToResourceKind(kind string) string {
	switch kind {
	case extKindStory:
		return kindStories
	case extKindBug:
		return kindBugs
	case extKindTask:
		return kindTasks
	}
	return ""
}

func (r *syncRun) emitDeletion(externalID string) error {
	item := types.FetchedItem{
		ExternalID: externalID,
		IsDeleted:  true,
		// A failed lookup/delete must abort the stream so this ID stays in the
		// cursor and is retried, instead of being counted as a deletion.
		RetryOnFailure: true,
		Metadata:       map[string]string{"channel": types.ChannelTAPD},
	}
	if err := r.emit(item); err != nil {
		return err
	}
	delete(r.cur.Items, externalID)
	delete(r.cur.FullSyncBaseline, externalID)
	delete(r.cur.Retry, externalID)
	return r.mutated()
}

// reconcile removes items that a complete full-sync traversal did not see.
func (r *syncRun) reconcile(sel *selection) error {
	if !r.full || len(r.cur.FullSyncBaseline) == 0 {
		return nil
	}
	// Safety valve: a successful but empty listing (permissions changed, API
	// glitch) must never tombstone a previously populated inventory.
	seenByKey := map[string]int{}
	for externalID := range r.seen {
		workspaceID, kind, _, ok := parseExternalID(externalID)
		if ok {
			seenByKey[workspaceID+"|"+kind]++
		}
	}
	missing := map[string]bool{}
	for externalID, known := range r.cur.FullSyncBaseline {
		if r.seen[externalID] {
			continue
		}
		workspaceID, kind, _, ok := parseExternalID(externalID)
		if !ok {
			continue
		}
		ws := sel.workspaces[workspaceID]
		if ws == nil {
			continue
		}
		if seenByKey[workspaceID+"|"+kind] == 0 {
			continue
		}
		switch kind {
		case extKindWiki:
			if !ws.wikiSelected() {
				continue
			}
			if !ws.wikiAll && !r.deletedWikiInScope(workspaceID, known, ws) {
				continue
			}
		case extKindStory:
			if !ws.stories {
				continue
			}
		case extKindBug:
			if !ws.bugs {
				continue
			}
		case extKindTask:
			if !ws.tasks {
				continue
			}
		case extKindDoc:
			// Document deletions are reconciled on every run by syncDocuments.
			continue
		default:
			continue
		}
		missing[externalID] = true
	}
	if len(missing) > 0 && r.unsaved > 0 {
		if err := r.checkpoint(); err != nil {
			return err
		}
	}
	for _, externalID := range sortedKeys(missing) {
		if err := r.emitDeletion(externalID); err != nil {
			return err
		}
	}
	return nil
}

func (r *syncRun) deletedWikiInScope(workspaceID string, known cursorItem, ws *workspaceSelection) bool {
	if known.Root != "" {
		for _, root := range ws.wikiRoots {
			if root == known.Root {
				return true
			}
		}
		return false
	}
	// Legacy cursor entries have no owning root ID; fall back to the stored
	// name-derived path.
	itemPath := known.Path
	if itemPath == "" {
		// A cursor written by an older connector version carries no path; do
		// not guess and delete.
		return false
	}
	for _, root := range ws.wikiRoots {
		rootPath := r.cur.WikiRoots[wikiRootKey(workspaceID, root)]
		if rootPath == "" {
			continue
		}
		if itemPath == rootPath || strings.HasPrefix(itemPath, rootPath+"/") {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Streaming plumbing
// ---------------------------------------------------------------------------

func (r *syncRun) emit(item types.FetchedItem) error {
	if err := r.canceledOr(nil); err != nil {
		return err
	}
	return r.canceledOr(r.h.Emit(r.ctx, item))
}

func (r *syncRun) checkpoint() error {
	if err := r.canceledOr(nil); err != nil {
		return err
	}
	if err := r.h.Checkpoint(r.ctx, r.cur.toSyncCursor(r.lastSync)); err != nil {
		return r.canceledOr(err)
	}
	r.unsaved = 0
	r.lastCheckpoint = time.Now()
	return nil
}

func (r *syncRun) mutated() error {
	r.unsaved++
	if r.unsaved >= checkpointEveryItems || time.Since(r.lastCheckpoint) >= checkpointInterval {
		return r.checkpoint()
	}
	return nil
}

func (r *syncRun) abort(err error) error {
	if err == nil {
		return nil
	}
	canceled := r.canceledOr(err)
	if errors.Is(canceled, datasource.ErrSyncCanceled) {
		return canceled
	}
	if r.unsaved > 0 {
		if checkpointErr := r.checkpoint(); checkpointErr != nil {
			return errors.Join(err, checkpointErr)
		}
	}
	return err
}

func (r *syncRun) canceledOr(err error) error {
	if r.ctx.Err() != nil {
		return errors.Join(datasource.ErrSyncCanceled, r.ctx.Err())
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(datasource.ErrSyncCanceled, err)
	}
	return err
}

func (r *syncRun) isFatal(err error) bool {
	if r.ctx.Err() != nil {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return errors.Is(err, datasource.ErrInvalidCredentials)
}

func (r *syncRun) unchanged(externalID, fingerprint string) bool {
	previous, known := r.cur.Items[externalID]
	if !known || previous.FP != fingerprint {
		return false
	}
	delete(r.cur.Retry, externalID)
	datasource.RecordUnchangedItem(r.h)
	return true
}

func (r *syncRun) recordItemFailure(
	workspaceID, externalID, title, resourceID string, cause error,
) error {
	r.cur.Retry[externalID] = true
	code := reasonOf(cause)
	message := reasonText[code]
	item := types.FetchedItem{
		ExternalID:       externalID,
		Title:            title,
		SourceResourceID: resourceID,
		Metadata: map[string]string{
			"channel":                 types.ChannelTAPD,
			"tapd_workspace_id":       workspaceID,
			"error":                   message,
			"error_reason":            message,
			"error_reason_code":       code,
			"error_reason_code_value": itoa(apiStatusOf(cause)),
		},
	}
	if item.Metadata["error_reason_code_value"] == "0" {
		delete(item.Metadata, "error_reason_code_value")
	}
	if err := r.emit(item); err != nil {
		if errors.Is(err, datasource.ErrItemIngestFailed) {
			return nil
		}
		return err
	}
	return nil
}

func (r *syncRun) sinceTime() time.Time {
	if r.lastSync.IsZero() {
		return time.Time{}
	}
	return r.lastSync.Add(-modifiedOverlap)
}

func (r *syncRun) workspaceName(workspaceID string) string {
	if name := strings.TrimSpace(r.workspaceNames[workspaceID]); name != "" {
		return name
	}
	return "TAPD-" + workspaceID
}

func fallbackTitle(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return "untitled"
}

func shortID(id string) string {
	if len(id) <= 6 {
		return id
	}
	return id[len(id)-6:]
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
