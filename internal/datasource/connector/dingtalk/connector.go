package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	cursorVersion     = 2
	maxTraversalNodes = 1_000_000

	// resourceTypeBase and resourceTypeBaseChild are the picker types of a
	// multi-dimensional table and of the wiki documents living under one. They
	// are distinct from the listing's "folder"/"document" because what selecting
	// them syncs differs: a base= reference ingests every table of the Base as
	// one document, while each child is a separate wiki node that syncs only
	// when it is selected itself. The picker labels both, so a reader cannot
	// mistake the children for the Base's content.
	resourceTypeBase      = "base"
	resourceTypeBaseChild = "base_child"
)

// mediaExtensions are the file types this connector deliberately never
// downloads: media carries no text WeKnora could index.
var mediaExtensions = map[string]struct{}{
	"mp4": {}, "mov": {}, "avi": {}, "mkv": {}, "flv": {}, "wmv": {}, "m4v": {}, "webm": {},
	"mp3": {}, "wav": {}, "m4a": {}, "aac": {}, "flac": {},
}

// unsupportedDocumentExtensions names the native DingTalk document types the
// wiki API lists but this connector has no ingest path for, so a skip can name
// the concrete type instead of only saying the node is unsupported. The
// remaining types expose no read API at all.
var unsupportedDocumentExtensions = map[string]string{
	"amind": "DingTalk mind map",
	"appt":  "DingTalk presentation",
	"adraw": "DingTalk drawing",
}

// baseExtension is the wiki node extension of a multi-dimensional table
// (Base). A Base is ingestible, but not as a workspace document: its tables are
// read through the notable API only when the Base itself is selected (base=),
// and a workspace scan cannot turn one into an item. It therefore has its own
// deliberate-skip reason instead of sitting in the map above, where it would
// claim there is no ingest path.
const baseExtension = "able"

// isBaseNode reports whether a wiki node is a multi-dimensional table. Nothing
// else about the node says so: GET /v2.0/wiki/nodes answers for a Base's id
// exactly as it does for a document's, reporting the same FILE/ALIDOC shape, so
// the extension is the one fact that separates the two — and therefore the one
// fact that decides which reference form can read the node at all.
func isBaseNode(n node) bool {
	return strings.EqualFold(strings.TrimSpace(n.Extension), baseExtension)
}

// skipReason explains, in the words of the sync log, why a node the connector
// just listed will not be ingested. Every answer is deterministic: retrying the
// sync can never turn such a node into a document, which is what separates a
// skip from a failed read that must be retried.
func skipReason(n node, settings documentSettings) string {
	extension := strings.ToLower(strings.TrimSpace(n.Extension))
	_, knownMediaExtension := mediaExtensions[extension]
	if strings.EqualFold(n.Category, "VIDEO") || knownMediaExtension {
		return "video/media files are deliberately not downloaded by this connector"
	}
	// An uploaded file this connector could read, but this data source was
	// never told to. Naming the switch makes the skip actionable instead of
	// looking like a missing feature.
	if n.isBinaryDocument() && !settings.IncludeUploadedFiles {
		return "uploaded files are not ingested because include_uploaded_files is not enabled for this data source"
	}
	if isBaseNode(n) {
		return "DingTalk multi-dimensional table is ingested only through a base= selection, " +
			"not as a workspace document"
	}
	if label := unsupportedDocumentExtensions[extension]; label != "" {
		return label + " has no ingest path in this connector yet"
	}
	return "no ingest path for this DingTalk node type in this connector yet"
}

// scopeLabel names a sync scope the way an operator can match it in DingTalk:
// the workspace followed by the node the scan starts from.
func scopeLabel(scope syncScope) string {
	nodeID := scope.StartNodeID
	if scope.Document != nil {
		nodeID = scope.Document.ID
	}
	if nodeID == "" {
		return scope.Reference.WorkspaceID
	}
	return scope.Reference.WorkspaceID + "/" + nodeID
}

var (
	_ datasource.Connector          = (*Connector)(nil)
	_ datasource.FullSyncWithCursor = (*Connector)(nil)
)

type apiFactory func(*config) dingTalkAPI

// Connector imports DingTalk wiki documents: native adoc documents through the
// blocks API, and uploaded Office/PDF files through the 钉盘 download API.
type Connector struct {
	newAPI apiFactory
}

// NewConnector creates a DingTalk data source connector.
func NewConnector() *Connector {
	return &Connector{newAPI: func(cfg *config) dingTalkAPI { return newClient(cfg) }}
}

func (c *Connector) api(cfg *config) dingTalkAPI {
	if c != nil && c.newAPI != nil {
		return c.newAPI(cfg)
	}
	return newClient(cfg)
}

// Type returns the registered data source type.
func (c *Connector) Type() string {
	return types.ConnectorTypeDingTalk
}

// maxValidateProbes caps how many documents Validate reads before giving up.
// An app missing the document read permission fails every probe, so without a
// cap a large tenant would turn one Validate into hundreds of serial calls.
const maxValidateProbes = 5

// Validate checks the application credentials and operator access, including
// node listing and a sample document read when one is visible.
//
// A saved base= selection is content in its own right and is probed first: a
// Base lives outside the workspace tree, so proving it readable proves the
// credentials even when no workspace is reachable.
//
// A data source that selects resources is validated against those resources
// only. They are what the operator asked to sync, so an unrelated workspace
// that happens to be listed first, and that the operator cannot read, must not
// decide whether the selection is usable: a selected folder or workspace is
// walked for one readable document, and a selected document is probed
// directly. Without a selection there is nothing narrower to sample, so the
// whole tenant is walked as before.
//
// In both modes the operator is not expected to reach every object: app
// credentials are valid as long as one reachable document can be read. A
// failed probe does not condemn the object it was found in; the walk keeps
// looking, inside the probe cap, for another document the operator can read.
// When the cap itself stops a conclusive walk, the error says how many
// documents were read.
func (c *Connector) Validate(ctx context.Context, dataSourceConfig *types.DataSourceConfig) error {
	cfg, err := parseConfig(dataSourceConfig)
	if err != nil {
		return err
	}
	api := c.api(cfg)
	settings := parseDocumentSettings(dataSourceConfig)

	// A saved selection is re-read for the one mistake the picker cannot show:
	// a multi-dimensional table's id committed under the node kind. The
	// wiki-nodes API answers for a Base exactly as it does for a document, so
	// such a reference describes itself with the Base's own name and then syncs
	// nothing — its failure arrives at sync time as "resource is unavailable",
	// which sends an operator looking for a permission problem that is not
	// there. The extension is the fact that separates the two, so the verdict
	// is available here, at save time, in the terms that fix it: the id, the
	// type it really is, and the reference form that reads it.
	//
	// This runs before the probes below, which accept as soon as one reference
	// proves readable: a selection that is partly wrong must still be reported
	// rather than covered by the part that works.
	for _, resourceID := range dataSourceConfig.ResourceIDs {
		ref, err := decodeResourceReference(resourceID)
		if err != nil || ref.NodeID == "" {
			continue
		}
		described, err := api.getNode(ctx, ref.NodeID)
		if err != nil {
			if isContextError(err) {
				return fmt.Errorf("validate DingTalk data source: %w", err)
			}
			// A node the wiki API will not answer for is the sync's to report:
			// this check corrects a reference whose kind is provably wrong, it
			// does not duplicate the sync's reachability probe.
			continue
		}
		if !isBaseNode(described) {
			continue
		}
		baseID, err := baseFormReference(ref.NodeID)
		if err != nil {
			return err
		}
		return fmt.Errorf(
			"validate DingTalk data source: DingTalk node %q is a multi-dimensional table (able), "+
				"which a node reference cannot read; re-add the id as a multi-dimensional table (%s)",
			ref.NodeID, baseID)
	}

	// Each base reference is probed through the same call the sync uses, so a
	// pass here means the selection will really produce content.
	var baseErr error
	for _, resourceID := range dataSourceConfig.ResourceIDs {
		ref, err := decodeResourceReference(resourceID)
		if err != nil || ref.BaseID == "" {
			// A malformed selection is reported by the sync, which has the
			// per-scope failure channel to carry it.
			continue
		}
		if _, err := api.listNotableTables(ctx, ref.BaseID); err != nil {
			baseErr = fmt.Errorf("base %q: %w", ref.BaseID, err)
			continue
		}
		return nil
	}

	if selected := uniqueIDs(dataSourceConfig.ResourceIDs); len(selected) > 0 {
		return validateSelectedResources(ctx, api, selected, settings, baseErr)
	}
	return validateTenantCredentials(ctx, api, settings)
}

