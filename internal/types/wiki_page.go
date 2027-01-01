package types

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
)

// WikiCategoryMaxDepth is the hard cap on how many folder levels a wiki page's
// category_path may keep. The ingest prompts intentionally ask the model for at
// most 2 levels to keep the directory tree shallow; this storage cap is one
// level deeper as a defensive bound so a slightly over-eager model (or a
// reconcile remap) cannot create an unbounded breadcrumb. It is the single
// source of truth shared by the service, repository, and taxonomy layers so
// stored paths and queried paths are always cleaned identically.
const WikiCategoryMaxDepth = 3

var wikiCategorySeparatorReplacer = strings.NewReplacer("／", "/", "｜", "/", "|", "/")

// CleanWikiCategoryPart normalizes a single raw category label that may itself
// carry embedded separators, wrapping quotes/brackets, or page-type noise, and
// returns the cleaned sub-labels (type labels such as "entity"/"实体" dropped).
func CleanWikiCategoryPart(part string) []string {
	part = strings.TrimSpace(part)
	if part == "" {
		return nil
	}
	part = wikiCategorySeparatorReplacer.Replace(part)
	rawParts := strings.Split(part, "/")
	cleaned := make([]string, 0, len(rawParts))
	for _, raw := range rawParts {
		label := strings.TrimSpace(raw)
		label = strings.Trim(label, `"'“”‘’[]（）()`)
		label = strings.TrimSpace(label)
		if label == "" || isWikiTypeCategoryLabel(label) {
			continue
		}
		cleaned = append(cleaned, label)
	}
	return cleaned
}

// CleanWikiCategoryPath cleans, deduplicates, and caps a full category path at
// WikiCategoryMaxDepth. Centralizing this guarantees that the path a page is
// stored with and the path a list/filter query is matched against go through
// the exact same normalization, so directory filters cannot silently drift.
func CleanWikiCategoryPath(parts []string) []string {
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		for _, label := range CleanWikiCategoryPart(part) {
			if containsWikiString(cleaned, label) {
				continue
			}
			cleaned = append(cleaned, label)
			if len(cleaned) >= WikiCategoryMaxDepth {
				return cleaned
			}
		}
	}
	return cleaned
}

