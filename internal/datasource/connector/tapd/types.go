// Package tapd synchronizes TAPD wiki pages, work items (stories, bugs,
// tasks) and project documents into WeKnora knowledge bases.
//
// TAPD's public API is read with either basic auth (enterprise API account) or
// a Bearer OAuth access token. Resource IDs encode the TAPD project and the
// module being browsed, e.g. "ws:47500486:wiki:1147500486001014640".
package tapd

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	htmltomd "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	defaultBaseURL = "https://api.tapd.cn"

	// Resource kinds. The first four are modules under a TAPD project; "wiki"
	// also covers individual wiki nodes.
	kindProject   = "project"
	kindWiki      = "wiki"
	kindStories   = "stories"
	kindBugs      = "bugs"
	kindTasks     = "tasks"
	kindDocuments = "documents"

	// External ID kinds, used in tapd:<workspace>:<kind>:<id>.
	extKindWiki  = "wiki"
	extKindStory = "story"
	extKindBug   = "bug"
	extKindTask  = "task"
	extKindDoc   = "doc"

	// wikiMaxAncestors keeps the derived folder path within WeKnora's
	// MaxKnowledgeFolderDepth (16) after adding the workspace and module names.
	wikiMaxAncestors = 10

	// maxDownloadBytes bounds a single project-document download.
	maxDownloadBytes = 200 << 20
)

// TAPD field selections. Asking for only the fields we use keeps responses
// small and avoids pulling multi-megabyte HTML bodies during a tree scan.
const (
	wikiMetaFields    = "id,name,parent_wiki_id,modified"
	wikiContentFields = "id,name,workspace_id,parent_wiki_id,modified,created,creator,markdown_description,description,is_rich"
	wikiNameFields    = "id,name,parent_wiki_id"
)

// reason codes surfaced in SyncItemError.Code.
const (
	reasonAuth          = "tapd_auth_or_permission"
	reasonRateLimited   = "tapd_rate_limited"
	reasonNotFound      = "tapd_not_found"
	reasonAPI           = "tapd_api_error"
	reasonSyncFailed    = "tapd_sync_failed"
	reasonDownload      = "tapd_document_download_failed"
	reasonUnsupported   = "tapd_unsupported_file"
	reasonTooLarge      = "tapd_document_too_large"
	reasonLoginRequired = "tapd_document_login_required"
)

var reasonText = map[string]string{
	reasonAuth:          "TAPD rejected the credentials or the account cannot access this project",
	reasonRateLimited:   "TAPD rate limit was exceeded",
	reasonNotFound:      "The TAPD resource was not found",
	reasonAPI:           "TAPD returned an error",
	reasonSyncFailed:    "Failed to fetch the TAPD resource",
	reasonDownload:      "Failed to download the TAPD project document",
	reasonUnsupported:   "The file type is not supported by WeKnora",
	reasonTooLarge:      "The TAPD file exceeds the configured size limit",
	reasonLoginRequired: "TAPD redirected the download to its login page; an enterprise API account is required",
}

// ---------------------------------------------------------------------------
// Configuration
// ---------------------------------------------------------------------------

type config struct {
	baseURL     string
	apiUser     string
	apiPassword string
	accessToken string
	nick        string
	companyID   string
}

func (c config) usesBasicAuth() bool { return c.apiUser != "" && c.apiPassword != "" }

// scope binds a cursor to the deployment and account. Rotating a password or
// access token keeps the same scope so an existing data source can resume.
func (c config) scope() string {
	identity := c.apiUser
	if identity == "" {
		// Bearer tokens rotate; bind the cursor to the deployment and the
		// optional company/nick rather than to the secret itself.
		identity = "bearer"
		if c.companyID != "" {
			identity += ":company:" + c.companyID
		}
		if c.nick != "" {
			identity += ":nick:" + c.nick
		}
	}
	sum := sha256.Sum256([]byte(c.baseURL + "\x00" + identity))
	return hex.EncodeToString(sum[:])
}