// ValidateCredentials checks workspace discovery without reading any document.
func (c *Connector) ValidateCredentials(ctx context.Context, dataSourceConfig *types.DataSourceConfig) error {
	cfg, err := parseConfig(dataSourceConfig)
	if err != nil {
		return err
	}
	if _, err := c.api(cfg).listWorkspaces(ctx); err != nil {
		return fmt.Errorf("validate DingTalk credentials: %w", err)
	}
	return nil
}

// validateTenantCredentials samples every workspace in the tenant, which is
// what a data source without a selection is going to sync.
func validateTenantCredentials(ctx context.Context, api dingTalkAPI, settings documentSettings) error {
	workspaces, err := api.listWorkspaces(ctx)
	if err != nil {
		return fmt.Errorf("validate DingTalk data source: %w", err)
	}

	var (
		lastErr       error
		sawDocument   bool
		inconclusive  bool
		workspaceFail int
		probes        int
		listings      int
		probeCapHit   bool
	)
	for i, item := range workspaces {
		rootNodeID := strings.TrimSpace(item.RootNodeID)
		if rootNodeID == "" {
			continue
		}
		readable, unexplored, hitCap, err := sampleWorkspace(
			ctx, api, item.Name, rootNodeID, settings,
			&listings, &probes, &sawDocument, &lastErr,
		)
		if err != nil {
			lastErr = fmt.Errorf("workspace %q: %w", item.Name, err)
			// A cancelled or timed-out request proves nothing about the
			// credentials, so it must never fall through to acceptance.
			if ctx.Err() != nil || isContextError(err) {
				return fmt.Errorf("validate DingTalk data source: %w", lastErr)
			}
			workspaceFail++
			continue
		}
		if readable {
			return nil
		}
		if unexplored {
			inconclusive = true
		}
		// Once the cap is spent no further probe can succeed, so walking on
		// could only find an unlistable folder and turn the failed probes
		// into acceptance.
		if probes >= maxValidateProbes {
			probeCapHit = hitCap || i+1 < len(workspaces)
			break
		}
	}
	return validateOutcome(inconclusive, sawDocument, workspaceFail, probeCapHit, lastErr)
}

// validateSelectedResources checks only the scopes a data source selects.
// References are resolved through the same code path a sync uses, so Validate
// answers the question the operator asked — would this selection sync
// anything? — instead of sampling workspaces the selection never mentions.
//
// A reference this build cannot resolve is reported rather than quietly
// replaced by the tenant walk: the data source would fail on that resource,
// and a selection the picker can no longer resolve is exactly what the
// operator needs to see.
//
// baseErr carries a Base selection that was probed and failed. Unlike an
// unexplored folder it is not an unknown, so it is reported even when the walk
// above is inconclusive.
func validateSelectedResources(
	ctx context.Context,
	api dingTalkAPI,
	selected []string,
	settings documentSettings,
	baseErr error,
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("validate DingTalk data source: %w", err)
	}
	// A selection of self-addressing references — a Base, or a node named
	// without a workspace — is resolved by id, so it validates even when the
	// workspace listing is unavailable.
	var workspaces []workspace
	if workspaceListingRequired(selected) {
		listed, listErr := api.listWorkspaces(ctx)
		if listErr != nil {
			return fmt.Errorf("validate DingTalk data source: %w", listErr)
		}
		workspaces = listed
	}
	scopes, failures, err := resolveSyncScopes(ctx, api, workspaces, selected, settings)
	if err != nil {
		return fmt.Errorf("validate DingTalk data source: %w", err)
	}
	names := make(map[string]string, len(workspaces))
	for _, item := range workspaces {
		names[item.ID] = item.Name
	}

	var (
		lastErr      error
		resolveErr   error
		sawDocument  bool
		inconclusive bool
		scopeFail    int
		probes       int
		listings     int
		probeCapHit  bool
	)
	for _, resourceID := range selected {
		failure := failures[resourceID]
		if failure == nil {
			continue
		}
		scopeFail++
		if resolveErr == nil {
			resolveErr = fmt.Errorf("resource %s: %w", resourceID, failure)
		}
	}
	for i, scope := range scopes {
		if scope.Reference.BaseID != "" {
			// A Base has no workspace tree to sample: it was probed before this
			// walk, by the same call the sync reads it through.
			continue
		}
		// A failed probe names the workspace it was found in, the way the
		// tenant-wide sample does, so it stays actionable.
		name := names[scope.Reference.WorkspaceID]
		if name == "" {
			name = scope.Reference.WorkspaceID
		}
		readable, unexplored, hitCap, err := sampleScope(
			ctx, api, scope, name, settings,
			&listings, &probes, &sawDocument, &lastErr,
		)
		if err != nil {
			// Name the selected node when the selection is one: a folder that
			// cannot be listed is what the operator has to look at, and the
			// workspace alone would not say which folder.
			label := fmt.Sprintf("workspace %q", name)
			if scope.Reference.NodeID != "" {
				label = fmt.Sprintf("workspace %q node %q", name, scope.Reference.NodeID)
			}
			lastErr = fmt.Errorf("%s: %w", label, err)
			// A cancelled or timed-out request proves nothing about the
			// credentials, so it must never fall through to acceptance.
			if ctx.Err() != nil || isContextError(err) {
				return fmt.Errorf("validate DingTalk data source: %w", lastErr)
			}
			scopeFail++
			continue
		}
		if readable {
			return nil
		}
		if unexplored {
			inconclusive = true
		}
		if probes >= maxValidateProbes {
			probeCapHit = hitCap || i+1 < len(scopes)
			break
		}
	}
	if baseErr != nil {
		return fmt.Errorf("validate DingTalk data source: %w", baseErr)
	}
	if lastErr == nil {
		// A failed probe names a workspace and a document the operator can act
		// on; a reference that does not resolve can only name itself.
		lastErr = resolveErr
	}
	return validateOutcome(inconclusive, sawDocument, scopeFail, probeCapHit, lastErr)
}

// sampleScope probes one resolved selection scope. A selected document is read
// through its own read API, while a selected folder or workspace is walked the
// way the tenant sample walks a workspace root, so a readable document below
// the selected folder is still found.
func sampleScope(
	ctx context.Context,
	api dingTalkAPI,
	scope syncScope,
	workspaceName string,
	settings documentSettings,
	listings *int,
	probes *int,
	sawDocument *bool,
	lastErr *error,
) (readable, unexplored, capHit bool, err error) {
	if scope.Document == nil {
		return sampleWorkspace(
			ctx, api, workspaceName, scope.StartNodeID, settings,
			listings, probes, sawDocument, lastErr,
		)
	}
	document := *scope.Document
	*probes++
	*sawDocument = true
	if probeErr := verifyDocument(ctx, api, document); probeErr != nil {
		if ctx.Err() != nil || isContextError(probeErr) {
			return false, false, false, fmt.Errorf("document %q: %w", document.title(), probeErr)
		}
		*lastErr = fmt.Errorf(
			"workspace %q document %q: %w", workspaceName, document.title(), probeErr,
		)
		return false, false, false, nil
	}
	return true, false, false, nil
}

// validateOutcome folds the counters of a validate walk into its result. The
// tenant-wide sample and the selection-scoped one both end here, because they
// answer the same question: is there a document in what this data source syncs
// that the operator can read?
//
// Folders were left unexplored, because the listing budget ran out or a folder
// could not be listed, so an unreadable document elsewhere does not prove the
// data source is unusable. A probe cap hit in that situation stays quiet too:
// the walk cannot claim it sampled every visible document.
//
// Nothing readable anywhere. Only a scope that exposed no document at all is
// accepted: there was nothing to read, so credentials could not be disproved.
// A document that exists but cannot be read means the data source would sync
// nothing, which is worth reporting.
func validateOutcome(
	inconclusive bool,
	sawDocument bool,
	failures int,
	probeCapHit bool,
	lastErr error,
) error {
	if inconclusive {
		return nil
	}
	if !sawDocument && failures == 0 {
		return nil
	}
	if lastErr == nil {
		return nil
	}
	if probeCapHit {
		return fmt.Errorf(
			"validate DingTalk data source: %w; only the first %d documents were probed",
			lastErr, maxValidateProbes,
		)
	}
	return fmt.Errorf("validate DingTalk data source: %w", lastErr)
}

// maxValidateListings caps the node listing pages Validate requests while
// looking for a document, shared by all workspaces. Each page is one HTTP
// request of up to 50 nodes, and only the first page of each workspace root is
// outside the budget, so the walk issues at most
// len(workspaces) + maxValidateListings node listing requests (plus the
// client's retries of each).
const maxValidateListings = 20