// TrimWikiFolderSegments keeps folder path segments verbatim, dropping only
// blank entries. Folder names are validated on creation (no separators), and
// the folder tree is the source of truth for a page's placement, so unlike
// CleanWikiCategoryPath no page-type filtering, deduplication, or depth cap
// applies: a user may legitimately name a folder "概念" or "Concepts".
func TrimWikiFolderSegments(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// WikiFolderPathSegments splits a materialized folder path ("AI/RAG") into its
// literal segments. An empty/blank path yields nil (the wiki root).
func WikiFolderPathSegments(path string) []string {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	return TrimWikiFolderSegments(strings.Split(path, "/"))
}

// SplitWikiPageTypes parses a page_type value that may carry several
// comma-separated types (e.g. "entity,concept") into a deduplicated slice,
// dropping blanks. An empty/whitespace-only input yields nil ("no filter").
// Shared by the handler (query parsing) and repository (List filter) so the
// two layers split identically.
func SplitWikiPageTypes(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	seen := make(map[string]struct{})
	out := make([]string, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, ok := seen[part]; ok {
			continue
		}
		seen[part] = struct{}{}
		out = append(out, part)
	}
	return out
}

func isWikiTypeCategoryLabel(label string) bool {
	normalized := strings.ToLower(strings.TrimSpace(label))
	normalized = strings.TrimSuffix(normalized, "s")
	switch normalized {
	case "entity", "实体", "實體", "concept", "概念", "summary", "摘要", "wiki", "页面", "頁面":
		return true
	default:
		return false
	}
}

func containsWikiString(slice []string, s string) bool {
	for _, v := range slice {
		if v == s {
			return true
		}
	}
	return false
}

// WikiPageType constants define the types of wiki pages
const (
	// WikiPageTypeSummary represents a document summary page
	WikiPageTypeSummary = "summary"
	// WikiPageTypeEntity represents an entity page (person, organization, place, etc.)
	WikiPageTypeEntity = "entity"
	// WikiPageTypeConcept represents a concept/topic page
	WikiPageTypeConcept = "concept"
	// WikiPageTypeIndex represents the wiki index page (index.md)
	WikiPageTypeIndex = "index"
	// WikiPageTypeSynthesis represents a synthesis/analysis page.
	// NOT auto-created by ingest — Agent creates these via wiki_write_page tool
	// when it generates cross-document analysis, trends, or insights during conversations.
	WikiPageTypeSynthesis = "synthesis"
	// WikiPageTypeComparison represents a comparison page.
	// NOT auto-created by ingest — Agent creates these via wiki_write_page tool
	// when the user asks to compare entities, concepts, or approaches.
	WikiPageTypeComparison = "comparison"
)

// WikiPageStatus constants
const (
	// WikiPageStatusDraft indicates the page is a draft
	WikiPageStatusDraft = "draft"
	// WikiPageStatusPublished indicates the page is published and visible
	WikiPageStatusPublished = "published"
	// WikiPageStatusArchived indicates the page is archived
	WikiPageStatusArchived = "archived"
)

// IsValidWikiPageType reports whether pageType is one of the known page
// types. Unknown values would silently disappear from the type-filtered
// listings the browser is built on, so write paths reject them.
func IsValidWikiPageType(pageType string) bool {
	switch pageType {
	case WikiPageTypeSummary, WikiPageTypeEntity, WikiPageTypeConcept,
		WikiPageTypeIndex, WikiPageTypeSynthesis, WikiPageTypeComparison:
		return true
	default:
		return false
	}
}

// IsValidWikiPageStatus reports whether status is one of the known statuses.
func IsValidWikiPageStatus(status string) bool {
	switch status {
	case WikiPageStatusDraft, WikiPageStatusPublished, WikiPageStatusArchived:
		return true
	default:
		return false
	}
}

// WikiPageContribution is a read-only section of a large page. Its source
// is the authority for its lifetime. Edits and revision restores concern the
// independent root body and cannot promote this text to manual content.
type WikiPageContribution struct {
	PageID      string      `json:"-" gorm:"primaryKey;type:varchar(36)"`
	KnowledgeID string      `json:"knowledge_id" gorm:"primaryKey;type:varchar(128)"`
	Title       string      `json:"title,omitempty" gorm:"-"`
	Content     string      `json:"content" gorm:"type:text;not null"`
	ChunkRefs   StringArray `json:"-" gorm:"type:json;not null"`
	Page        *WikiPage   `json:"-" gorm:"foreignKey:PageID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName returns the table used for source sections.
func (WikiPageContribution) TableName() string { return "wiki_page_contributions" }

// WikiPage represents a single wiki page in a wiki knowledge base.
// Wiki pages are LLM-generated, interlinked markdown documents that form
// a persistent, compounding knowledge artifact.
type WikiPage struct {
	// Unique identifier (UUID)
	ID string `json:"id" gorm:"type:varchar(36);primaryKey"`
	// Workspace ID for multi-workspace isolation
	TenantID uint64 `json:"tenant_id" gorm:"index"`
	// Knowledge base this page belongs to
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);index"`
	// URL-friendly slug for addressing, e.g. "entity/acme-corp", "concept/rag"
	// Unique within a knowledge base
	Slug string `json:"slug" gorm:"type:varchar(255);uniqueIndex:idx_kb_slug" extensions:"x-agent"`
	// Human-readable title
	Title string `json:"title" gorm:"type:varchar(512)" extensions:"x-agent"`
	// Page type: summary, entity, concept, index, synthesis, comparison
	PageType string `json:"page_type" gorm:"type:varchar(32);index" extensions:"x-agent"`
	// Page status: draft, published, archived
	Status string `json:"status" gorm:"type:varchar(32);default:'published'" extensions:"x-agent"`
	// Full markdown content
	Content string `json:"content" gorm:"type:text"`
	// One-line summary for index listing
	Summary string `json:"summary" gorm:"type:text" extensions:"x-agent"`
	// Alternate names, abbreviations, acronyms or translated names
	Aliases StringArray `json:"aliases" gorm:"type:json"`
	// ParentSlug optionally points at the wiki page that should act as this
	// page's semantic parent in the directory tree. The parent may be empty
	// when the page is grouped only by FolderID.
	ParentSlug string `json:"parent_slug,omitempty" gorm:"type:varchar(255)"`
	// FolderID is the single source of truth for where this page sits in the
	// directory tree — a reference to wiki_folders.id ("" = wiki root). The
	// CategoryPath / WikiPath / Depth fields below are denormalized caches
	// recomputed from this folder's chain on every write so list/index/search
	// queries don't have to join wiki_folders.
	FolderID string `json:"folder_id,omitempty" gorm:"column:folder_id;type:varchar(36);default:''" extensions:"x-agent"`
	// CategoryPath is the directory breadcrumb that groups this page in the
	// wiki browser, e.g. ["AI", "LLM 应用", "RAG"]. Derived cache of the
	// folder chain identified by FolderID.
	CategoryPath StringArray `json:"category_path,omitempty" gorm:"type:json"`
	// WikiPath is a normalized, sortable path derived from page_type,
	// category_path, and title. It keeps large directory listings cheap to sort.
	WikiPath string `json:"wiki_path,omitempty" gorm:"type:varchar(1024);index"`
	// Depth is len(CategoryPath), cached for filtering / display.
	Depth int `json:"depth,omitempty" gorm:"default:0;index"`
	// SortOrder allows generated or manually edited pages to control sibling
	// ordering before falling back to title.
	SortOrder int `json:"sort_order,omitempty" gorm:"default:0;index"`
	// References to source knowledge IDs that contributed to this page.
	// Format matches the legacy "<knowledge_id>|<doc_title>" convention used
	// across the ingest pipeline, so retract / display code can split on `|`
	// to recover the title. Document-level granularity.
	SourceRefs StringArray `json:"source_refs" gorm:"type:json"`
	// ChunkRefs records the specific source-document chunks this page was
	// built from — one UUID per cited chunk. Populated during ingest from
	// the chunk-citation pass; refreshed wholesale whenever the page is
	// re-materialized. Empty for summary pages (they are document-level
	// synopses and don't carry chunk-level citations). Use this when you
	// need to surface the underlying evidence for a wiki page, or to
	// retract citations when a source document is deleted.
	ChunkRefs StringArray `json:"chunk_refs" gorm:"type:json"`
	// Slugs of pages that link TO this page (backlinks)
	InLinks StringArray `json:"in_links" gorm:"type:json"`
	// Slugs of pages this page links to (outbound links)
	OutLinks StringArray `json:"out_links" gorm:"type:json"`
	// Incremented atomically with the affected source sections. Once a hub,
	// keep using source updates even when it shrinks below the threshold.
	ContributionVersion int64                  `json:"contribution_version,omitempty" gorm:"not null;default:0"`
	Contributions       []WikiPageContribution `json:"contributions,omitempty" gorm:"-"`
	// Arbitrary metadata (tags, categories, dates, etc.)
	PageMetadata JSON `json:"page_metadata" gorm:"column:page_metadata;type:json"`
	// Version number. Incremented only when a user-visible content field
	// (title, content, summary, page_type, status) actually changes; pure
	// bookkeeping writes (link maintenance, same-content re-ingest, status
	// sync from background jobs) leave it untouched so it can be used as a
	// real "the page was edited" signal.
	Version int `json:"version" gorm:"default:1" extensions:"x-agent"`
	// ProgressSnapshot 绑定进度写入前的完整读取状态，不落库、不对外暴露，也不改变版本语义。
	ProgressSnapshot string `json:"-" gorm:"-"`
	// LastEditSource records who authored the CURRENT version: pipeline |
	// agent | user | revert. Empty for legacy rows (treated as pipeline).
	// When the version is superseded this value travels into the revision
	// snapshot, so each historical version keeps its own author kind.
	LastEditSource string `json:"last_edit_source,omitempty" gorm:"type:varchar(16);default:''"`
	// LastEditorID is the user id of the caller that produced the current
	// version (empty for background pipeline writes).
	LastEditorID string `json:"last_editor_id,omitempty" gorm:"type:varchar(64);default:''"`
	// Creation time
	CreatedAt time.Time `json:"created_at"`
	// Last update time
	UpdatedAt time.Time `json:"updated_at" extensions:"x-agent"`
	// Soft delete
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// WikiPageDetail adds display titles to the page detail response without
// persisting them or loading backlink content.
type WikiPageDetail struct {
	*WikiPage
	InLinkTitles map[string]string `json:"in_link_titles"`
}

// TableName specifies the database table name
func (WikiPage) TableName() string {
	return "wiki_pages"
}

// Wiki edit source constants describe who authored a page version. Stored in
// WikiPage.LastEditSource (current version) and WikiPageRevision.EditSource
// (historical versions).
const (
	// WikiEditSourcePipeline marks versions written by the wiki ingest
	// pipeline (also the fallback for legacy rows with an empty source).
	WikiEditSourcePipeline = "pipeline"
	// WikiEditSourceAgent marks versions written through the agent wiki
	// tools (wiki_write_page / wiki_replace_text / ...).
	WikiEditSourceAgent = "agent"
	// WikiEditSourceUser marks versions written by a human through the
	// wiki editor UI / REST API.
	WikiEditSourceUser = "user"
	// WikiEditSourceRevert marks versions produced by rolling the page
	// back to an earlier revision.
	WikiEditSourceRevert = "revert"
)

// NormalizeWikiEditSource maps unknown / empty values to
// WikiEditSourcePipeline so legacy rows and forgotten call sites degrade to
// the historical behavior ("the machine wrote this").
func NormalizeWikiEditSource(source string) string {
	switch source {
	case WikiEditSourceAgent, WikiEditSourceUser, WikiEditSourceRevert, WikiEditSourcePipeline:
		return source
	default:
		return WikiEditSourcePipeline
	}
}

// WikiPageRevision is one immutable snapshot of a superseded page version.
// The current version lives only in wiki_pages; when an edit replaces
// version V the pre-edit state is inserted here as (page_id, V) inside the
// same transaction, so every historical version stays diffable and
// revertable. Rows are pruned per WikiRevisionPruneRequest to bound storage
// on hot pipeline pages.
type WikiPageRevision struct {
	ID              string      `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID        uint64      `json:"tenant_id" gorm:"index"`
	KnowledgeBaseID string      `json:"knowledge_base_id" gorm:"type:varchar(36);index:idx_wiki_page_revisions_kb_slug"`
	PageID          string      `json:"page_id" gorm:"type:varchar(36);uniqueIndex:idx_wiki_page_revisions_page_version"`
	Slug            string      `json:"slug" gorm:"type:varchar(255);index:idx_wiki_page_revisions_kb_slug"`
	Version         int         `json:"version" gorm:"uniqueIndex:idx_wiki_page_revisions_page_version" extensions:"x-agent"`
	Title           string      `json:"title" gorm:"type:varchar(512)" extensions:"x-agent"`
	PageType        string      `json:"page_type" gorm:"type:varchar(32)"`
	Status          string      `json:"status" gorm:"type:varchar(32)"`
	Content         string      `json:"content,omitempty" gorm:"type:text" extensions:"x-agent,x-agent-max-runes=8000"`
	Summary         string      `json:"summary" gorm:"type:text" extensions:"x-agent"`
	Aliases         StringArray `json:"aliases" gorm:"type:json"`
	// Author of THIS version (same semantics as WikiPage.LastEditSource).
	EditSource string `json:"edit_source" gorm:"type:varchar(16);default:''" extensions:"x-agent"`
	EditorID   string `json:"editor_id" gorm:"type:varchar(64);default:''"`
	// When this version was authored (the page's updated_at while current).
	EditedAt  time.Time `json:"edited_at" extensions:"x-agent"`
	CreatedAt time.Time `json:"created_at"`
}

// TableName specifies the database table name
func (WikiPageRevision) TableName() string {
	return "wiki_page_revisions"
}

// Snapshot retention is two-tiered, because the two kinds of history have
// very different value. A hot hub page is rewritten by the ingest pipeline on
// every related batch, so machine snapshots would otherwise crowd out the
// handful of human/agent edits this feature exists to protect.
const (
	// WikiMaxRevisionsPerPage is how many recent versions are kept for
	// prunable (machine-authored) snapshots.
	WikiMaxRevisionsPerPage = 50
	// WikiMaxRevisionsHardCap is the absolute per-page ceiling, applied
	// regardless of author, so a page edited only by hand still has bounded
	// storage.
	WikiMaxRevisionsHardCap = 200
)

// WikiPrunableEditSources lists the edit sources whose snapshots may be
// dropped by the soft cap. Everything else (user / agent / revert) survives
// until the hard cap. Legacy rows carry an empty source, hence "".
var WikiPrunableEditSources = []string{"", WikiEditSourcePipeline}

// WikiRevisionPruneRequest describes the two-tier retention applied to one
// page's snapshot history. A version threshold <= 0 disables that tier.
type WikiRevisionPruneRequest struct {
	PageID string
	// KeepFromVersion: snapshots below this version are dropped, but only
	// when their edit source is listed in PrunableSources.
	KeepFromVersion int
	PrunableSources []string
	// HardKeepFromVersion: snapshots below this version are always dropped,
	// whatever their author.
	HardKeepFromVersion int
}

// WikiPageUpdateRequest is the partial-update payload for
// PUT /wiki/pages/*slug. All content fields are optional pointers — absent
// fields keep their stored value, so a client can change just the body
// without re-sending (and risking clobbering) title/status/aliases.
type WikiPageUpdateRequest struct {
	Title    *string      `json:"title,omitempty"`
	Content  *string      `json:"content,omitempty"`
	Summary  *string      `json:"summary,omitempty"`
	PageType *string      `json:"page_type,omitempty"`
	Status   *string      `json:"status,omitempty"`
	Aliases  *StringArray `json:"aliases,omitempty"`
	// Version is the optimistic-lock guard: when > 0 the update is rejected
	// with a conflict if the stored version differs (someone else edited the
	// page since the client loaded it). 0 skips the check (legacy clients).
	Version int `json:"version,omitempty"`
}

// WikiPageRevisionListResponse is the payload for GET /wiki/revisions/*slug.
// Revisions hold the superseded versions (content omitted in list mode);
// the current version is described by CurrentVersion + the page row itself,
// which the frontend already has.
type WikiPageRevisionListResponse struct {
	Revisions      []*WikiPageRevision `json:"revisions"`
	Total          int64               `json:"total" extensions:"x-agent"`
	CurrentVersion int                 `json:"current_version" extensions:"x-agent"`
}

// WikiPageRevertRequest rolls a page back to one of its stored revisions.
// Slug travels in the body (not the path) for the same reason as
// WikiPageMoveRequest: hierarchical slugs collide with gin's catch-all.
type WikiPageRevertRequest struct {
	// Slug of the page to revert.
	Slug string `json:"slug" binding:"required" extensions:"x-agent"`
	// Revision to restore. Versions start at 1.
	Version int `json:"version" binding:"required" minimum:"1" extensions:"x-agent"`
}

// WikiFolderRootID is the sentinel parent/folder id meaning "the wiki root"
// (a page or folder directly under the top level, with no parent folder).
const WikiFolderRootID = ""

// WikiFolder is a first-class directory node in the wiki browser. Folders
// exist independently of pages — an empty folder persists so users can lay
// out a skeleton and file pages into it later. The tree is an adjacency list
// (ParentID, "" = root); Path is the materialized "/"-joined name chain kept
// purely for cheap display/sort. A wiki page's placement is WikiPage.FolderID.
// Wiki folder column limits, counted in characters as stored by Postgres.
const (
	// MaxWikiFolderNameRunes matches wiki_folders.name varchar(255).
	MaxWikiFolderNameRunes = 255
	// MaxWikiFolderPathRunes matches wiki_folders.path varchar(1024).
	MaxWikiFolderPathRunes = 1024
)

type WikiFolder struct {
	ID              string         `json:"id" gorm:"type:varchar(36);primaryKey" extensions:"x-agent=folder_id"`
	TenantID        uint64         `json:"tenant_id" gorm:"index"`
	KnowledgeBaseID string         `json:"knowledge_base_id" gorm:"type:varchar(36);index"`
	ParentID        string         `json:"parent_id" gorm:"column:parent_id;type:varchar(36);index;default:''" extensions:"x-agent"`
	Name            string         `json:"name" gorm:"type:varchar(255)" extensions:"x-agent"`
	Path            string         `json:"path" gorm:"type:varchar(1024)" extensions:"x-agent"`
	Depth           int            `json:"depth" gorm:"default:0"`
	SortOrder       int            `json:"sort_order" gorm:"default:0"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TableName specifies the database table name
func (WikiFolder) TableName() string {
	return "wiki_folders"
}

// WikiFolderNode is one directory node returned to the browser, enriched with
// the live page count directly under it and whether it has child folders so
// the UI can render an expand affordance without a second round-trip.
type WikiFolderNode struct {
	WikiFolder
	PageCount   int64 `json:"page_count" extensions:"x-agent"`
	HasChildren bool  `json:"has_children" extensions:"x-agent"`
}

// WikiFolderListResponse is the payload for listing the direct children of a
// folder (parent_id="" = root level).
type WikiFolderListResponse struct {
	ParentID string           `json:"parent_id"`
	Folders  []WikiFolderNode `json:"folders"`
}

// WikiFolderCreateRequest creates a new (initially empty) folder under ParentID.
type WikiFolderCreateRequest struct {
	// Parent folder id; empty means the top level.
	ParentID string `json:"parent_id" extensions:"x-agent"`
	// Folder name.
	Name string `json:"name" extensions:"x-agent"`
}

// WikiFolderUpdateRequest renames and/or reparents a folder. ParentID is
// applied only when MoveParent is true so a pure rename doesn't have to
// re-send the (possibly root "") parent and risk an accidental move.
type WikiFolderUpdateRequest struct {
	Name       string `json:"name,omitempty"`
	ParentID   string `json:"parent_id,omitempty"`
	MoveParent bool   `json:"move_parent,omitempty"`
}

// WikiPageMoveRequest relocates the page identified by Slug into FolderID
// ("" = root). Slug is carried in the body (not the path) because wiki slugs
// are hierarchical ("entity/acme") and would collide with gin's catch-all.
type WikiPageMoveRequest struct {
	// Slug of the page to move.
	Slug string `json:"slug" binding:"required" extensions:"x-agent"`
	// Target folder id; empty means the top level.
	FolderID string `json:"folder_id" extensions:"x-agent"`
}

// WikiExtractionGranularity controls how aggressive Pass 0 (candidate slug
// extraction) is. Higher granularity = more slugs, lower = tighter focus on
// the document's main subjects.
type WikiExtractionGranularity string

const (
	// WikiExtractionFocused keeps only the document's main subjects (e.g.
	// a resume yields the person + their projects, nothing else). Most
	// aggressive slug pruning; avoids index bloat from incidental technology
	// names and generic concepts.
	WikiExtractionFocused WikiExtractionGranularity = "focused"

	// WikiExtractionStandard is the default: main subjects plus entities /
	// concepts that are substantively discussed (a dedicated paragraph or
	// multiple bullet points). Skips one-off mentions and commodity terms.
	WikiExtractionStandard WikiExtractionGranularity = "standard"

	// WikiExtractionExhaustive extracts every named entity and recognizable
	// concept, including stacks/libs mentioned in passing. Matches the
	// pre-granularity behavior. Useful when the KB is being used as a
	// glossary rather than a curated wiki.
	WikiExtractionExhaustive WikiExtractionGranularity = "exhaustive"
)

// IsValid reports whether g is one of the three recognized levels.
func (g WikiExtractionGranularity) IsValid() bool {
	switch g {
	case WikiExtractionFocused, WikiExtractionStandard, WikiExtractionExhaustive:
		return true
	}
	return false
}

// Normalize returns g if valid, otherwise WikiExtractionStandard. Callers
// pipe config through this so historical rows with empty / unknown values
// don't surprise the extraction prompt.
func (g WikiExtractionGranularity) Normalize() WikiExtractionGranularity {
	if g.IsValid() {
		return g
	}
	return WikiExtractionStandard
}

// WikiConfig stores wiki-specific configuration for a knowledge base.
// Applicable to document-type knowledge bases with wiki feature enabled.
// Whether the wiki feature is turned on is controlled by IndexingStrategy.WikiEnabled;
// this struct only carries wiki-specific tunables.
type WikiConfig struct {
	// AutoGenerate disables background Wiki generation when false. Omitted means true.
	// Manual page APIs and Wiki retrieval remain available while Wiki is enabled.
	AutoGenerate *bool `yaml:"auto_generate,omitempty" json:"auto_generate,omitempty" default:"true" extensions:"x-agent=wiki_auto_generate"`
	// SynthesisModelID is the model that writes Wiki pages. Empty uses summary_model_id.
	SynthesisModelID string `yaml:"synthesis_model_id" json:"synthesis_model_id" extensions:"x-agent=wiki_synthesis_model_id"`
	// MaxPagesPerIngest limits pages created or updated per ingest. 0 means no limit.
	MaxPagesPerIngest int `yaml:"max_pages_per_ingest" json:"max_pages_per_ingest" minimum:"0" maximum:"1000" extensions:"x-agent=wiki_max_pages"`
	// ExtractionGranularity is focused, standard or exhaustive. Empty means standard.
	ExtractionGranularity WikiExtractionGranularity `yaml:"extraction_granularity" json:"extraction_granularity,omitempty" enums:"focused,standard,exhaustive" extensions:"x-agent=wiki_granularity"`
	// ContentInstructions sets tone and emphasis for generated Wiki prose. Citations stay fixed.
	ContentInstructions string `yaml:"content_instructions,omitempty" json:"content_instructions,omitempty" extensions:"x-agent=wiki_content_instructions,x-agent-detail,x-agent-max-bytes=4000"`
	// ExtractionInstructions tells page extraction which concepts to keep. The output format stays fixed.
	ExtractionInstructions string `yaml:"extraction_instructions,omitempty" json:"extraction_instructions,omitempty" extensions:"x-agent=wiki_extraction_instructions,x-agent-detail,x-agent-max-bytes=4000"`
	// Taxonomy restricts automatic placement of newly generated entity and concept pages.
	Taxonomy *WikiTaxonomyConfig `yaml:"taxonomy,omitempty" json:"taxonomy,omitempty"`

	// Wiki ingest concurrency is two-level:
	//   1. batch-level: multiple batches per KB run concurrently in the wiki
	//      worker pool, capped by IngestMaxInflight (below).
	//   2. batch-internal: within one batch, Map and Reduce fan out with
	//      errgroups sized by IngestMapParallel / IngestReduceParallel.
	// Effective peak in-flight LLM calls for one KB ≈
	//   IngestMaxInflight × max(IngestMapParallel, IngestReduceParallel),
	// further bounded by the wiki pool size (WEKNORA_WIKI_ASYNQ_CONCURRENCY).

	// IngestBatchSize controls how many pending ops a single batch claims and
	// processes before scheduling a follow-up. 0 falls back to the hard-coded
	// default (5). Larger batches amortize per-batch setup and let more docs
	// share the batch-internal Map/Reduce fan-out; smaller batches spread a
	// KB's backlog across more concurrent batches (finer scheduling grain).
	IngestBatchSize int `yaml:"ingest_batch_size" json:"ingest_batch_size,omitempty"`

	// IngestMapParallel sets the errgroup limit for the Map phase
	// (per-document extraction + summary + chunk citation) WITHIN one batch.
	// 0 falls back to 10. Bound by the LLM provider's concurrency limit and
	// the worker's outbound HTTP pool. Remember it multiplies with the number
	// of concurrent batches (IngestMaxInflight).
	IngestMapParallel int `yaml:"ingest_map_parallel" json:"ingest_map_parallel,omitempty"`

	// IngestReduceParallel sets the errgroup limit for the Reduce phase
	// (per-slug page write) WITHIN one batch. 0 falls back to 10. Bound by the
	// same LLM concurrency / HTTP pool considerations as the Map phase, plus
	// DB connection pool size. Same multiplier caveat as IngestMapParallel.
	IngestReduceParallel int `yaml:"ingest_reduce_parallel" json:"ingest_reduce_parallel,omitempty"`

	// IngestMaxInflight caps how many ingest batches for THIS KB may run
	// concurrently in the shared wiki worker pool (standard/Redis mode
	// only). 0 falls back to the hard-coded default (4). Since Phase 3
	// removed the exclusive per-KB lock, one KB's backlog could otherwise
	// monopolize the whole pool during a bulk import and starve other KBs;
	// this knob trades a single KB's peak throughput for cross-KB fairness.
	// Set it >= the wiki pool size to effectively disable the cap.
	IngestMaxInflight int `yaml:"ingest_max_inflight" json:"ingest_max_inflight,omitempty"`
}

// WikiTaxonomyConfig defines the top-level folders the Wiki ingester may assign.
// An empty category list restores automatic folder planning.
type WikiTaxonomyConfig struct {
	Categories []WikiTaxonomyCategory `yaml:"categories" json:"categories" maxItems:"30"`
	// Fallback names the folder for unmatched pages. Empty uses Uncategorized.
	Fallback string `yaml:"fallback,omitempty" json:"fallback,omitempty" maxLength:"80"`
}

// WikiTaxonomyCategory is an allowed folder and its business scope.
type WikiTaxonomyCategory struct {
	Name        string `yaml:"name" json:"name" maxLength:"80"`
	Description string `yaml:"description,omitempty" json:"description,omitempty" maxLength:"240"`
}

// HasCustomTaxonomy reports whether automatic folder planning is overridden.
func (c *WikiConfig) HasCustomTaxonomy() bool {
	return c != nil && c.Taxonomy != nil && len(c.Taxonomy.Categories) > 0
}

// FallbackName returns the configured or default folder for unmatched pages.
func (c *WikiTaxonomyConfig) FallbackName() string {
	name := strings.TrimSpace(c.Fallback)
	if name == "" {
		name = "Uncategorized"
	}
	for _, category := range c.Categories {
		if folder := strings.TrimSpace(category.Name); strings.EqualFold(folder, name) {
			return folder
		}
	}
	return name
}

// Validate bounds the model input and checks that every name identifies a distinct folder.
func (c *WikiTaxonomyConfig) Validate() error {
	if c == nil {
		return nil
	}
	if len(c.Categories) > 30 {
		return fmt.Errorf("wiki taxonomy supports at most 30 categories")
	}
	validName := func(name string) bool {
		return name != "" && utf8.RuneCountInString(name) <= 80 &&
			!strings.ContainsAny(name, "/／|｜") && !strings.ContainsFunc(name, unicode.IsControl)
	}
	fallback := c.FallbackName()
	if !validName(fallback) {
		return fmt.Errorf("wiki taxonomy fallback must be a folder name of at most 80 characters")
	}
	names := make([]string, 0, len(c.Categories))
	for i, category := range c.Categories {
		name := strings.TrimSpace(category.Name)
		if !validName(name) {
			return fmt.Errorf("wiki taxonomy category %d must have a folder name of at most 80 characters", i+1)
		}
		for _, existing := range names {
			if strings.EqualFold(existing, name) {
				return fmt.Errorf("wiki taxonomy category %d duplicates another category", i+1)
			}
		}
		if utf8.RuneCountInString(category.Description) > 240 {
			return fmt.Errorf("wiki taxonomy category %d description exceeds 240 characters", i+1)
		}
		names = append(names, name)
	}
	return nil
}

// IsAutoGenerateEnabled preserves automatic generation for configurations saved
// before the switch existed.
func (c *WikiConfig) IsAutoGenerateEnabled() bool {
	return c == nil || c.AutoGenerate == nil || *c.AutoGenerate
}

// IngestBatchSizeOrDefault returns IngestBatchSize when set (> 0),
// otherwise the hard-coded fallback. Centralized so callers don't have
// to repeat the 0-check.
func (c *WikiConfig) IngestBatchSizeOrDefault(fallback int) int {
	if c == nil || c.IngestBatchSize <= 0 {
		return fallback
	}
	return c.IngestBatchSize
}

// IngestMapParallelOrDefault returns IngestMapParallel when set,
// otherwise the hard-coded fallback.
func (c *WikiConfig) IngestMapParallelOrDefault(fallback int) int {
	if c == nil || c.IngestMapParallel <= 0 {
		return fallback
	}
	return c.IngestMapParallel
}

// IngestReduceParallelOrDefault returns IngestReduceParallel when set,
// otherwise the hard-coded fallback.
func (c *WikiConfig) IngestReduceParallelOrDefault(fallback int) int {
	if c == nil || c.IngestReduceParallel <= 0 {
		return fallback
	}
	return c.IngestReduceParallel
}

// IngestMaxInflightOrDefault returns IngestMaxInflight when set,
// otherwise the hard-coded fallback.
func (c *WikiConfig) IngestMaxInflightOrDefault(fallback int) int {
	if c == nil || c.IngestMaxInflight <= 0 {
		return fallback
	}
	return c.IngestMaxInflight
}

// Value implements the driver.Valuer interface
func (c WikiConfig) Value() (driver.Value, error) {
	return json.Marshal(c)
}

// Scan implements the sql.Scanner interface
func (c *WikiConfig) Scan(value interface{}) error {
	if value == nil {
		return nil
	}
	var b []byte
	switch v := value.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return nil
	}
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	return json.Unmarshal(b, c)
}

// WikiPageListRequest represents a request to list wiki pages with filtering
type WikiPageListRequest struct {
	SourceRef       string      `json:"source_ref,omitempty"` // source document ID
	KnowledgeBaseID string      `json:"knowledge_base_id"`
	PageType        string      `json:"page_type,omitempty"`      // filter by type
	Status          string      `json:"status,omitempty"`         // filter by status
	Query           string      `json:"query,omitempty"`          // full-text search
	FolderID        *string     `json:"folder_id,omitempty"`      // exact folder placement ("" = root)
	CategoryPath    StringArray `json:"category_path,omitempty"`  // exact directory path
	CategoryDepth   *int        `json:"category_depth,omitempty"` // exact directory depth, including 0 for root
	Page            int         `json:"page,omitempty"`           // pagination page (1-based)
	PageSize        int         `json:"page_size,omitempty"`      // pagination size
	SortBy          string      `json:"sort_by,omitempty"`        // "updated_at", "created_at", "title"
	SortOrder       string      `json:"sort_order,omitempty"`     // "asc" or "desc"
}

// WikiPageListResponse represents a paginated list of wiki pages
type WikiPageListResponse struct {
	Pages      []*WikiPage `json:"pages"`
	Total      int64       `json:"total"`
	Page       int         `json:"page"`
	PageSize   int         `json:"page_size"`
	TotalPages int         `json:"total_pages"`
}

// WikiGraphMode enumerates the graph query modes exposed to the API.
const (
	// WikiGraphModeOverview returns the top-N most-connected pages as an
	// overview of the knowledge base. Intended for the first graph open.
	WikiGraphModeOverview = "overview"
	// WikiGraphModeEgo returns the neighborhood around a center page up to a
	// configurable depth. Intended for drill-down interactions.
	WikiGraphModeEgo = "ego"
)

// WikiGraphRequest is the service-layer input for graph queries. It is
// populated by the HTTP handler from query params and passed down to the
// service, which is responsible for enforcing mode-specific semantics.
//
// Limit policy: a non-positive `Limit` means "no cap" and is reserved for
// internal callers (e.g. wiki lint) that need the full graph. The HTTP
// handler always clamps `Limit` into a safe range before calling the
// service so external traffic can never request an uncapped graph.
type WikiGraphRequest struct {
	KnowledgeBaseID string
	Mode            string   // "overview" (default) | "ego"
	Center          string   // ego mode center slug (required when Mode == "ego")
	Depth           int      // ego mode BFS depth, >= 1
	Types           []string // optional page_type filter; empty = no filter
	Limit           int      // max nodes to return; <= 0 means uncapped
	// FamiliarKnowledgeIDs are documents this person keeps drawing answers
	// from. Pages whose source_refs intersect the set are marked Familiar so
	// the existing Wiki graph can light them up without cloning a second graph.
	FamiliarKnowledgeIDs []string
}

// WikiGraphData represents the link graph structure for visualization.
type WikiGraphData struct {
	Nodes []WikiGraphNode `json:"nodes"`
	Edges []WikiGraphEdge `json:"edges"`
	Meta  WikiGraphMeta   `json:"meta"`
}

// WikiGraphMeta describes how the returned subgraph relates to the full
// knowledge base graph. The frontend uses `Truncated` to decide whether to
// surface a "showing X of Y" hint and to enable ego-expansion UI.
type WikiGraphMeta struct {
	Mode      string `json:"mode"`
	Total     int    `json:"total"`            // total node count in the KB before filtering/limit
	Returned  int    `json:"returned"`         // number of nodes actually returned
	Truncated bool   `json:"truncated"`        // true when Returned < Total (after filters)
	Center    string `json:"center,omitempty"` // populated in ego mode
	Depth     int    `json:"depth,omitempty"`  // populated in ego mode
	// FamiliarCount is how many returned nodes are lit up for this person.
	FamiliarCount int `json:"familiar_count,omitempty"`
}

// WikiGraphNode represents a node in the wiki link graph
type WikiGraphNode struct {
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	PageType string `json:"page_type"`
	// Number of inbound + outbound links
	LinkCount int `json:"link_count"`
	// Familiar is true when this page was built from a document this person
	// keeps citing in answers. It is a personal overlay, not a property of
	// the page: two people looking at the same wiki see different highlights.
	Familiar bool `json:"familiar,omitempty"`
}

// WikiGraphEdge represents a directed edge in the wiki link graph
type WikiGraphEdge struct {
	Source string `json:"source"` // source slug
	Target string `json:"target"` // target slug
}

// WikiStats provides aggregate statistics about the wiki
type WikiStats struct {
	TotalPages    int64            `json:"total_pages" extensions:"x-agent"`
	PagesByType   map[string]int64 `json:"pages_by_type"`
	TotalLinks    int64            `json:"total_links" extensions:"x-agent"`
	OrphanCount   int64            `json:"orphan_count" extensions:"x-agent"`   // pages with no inbound links
	RecentUpdates []*WikiPage      `json:"recent_updates"`                      // last N updated pages
	PendingTasks  int64            `json:"pending_tasks" extensions:"x-agent"`  // number of documents waiting to be ingested
	PendingIssues int64            `json:"pending_issues" extensions:"x-agent"` // number of pending wiki issues
	IsActive      bool             `json:"is_active" extensions:"x-agent"`      // whether wiki ingestion is currently running
}

// WikiPageIssue represents an issue flagged on a specific wiki page.
// These issues are typically identified by agents or linters and stored for review.
type WikiPageIssue struct {
	ID                    string         `json:"id" gorm:"type:varchar(36);primaryKey" extensions:"x-agent=issue_id"`
	TenantID              uint64         `json:"tenant_id" gorm:"index"`
	KnowledgeBaseID       string         `json:"knowledge_base_id" gorm:"type:varchar(36);index"`
	Slug                  string         `json:"slug" gorm:"type:varchar(255);index" extensions:"x-agent"`
	IssueType             string         `json:"issue_type" gorm:"type:varchar(50)" extensions:"x-agent"`
	Description           string         `json:"description" gorm:"type:text" extensions:"x-agent"`
	SuspectedKnowledgeIDs StringArray    `json:"suspected_knowledge_ids" gorm:"type:json" extensions:"x-agent=knowledge_ids"`
	Status                string         `json:"status" gorm:"type:varchar(20);default:'pending';index" extensions:"x-agent"`
	ReportedBy            string         `json:"reported_by" gorm:"type:varchar(100)" extensions:"x-agent"`
	CreatedAt             time.Time      `json:"created_at" extensions:"x-agent"`
	UpdatedAt             time.Time      `json:"updated_at"`
	DeletedAt             gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TableName specifies the database table name
func (WikiPageIssue) TableName() string {
	return "wiki_page_issues"
}

// WikiIndexEntry is a single row in the structured wiki index response.
// Only the columns needed to render a clickable directory entry are
// carried — the backend projects SELECT slug, title, summary so a 40k-
// page KB does not pay for TEXT content transport on every index open.
type WikiIndexEntry struct {
	Slug         string      `json:"slug"`
	Title        string      `json:"title"`
	Summary      string      `json:"summary"`
	ParentSlug   string      `json:"parent_slug,omitempty"`
	CategoryPath StringArray `json:"category_path,omitempty"`
	WikiPath     string      `json:"wiki_path,omitempty"`
	Depth        int         `json:"depth,omitempty"`
	SortOrder    int         `json:"sort_order,omitempty"`
}

// WikiIndexGroup bundles the entries for one page_type into a page-sized
// slice. `Total` is the full count across the KB for the type; `Items`
// holds the current paginated window starting at `NextOffset - len(Items)`.
// An empty NextCursor means the window is already at the end of the type.
type WikiIndexGroup struct {
	Type       string           `json:"type"`
	Total      int64            `json:"total"`
	Items      []WikiIndexEntry `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

// WikiIndexResponse is what GET /wiki/index returns. The heavy directory
// markdown that used to sit in wiki_pages.content is gone — only the LLM-
// generated intro survives there. Everything else is assembled on demand
// from the index repo's light-column projection, keeping index reads
// O(page_size) regardless of KB size.
type WikiIndexResponse struct {
	Intro   string           `json:"intro"`
	Version int              `json:"version"`
	Groups  []WikiIndexGroup `json:"groups"`
}

// WikiPageLite is a slim projection of WikiPage carrying only the fields
// the wiki ingest pipeline reaches for during Map / Reduce. It exists so
// per-batch fetcher queries don't have to load the full multi-MB content
// column for every page they want a title or out-link from.
//
// Use cases:
//
//   - SlugTitleFetcher: resolve slug -> title for cross-link injection.
//   - cleanDeadLinks: read out_links + status without pulling content.
//   - dedup pre-filter: title + aliases + page_type for the trgm /
//     surface-similarity comparisons.
//
// Aliases is included because dedup and cross-link injection both treat
// the alias surface forms as first-class match targets; OutLinks is
// included so dead-link cleanup can determine which pages reference a
// given dead slug without a second query.
type WikiPageLite struct {
	Slug     string      `json:"slug"`
	Title    string      `json:"title"`
	PageType string      `json:"page_type"`
	Status   string      `json:"status"`
	Aliases  StringArray `json:"aliases,omitempty"`
	OutLinks StringArray `json:"out_links,omitempty"`
}

// ParseWikiSourceRef splits a source_refs entry into its durable knowledge ID
// and optional display title. Entries are stored as "uuid" or "uuid|title";
// both halves are trimmed and a leading "|" yields an empty ID. This is the
// only parser of the format: every reader must go through it so that a ref
// with stray whitespace resolves identically on the scope-authorization,
// deletion, lint, and rendering paths.
func ParseWikiSourceRef(ref string) (knowledgeID, title string) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", ""
	}
	i := strings.IndexByte(ref, '|')
	if i < 0 {
		return ref, ""
	}
	return strings.TrimSpace(ref[:i]), strings.TrimSpace(ref[i+1:])
}

// FormatWikiSourceRef builds the stored source_refs entry for a knowledge ID
// and optional title. A title that contains "|" is kept verbatim: the parser
// splits on the first pipe only, so the ID half stays unambiguous.
func FormatWikiSourceRef(knowledgeID, title string) string {
	knowledgeID = strings.TrimSpace(knowledgeID)
	title = strings.TrimSpace(title)
	if knowledgeID == "" {
		return ""
	}
	if title == "" {
		return knowledgeID
	}
	return knowledgeID + "|" + title
}

// WikiSourceKnowledgeID extracts the knowledge id from a source_refs entry,
// stored as "uuid" or "uuid|title".
func WikiSourceKnowledgeID(ref string) string {
	knowledgeID, _ := ParseWikiSourceRef(ref)
	return knowledgeID
}

// WikiSourceRefMatchesKnowledge reports whether a source_refs entry points at
// the given knowledge ID, in either the bare or the "uuid|title" form.
func WikiSourceRefMatchesKnowledge(ref, knowledgeID string) bool {
	knowledgeID = strings.TrimSpace(knowledgeID)
	return knowledgeID != "" && WikiSourceKnowledgeID(ref) == knowledgeID
}

// SourceKnowledgeIDs returns the document ids this page was built from.
func (p *WikiPage) SourceKnowledgeIDs() []string {
	if p == nil || len(p.SourceRefs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(p.SourceRefs))
	for _, ref := range p.SourceRefs {
		if id := WikiSourceKnowledgeID(ref); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// BuiltFrom reports whether any of this page's sources is in the given set.
func (p *WikiPage) BuiltFrom(knowledgeIDs map[string]struct{}) bool {
	if p == nil || len(knowledgeIDs) == 0 {
		return false
	}
	for _, id := range p.SourceKnowledgeIDs() {
		if _, ok := knowledgeIDs[id]; ok {
			return true
		}
	}
	return false
}