// configValue prefers (trimmed) credentials and falls back to settings, matching
// Confluence: non-secret fields are mirrored into settings so the edit dialog
// can display them, while the authoritative value may still arrive as a
// credential on the first create request.
func configValue(ds *types.DataSourceConfig, name string) string {
	if ds == nil {
		return ""
	}
	if v, ok := ds.Credentials[name].(string); ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	if v, ok := ds.Settings[name].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func parseConfig(ds *types.DataSourceConfig) (config, error) {
	if ds == nil {
		return config{}, fmt.Errorf("%w: TAPD configuration is required", datasource.ErrInvalidConfig)
	}
	cfg := config{
		baseURL:     configValue(ds, "base_url"),
		apiUser:     configValue(ds, "api_user"),
		apiPassword: configValue(ds, "api_password"),
		accessToken: configValue(ds, "access_token"),
		nick:        configValue(ds, "nick"),
		companyID:   configValue(ds, "company_id"),
	}
	normalized, err := normalizeBaseURL(cfg.baseURL)
	if err != nil {
		return config{}, err
	}
	cfg.baseURL = normalized
	if !cfg.usesBasicAuth() && cfg.accessToken == "" {
		return config{}, fmt.Errorf(
			"%w: TAPD api_user/api_password or access_token is required",
			datasource.ErrInvalidCredentials,
		)
	}
	return cfg, nil
}

func normalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(strings.TrimRight(raw, "/"))
	if raw == "" {
		raw = defaultBaseURL
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%w: base_url must be an HTTP(S) TAPD API address", datasource.ErrInvalidConfig)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	normalized := strings.TrimRight(parsed.String(), "/")
	if err := datasource.ValidateConnectorBaseURL(normalized); err != nil {
		return "", fmt.Errorf("%w: %v", datasource.ErrInvalidConfig, err)
	}
	return normalized, nil
}

// ---------------------------------------------------------------------------
// Resource identifiers
// ---------------------------------------------------------------------------

type resourceRef struct {
	WorkspaceID string
	Kind        string
	WikiID      string
}

func projectResourceID(workspaceID string) string { return "ws:" + workspaceID }

func moduleResourceID(workspaceID, kind string) string {
	return "ws:" + workspaceID + ":" + kind
}

func wikiNodeResourceID(workspaceID, wikiID string) string {
	return "ws:" + workspaceID + ":" + kindWiki + ":" + wikiID
}

func parseResourceRef(raw string) (resourceRef, error) {
	invalid := func(reason string) (resourceRef, error) {
		return resourceRef{}, fmt.Errorf("%w: invalid TAPD resource ID %q (%s)", datasource.ErrInvalidConfig, raw, reason)
	}
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 4 || parts[0] != "ws" {
		return invalid("expected ws:<workspace>[:<module>[:<wiki_id>]]")
	}
	if !isDigits(parts[1]) {
		return invalid("workspace ID must be numeric")
	}
	ref := resourceRef{WorkspaceID: parts[1]}
	switch len(parts) {
	case 2:
		ref.Kind = kindProject
	case 3:
		switch parts[2] {
		case kindWiki, kindStories, kindBugs, kindTasks, kindDocuments:
			ref.Kind = parts[2]
		default:
			return invalid("unknown module")
		}
	case 4:
		if parts[2] != kindWiki {
			return invalid("only wiki nodes can be nested")
		}
		if !isDigits(parts[3]) {
			return invalid("wiki ID must be numeric")
		}
		ref.Kind = kindWiki
		ref.WikiID = parts[3]
	}
	return ref, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func wikiExternalID(workspaceID, wikiID string) string {
	return "tapd:" + workspaceID + ":" + extKindWiki + ":" + wikiID
}

func workItemExternalID(workspaceID, extKind, itemID string) string {
	return "tapd:" + workspaceID + ":" + extKind + ":" + itemID
}

func documentExternalID(workspaceID, docID string) string {
	return "tapd:" + workspaceID + ":" + extKindDoc + ":" + docID
}

// parseExternalID splits tapd:<workspace>:<kind>:<id>. The id may itself
// contain no colons, which is true for every TAPD identifier.
func parseExternalID(raw string) (workspaceID, kind, id string, ok bool) {
	parts := strings.SplitN(raw, ":", 4)
	if len(parts) != 4 || parts[0] != "tapd" || !isDigits(parts[1]) || parts[3] == "" {
		return "", "", "", false
	}
	return parts[1], parts[2], parts[3], true
}

// ---------------------------------------------------------------------------
// Names and paths
// ---------------------------------------------------------------------------

// safeSegment sanitizes one path segment and keeps it within the per-folder
// budget enforced by types.NormalizeKnowledgeFolderPath.
func safeSegment(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "untitled"
	}
	cleaned := datasource.SanitizeFileName(trimmed)
	cleaned = truncateUTF8(cleaned, types.MaxKnowledgeFolderSegmentLength)
	cleaned = strings.TrimRight(strings.TrimSpace(cleaned), ". ")
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return "untitled"
	}
	return cleaned
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// wikiFolderPath returns the workspace-relative folder that CONTAINS the file
// for the given wiki node: "Wiki" for a root node, "Wiki/parent/child" for a
// nested one. The node's own title is the file name, not a folder.
func wikiFolderPath(tree map[string]wiki, wikiID string) string {
	segments := []string{}
	node, ok := tree[wikiID]
	if !ok {
		return "Wiki"
	}
	parent := node.ParentWikiID
	for depth := 0; parent != "" && parent != "0" && depth < wikiMaxAncestors; depth++ {
		parentNode, exists := tree[parent]
		if !exists {
			break
		}
		segments = append(segments, safeSegment(parentNode.Name))
		parent = parentNode.ParentWikiID
	}
	// segments were collected leaf-ward-first; reverse into root-first order.
	for i, j := 0, len(segments)-1; i < j; i, j = i+1, j-1 {
		segments[i], segments[j] = segments[j], segments[i]
	}
	return path.Join(append([]string{"Wiki"}, segments...)...)
}

// wikiNodePath is the full logical path of a wiki node (folder + own title).
func wikiNodePath(tree map[string]wiki, wikiID string) string {
	node, ok := tree[wikiID]
	if !ok {
		return ""
	}
	return path.Join(wikiFolderPath(tree, wikiID), safeSegment(node.Name))
}

func joinKnowledgePath(workspaceName, folder, fileName string) string {
	parts := []string{safeSegment(workspaceName)}
	for _, segment := range strings.Split(folder, "/") {
		if segment != "" {
			parts = append(parts, segment)
		}
	}
	parts = append(parts, fileName)
	return path.Join(parts...)
}

func markdownFileName(title string) string {
	base := safeSegment(title)
	// SanitizeFileName caps at 200 bytes; reserve room for the extension.
	const maxBase = 190
	base = truncateUTF8(base, maxBase)
	return base + ".md"
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---------------------------------------------------------------------------
// Time helpers
// ---------------------------------------------------------------------------

var tapdLocation = time.FixedZone("CST", 8*3600)

func parseTAPDTime(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, value, tapdLocation); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func formatTAPDTime(t time.Time) string {
	return t.In(tapdLocation).Format("2006-01-02 15:04:05")
}

// ---------------------------------------------------------------------------
// Content rendering
// ---------------------------------------------------------------------------

func htmlToMarkdown(html string) string {
	if strings.TrimSpace(html) == "" {
		return ""
	}
	md, err := htmltomd.ConvertString(html)
	if err != nil || strings.TrimSpace(md) == "" {
		return strings.TrimSpace(html)
	}
	return strings.TrimSpace(md)
}

func wikiMarkdown(w wiki) []byte {
	body := strings.TrimSpace(w.MarkdownDescription)
	if body == "" {
		body = htmlToMarkdown(w.Description)
	}
	if body == "" {
		body = "（TAPD 文档正文为空）"
	}
	return []byte(body + "\n")
}

func webURL(baseURL, workspaceID, pathSuffix string) string {
	// API and UI live on different hosts in TAPD cloud; the canonical web host
	// is derived from the base URL only for on-prem deployments.
	host := "https://www.tapd.cn"
	if !strings.Contains(baseURL, "api.tapd.cn") {
		host = strings.TrimSuffix(baseURL, "/api")
	}
	return host + "/" + workspaceID + pathSuffix
}

func wikiWebURL(baseURL, workspaceID, wikiID string) string {
	return webURL(baseURL, workspaceID, "/markdown_wikis/show/#"+wikiID)
}

func storyWebURL(baseURL, workspaceID, storyID string) string {
	return webURL(baseURL, workspaceID, "/prong/stories/view/"+storyID)
}

func bugWebURL(baseURL, workspaceID, bugID string) string {
	return webURL(baseURL, workspaceID, "/bugtrace/bugs/view/"+bugID)
}

func taskWebURL(baseURL, workspaceID, taskID string) string {
	return webURL(baseURL, workspaceID, "/prong/tasks/view/"+taskID)
}

// workItemMarkdown renders a compact, stable Markdown document: a metadata
// table followed by the HTML description converted to Markdown. Custom fields
// are intentionally omitted in v1.
func workItemMarkdown(kind, workspaceID, baseURL string, item workItem) []byte {
	title := strings.TrimSpace(item.Name)
	if title == "" {
		title = strings.TrimSpace(item.Title)
	}
	if title == "" {
		title = item.ID
	}
	rows := [][2]string{
		{"类型", workItemKindLabel(kind)},
		{"状态", item.Status},
		{"处理人", item.Owner},
		{"创建人", item.Creator},
		{"创建时间", item.Created},
		{"更新时间", item.Modified},
	}
	switch kind {
	case kindStories:
		rows = append(rows, [2]string{"迭代", item.IterationID}, [2]string{"优先级", item.Priority}, [2]string{"需求类别", item.WorkitemTypeID})
	case kindBugs:
		rows = append(rows, [2]string{"严重程度", item.Severity}, [2]string{"优先级", item.Priority}, [2]string{"报告人", item.Reporter}, [2]string{"修复人", item.Fixer}, [2]string{"解决方案", item.Resolution})
	case kindTasks:
		rows = append(rows, [2]string{"开始时间", item.Begin}, [2]string{"结束时间", item.Due})
	}
	var link string
	switch kind {
	case kindStories:
		link = storyWebURL(baseURL, workspaceID, item.ID)
	case kindBugs:
		link = bugWebURL(baseURL, workspaceID, item.ID)
	case kindTasks:
		link = taskWebURL(baseURL, workspaceID, item.ID)
	}
	rows = append(rows, [2]string{"TAPD 链接", link})
	rows = append(rows, [2]string{"TAPD ID", item.ID})

	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n| 字段 | 值 |\n| --- | --- |\n")
	for _, row := range rows {
		value := strings.ReplaceAll(strings.TrimSpace(row[1]), "|", "\\|")
		if value == "" {
			value = "-"
		}
		b.WriteString("| ")
		b.WriteString(row[0])
		b.WriteString(" | ")
		b.WriteString(value)
		b.WriteString(" |\n")
	}
	b.WriteString("\n## 描述\n\n")
	body := htmlToMarkdown(item.Description)
	if body == "" {
		body = "（无描述）"
	}
	b.WriteString(body)
	b.WriteString("\n")
	return []byte(b.String())
}

func workItemKindLabel(kind string) string {
	switch kind {
	case kindStories:
		return "需求"
	case kindBugs:
		return "缺陷"
	case kindTasks:
		return "任务"
	default:
		return kind
	}
}

// ---------------------------------------------------------------------------
// Work item endpoint table
// ---------------------------------------------------------------------------

type workItemKind struct {
	resourceKind string
	externalKind string
	path         string
	responseKey  string
	fields       string
}

func workItemKindFor(resourceKind string) (workItemKind, bool) {
	switch resourceKind {
	case kindStories:
		return workItemKind{
			resourceKind: kindStories,
			externalKind: extKindStory,
			path:         "/stories",
			responseKey:  "Story",
			fields:       "id,name,description,status,owner,creator,created,modified,iteration_id,workitem_type_id,priority",
		}, true
	case kindBugs:
		return workItemKind{
			resourceKind: kindBugs,
			externalKind: extKindBug,
			path:         "/bugs",
			responseKey:  "Bug",
			fields:       "id,title,description,status,owner,creator,created,modified,iteration_id,priority,severity,reporter,fixer,resolution",
		}, true
	case kindTasks:
		return workItemKind{
			resourceKind: kindTasks,
			externalKind: extKindTask,
			path:         "/tasks",
			responseKey:  "Task",
			fields:       "id,name,description,status,owner,creator,created,modified,begin,due",
		}, true
	default:
		return workItemKind{}, false
	}
}

func removedPathFor(kind string) (path string, responseKey string, ok bool) {
	switch kind {
	case kindStories:
		return "/stories/get_removed_stories", "RemovedStory", true
	case kindBugs:
		return "/bugs/get_removed_bugs", "RemovedBug", true
	case kindTasks:
		return "/tasks/get_removed_tasks", "RemovedTask", true
	default:
		return "", "", false
	}
}

// documentExtensions maps TAPD document types and MIME types to a supported
// file extension when the stored name has none (TAPD online "word" documents
// and mind maps are named without an extension).
var mimeExtension = map[string]string{
	"application/pdf":    ".pdf",
	"application/msword": ".doc",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
	"application/vnd.ms-excel": ".xls",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.ms-powerpoint":                                             ".ppt",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
	"text/markdown": ".md",
	"text/plain":    ".txt",
	"text/html":     ".html",
}

func normalizeExtension(name string) string {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	return ext
}

// resolveDocumentName returns a file name with a WeKnora-supported extension,
// or "" when the document format cannot be ingested.
func resolveDocumentName(docName, dispositionName, contentType, tapdType string) string {
	candidates := []string{dispositionName, docName}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		ext := normalizeExtension(candidate)
		if ext != "" && isSupportedExtension(ext) {
			base := strings.TrimSuffix(candidate, path.Ext(candidate))
			return truncateUTF8(safeSegment(base), 190) + ext
		}
	}
	contentType = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if ext, ok := mimeExtension[contentType]; ok && isSupportedExtension(ext) {
		return truncateUTF8(safeSegment(docName), 190) + ext
	}
	switch strings.ToLower(strings.TrimSpace(tapdType)) {
	case "word":
		return truncateUTF8(safeSegment(docName), 190) + ".docx"
	case "mindmap":
		return truncateUTF8(safeSegment(docName), 190) + ".xmind"
	}
	// A stored name without a usable extension cannot be parsed reliably.
	return ""
}

func isSupportedExtension(ext string) bool {
	return utils.IsSupportedImportExtension(ext)
}

// parseDocumentDisposition extracts a filename from Content-Disposition.
func parseDocumentDisposition(header string) string {
	if header == "" {
		return ""
	}
	parts := strings.Split(header, ";")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		lower := strings.ToLower(part)
		if strings.HasPrefix(lower, "filename*=") {
			value := strings.TrimSpace(part[len("filename*="):])
			// RFC 5987: UTF-8''percent-encoded
			if idx := strings.Index(value, "''"); idx >= 0 {
				value = value[idx+2:]
			}
			if decoded, err := url.QueryUnescape(value); err == nil {
				return strings.Trim(decoded, "\"")
			}
		}
		if strings.HasPrefix(lower, "filename=") {
			value := strings.TrimSpace(part[len("filename="):])
			return strings.Trim(strings.TrimSpace(value), "\"")
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Misc
// ---------------------------------------------------------------------------

func isControlFree(s string) bool {
	return !strings.ContainsFunc(s, unicode.IsControl)
}

func itoa(n int) string { return strconv.Itoa(n) }