// sampleWorkspace walks one workspace breadth-first, the way scanWorkspace
// does, and probes ingestible documents until one is readable, the probe cap
// is spent, or the walk runs out of nodes. It requests one page at a time
// instead of listing whole folders, so the budget bounds real requests.
//
// unexplored reports that some folder was never opened or could not be listed,
// so a failed probe elsewhere must not reject the data source. readable reports
// that a probe succeeded. The walk stops as soon as the failed probe that
// spends maxValidateProbes returns, without another listing; capHit then
// reports that nodes of this workspace were still left to visit. The caller
// turns that into an error only when the walk is conclusive.
//
// A folder's later pages are held back once the listings still in the budget
// are no longer enough to open every sibling already queued, so each of those
// siblings still gets one page. The unread tail is not itself "unexplored"
// when a document was probed after it was skipped: the reservation is what
// made room for that probe. A tail skipped with no probe after it stays
// inconclusive, because the only readable document may sit on a page the
// sample never requested. A folder that receives no page at all, a subfolder
// listing error, a repeated page token, or a tail with no sibling waiting all
// stay inconclusive too.
//
// Any failed page of the workspace root is a hard error, matching listNodes
// during sync. Subfolder listing errors stay inconclusive unless the request
// was cancelled or timed out.
//
// The walk selects nodes with the same settings-aware predicate the picker and
// the sync use, so a type the data source does not ingest is never probed.
func sampleWorkspace(
	ctx context.Context,
	api dingTalkAPI,
	workspaceName string,
	rootNodeID string,
	settings documentSettings,
	listings *int,
	probes *int,
	sawDocument *bool,
	lastErr *error,
) (readable, unexplored, capHit bool, err error) {
	queue := []string{rootNodeID}
	visited := map[string]struct{}{rootNodeID: {}}
	uncoveredSkip := false
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		// Finish every page of a folder before descending, like listNodes
		// does for scanWorkspace: a document on a later page of this folder
		// must be found before the budget is spent on its subfolders.
		// Siblings already on the queue stay ahead of those subfolders.
		var subfolders []string
		pageToken := ""
		seenTokens := map[string]struct{}{}
		for {
			// Reserve one listing per sibling already queued before spending
			// another page on this folder. The root's own pages have an empty
			// queue here — its children are not queued until the root is
			// finished — so a document on the root's next page is still read
			// before the walk descends.
			if pageToken != "" && *listings+len(queue) >= maxValidateListings {
				if len(queue) == 0 {
					unexplored = true
				} else {
					uncoveredSkip = true
				}
				break
			}
			rootPage := parent == rootNodeID && pageToken == ""
			if !rootPage {
				if *listings >= maxValidateListings {
					return false, true, false, nil
				}
				*listings++
			}
			children, next, listErr := api.listNodesPage(ctx, parent, pageToken)
			if listErr != nil {
				if parent == rootNodeID || ctx.Err() != nil || isContextError(listErr) {
					return false, false, false, listErr
				}
				// The documents this operator can read may live in exactly
				// this folder, so its failure leaves the walk inconclusive
				// rather than treating the folder as empty.
				unexplored = true
				break
			}
			for i, child := range children {
				if child.isIngestible(settings) {
					*probes++
					*sawDocument = true
					uncoveredSkip = false
					probeErr := verifyDocument(ctx, api, child)
					if probeErr != nil {
						if ctx.Err() != nil || isContextError(probeErr) {
							return false, false, false, fmt.Errorf("document %q: %w", child.Name, probeErr)
						}
						*lastErr = fmt.Errorf(
							"workspace %q document %q: %w", workspaceName, child.Name, probeErr,
						)
						if *probes >= maxValidateProbes {
							more := i+1 < len(children) || len(subfolders) > 0 ||
								next != "" || len(queue) > 0
							return false, unexplored, more, nil
						}
						continue
					}
					return true, false, false, nil
				}
				if child.isFolder() || child.HasChildren {
					if _, seen := visited[child.ID]; seen {
						continue
					}
					visited[child.ID] = struct{}{}
					subfolders = append(subfolders, child.ID)
				}
			}
			if next == "" {
				break
			}
			if _, repeated := seenTokens[next]; repeated {
				// listNodes rejects a repeated nextToken; here the rest of the
				// folder is simply unknown.
				unexplored = true
				break
			}
			seenTokens[next] = struct{}{}
			pageToken = next
		}
		queue = append(queue, subfolders...)
	}
	if uncoveredSkip {
		unexplored = true
	}
	return false, unexplored, false, nil
}

// verifyDocument proves one visible document is readable. Native documents are
// probed through their own read API — the blocks API for adoc — while uploaded
// files resolve their 钉盘 download location, which exercises the same
// permissions and returns the same errors a real download would, without
// transferring the payload.
//
// #3782 landed a narrower version of this probe (the blocks API only) with a
// comment saying uploaded files and native spreadsheets join it "when their
// ingest paths land". This is that follow-up: an uploaded file is not an adoc,
// so probing it through documentBlocks would report a readable file as
// unreadable and reject a working data source.
func verifyDocument(ctx context.Context, api dingTalkAPI, document node) error {
	if document.isOnlineDocument() {
		_, err := api.documentBlocks(ctx, document.ID)
		return err
	}
	return api.verifyDocumentDownload(ctx, document.ID)
}

// ListResources lazily lists selectable workspaces, folders and documents.
func (c *Connector) ListResources(
	ctx context.Context,
	dataSourceConfig *types.DataSourceConfig,
	parentID string,
) ([]types.Resource, error) {
	cfg, err := parseConfig(dataSourceConfig)
	if err != nil {
		return nil, err
	}
	api := c.api(cfg)
	settings := parseDocumentSettings(dataSourceConfig)
	if strings.TrimSpace(parentID) == "" {
		workspaces, err := api.listWorkspaces(ctx)
		if err != nil {
			return nil, err
		}
		resources := make([]types.Resource, 0, len(workspaces))
		for _, item := range workspaces {
			if strings.TrimSpace(item.ID) == "" {
				continue
			}
			resourceID, err := encodeResourceReference(resourceReference{WorkspaceID: item.ID})
			if err != nil {
				return nil, err
			}
			name := strings.TrimSpace(item.Name)
			if name == "" {
				name = item.ID
			}
			resources = append(resources, types.Resource{
				ExternalID:  resourceID,
				Name:        name,
				Type:        "wiki_space",
				Description: item.Description,
				URL:         item.URL,
				ModifiedAt:  parseDingTalkTime(item.ModifiedTime),
				HasChildren: strings.TrimSpace(item.RootNodeID) != "",
				Metadata: map[string]interface{}{
					"workspace_id": item.ID,
				},
			})
		}
		sortResources(resources)
		return resources, nil
	}

	// A describe request names a saved reference, not a parent whose children
	// are wanted: it answers with one row for the reference itself. It comes
	// first because the describe form is not a resource reference and would not
	// decode as one. The log line says which of the two the picker asked for, so
	// a name lookup is never mistaken for an expansion in the server log.
	if reference, isDescribe := strings.CutPrefix(parentID, describedResourcePrefix); isDescribe {
		logger.Debugf(ctx, "[DingTalk] describe resource %s", reference)
		resource, err := describeResource(ctx, api, reference)
		if err != nil {
			return nil, err
		}
		return []types.Resource{resource}, nil
	}
	parentRef, err := decodeResourceReference(parentID)
	if err != nil {
		return nil, err
	}
	if parentRef.BaseID != "" {
		// A Base is a wiki node, so GET /v2.0/wiki/nodes?parentNodeId=<baseId>
		// lists the documents that live under it and the picker can expand one
		// like any other node. The listing is reached through the id the
		// reference already carries: a Base is self-addressing, so this works
		// even when its workspace is never enumerated. The children are wiki
		// nodes, not the Base's tables — the tables are what the sync reads, and
		// the Base's own row says so.
		children, err := api.listNodes(ctx, parentRef.BaseID)
		if err != nil {
			return nil, err
		}
		resources := make([]types.Resource, 0, len(children))
		for _, child := range children {
			if !child.isFolder() && !child.isIngestible(settings) {
				continue
			}
			// A child is addressed as a bare node reference: its own id is what
			// resolves it, and it cannot hang off a workspace-rooted ancestor
			// path because a Base is not a workspace root.
			childRef := parentRef.child(child.ID)
			resourceID, err := encodeResourceReference(childRef)
			if err != nil {
				return nil, err
			}
			resources = append(resources, types.Resource{
				ExternalID:  resourceID,
				Name:        child.title(),
				Type:        resourceTypeBaseChild,
				URL:         child.URL,
				ModifiedAt:  child.modifiedAt(),
				ParentID:    parentID,
				HasChildren: child.isFolder(),
				Metadata: map[string]interface{}{
					// The child reports the workspace it lives in: a base
					// reference names none, and the workspace of a Base is not
					// enumerable in the first place.
					"workspace_id": child.WorkspaceID,
					"node_id":      child.ID,
					"category":     child.Category,
					"extension":    child.Extension,
				},
			})
		}
		sortResources(resources)
		return resources, nil
	}
	parentNodeID := parentRef.NodeID
	if parentNodeID == "" {
		workspaces, err := api.listWorkspaces(ctx)
		if err != nil {
			return nil, err
		}
		item, exists := workspaceByID(workspaces, parentRef.WorkspaceID)
		if !exists {
			// A workspace that is not in the listing is not a failure here.
			// Personal spaces are readable by id but are never enumerated, and
			// the picker asks for a saved selection's ancestors when it reveals
			// it: answering "no children" is correct, whereas an error surfaces
			// as a spurious failure toast for a data source that syncs fine.
			// The sync path keeps the strict check, because a whole workspace
			// that cannot be enumerated genuinely cannot be synced.
			logger.Debugf(ctx,
				"[DingTalk] workspace %q is not in the listing; reporting no children",
				parentRef.WorkspaceID)
			return []types.Resource{}, nil
		}
		parentNodeID = strings.TrimSpace(item.RootNodeID)
		if parentNodeID == "" {
			return []types.Resource{}, nil
		}
	} else {
		workspaces, err := api.listWorkspaces(ctx)
		if err != nil {
			return nil, err
		}
		scopes, failures, err := resolveSyncScopes(ctx, api, workspaces, []string{parentID}, settings)
		if err != nil {
			return nil, err
		}
		if failure := failures[parentID]; failure != nil {
			return nil, failure
		}
		if len(scopes) != 1 {
			// One reference resolves to exactly one scope. Any other count means
			// there is nothing behind it that could be listed; the picker reads
			// an error as a failed expansion, so the honest empty listing is
			// returned instead.
			logger.Warnf(ctx,
				"[DingTalk] expand %s: resolved %d scopes, want one; reporting no children",
				parentID, len(scopes))
			return []types.Resource{}, nil
		}
		if scopes[0].Document != nil {
			// A document is a leaf: it genuinely has no children. Returning an
			// error here (the previous "is not an expandable folder") surfaces
			// in the picker as a failure toast for a selection that syncs fine,
			// so the empty listing is the correct answer. The picker is told
			// HasChildren=false for a document, which is what keeps it from
			// offering the expander in the first place.
			logger.Warnf(ctx,
				"[DingTalk] expand %s: the reference is a document, not a folder; reporting no children",
				parentID)
			return []types.Resource{}, nil
		}
		// Adopt the resolved reference rather than the saved one: a bare node
		// reference names no workspace, and its children must embed the
		// workspace the node itself reported or their ids could not be resolved
		// on the next call.
		parentRef = scopes[0].Reference
		parentNodeID = scopes[0].StartNodeID
	}

	children, err := api.listNodes(ctx, parentNodeID)
	if err != nil {
		return nil, err
	}
	resources := make([]types.Resource, 0, len(children))
	for _, child := range children {
		if !child.isFolder() && !child.isIngestible(settings) {
			continue
		}
		if child.WorkspaceID != "" && parentRef.WorkspaceID != "" &&
			child.WorkspaceID != parentRef.WorkspaceID {
			return nil, fmt.Errorf("DingTalk node %q belongs to a different workspace", child.ID)
		}
		childRef := parentRef.child(child.ID)
		resourceID, err := encodeResourceReference(childRef)
		if err != nil {
			return nil, err
		}
		resourceType := "document"
		if child.isFolder() {
			resourceType = "folder"
		}
		resources = append(resources, types.Resource{
			ExternalID:  resourceID,
			Name:        child.title(),
			Type:        resourceType,
			URL:         child.URL,
			ModifiedAt:  child.modifiedAt(),
			ParentID:    parentID,
			HasChildren: child.isFolder(),
			Metadata: map[string]interface{}{
				"workspace_id": parentRef.WorkspaceID,
				"node_id":      child.ID,
				"category":     child.Category,
				"extension":    child.Extension,
			},
		})
	}
	sortResources(resources)
	return resources, nil
}

// ResolveResourceAncestors restores the paths embedded in saved selections.
func (c *Connector) ResolveResourceAncestors(
	ctx context.Context,
	dataSourceConfig *types.DataSourceConfig,
	resourceIDs []string,
) ([]string, error) {
	if _, err := parseConfig(dataSourceConfig); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	var ancestors []string
	for _, resourceID := range resourceIDs {
		ref, err := decodeResourceReference(resourceID)
		if err != nil {
			return nil, err
		}
		ids, err := resourceAncestorIDs(ref)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			ancestors = append(ancestors, id)
		}
	}
	return ancestors, nil
}

func sortResources(resources []types.Resource) {
	sort.SliceStable(resources, func(i, j int) bool {
		left, right := strings.ToLower(resources[i].Name), strings.ToLower(resources[j].Name)
		if left == right {
			return resources[i].ExternalID < resources[j].ExternalID
		}
		return left < right
	})
}

func workspaceByID(workspaces []workspace, workspaceID string) (workspace, bool) {
	for _, item := range workspaces {
		if item.ID == workspaceID {
			return item, true
		}
	}
	return workspace{}, false
}

// FetchAll reads every supported document in the selected scopes.
func (c *Connector) FetchAll(
	ctx context.Context,
	dataSourceConfig *types.DataSourceConfig,
	resourceIDs []string,
) ([]types.FetchedItem, error) {
	items, _, err := c.sync(ctx, dataSourceConfig, resourceIDs, nil, syncMode{})
	return items, err
}

// FetchAllFromCursor re-fetches every document and reconciles deletions against
// the previous cursor so a scheduled full sync still honours deletion_sync.
func (c *Connector) FetchAllFromCursor(
	ctx context.Context,
	dataSourceConfig *types.DataSourceConfig,
	resourceIDs []string,
	cursor *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	if dataSourceConfig == nil {
		return nil, nil, fmt.Errorf("%w: config is nil", datasource.ErrInvalidConfig)
	}
	previous, err := decodeCursor(cursor)
	if err != nil {
		return nil, nil, err
	}
	return c.syncAndEncodeCursor(
		ctx, dataSourceConfig, resourceIDs, previous,
		syncMode{reconcileDeletions: true},
	)
}

// FetchIncremental reads changed documents and reconciles complete selections.
func (c *Connector) FetchIncremental(
	ctx context.Context,
	dataSourceConfig *types.DataSourceConfig,
	cursor *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	if dataSourceConfig == nil {
		return nil, nil, fmt.Errorf("%w: config is nil", datasource.ErrInvalidConfig)
	}
	previous, err := decodeCursor(cursor)
	if err != nil {
		return nil, nil, err
	}
	return c.syncAndEncodeCursor(
		ctx, dataSourceConfig, dataSourceConfig.ResourceIDs, previous,
		syncMode{skipUnchanged: true, reconcileDeletions: true},
	)
}

func (c *Connector) syncAndEncodeCursor(
	ctx context.Context,
	dataSourceConfig *types.DataSourceConfig,
	resourceIDs []string,
	previous *cursorState,
	mode syncMode,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	items, next, syncErr := c.sync(ctx, dataSourceConfig, resourceIDs, previous, mode)
	if next == nil {
		return items, nil, syncErr
	}
	encoded, err := encodeCursor(next)
	if err != nil {
		return nil, nil, err
	}
	return items, &types.SyncCursor{
		LastSyncTime:    next.SyncedAt,
		ConnectorCursor: encoded,
	}, syncErr
}

type cursorState struct {
	Version    int                          `json:"version"`
	SyncedAt   time.Time                    `json:"synced_at"`
	Resources  map[string]map[string]string `json:"resources"`
	Workspaces map[string]map[string]string `json:"workspaces,omitempty"`
}

type syncMode struct {
	skipUnchanged      bool
	reconcileDeletions bool
}

type syncScope struct {
	ResourceID  string
	Reference   resourceReference
	StartNodeID string
	Document    *node
	// FolderPath is the folder hierarchy between the workspace root and the
	// scope's own node, root-first, with the scope's own folder name last. It
	// anchors every document the scope yields, so selecting a subfolder and
	// selecting the whole workspace file the same document under the same
	// folder instead of under two.
	FolderPath []string
}

func (s syncScope) contains(candidate syncScope) bool {
	// A Base has no workspace and no node, so the workspace comparison below
	// would make every Base scope look like it covers every other one. Two
	// Bases are only related when they are the same Base.
	if s.Reference.BaseID != "" || candidate.Reference.BaseID != "" {
		return s.Reference.BaseID != "" && s.Reference.BaseID == candidate.Reference.BaseID
	}
	if s.Reference.WorkspaceID != candidate.Reference.WorkspaceID {
		return false
	}
	if s.Reference.NodeID == "" {
		return true
	}
	if s.Document != nil {
		return s.Reference.NodeID == candidate.Reference.NodeID
	}
	if s.Reference.NodeID == candidate.Reference.NodeID {
		return true
	}
	for _, ancestor := range candidate.Reference.Ancestors {
		if ancestor == s.Reference.NodeID {
			return true
		}
	}
	return false
}

func (c *Connector) sync(
	ctx context.Context,
	dataSourceConfig *types.DataSourceConfig,
	resourceIDs []string,
	previous *cursorState,
	mode syncMode,
) ([]types.FetchedItem, *cursorState, error) {
	cfg, err := parseConfig(dataSourceConfig)
	if err != nil {
		return nil, nil, err
	}
	selected := uniqueIDs(resourceIDs)
	if len(selected) == 0 {
		return nil, nil, errors.New("no DingTalk resources selected")
	}

	api := c.api(cfg)
	settings := parseDocumentSettings(dataSourceConfig)
	if settings.PreserveFolderStructure {
		logger.Infof(ctx, "[DingTalk] source folder structure is encoded into document file names")
	}

	// A Base lives outside the workspace tree, so a selection made only of
	// base references must not depend on the workspace listing at all: it is
	// resolved by id, and a tenant whose listing is unavailable can still sync it.
	var workspaces []workspace
	if workspaceListingRequired(selected) {
		workspaces, err = api.listWorkspaces(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	scopes, failures, err := resolveSyncScopes(ctx, api, workspaces, selected, settings)
	if err != nil {
		return nil, nil, err
	}
	// The workspace name is the first folder segment of every encoded path. It
	// is read from the listing the sync already made, so the leading level
	// costs no extra request.
	workspaceFolderNames := make(map[string]string, len(workspaces))
	for _, item := range workspaces {
		workspaceFolderNames[item.ID] = workspaceFolderName(item)
	}

	next := &cursorState{
		Version:   cursorVersion,
		SyncedAt:  time.Now().UTC(),
		Resources: make(map[string]map[string]string, len(scopes)),
	}
	var items []types.FetchedItem
	failedDocuments := 0
	complete := len(failures) == 0
	seenDocuments := make(map[string]struct{})
	type deletionCandidate struct {
		resourceID string
		documentID string
		revision   string
	}
	var deletions []deletionCandidate
	for _, resourceID := range selected {
		if failure := failures[resourceID]; failure != nil {
			if previous != nil {
				next.Resources[resourceID] = cloneRevisions(previous.Resources[resourceID])
			}
			items = append(items, failedResource(resourceID, failure))
		}
	}

	for _, scope := range scopes {
		oldRevisions := map[string]string{}
		if previous != nil {
			if stored := previous.Resources[scope.ResourceID]; stored != nil {
				oldRevisions = stored
			}
		}
		if baseID := scope.Reference.BaseID; baseID != "" {
			// A Base is one object with no tree: nothing to scan and nothing to
			// skip, so the scope yields exactly one item. Its tables are counted
			// as one unit in the summary line for the same reason.
			item, readErr := readBase(ctx, api, scope.ResourceID, baseID)
			if readErr != nil {
				if isContextError(readErr) {
					return nil, nil, readErr
				}
				next.Resources[scope.ResourceID] = cloneRevisions(oldRevisions)
				logger.Warnf(ctx, "[DingTalk] read base %s failed, will retry next sync: %v",
					baseID, readErr)
				items = append(items, failedBase(scope.ResourceID, baseID, readErr))
				logger.Infof(ctx, "[DingTalk] scope base/%s: total=1 synced=0 skipped=0 failed=1",
					baseID)
				failedDocuments++
				continue
			}
			seenDocuments[baseID] = struct{}{}
			items = append(items, item)
			// A Base exposes no revision the connector could compare, so it is
			// re-read on every sync. Recording it keeps it out of the deletion
			// reconciliation below, which must never delete a live selection.
			next.Resources[scope.ResourceID] = map[string]string{baseID: ""}
			logger.Infof(ctx, "[DingTalk] scope base/%s: total=1 synced=1 skipped=0 failed=0",
				baseID)
			continue
		}
		documents, skipped, err := scanScope(ctx, api, scope, settings)
		if err != nil {
			if isContextError(err) {
				return nil, nil, err
			}
			// Never infer deletions from an incomplete tree. Other independent
			// selections may still complete, while this scope keeps its previous
			// cursor and is retried on the next run.
			logger.Warnf(ctx, "[DingTalk] scan scope %s failed, will retry next sync: %v",
				scopeLabel(scope), err)
			complete = false
			next.Resources[scope.ResourceID] = cloneRevisions(oldRevisions)
			items = append(items, failedResource(scope.ResourceID, err))
			continue
		}

		// Skipped nodes are deterministic: no retry can turn one into a
		// document, so they are reported once and never retried — unlike a
		// failed read below, which must stay retryable.
		for _, node := range skipped {
			logger.Infof(ctx, "[DingTalk] skip node %s (name=%q type=%s category=%s extension=%s): %s",
				node.ID, node.title(), node.Type, node.Category, node.Extension, skipReason(node, settings))
		}

		newRevisions := make(map[string]string, len(documents))
		currentDocuments := make(map[string]struct{}, len(documents))
		synced := 0
		failed := 0

		for _, scanned := range documents {
			document := scanned.node
			if document.ID == "" {
				continue
			}
			seenDocuments[document.ID] = struct{}{}
			currentDocuments[document.ID] = struct{}{}
			revision := document.revision()
			oldRevision, existed := oldRevisions[document.ID]
			if mode.skipUnchanged && revision != "" && existed && revision == oldRevision {
				newRevisions[document.ID] = revision
				continue
			}

			folders := documentFolders(
				settings, workspaceFolderNames[scope.Reference.WorkspaceID],
				scope.FolderPath, scanned.folders,
			)
			item, err := readDocument(
				ctx, api, scope.ResourceID, scope.Reference.WorkspaceID, document, folders,
			)
			if err != nil {
				if isContextError(err) {
					return nil, nil, err
				}
				logger.Warnf(ctx,
					"[DingTalk] read document %s (name=%q extension=%s) failed, will retry next sync: %v",
					document.ID, document.title(), document.Extension, err)
				items = append(items, failedDocument(
					scope.ResourceID, scope.Reference.WorkspaceID, document, err,
				))
				failed++
				if existed {
					// Do not advance failed documents. The next incremental run
					// must retry them even if modifiedTime remains unchanged.
					newRevisions[document.ID] = oldRevision
				}
				continue
			}
			items = append(items, item)
			synced++
			newRevisions[document.ID] = revision
		}

		if mode.reconcileDeletions {
			for documentID, revision := range oldRevisions {
				if _, exists := currentDocuments[documentID]; exists {
					continue
				}
				deletions = append(deletions, deletionCandidate{scope.ResourceID, documentID, revision})
			}
		}
		next.Resources[scope.ResourceID] = newRevisions

		// One line per scope, in the same shape as the IMA connector's. total
		// counts every file the scope listed — synced + still-unchanged +
		// failed + skipped — so a scope that quietly loses two thirds of its
		// nodes can no longer look like a clean run.
		logger.Infof(ctx, "[DingTalk] scope %s: total=%d synced=%d skipped=%d failed=%d",
			scopeLabel(scope), len(documents)+len(skipped), synced, len(skipped), failed)
		failedDocuments += failed
	}

	// Reconcile the union of all selections. Moving a document between two
	// selected folders must never generate both an upsert and a deletion.
	// An unavailable scope could contain a moved document, so defer deletions
	// and retain their revisions until every scope can be scanned again.
	sort.Slice(deletions, func(i, j int) bool { return deletions[i].documentID < deletions[j].documentID })
	deleted := make(map[string]struct{})
	for _, candidate := range deletions {
		if _, visible := seenDocuments[candidate.documentID]; visible {
			continue
		}
		if !complete {
			next.Resources[candidate.resourceID][candidate.documentID] = candidate.revision
			continue
		}
		if _, exists := deleted[candidate.documentID]; exists {
			continue
		}
		deleted[candidate.documentID] = struct{}{}
		items = append(items, types.FetchedItem{
			ExternalID: candidate.documentID, IsDeleted: true, SourceResourceID: candidate.resourceID,
		})
	}
	if !mode.skipUnchanged && !mode.reconcileDeletions {
		next = nil
	}
	if !complete || failedDocuments > 0 {
		// Failure items carry localized reason codes. Returning the same raw
		// diagnostics in Details would duplicate them as untranslated UI text.
		return items, next, &datasource.PartialFetchError{}
	}
	return items, next, nil
}

func resolveSyncScopes(
	ctx context.Context,
	api dingTalkAPI,
	workspaces []workspace,
	resourceIDs []string,
	settings documentSettings,
) ([]syncScope, map[string]error, error) {
	byID := make(map[string]workspace, len(workspaces))
	for _, item := range workspaces {
		// An entry keyed by the empty id would make the bare node form look like
		// an enumerated workspace, which it must never be.
		if strings.TrimSpace(item.ID) == "" {
			continue
		}
		byID[item.ID] = item
	}
	childrenCache := make(map[string][]node)
	listChildren := func(parentNodeID string) ([]node, error) {
		if cached, exists := childrenCache[parentNodeID]; exists {
			return cached, nil
		}
		children, err := api.listNodes(ctx, parentNodeID)
		if err != nil {
			return nil, err
		}
		childrenCache[parentNodeID] = children
		return children, nil
	}

	resolve := func(resourceID string) (syncScope, error) {
		ref, err := decodeResourceReference(resourceID)
		if err != nil {
			return syncScope{}, err
		}
		canonicalID, err := encodeResourceReference(ref)
		if err != nil {
			return syncScope{}, err
		}
		if ref.BaseID != "" {
			// A Base is addressed by its own id and has no workspace to look
			// up, so it resolves without the workspace listing.
			return syncScope{ResourceID: canonicalID, Reference: ref}, nil
		}

		item, enumerated := byID[ref.WorkspaceID]
		rootNodeID := strings.TrimSpace(item.RootNodeID)
		if ref.NodeID == "" {
			// The whole-workspace form has no other way to learn the workspace
			// root, so this is the one form that requires the workspace to be
			// enumerated.
			if !enumerated {
				return syncScope{}, fmt.Errorf("%w: DingTalk workspace %q is unavailable",
					datasource.ErrResourceNotFound, ref.WorkspaceID)
			}
			if rootNodeID == "" {
				return syncScope{}, fmt.Errorf("DingTalk workspace %q has no root node", ref.WorkspaceID)
			}
			return syncScope{
				ResourceID: canonicalID, Reference: ref, StartNodeID: rootNodeID,
			}, nil
		}

		// An explicitly referenced node must resolve even when its workspace is
		// never enumerated: GET /v2.0/wiki/workspaces returns team workspaces
		// only, so a node in the operator's personal space is reachable by id
		// but absent from that list. When the workspace is enumerated its tree
		// is walked as before; otherwise — the bare node form included, which
		// names no workspace at all — the node is read directly and the wiki API
		// decides whether it is readable.
		if enumerated && rootNodeID != "" {
			selectedNode, ancestorFolders, err := walkToSelectedNode(ref, rootNodeID, listChildren)
			if err != nil {
				return syncScope{}, err
			}
			return scopeForNode(ref, canonicalID, selectedNode, ancestorFolders, settings)
		}

		selectedNode, err := api.getNode(ctx, ref.NodeID)
		if err != nil {
			return syncScope{}, fmt.Errorf("resolve DingTalk node %q: %w", ref.NodeID, err)
		}
		if ref.WorkspaceID == "" {
			// The bare node form names no workspace: the user cannot know one,
			// and a personal-space node is in no listed workspace anyway. The
			// node reports the workspace it lives in, so the scope adopts it —
			// the scope label, the cursor key and the metadata of every document
			// below then carry the workspace the reference omitted. Re-encoding
			// the canonical id makes the cursor key identical whether the same
			// node was picked from the tree or pasted.
			ref.WorkspaceID = strings.TrimSpace(selectedNode.WorkspaceID)
			canonicalID, err = encodeResourceReference(ref)
			if err != nil {
				return syncScope{}, err
			}
		}
		// A node read directly by id carries no folder path: the tree it lives
		// in was never listed, so there is no ancestor name to anchor on.
		return scopeForNode(ref, canonicalID, selectedNode, nil, settings)
	}
	var scopes []syncScope
	failures := make(map[string]error)
	for _, resourceID := range resourceIDs {
		scope, err := resolve(resourceID)
		if err != nil {
			if isContextError(err) {
				return nil, nil, err
			}
			failures[resourceID] = err
			continue
		}
		scopes = append(scopes, scope)
	}

	sort.SliceStable(scopes, func(i, j int) bool {
		leftDepth := len(scopes[i].Reference.Ancestors)
		rightDepth := len(scopes[j].Reference.Ancestors)
		if scopes[i].Reference.NodeID != "" {
			leftDepth++
		}
		if scopes[j].Reference.NodeID != "" {
			rightDepth++
		}
		if leftDepth == rightDepth {
			return scopes[i].ResourceID < scopes[j].ResourceID
		}
		return leftDepth < rightDepth
	})
	compacted := make([]syncScope, 0, len(scopes))
	for _, scope := range scopes {
		covered := false
		for _, parent := range compacted {
			if parent.contains(scope) {
				covered = true
				break
			}
		}
		if !covered {
			compacted = append(compacted, scope)
		}
	}
	return compacted, failures, nil
}

// walkToSelectedNode follows a saved reference's ancestor path from the
// workspace root and returns the selected node together with the folder titles
// that path names, root-first. This is the strict resolution: every ancestor
// must exist, be a folder and belong to the same workspace, so a stale saved
// path is reported instead of fetching something else. The names come off
// listings this walk has to make anyway, so anchoring the document path at the
// workspace root costs no extra request; a reference saved without ancestors
// yields a shallower path rather than an error.
func walkToSelectedNode(
	ref resourceReference,
	rootNodeID string,
	listChildren func(string) ([]node, error),
) (node, []string, error) {
	var ancestorFolders []string
	parentNodeID := rootNodeID
	for _, ancestorID := range ref.Ancestors {
		children, err := listChildren(parentNodeID)
		if err != nil {
			return node{}, nil, fmt.Errorf("resolve DingTalk resource path: %w", err)
		}
		ancestor, exists := childByID(children, ancestorID)
		if !exists || !ancestor.isFolder() {
			return node{}, nil, fmt.Errorf("%w: DingTalk ancestor %q is unavailable",
				datasource.ErrResourceNotFound, ancestorID)
		}
		if ancestor.WorkspaceID != "" && ancestor.WorkspaceID != ref.WorkspaceID {
			return node{}, nil, fmt.Errorf("DingTalk ancestor %q belongs to a different workspace", ancestorID)
		}
		ancestorFolders = append(ancestorFolders, ancestor.title())
		parentNodeID = ancestor.ID
	}
	children, err := listChildren(parentNodeID)
	if err != nil {
		return node{}, nil, fmt.Errorf("resolve DingTalk resource: %w", err)
	}
	selectedNode, exists := childByID(children, ref.NodeID)
	if !exists {
		return node{}, nil, fmt.Errorf("%w: DingTalk node %q is unavailable",
			datasource.ErrResourceNotFound, ref.NodeID)
	}
	return selectedNode, ancestorFolders, nil
}

// scopeForNode turns a resolved node into a sync scope, refusing a node that
// belongs to a different workspace than the reference names. Both resolution
// paths share it so a directly read node is checked exactly like a listed one.
// ancestorFolders is the folder path the reference itself names, root-first; a
// node read directly by id has none.
func scopeForNode(
	ref resourceReference,
	canonicalID string,
	selectedNode node,
	ancestorFolders []string,
	settings documentSettings,
) (syncScope, error) {
	if strings.TrimSpace(selectedNode.ID) == "" {
		return syncScope{}, fmt.Errorf("%w: DingTalk node %q is unavailable",
			datasource.ErrResourceNotFound, ref.NodeID)
	}
	if selectedNode.WorkspaceID != "" && ref.WorkspaceID != "" &&
		selectedNode.WorkspaceID != ref.WorkspaceID {
		return syncScope{}, fmt.Errorf("DingTalk node %q belongs to a different workspace", ref.NodeID)
	}
	switch {
	case selectedNode.isFolder():
		return syncScope{
			ResourceID: canonicalID, Reference: ref, StartNodeID: selectedNode.ID,
			FolderPath: appendFolder(ancestorFolders, selectedNode.title()),
		}, nil
	case selectedNode.isIngestible(settings):
		document := selectedNode
		return syncScope{
			ResourceID: canonicalID, Reference: ref, Document: &document,
			FolderPath: ancestorFolders,
		}, nil
	default:
		return syncScope{}, fmt.Errorf("DingTalk node %q is not a supported online document or folder",
			ref.NodeID)
	}
}

// workspaceListingRequired reports whether any selection has to consult the
// workspace tree. A base reference has no workspace at all, and a bare node
// reference names none: both are resolved by id and must keep working when the
// listing does not. A node reference that does name a workspace still uses the
// listing when it is available, so a saved ancestor path is validated against
// the real tree; the listing is a prerequisite only for the whole-workspace
// form, which has no other way to learn the root.
func workspaceListingRequired(resourceIDs []string) bool {
	for _, resourceID := range resourceIDs {
		// Anything that is not provably self-addressing — a Base, or a node
		// named without a workspace — keeps the previous conservative answer.
		if ref, err := decodeResourceReference(resourceID); err == nil &&
			(ref.BaseID != "" || (ref.NodeID != "" && ref.WorkspaceID == "")) {
			continue
		}
		return true
	}
	return false
}

func childByID(children []node, nodeID string) (node, bool) {
	for _, child := range children {
		if child.ID == nodeID {
			return child, true
		}
	}
	return node{}, false
}

// scannedDocument pairs an ingestible node with the folder hierarchy the walk
// found it under, relative to the scan's root node. The hierarchy is carried
// alongside the node rather than recomputed later: the breadth-first walk is
// the only place that knows which parent listed the node.
type scannedDocument struct {
	node
	// folders holds the folder titles between the scan root and the document,
	// root-first. A document sitting directly in the scan root has none.
	folders []string
}

// appendFolder returns parent plus one folder title. The result is always a
// fresh slice: appending in place would let one sibling's name overwrite
// another's inside a shared backing array.
func appendFolder(parent []string, name string) []string {
	folders := make([]string, 0, len(parent)+1)
	folders = append(folders, parent...)
	return append(folders, name)
}

// scanScope lists every ingestible document in one scope, together with the
// nodes it saw but cannot ingest. The skipped nodes are returned rather than
// discarded so the caller can report them: a full sync must never look clean
// while silently dropping part of the tree.
func scanScope(
	ctx context.Context,
	api dingTalkAPI,
	scope syncScope,
	settings documentSettings,
) ([]scannedDocument, []node, error) {
	if scope.Document != nil {
		// A single-document scope has no tree to walk; the scope's own
		// FolderPath already carries the folders above it.
		return []scannedDocument{{node: *scope.Document}}, nil, nil
	}
	return scanWorkspace(ctx, api, scope.Reference.WorkspaceID, scope.StartNodeID, settings)
}

// scanWorkspace walks a workspace subtree breadth-first. Folders are traversal
// only; every file is either an ingestible document or a skip. Each document is
// reported with the folder titles the walk descended through to reach it, so
// the caller can mirror the source hierarchy in the knowledge base.
func scanWorkspace(
	ctx context.Context,
	api dingTalkAPI,
	workspaceID string,
	rootNodeID string,
	settings documentSettings,
) ([]scannedDocument, []node, error) {
	queue := []string{rootNodeID}
	visitedParents := make(map[string]struct{})
	seenNodes := make(map[string]struct{})
	// foldersByParent maps a node ID to the folder titles between the scan root
	// and that node, root-first. Only nodes the walk descends through get an
	// entry; the scan root itself has none.
	foldersByParent := map[string][]string{rootNodeID: nil}
	var documents []scannedDocument
	var skipped []node

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		parentID := queue[0]
		queue = queue[1:]
		if _, visited := visitedParents[parentID]; visited {
			continue
		}
		visitedParents[parentID] = struct{}{}

		children, err := api.listNodes(ctx, parentID)
		if err != nil {
			return nil, nil, err
		}
		for _, child := range children {
			if child.ID == "" {
				continue
			}
			// An unknown workspace contradicts nothing: a bare node reference
			// whose provider reported no workspace must still scan.
			if workspaceID != "" && child.WorkspaceID != "" && child.WorkspaceID != workspaceID {
				return nil, nil, fmt.Errorf("DingTalk node %q belongs to a different workspace", child.ID)
			}
			if _, seen := seenNodes[child.ID]; seen {
				continue
			}
			seenNodes[child.ID] = struct{}{}
			if len(seenNodes) > maxTraversalNodes {
				return nil, nil, fmt.Errorf("DingTalk workspace exceeds %d nodes", maxTraversalNodes)
			}
			switch {
			case child.isIngestible(settings):
				documents = append(documents, scannedDocument{
					node:    child,
					folders: foldersByParent[parentID],
				})
			case child.isFolder():
				// Containers hold no content of their own, so they are never
				// reported as skipped.
			default:
				skipped = append(skipped, child)
			}
			if child.isFolder() || child.HasChildren {
				foldersByParent[child.ID] = appendFolder(foldersByParent[parentID], child.title())
				queue = append(queue, child.ID)
			}
		}
	}
	sort.SliceStable(documents, func(i, j int) bool {
		return documents[i].ID < documents[j].ID
	})
	sort.SliceStable(skipped, func(i, j int) bool {
		return skipped[i].ID < skipped[j].ID
	})
	return documents, skipped, nil
}

func cloneRevisions(revisions map[string]string) map[string]string {
	cloned := make(map[string]string, len(revisions))
	for documentID, revision := range revisions {
		cloned[documentID] = revision
	}
	return cloned
}

type renderResult struct {
	Markdown     string
	UnknownTypes []string
}

// unknownBlockTypes identifies a document whose Blocks payload contains types
// the renderer does not model. The log line and the pipeline event are both
// built from this value, so the collection logic is testable on its own
// instead of through log text.
type unknownBlockTypes struct {
	NodeID     string
	Title      string
	URL        string
	BlockTypes []string
}

// collectUnknownBlockTypes reports the unknown block types of a rendered
// document, or false when the document rendered without loss.
func collectUnknownBlockTypes(document node, rendered renderResult) (unknownBlockTypes, bool) {
	if len(rendered.UnknownTypes) == 0 {
		return unknownBlockTypes{}, false
	}
	types := make([]string, len(rendered.UnknownTypes))
	copy(types, rendered.UnknownTypes)
	return unknownBlockTypes{
		NodeID:     document.ID,
		Title:      document.title(),
		URL:        strings.TrimSpace(document.URL),
		BlockTypes: types,
	}, true
}

func (u unknownBlockTypes) fields() map[string]interface{} {
	return map[string]interface{}{
		"node_id":     u.NodeID,
		"title":       u.Title,
		"url":         u.URL,
		"block_types": strings.Join(u.BlockTypes, ","),
		"count":       len(u.BlockTypes),
	}
}

// warnUnknownBlockTypes surfaces blocks the renderer could not model. The type
// names also land in document metadata, but metadata is invisible to operators
// watching sync logs, so the loss is reported as a warning and as a structured
// pipeline event as well. Content of those blocks is still missing from the
// rendered Markdown until their payloads are modelled.
func warnUnknownBlockTypes(ctx context.Context, document node, rendered renderResult) {
	unknown, ok := collectUnknownBlockTypes(document, rendered)
	if !ok {
		return
	}
	logger.Warnf(ctx,
		"[DingTalk] document %s (%s) contains unmodelled block types %s; their text is not rendered",
		unknown.NodeID, unknown.Title, strings.Join(unknown.BlockTypes, ", "))
	common.PipelineWarn(ctx, "DingTalkConnector", "unknown_block_types", unknown.fields())
}

// readDocument turns one supported wiki node into a FetchedItem. Native adoc
// documents are rendered from their blocks, and uploaded files are transferred
// byte-for-byte so WeKnora's own parsers can read them. folders is the source
// folder hierarchy to encode in the item's FileName, or nil to keep the
// historical flat name.
func readDocument(
	ctx context.Context,
	api dingTalkAPI,
	sourceResourceID string,
	workspaceID string,
	document node,
	folders []string,
) (types.FetchedItem, error) {
	switch {
	case document.isOnlineDocument():
		blocks, err := api.documentBlocks(ctx, document.ID)
		if err != nil {
			return types.FetchedItem{}, err
		}
		rendered := renderDocument(document.title(), blocks)
		// The renderer stays context-free; the warning is emitted here, where
		// both the request context and the node identity are known. Uploaded
		// files take the default branch and have no rendering step to lose.
		warnUnknownBlockTypes(ctx, document, rendered)
		return fetchedDocument(sourceResourceID, workspaceID, document, rendered, folders), nil
	default:
		data, err := api.downloadDocument(ctx, document.ID)
		if err != nil {
			return types.FetchedItem{}, err
		}
		return fetchedBinaryDocument(sourceResourceID, workspaceID, document, data, folders), nil
	}
}

// documentFolders assembles the folder segments a document's FileName encodes:
// the workspace, the folders between the workspace root and the scope's own
// node, then the folders the scan descended through.
//
// It returns nil when the switch is off, which is what keeps the emitted
// FileName byte-for-byte identical to previous releases for every data source
// that never turned it on.
func documentFolders(
	settings documentSettings,
	workspaceName string,
	scopeFolders []string,
	scanFolders []string,
) []string {
	if !settings.PreserveFolderStructure {
		return nil
	}
	folders := make([]string, 0, len(scopeFolders)+len(scanFolders)+1)
	if workspaceName != "" {
		folders = append(folders, workspaceName)
	}
	folders = append(folders, scopeFolders...)
	return append(folders, scanFolders...)
}

// workspaceFolderName names a workspace the way the resource picker does: the
// workspace name, falling back to its ID, which is what an operator sees when a
// tenant exposes no name.
func workspaceFolderName(item workspace) string {
	if name := strings.TrimSpace(item.Name); name != "" {
		return name
	}
	return item.ID
}

// buildFolderFileName prepends the folder hierarchy to a document's file name.
//
// folder_path downstream is derived from FileName alone
// (SplitKnowledgeRelativePath → NormalizeKnowledgeFolderPath), so the hierarchy
// has to be encoded here as a relative path.
//
// Every level is sanitised on its own, as the Yuque connector's own folder
// encoding does, so a "/" inside a folder name cannot silently create an extra
// nesting level. Folder names the downstream normaliser rejects outright — ".",
// "..", an empty name — drop their level instead of failing the sync. An empty
// folder list, which is what the default settings produce, returns the file
// name unchanged.
func buildFolderFileName(folders []string, fileName string) string {
	if len(folders) == 0 {
		return fileName
	}
	segments := make([]string, 0, len(folders))
	for _, folder := range folders {
		segments = append(segments, datasource.SanitizeFileName(folder))
	}
	return strings.Join(segments, "/") + "/" + fileName
}

// documentMetadata describes a wiki node the same way for rendered and
// downloaded documents, so both stay searchable by their DingTalk identity.
func documentMetadata(workspaceID string, document node) map[string]string {
	return map[string]string{
		"channel":      types.ChannelDingtalk,
		"workspace_id": workspaceID,
		"node_id":      document.ID,
		"category":     document.Category,
		"extension":    document.Extension,
	}
}

// documentURL is the address a reader can open the node at in DingTalk.
func documentURL(document node) string {
	if url := strings.TrimSpace(document.URL); url != "" {
		return url
	}
	return "https://alidocs.dingtalk.com/i/nodes/" + url.PathEscape(document.ID)
}

func fetchedDocument(
	sourceResourceID string,
	workspaceID string,
	document node,
	rendered renderResult,
	folders []string,
) types.FetchedItem {
	metadata := documentMetadata(workspaceID, document)
	if len(rendered.UnknownTypes) > 0 {
		metadata["unknown_block_types"] = strings.Join(rendered.UnknownTypes, ",")
	}
	return types.FetchedItem{
		ExternalID:       document.ID,
		Title:            document.title(),
		Content:          []byte(rendered.Markdown),
		ContentType:      "text/markdown",
		FileName:         buildFolderFileName(folders, renderedDocumentFileName(document.title())),
		URL:              documentURL(document),
		UpdatedAt:        document.modifiedAt(),
		Metadata:         metadata,
		SourceResourceID: sourceResourceID,
	}
}

// renderedDocumentFileName names a document this connector renders as markdown.
// The node's name is used as reported — a DingTalk name normally carries its
// own extension — but ".md" is appended exactly once, so a name that already
// ends in .md does not grow a second extension.
func renderedDocumentFileName(title string) string {
	name := sanitizeFilename(title)
	if stem, trimmed := trimSuffixFold(name, ".md"); trimmed {
		name = stem
	}
	return name + ".md"
}

// fetchedBinaryDocument wraps an uploaded file's raw bytes. The file name keeps
// the original extension because that is what selects the parser during
// ingestion; the MIME type records the same fact and is set to a concrete Office
// type rather than the generic octet-stream the object store reports.
func fetchedBinaryDocument(
	sourceResourceID string,
	workspaceID string,
	document node,
	data []byte,
	folders []string,
) types.FetchedItem {
	contentType, ok := document.binaryContentType()
	if !ok {
		contentType = "application/octet-stream"
	}
	return types.FetchedItem{
		ExternalID:       document.ID,
		Title:            document.title(),
		Content:          data,
		ContentType:      contentType,
		FileName:         buildFolderFileName(folders, binaryDocumentFileName(document)),
		URL:              documentURL(document),
		UpdatedAt:        document.modifiedAt(),
		Metadata:         documentMetadata(workspaceID, document),
		SourceResourceID: sourceResourceID,
	}
}

// binaryDocumentFileName derives the stored file name. DingTalk node names
// normally already end in the extension, so it is replaced rather than
// appended: "Employee-Handbook.docx" must not become
// "Employee-Handbook.docx.docx".
func binaryDocumentFileName(document node) string {
	extension := strings.ToLower(strings.TrimSpace(document.Extension))
	name := strings.TrimSpace(document.title())
	if extension == "" {
		return sanitizeFilename(name)
	}
	if stem, ok := trimSuffixFold(name, "."+extension); ok {
		name = stem
	}
	return sanitizeFilename(name) + "." + extension
}

// trimSuffixFold removes suffix from value, comparing case-insensitively.
func trimSuffixFold(value, suffix string) (string, bool) {
	if !strings.HasSuffix(strings.ToLower(value), strings.ToLower(suffix)) {
		return value, false
	}
	return value[:len(value)-len(suffix)], true
}

func failedDocument(
	sourceResourceID string,
	workspaceID string,
	document node,
	err error,
) types.FetchedItem {
	reasonCode := "dingtalk_document_failed"
	reason := "DingTalk document could not be read; retry on the next sync"
	if errors.Is(err, errDocumentTooLarge) {
		reasonCode = "dingtalk_document_too_large"
		reason = "DingTalk file exceeds the 64 MiB download limit; skipped for this sync. Compress or split the file."
	}
	return types.FetchedItem{
		ExternalID:       document.ID,
		Title:            document.title(),
		SourceResourceID: sourceResourceID,
		Metadata: map[string]string{
			"channel":           types.ChannelDingtalk,
			"workspace_id":      workspaceID,
			"node_id":           document.ID,
			"error":             err.Error(),
			"error_reason_code": reasonCode,
			"error_reason":      reason,
		},
	}
}

// failedBase reports an unreadable Base selection the way a failed document is
// reported: retryable, with no content, so a sync never looks clean while an
// explicitly selected resource produced nothing.
func failedBase(sourceResourceID, baseID string, err error) types.FetchedItem {
	return types.FetchedItem{
		ExternalID:       baseID,
		Title:            baseID,
		SourceResourceID: sourceResourceID,
		Metadata: map[string]string{
			"channel":           types.ChannelDingtalk,
			"base_id":           baseID,
			"error":             err.Error(),
			"error_reason_code": "dingtalk_document_failed",
			"error_reason":      "DingTalk multi-dimensional table could not be read; retry on the next sync",
		},
	}
}

func failedResource(resourceID string, err error) types.FetchedItem {
	return types.FetchedItem{
		ExternalID:       "dingtalk-resource:" + resourceID,
		SourceResourceID: resourceID,
		Metadata: map[string]string{
			"channel":           types.ChannelDingtalk,
			"error":             err.Error(),
			"error_reason_code": "dingtalk_resource_failed",
			"error_reason":      "DingTalk resource is unavailable; check access and the saved selection, then retry",
		},
	}
}

func decodeCursor(cursor *types.SyncCursor) (*cursorState, error) {
	empty := &cursorState{
		Version:   cursorVersion,
		Resources: make(map[string]map[string]string),
	}
	if cursor == nil || cursor.ConnectorCursor == nil {
		return empty, nil
	}
	raw, err := json.Marshal(cursor.ConnectorCursor)
	if err != nil {
		return nil, fmt.Errorf("marshal DingTalk cursor: %w", err)
	}
	var decoded cursorState
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("decode DingTalk cursor: %w", err)
	}
	switch decoded.Version {
	case 1:
		decoded.Resources = make(map[string]map[string]string, len(decoded.Workspaces))
		for workspaceID, revisions := range decoded.Workspaces {
			decoded.Resources[workspaceID] = cloneRevisions(revisions)
		}
		decoded.Workspaces = nil
		decoded.Version = cursorVersion
	case cursorVersion:
	default:
		return nil, fmt.Errorf("unsupported DingTalk cursor version %d", decoded.Version)
	}
	if decoded.Resources == nil {
		decoded.Resources = make(map[string]map[string]string)
	}
	return &decoded, nil
}

func encodeCursor(cursor *cursorState) (map[string]interface{}, error) {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return nil, fmt.Errorf("marshal DingTalk cursor: %w", err)
	}
	var encoded map[string]interface{}
	if err := json.Unmarshal(raw, &encoded); err != nil {
		return nil, fmt.Errorf("encode DingTalk cursor: %w", err)
	}
	return encoded, nil
}

func uniqueIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func parseDingTalkTime(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04Z07:00",
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04Z",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Map(func(value rune) rune {
		if unicode.IsControl(value) {
			return '_'
		}
		return value
	}, name)
	name = strings.NewReplacer(
		"/", "_", "\\", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_",
	).Replace(name)
	name = strings.Trim(name, " ._")
	if name == "" {
		return "untitled"
	}

	const maxBytes = 200
	if len(name) > maxBytes {
		name = name[:maxBytes]
		for len(name) > 0 {
			r, size := utf8.DecodeLastRuneInString(name)
			if r != utf8.RuneError || size != 1 {
				break
			}
			name = name[:len(name)-1]
		}
		name = strings.Trim(name, " ._")
	}
	if name == "" {
		return "untitled"
	}
	return name
}
