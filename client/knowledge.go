// Package client provides the implementation for interacting with the WeKnora API
// The Knowledge related interfaces are used to manage knowledge entries in the knowledge base
// Knowledge entries can be created from local files, web URLs, or directly from text content
// They can also be retrieved, deleted, and downloaded as files
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Knowledge represents knowledge information
type Knowledge struct {
	ID               string          `json:"id"`
	TenantID         uint64          `json:"tenant_id"`
	KnowledgeBaseID  string          `json:"knowledge_base_id"`
	TagID            string          `json:"tag_id"`
	Tags             []Tag           `json:"tags"`
	Type             string          `json:"type"`
	Title            string          `json:"title"`
	Description      string          `json:"description"`
	Source           string          `json:"source"`
	Channel          string          `json:"channel"`
	ParseStatus      string          `json:"parse_status"`
	SummaryStatus    string          `json:"summary_status"`
	EnableStatus     string          `json:"enable_status"`
	EmbeddingModelID string          `json:"embedding_model_id"`
	FileName         string          `json:"file_name"`
	FolderPath       string          `json:"folder_path"`
	FileType         string          `json:"file_type"`
	FileSize         int64           `json:"file_size"`
	FileHash         string          `json:"file_hash"`
	FilePath         string          `json:"file_path"`
	StorageSize      int64           `json:"storage_size"`
	Metadata         json.RawMessage `json:"metadata"` // Extensible metadata for storing machine information, paths, etc.
	CustomMetadata   json.RawMessage `json:"custom_metadata"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	ProcessedAt      *time.Time      `json:"processed_at"`
	ErrorMessage     string          `json:"error_message"`
}

// KnowledgeResponse represents the API response containing a single knowledge entry
type KnowledgeResponse struct {
	Success bool      `json:"success"`
	Data    Knowledge `json:"data"`
	Code    string    `json:"code"`
	Message string    `json:"message"`
}

// KnowledgeListResponse represents the API response containing a list of knowledge entries with pagination
type KnowledgeListResponse struct {
	Success  bool        `json:"success"`
	Data     []Knowledge `json:"data"`
	Total    int64       `json:"total"`
	Page     int         `json:"page"`
	PageSize int         `json:"page_size"`
}

// KnowledgeBatchResponse represents the API response for batch knowledge retrieval
type KnowledgeBatchResponse struct {
	Success bool        `json:"success"`
	Data    []Knowledge `json:"data"`
}

// UpdateImageInfoRequest represents the request structure for updating a chunk
// Used for requesting chunk information updates
type UpdateImageInfoRequest struct {
	ImageInfo string `json:"image_info"` // Image information in JSON format
}

// ErrDuplicateFile is returned when attempting to create a knowledge entry with a file that already exists
var ErrDuplicateFile = errors.New("file already exists")

// ErrDuplicateURL is returned when attempting to create a knowledge entry with a URL that already exists
var ErrDuplicateURL = errors.New("URL already exists")

// KnowledgeProcessOverrides stores per-upload parse config overrides sent as process_config.
// When nil, the server uses the knowledge base defaults only.
type KnowledgeProcessOverrides struct {
	ParserEngineOverrides map[string]string `json:"parser_engine_overrides,omitempty"`
	SummaryEnabled        *bool             `json:"summary_enabled,omitempty"`

	// ParserEngineRules inherits when nil and resets to the server's
	// type-level defaults when explicitly empty.
	ParserEngineRules        []ParserEngineRule        `json:"parser_engine_rules,omitzero"`
	ChunkingConfig           *ChunkingConfig           `json:"-"`
	EnableMultimodel         *bool                     `json:"enable_multimodel,omitempty"`
	VLMConfig                *VLMConfig                `json:"-"`
	ASRConfig                *ASRConfig                `json:"-"`
	QuestionGenerationConfig *QuestionGenerationConfig `json:"-"`
	GraphEnabled             *bool                     `json:"graph_enabled,omitempty"`
	ExtractConfig            *ExtractConfig            `json:"-"`

	// Prefer these per-document fields to the complete KB configuration
	// above when specifying only part of a section. They take precedence.
	Chunking            *DocumentChunking   `json:"chunking_config,omitempty"`
	Vision              *DocumentVision     `json:"vlm_config,omitempty"`
	Audio               *DocumentASR        `json:"asr_config,omitempty"`
	Questions           *DocumentQuestions  `json:"question_generation_config,omitempty"`
	Extraction          *DocumentExtraction `json:"extract_config,omitempty"`
	ImageVectorEnabled  *bool               `json:"image_vector_enabled,omitempty"`
	ImageAttrsEnabled   *bool               `json:"image_attrs_enabled,omitempty"`
	ImagePipeline       *string             `json:"image_pipeline,omitempty"`
	ImagePipelineParams json.RawMessage     `json:"image_pipeline_params,omitempty"`
	ImageActions        json.RawMessage     `json:"image_actions,omitempty"`

	// rawDecoded keeps the decoded payload so MarshalJSON can detect when a
	// legacy caller edited ChunkingConfig/VLMConfig/... after json.Unmarshal.
	rawDecoded json.RawMessage
}

// DocumentASR inherits the KB switch when only language or model changes.
type DocumentASR struct {
	Enabled  *bool  `json:"enabled,omitempty"`
	ModelID  string `json:"model_id,omitempty"`
	Language string `json:"language,omitempty"`
}

// DocumentQuestions customizes question generation for one document.
type DocumentQuestions struct {
	Enabled            *bool  `json:"enabled,omitempty"`
	ModelID            string `json:"model_id,omitempty"`
	QuestionCount      int    `json:"question_count,omitempty"`
	CustomInstructions string `json:"custom_instructions,omitempty"`
}

// DocumentExtraction customizes graph extraction for one document.
type DocumentExtraction struct {
	Enabled            *bool            `json:"enabled,omitempty"`
	Text               string           `json:"text,omitempty"`
	Tags               []string         `json:"tags,omitzero"`
	Nodes              []*GraphNode     `json:"nodes,omitzero"`
	Relations          []*GraphRelation `json:"relations,omitzero"`
	CustomInstructions string           `json:"custom_instructions,omitempty"`
}

// DocumentChunking distinguishes an explicit zero or false from inheritance.
type DocumentChunking struct {
	ChunkSize                 int                `json:"chunk_size,omitempty"`
	ChunkOverlap              *int               `json:"chunk_overlap,omitempty"`
	Separators                []string           `json:"separators,omitzero"`
	ParserEngineRules         []ParserEngineRule `json:"parser_engine_rules,omitzero"`
	EnableParentChild         *bool              `json:"enable_parent_child,omitempty"`
	ParentChunkSize           int                `json:"parent_chunk_size,omitempty"`
	ChildChunkSize            int                `json:"child_chunk_size,omitempty"`
	Strategy                  string             `json:"strategy,omitempty"`
	TokenLimit                *int               `json:"token_limit,omitempty"`
	Languages                 []string           `json:"languages,omitzero"`
	TableMetadataInstructions string             `json:"table_metadata_instructions,omitempty"`
}

// DocumentVision selects a model without implicitly changing the KB switch.
type DocumentVision struct {
	ModelName           string `json:"model_name,omitempty"`
	BaseURL             string `json:"base_url,omitempty"`
	InterfaceType       string `json:"interface_type,omitempty"`
	Enabled             *bool  `json:"enabled,omitempty"`
	ModelID             string `json:"model_id,omitempty"`
	DescriptionLanguage string `json:"description_language,omitempty"`
	CustomInstructions  string `json:"custom_instructions,omitempty"`
}

// MarshalJSON keeps the old Go fields source-compatible. The original
// chunking contract inherited the KB overlap when zero, so a chunk-size-only
// call must not start pinning a zero overlap after a server upgrade.
func (o KnowledgeProcessOverrides) MarshalJSON() ([]byte, error) {
	type plain KnowledgeProcessOverrides
	if len(o.rawDecoded) > 0 {
		var base KnowledgeProcessOverrides
		if err := base.unmarshalDecoded(o.rawDecoded); err == nil {
			if reflect.DeepEqual(o.Chunking, base.Chunking) &&
				!reflect.DeepEqual(o.ChunkingConfig, base.ChunkingConfig) {
				o.Chunking = nil
			}
			if reflect.DeepEqual(o.Vision, base.Vision) && !reflect.DeepEqual(o.VLMConfig, base.VLMConfig) {
				o.Vision = nil
			}
			if reflect.DeepEqual(o.Audio, base.Audio) && !reflect.DeepEqual(o.ASRConfig, base.ASRConfig) {
				o.Audio = nil
			}
			if reflect.DeepEqual(o.Questions, base.Questions) &&
				!reflect.DeepEqual(o.QuestionGenerationConfig, base.QuestionGenerationConfig) {
				o.Questions = nil
			}
			if reflect.DeepEqual(o.Extraction, base.Extraction) &&
				!reflect.DeepEqual(o.ExtractConfig, base.ExtractConfig) {
				o.Extraction = nil
			}
		}
	}
	chunking := o.Chunking
	if c := o.ChunkingConfig; chunking == nil && c != nil {
		chunking = &DocumentChunking{
			ChunkSize: c.ChunkSize, Separators: c.Separators, ParserEngineRules: c.ParserEngineRules,
			ParentChunkSize: c.ParentChunkSize, ChildChunkSize: c.ChildChunkSize, Strategy: c.Strategy,
			Languages: c.Languages, TableMetadataInstructions: c.TableMetadataInstructions,
		}
		if c.ChunkOverlap != 0 {
			chunking.ChunkOverlap = &c.ChunkOverlap
		}
		if c.TokenLimit != 0 {
			chunking.TokenLimit = &c.TokenLimit
		}
		if c.EnableParentChild {
			chunking.EnableParentChild = &c.EnableParentChild
		}
	}
	o.Chunking = chunking
	if c := o.VLMConfig; o.Vision == nil && c != nil {
		o.Vision = &DocumentVision{ModelID: c.ModelID, Enabled: &c.Enabled}
	}
	if c := o.ASRConfig; o.Audio == nil && c != nil {
		o.Audio = &DocumentASR{Enabled: &c.Enabled, ModelID: c.ModelID, Language: c.Language}
	}
	if c := o.QuestionGenerationConfig; o.Questions == nil && c != nil {
		o.Questions = &DocumentQuestions{Enabled: &c.Enabled, QuestionCount: c.QuestionCount}
	}
	if c := o.ExtractConfig; o.Extraction == nil && c != nil {
		o.Extraction = &DocumentExtraction{
			Enabled: &c.Enabled, Text: c.Text, Tags: c.Tags, Nodes: c.Nodes, Relations: c.Relations,
		}
	}
	return json.Marshal(plain(o))
}

// UnmarshalJSON populates both the sparse per-document fields and the legacy
// KB-shaped struct fields so existing SDK callers keep working on read paths.
func (o *KnowledgeProcessOverrides) UnmarshalJSON(data []byte) error {
	if err := o.unmarshalDecoded(data); err != nil {
		return err
	}
	o.rawDecoded = append(json.RawMessage(nil), data...)
	return nil
}

func (o *KnowledgeProcessOverrides) unmarshalDecoded(data []byte) error {
	type plain KnowledgeProcessOverrides
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*o = KnowledgeProcessOverrides(p)
	if c := o.Chunking; c != nil {
		legacy := &ChunkingConfig{
			ChunkSize: c.ChunkSize, Separators: c.Separators, ParserEngineRules: c.ParserEngineRules,
			ParentChunkSize: c.ParentChunkSize, ChildChunkSize: c.ChildChunkSize, Strategy: c.Strategy,
			Languages: c.Languages, TableMetadataInstructions: c.TableMetadataInstructions,
		}
		if c.ChunkOverlap != nil {
			legacy.ChunkOverlap = *c.ChunkOverlap
		}
		if c.TokenLimit != nil {
			legacy.TokenLimit = *c.TokenLimit
		}
		if c.EnableParentChild != nil {
			legacy.EnableParentChild = *c.EnableParentChild
		}
		o.ChunkingConfig = legacy
	}
	if c := o.Vision; c != nil {
		legacy := &VLMConfig{ModelID: c.ModelID}
		if c.Enabled != nil {
			legacy.Enabled = *c.Enabled
		}
		o.VLMConfig = legacy
	}
	if c := o.Audio; c != nil {
		legacy := &ASRConfig{ModelID: c.ModelID, Language: c.Language}
		if c.Enabled != nil {
			legacy.Enabled = *c.Enabled
		}
		o.ASRConfig = legacy
	}
	if c := o.Questions; c != nil {
		legacy := &QuestionGenerationConfig{QuestionCount: c.QuestionCount}
		if c.Enabled != nil {
			legacy.Enabled = *c.Enabled
		}
		o.QuestionGenerationConfig = legacy
	}
	if c := o.Extraction; c != nil {
		legacy := &ExtractConfig{
			Text: c.Text, Tags: c.Tags, Nodes: c.Nodes, Relations: c.Relations,
		}
		if c.Enabled != nil {
			legacy.Enabled = *c.Enabled
		}
		o.ExtractConfig = legacy
	}
	return nil
}

// CreateKnowledgeFromFile creates a knowledge entry from a local file path
// Parameters:
//   - knowledgeBaseID: The ID of the knowledge base
//   - filePath: The local file path
//   - metadata: Optional metadata for the knowledge entry
//   - enableMultimodel: Optional flag to enable multimodal processing
//   - customFileName: Optional custom file name (useful for folder uploads with path)
//   - channel: Optional ingestion channel (e.g. "web", "api", "wechat"); empty defaults to "web"
//   - processConfig: Optional parse config overrides (serialized as process_config form field)
func (c *Client) CreateKnowledgeFromFile(ctx context.Context,
	knowledgeBaseID string, filePath string, metadata map[string]string, enableMultimodel *bool, customFileName string, channel string,
	processConfig *KnowledgeProcessOverrides,
) (*Knowledge, error) {
	// Open the local file
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	// Get file information
	fileInfo, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to get file information: %w", err)
	}

	// Create a multipart form writer
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", fileInfo.Name())
	if err != nil {
		return nil, fmt.Errorf("failed to create form file: %w", err)
	}

	// Copy file contents
	_, err = io.Copy(part, file)
	if err != nil {
		return nil, fmt.Errorf("failed to copy file content: %w", err)
	}

	// Add enable_multimodel field
	if enableMultimodel != nil {
		if err := writer.WriteField("enable_multimodel", strconv.FormatBool(*enableMultimodel)); err != nil {
			return nil, fmt.Errorf("failed to write enable_multimodel field: %w", err)
		}
	}

	// Add metadata to the request if provided
	if metadata != nil {
		metadataBytes, err := json.Marshal(metadata)
		if err != nil {
			return nil, fmt.Errorf("failed to serialize metadata: %w", err)
		}
		if err := writer.WriteField("metadata", string(metadataBytes)); err != nil {
			return nil, fmt.Errorf("failed to write metadata field: %w", err)
		}
	}

	// Add custom file name if provided
	if customFileName != "" {
		if err := writer.WriteField("fileName", customFileName); err != nil {
			return nil, fmt.Errorf("failed to write fileName field: %w", err)
		}
	}

	if channel != "" {
		if err := writer.WriteField("channel", channel); err != nil {
			return nil, fmt.Errorf("failed to write channel field: %w", err)
		}
	}

	if processConfig != nil {
		processConfigBytes, err := json.Marshal(processConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to serialize process_config: %w", err)
		}
		if err := writer.WriteField("process_config", string(processConfigBytes)); err != nil {
			return nil, fmt.Errorf("failed to write process_config field: %w", err)
		}
	}

	// Close the multipart writer
	err = writer.Close()
	if err != nil {
		return nil, fmt.Errorf("failed to close writer: %w", err)
	}

	// Construct the request with its completed buffer so net/http can replay it
	// after an authentication refresh or a redirect.
	path := fmt.Sprintf("/api/v1/knowledge-bases/%s/knowledge/file", knowledgeBaseID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.applyAuthHeaders(ctx, req)

	// Send the request
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	// Parse the response
	var response KnowledgeResponse
	if resp.StatusCode == http.StatusConflict {
		if err := decodeResponseBody(resp.Body, &response); err != nil {
			return nil, fmt.Errorf("failed to parse response: %w", err)
		}
		return &response.Data, ErrDuplicateFile
	} else if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}
	return &response.Data, nil
}

// CreateKnowledgeFromURLRequest contains the parameters for creating a knowledge entry from a URL.
// When FileName or FileType is provided (or the URL path has a known file extension such as .pdf/.docx/.doc/.txt/.md),
// the server automatically switches to file-download mode instead of web-page crawling.
// YouTube video links are imported from the video's captions (or ASR over its audio) instead;
// use CreateKnowledgeFromYouTube for playlist links or batches.
type CreateKnowledgeFromURLRequest struct {
	TagIDs []string `json:"tag_ids,omitempty"`

	// URL is the target URL (required)
	URL string `json:"url"`
	// FileName is the optional file name; used to hint file-download mode when URL has no extension
	FileName string `json:"file_name,omitempty"`
	// FileType is the optional file type (e.g. "pdf"); used to hint file-download mode
	FileType string `json:"file_type,omitempty"`
	// EnableMultimodel is the optional flag to enable multimodal processing
	EnableMultimodel *bool `json:"enable_multimodel,omitempty"`
	// Title is the optional title for the knowledge entry
	Title string `json:"title,omitempty"`
	// TagID is the optional tag ID to associate with the knowledge entry
	TagID string `json:"tag_id,omitempty"`
	// Channel identifies the ingestion channel (e.g. "web", "browser_extension", "api")
	Channel string `json:"channel,omitempty"`
	// ProcessConfig is optional per-upload parse config overrides (KnowledgeProcessOverrides).
	ProcessConfig *KnowledgeProcessOverrides `json:"process_config,omitempty"`
}

// CreateKnowledgeFromURL creates a knowledge entry from a URL.
// When req.FileName or req.FileType is provided (or the URL path has a known file extension),
// the server automatically switches to file-download mode instead of web-page crawling.
func (c *Client) CreateKnowledgeFromURL(
	ctx context.Context,
	knowledgeBaseID string,
	req CreateKnowledgeFromURLRequest,
) (*Knowledge, error) {
	path := fmt.Sprintf("/api/v1/knowledge-bases/%s/knowledge/url", knowledgeBaseID)

	reqBody := req
	if len(reqBody.TagIDs) == 0 && req.TagID != "" {
		reqBody.TagIDs = []string{req.TagID}
	}

	resp, err := c.doRequest(ctx, http.MethodPost, path, reqBody, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var response KnowledgeResponse
	if resp.StatusCode == http.StatusConflict {
		if err := decodeResponseBody(resp.Body, &response); err != nil {
			return nil, fmt.Errorf("failed to parse response: %w", err)
		}
		return &response.Data, ErrDuplicateURL
	} else if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// CreateKnowledgeFromYouTubeRequest contains the parameters for a batch YouTube import.
type CreateKnowledgeFromYouTubeRequest struct {
	// URLs are YouTube video and/or playlist links, at most 100 per request (required)
	URLs []string `json:"urls"`
	// FolderPath is the folder single videos are placed in; each playlist's videos go into a
	// subfolder named after the playlist. Empty means the knowledge base root.
	FolderPath string `json:"folder_path,omitempty"`
	// EnableMultimodel is the optional flag to enable multimodal processing
	EnableMultimodel *bool `json:"enable_multimodel,omitempty"`
	// TagIDs are optional tag IDs applied to every imported video
	TagIDs []string `json:"tag_ids,omitempty"`
	// Channel identifies the ingestion channel (e.g. "web", "api")
	Channel string `json:"channel,omitempty"`
	// ProcessConfig is optional per-upload parse config overrides applied to every video.
	ProcessConfig *KnowledgeProcessOverrides `json:"process_config,omitempty"`
}

// YouTubeImportItem describes a link or video that was skipped as a duplicate or failed.
type YouTubeImportItem struct {
	URL         string `json:"url"`
	VideoID     string `json:"video_id,omitempty"`
	Title       string `json:"title,omitempty"`
	KnowledgeID string `json:"knowledge_id,omitempty"`
	Error       string `json:"error,omitempty"`
}

// YouTubeImportPlaylist summarises one playlist link of a YouTube import.
type YouTubeImportPlaylist struct {
	URL        string `json:"url"`
	PlaylistID string `json:"playlist_id"`
	Title      string `json:"title"`
	// FolderPath is the folder this playlist's videos were placed in.
	FolderPath string `json:"folder_path"`
	// Videos is the number of importable videos taken from this playlist.
	Videos int `json:"videos"`
}

// YouTubeImportResult is the outcome of a batch YouTube import.
type YouTubeImportResult struct {
	// TotalVideos is the number of distinct videos considered.
	TotalVideos int `json:"total_videos"`
	// Truncated reports that the links exceeded the server's per-import video limit.
	Truncated  bool                    `json:"truncated"`
	Playlists  []YouTubeImportPlaylist `json:"playlists"`
	Created    []Knowledge             `json:"created"`
	Duplicates []YouTubeImportItem     `json:"duplicates"`
	Failed     []YouTubeImportItem     `json:"failed"`
}

// CreateKnowledgeFromYouTube queues one knowledge entry per distinct video across a batch of
// YouTube video and playlist links. Each video is processed asynchronously from its transcript;
// poll the created entries for parse status.
func (c *Client) CreateKnowledgeFromYouTube(
	ctx context.Context,
	knowledgeBaseID string,
	req CreateKnowledgeFromYouTubeRequest,
) (*YouTubeImportResult, error) {
	path := fmt.Sprintf("/api/v1/knowledge-bases/%s/knowledge/youtube", knowledgeBaseID)
	resp, err := c.doRequest(ctx, http.MethodPost, path, req, nil)
	if err != nil {
		return nil, err
	}

	var response struct {
		Success bool                `json:"success"`
		Data    YouTubeImportResult `json:"data"`
	}
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}
	return &response.Data, nil
}

// GetKnowledge retrieves a knowledge entry by its ID
func (c *Client) GetKnowledge(ctx context.Context, knowledgeID string) (*Knowledge, error) {
	path := fmt.Sprintf("/api/v1/knowledge/%s", knowledgeID)
	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}

	var response KnowledgeResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// GetKnowledgeBatch retrieves multiple knowledge entries by their IDs
func (c *Client) GetKnowledgeBatch(ctx context.Context, knowledgeIDs []string) ([]Knowledge, error) {
	path := "/api/v1/knowledge/batch"

	queryParams := url.Values{}
	for _, id := range knowledgeIDs {
		queryParams.Add("ids", id)
	}

	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, queryParams)
	if err != nil {
		return nil, err
	}

	var response KnowledgeBatchResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return response.Data, nil
}

// ListKnowledge lists knowledge entries in a knowledge base with pagination.
// For richer filtering (keyword, file type, parse status, source, time range)
// use ListKnowledgeWithFilter.
func (c *Client) ListKnowledge(ctx context.Context,
	knowledgeBaseID string,
	page int,
	pageSize int,
	tagID string,
) ([]Knowledge, int64, error) {
	return c.ListKnowledgeWithFilter(ctx, knowledgeBaseID, page, pageSize, KnowledgeListFilter{TagID: tagID})
}

// KnowledgeListFilter mirrors the server-side filters accepted by GET
// /api/v1/knowledge-bases/{id}/knowledge. Empty / zero fields are omitted from
// the request. FolderPath, when non-nil, selects a folder scope; the empty
// string means the knowledge base root. Omit FolderPath entirely for a flat
// listing across every folder.
type KnowledgeListFilter struct {
	// TagIDs matches any listed tag. When empty, TagID selects a single tag.
	TagIDs      []string
	TagID       string
	Keyword     string
	FileType    string
	ParseStatus string
	Source      string
	// StartTime / EndTime filter on knowledge updated_at. Zero values are skipped.
	// They are serialized in RFC3339 format.
	StartTime       time.Time
	EndTime         time.Time
	FolderPath      *string
	FolderRecursive bool
}

// ListKnowledgeWithFilter lists knowledge entries with the full filter surface.
func (c *Client) ListKnowledgeWithFilter(ctx context.Context,
	knowledgeBaseID string,
	page int,
	pageSize int,
	filter KnowledgeListFilter,
) ([]Knowledge, int64, error) {
	path := fmt.Sprintf("/api/v1/knowledge-bases/%s/knowledge", knowledgeBaseID)

	queryParams := url.Values{}
	queryParams.Add("page", strconv.Itoa(page))
	queryParams.Add("page_size", strconv.Itoa(pageSize))
	if len(filter.TagIDs) > 0 {
		queryParams.Set("tag_ids", strings.Join(filter.TagIDs, ","))
	} else if filter.TagID != "" {
		queryParams.Set("tag_ids", filter.TagID)
		queryParams.Set("tag_id", filter.TagID) // Older servers accept the singular filter.
	}
	if filter.Keyword != "" {
		queryParams.Add("keyword", filter.Keyword)
	}
	if filter.FileType != "" {
		queryParams.Add("file_type", filter.FileType)
	}
	if filter.ParseStatus != "" {
		queryParams.Add("parse_status", filter.ParseStatus)
	}
	if filter.Source != "" {
		queryParams.Add("source", filter.Source)
	}
	if !filter.StartTime.IsZero() {
		queryParams.Add("start_time", filter.StartTime.Format(time.RFC3339Nano))
	}
	if !filter.EndTime.IsZero() {
		queryParams.Add("end_time", filter.EndTime.Format(time.RFC3339Nano))
	}
	if filter.FolderPath != nil {
		queryParams.Add("folder_path", *filter.FolderPath)
		if filter.FolderRecursive {
			queryParams.Add("folder_recursive", "true")
		}
	}

	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, queryParams)
	if err != nil {
		return nil, 0, err
	}

	var response KnowledgeListResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, 0, err
	}

	return response.Data, response.Total, nil
}

// KnowledgeFolderNode is one node of the knowledge base folder tree.
type KnowledgeFolderNode struct {
	Path          string                 `json:"path"`
	Name          string                 `json:"name"`
	DocumentCount int64                  `json:"document_count"`
	TotalCount    int64                  `json:"total_count"`
	Children      []*KnowledgeFolderNode `json:"children,omitempty"`
}

// KnowledgeFolderTree is returned by ListKnowledgeFolders.
type KnowledgeFolderTree struct {
	RootDocumentCount  int64                  `json:"root_document_count"`
	TotalDocumentCount int64                  `json:"total_document_count"`
	Folders            []*KnowledgeFolderNode `json:"folders"`
}

// ListKnowledgeFolders returns the folder hierarchy of a knowledge base.
func (c *Client) ListKnowledgeFolders(ctx context.Context, knowledgeBaseID string) (*KnowledgeFolderTree, error) {
	path := fmt.Sprintf("/api/v1/knowledge-bases/%s/knowledge/folders", knowledgeBaseID)
	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}

	var response struct {
		Success bool                 `json:"success"`
		Data    *KnowledgeFolderTree `json:"data"`
	}
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}
	return response.Data, nil
}

// MoveKnowledgeToFolderRequest re-files knowledge entries under a folder path.
type MoveKnowledgeToFolderRequest struct {
	KBID       string   `json:"kb_id"`
	IDs        []string `json:"knowledge_ids"`
	FolderPath string   `json:"folder_path"`
}

// MoveKnowledgeToFolderResponse is the payload of POST /knowledge/folder.
type MoveKnowledgeToFolderResponse struct {
	MovedCount int64  `json:"moved_count"`
	FolderPath string `json:"folder_path"`
}

// MoveKnowledgeToFolder updates folder_path for the given knowledge entries.
// An empty FolderPath moves documents back to the knowledge base root.
func (c *Client) MoveKnowledgeToFolder(ctx context.Context, req *MoveKnowledgeToFolderRequest) (*MoveKnowledgeToFolderResponse, error) {
	resp, err := c.doRequest(ctx, http.MethodPost, "/api/v1/knowledge/folder", req, nil)
	if err != nil {
		return nil, err
	}

	var response struct {
		Success bool                           `json:"success"`
		Data    *MoveKnowledgeToFolderResponse `json:"data"`
	}
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}
	return response.Data, nil
}

// RenameKnowledgeFolderRequest moves a folder and its subtree to a new path.
type RenameKnowledgeFolderRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// RenameKnowledgeFolderResponse is the payload of PUT .../knowledge/folders.
type RenameKnowledgeFolderResponse struct {
	MovedCount int64  `json:"moved_count"`
	FolderPath string `json:"folder_path"`
}

// RenameKnowledgeFolder rewrites folder_path for a folder and every descendant.
func (c *Client) RenameKnowledgeFolder(
	ctx context.Context,
	knowledgeBaseID string,
	req *RenameKnowledgeFolderRequest,
) (*RenameKnowledgeFolderResponse, error) {
	path := fmt.Sprintf("/api/v1/knowledge-bases/%s/knowledge/folders", knowledgeBaseID)
	resp, err := c.doRequest(ctx, http.MethodPut, path, req, nil)
	if err != nil {
		return nil, err
	}

	var response struct {
		Success bool                           `json:"success"`
		Data    *RenameKnowledgeFolderResponse `json:"data"`
	}
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}
	return response.Data, nil
}

// DeleteKnowledge enqueues an asynchronous delete for the given knowledge entry.
// The server returns 200 once the task has been submitted; the actual deletion is
// performed by a background worker (same pipeline as BatchDeleteKnowledge).
func (c *Client) DeleteKnowledge(ctx context.Context, knowledgeID string) error {
	path := fmt.Sprintf("/api/v1/knowledge/%s", knowledgeID)
	resp, err := c.doRequest(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return err
	}

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message,omitempty"`
	}

	return parseResponse(resp, &response)
}

// DownloadKnowledgeFile downloads a knowledge file to the specified local path.
// The destination is replaced only after the download completes successfully.
// Failed downloads preserve an existing file and remove temporary data.
//
// Callers wanting more control (stream to stdout, validate filename before
// touching disk) should use OpenKnowledgeFile and io.Copy directly.
func (c *Client) DownloadKnowledgeFile(ctx context.Context, knowledgeID string, destPath string) error {
	_, body, err := c.OpenKnowledgeFile(ctx, knowledgeID)
	if err != nil {
		return err
	}
	defer body.Close()

	return saveDownloadedFile(body, destPath)
}

// OpenKnowledgeFile starts a download for the given knowledge entry and
// returns the server-suggested filename (parsed from Content-Disposition;
// empty when the server didn't send one) and a streaming reader for the
// body. Callers MUST Close the returned reader. The default ordinary-request
// timeout does not cut off the transfer; WithTimeout and context deadlines apply.
//
// Used by `weknora doc download` so the CLI can inspect the filename
// before opening the destination file — avoids streaming the full body
// to a temp file just to discover the request would have been rejected
// (overwrite without --force, missing --out for unnamed downloads, etc.).
func (c *Client) OpenKnowledgeFile(ctx context.Context, knowledgeID string) (string, io.ReadCloser, error) {
	path := fmt.Sprintf("/api/v1/knowledge/%s/download", knowledgeID)
	resp, err := c.doRequestStream(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return "", nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body := readErrorBody(resp.Body)
		_ = resp.Body.Close()
		return "", nil, newAPIError(resp.StatusCode, body)
	}
	filename := filenameFromContentDisposition(resp.Header.Get("Content-Disposition"))
	return filename, resp.Body, nil
}

// BatchDownloadKnowledgeRequest selects documents in one knowledge base for ZIP download.
type BatchDownloadKnowledgeRequest struct {
	IDs []string `json:"ids"`
}

// DownloadKnowledgeFiles downloads a ZIP of original files for the given
// knowledge IDs to destPath. Failed downloads preserve an existing file and
// remove temporary data.
func (c *Client) DownloadKnowledgeFiles(ctx context.Context, knowledgeBaseID string, ids []string, destPath string) error {
	_, body, err := c.OpenKnowledgeFilesArchive(ctx, knowledgeBaseID, ids)
	if err != nil {
		return err
	}
	defer body.Close()

	return saveDownloadedFile(body, destPath)
}

// OpenKnowledgeFilesArchive starts a batch download and returns the
// server-suggested ZIP filename and a streaming reader. Callers MUST Close
// the returned reader. The request uses the streaming HTTP client so the
// default 30s timeout does not cut off large archives.
func (c *Client) OpenKnowledgeFilesArchive(ctx context.Context, knowledgeBaseID string, ids []string) (string, io.ReadCloser, error) {
	path := fmt.Sprintf("/api/v1/knowledge-bases/%s/knowledge/batch-download", knowledgeBaseID)
	resp, err := c.doRequestStream(ctx, http.MethodPost, path, BatchDownloadKnowledgeRequest{IDs: ids}, nil)
	if err != nil {
		return "", nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body := readErrorBody(resp.Body)
		_ = resp.Body.Close()
		return "", nil, newAPIError(resp.StatusCode, body)
	}
	filename := filenameFromContentDisposition(resp.Header.Get("Content-Disposition"))
	return filename, resp.Body, nil
}

// filenameFromContentDisposition extracts the filename parameter from a
// Content-Disposition header. Returns "" on any parse failure or missing
// parameter — callers fall back to their own default in that case.
func filenameFromContentDisposition(h string) string {
	if h == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(h)
	if err != nil {
		return ""
	}
	return params["filename"]
}

func (c *Client) UpdateKnowledge(ctx context.Context, knowledge *Knowledge) error {
	path := fmt.Sprintf("/api/v1/knowledge/%s", knowledge.ID)

	resp, err := c.doRequest(ctx, http.MethodPut, path, knowledge, nil)
	if err != nil {
		return err
	}

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message,omitempty"`
	}

	return parseResponse(resp, &response)
}

// ReparseKnowledge triggers re-parsing of a knowledge entry
// This method deletes existing document content and re-parses the knowledge asynchronously.
// It's useful when you want to refresh the knowledge content with updated parsing configurations
// or when the original parsing failed and you want to retry.
//
// Parameters:
//   - ctx: Context for the request
//   - knowledgeID: The ID of the knowledge entry to reparse
//
// Returns:
//   - *Knowledge: The updated knowledge entry with status set to "pending"
//   - error: Error information if the request fails
//
// Example:
//
//	knowledge, err := client.ReparseKnowledge(ctx, "knowledge-id-123")
//	if err != nil {
//	    log.Fatalf("Failed to reparse knowledge: %v", err)
//	}
//	fmt.Printf("Knowledge reparse task submitted, status: %s\n", knowledge.ParseStatus)
func (c *Client) ReparseKnowledge(ctx context.Context, knowledgeID string) (*Knowledge, error) {
	return c.ReparseKnowledgeWithConfig(ctx, knowledgeID, nil)
}

// ReparseKnowledgeWithConfig retains document choices when config is nil.
// Pass &KnowledgeProcessOverrides{} to reset them or specify the desired set.
func (c *Client) ReparseKnowledgeWithConfig(
	ctx context.Context, knowledgeID string, config *KnowledgeProcessOverrides,
) (*Knowledge, error) {
	if knowledgeID == "" {
		return nil, fmt.Errorf("knowledge ID cannot be empty")
	}

	path := fmt.Sprintf("/api/v1/knowledge/%s/reparse", knowledgeID)
	var body any
	if config != nil {
		body = map[string]any{"process_config": config}
	}
	resp, err := c.doRequest(ctx, http.MethodPost, path, body, nil)
	if err != nil {
		return nil, err
	}

	var response KnowledgeResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// CancelKnowledgeParse cancels an in-progress knowledge parse.
// The server marks the knowledge as cancelled and best-effort dequeues
// any pending downstream tasks (multimodal, post-process, summary,
// question generation, graph extract) for the same knowledge ID. Any
// chunks/index already written are preserved; the user can re-trigger
// parsing later via ReparseKnowledge.
//
// Cancellable parse_status values:
//   - pending      — task has not started
//   - processing   — DocReader / chunking / embedding stage
//   - finalizing   — primary parse done, enrichment subtasks (summary,
//     question generation, graph extract) still running
//
// Returns an error when the knowledge is in a terminal state
// (completed, failed) or already being deleted.
//
// Parameters:
//   - ctx: Context for the request
//   - knowledgeID: The ID of the knowledge entry whose parse should be cancelled
//
// Returns:
//   - *Knowledge: The updated knowledge entry with status set to "cancelled"
//   - error: Error information if the request fails
//
// Example:
//
//	knowledge, err := client.CancelKnowledgeParse(ctx, "knowledge-id-123")
//	if err != nil {
//	    log.Fatalf("Failed to cancel parse: %v", err)
//	}
//	fmt.Printf("Knowledge parse cancelled, status: %s\n", knowledge.ParseStatus)
func (c *Client) CancelKnowledgeParse(ctx context.Context, knowledgeID string) (*Knowledge, error) {
	if knowledgeID == "" {
		return nil, fmt.Errorf("knowledge ID cannot be empty")
	}

	path := fmt.Sprintf("/api/v1/knowledge/%s/cancel-parse", knowledgeID)
	resp, err := c.doRequest(ctx, http.MethodPost, path, nil, nil)
	if err != nil {
		return nil, err
	}

	var response KnowledgeResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// KnowledgeSpanNode mirrors one node of the server's document-parsing trace
// tree (root → stage → subspan). Children carries nested subspans such as
// per-image multimodal calls or LLM generations under a stage.
type KnowledgeSpanNode struct {
	KnowledgeID  string                 `json:"knowledge_id"`
	Attempt      int                    `json:"attempt"`
	SpanID       string                 `json:"span_id"`
	ParentSpanID string                 `json:"parent_span_id,omitempty"`
	Name         string                 `json:"name"`
	Kind         string                 `json:"kind"`   // root / stage / subspan / generation
	Status       string                 `json:"status"` // pending / running / done / failed / skipped / cancelled
	Input        map[string]interface{} `json:"input,omitempty"`
	Output       map[string]interface{} `json:"output,omitempty"`
	Metadata     map[string]interface{} `json:"metadata,omitempty"`
	ErrorCode    string                 `json:"error_code,omitempty"`
	ErrorMessage string                 `json:"error_message,omitempty"`
	StartedAt    *time.Time             `json:"started_at,omitempty"`
	FinishedAt   *time.Time             `json:"finished_at,omitempty"`
	DurationMs   int64                  `json:"duration_ms,omitempty"`
	CreatedAt    time.Time              `json:"created_at"`
	UpdatedAt    time.Time              `json:"updated_at"`
	Children     []*KnowledgeSpanNode   `json:"children,omitempty"`
}

// KnowledgeSpanError describes the most recent failed span in a trace.
type KnowledgeSpanError struct {
	Stage      string     `json:"stage"`
	Code       string     `json:"code"`
	Message    string     `json:"message"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// KnowledgeProcessingTrace is the document-parsing trace for one parse
// attempt: a five-segment stage timeline (docreader, chunking, embedding,
// multimodal, postprocess) plus any subspans, with the current stage and
// last error surfaced for convenience.
type KnowledgeProcessingTrace struct {
	KnowledgeID    string              `json:"knowledge_id"`
	ParseStatus    string              `json:"parse_status"`
	CurrentAttempt int                 `json:"current_attempt"`
	CurrentStage   string              `json:"current_stage"`
	Trace          *KnowledgeSpanNode  `json:"trace"`
	LastError      *KnowledgeSpanError `json:"last_error,omitempty"`
}

type knowledgeProcessingTraceResponse struct {
	Success bool                     `json:"success"`
	Data    KnowledgeProcessingTrace `json:"data"`
}

// GetKnowledgeProcessingSpans fetches the document-parsing trace tree for a
// knowledge entry. The response always contains the five canonical stages;
// stages that have not produced rows yet are synthesized as "pending"
// placeholders so the timeline is stable to render.
//
// Parameters:
//   - ctx: Context for the request
//   - knowledgeID: The ID of the knowledge entry
//   - attempt: A specific parse attempt number; pass 0 for the latest attempt
//
// Returns:
//   - *KnowledgeProcessingTrace: The trace for the selected attempt
//   - error: Error information if the request fails
//
// Example:
//
//	trace, err := client.GetKnowledgeProcessingSpans(ctx, "knowledge-id-123", 0)
//	if err != nil {
//	    log.Fatalf("Failed to get parsing trace: %v", err)
//	}
//	fmt.Printf("parse_status=%s current_stage=%s\n", trace.ParseStatus, trace.CurrentStage)
func (c *Client) GetKnowledgeProcessingSpans(
	ctx context.Context, knowledgeID string, attempt int,
) (*KnowledgeProcessingTrace, error) {
	if knowledgeID == "" {
		return nil, fmt.Errorf("knowledge ID cannot be empty")
	}

	queryParams := url.Values{}
	if attempt > 0 {
		queryParams.Add("attempt", strconv.Itoa(attempt))
	}

	path := fmt.Sprintf("/api/v1/knowledge/%s/spans", knowledgeID)
	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, queryParams)
	if err != nil {
		return nil, err
	}

	var response knowledgeProcessingTraceResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// UpdateChunk updates a chunk's information
// Updates information for a specific chunk under a knowledge document
// Parameters:
//   - ctx: Context
//   - knowledgeID: Knowledge ID
//   - chunkID: Chunk ID
//   - request: Update request
//
// Returns:
//   - *Chunk: Updated chunk
//   - error: Error information
func (c *Client) UpdateImageInfo(ctx context.Context,
	knowledgeID string, chunkID string, request *UpdateImageInfoRequest,
) error {
	path := fmt.Sprintf("/api/v1/knowledge/image/%s/%s", knowledgeID, chunkID)
	resp, err := c.doRequest(ctx, http.MethodPut, path, request, nil)
	if err != nil {
		return err
	}

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message,omitempty"`
	}

	return parseResponse(resp, &response)
}

// CreateManualKnowledgeRequest contains the parameters for creating a manual Markdown knowledge entry.
type CreateManualKnowledgeRequest struct {
	// Status defaults to draft. Processing settings require "publish".
	Status        string                     `json:"status,omitempty"`
	ProcessConfig *KnowledgeProcessOverrides `json:"process_config,omitempty"`
	// TagIDs replaces TagID when nonempty. TagID remains supported for single-tag callers.
	TagIDs  []string `json:"tag_ids,omitempty"`
	Title   string   `json:"title"`
	Content string   `json:"content"`
	TagID   string   `json:"tag_id,omitempty"`
	Channel string   `json:"channel,omitempty"`
}

// UpdateManualKnowledgeRequest contains the parameters for updating a manual Markdown knowledge entry.
type UpdateManualKnowledgeRequest struct {
	// Status defaults to draft. Processing settings require "publish".
	Status        string                     `json:"status,omitempty"`
	ProcessConfig *KnowledgeProcessOverrides `json:"process_config,omitempty"`
	Title         string                     `json:"title,omitempty"`
	Content       string                     `json:"content,omitempty"`
}

// BatchUpdateKnowledgeTagsRequest sets tags on documents.
// Send Updates, or KnowledgeIDs together with TagIDs. An empty TagIDs clears
// the tags; omitting it while KnowledgeIDs is set is rejected.
type BatchUpdateKnowledgeTagsRequest struct {
	Updates      map[string]*string `json:"updates,omitempty"` // knowledge_id -> tag_id (nil to clear)
	KBID         string             `json:"kb_id,omitempty"`
	KnowledgeIDs []string           `json:"knowledge_ids,omitempty"`
	// Keep an explicit empty array on the wire; nil remains null and is rejected in the list form.
	TagIDs []string `json:"tag_ids"`
}

// MarshalJSON translates legacy single-tag updates to the server's tag arrays.
func (r BatchUpdateKnowledgeTagsRequest) MarshalJSON() ([]byte, error) {
	type requestAlias BatchUpdateKnowledgeTagsRequest
	updates := make(map[string][]string, len(r.Updates))
	for id, tag := range r.Updates {
		updates[id] = []string{}
		if tag != nil {
			updates[id] = []string{*tag}
		}
	}
	return json.Marshal(struct {
		requestAlias
		Updates map[string][]string `json:"updates,omitempty"`
	}{requestAlias: requestAlias(r), Updates: updates})
}

// CreateManualKnowledge creates a knowledge entry from manual Markdown content.
func (c *Client) CreateManualKnowledge(ctx context.Context, knowledgeBaseID string, request *CreateManualKnowledgeRequest) (*Knowledge, error) {
	if request != nil && request.ProcessConfig != nil &&
		!strings.EqualFold(strings.TrimSpace(request.Status), "publish") {
		return nil, errors.New("manual document processing settings require status publish")
	}
	path := fmt.Sprintf("/api/v1/knowledge-bases/%s/knowledge/manual", knowledgeBaseID)
	if request != nil {
		body := *request
		if len(body.TagIDs) == 0 && body.TagID != "" {
			body.TagIDs = []string{body.TagID}
		}
		request = &body
	}
	resp, err := c.doRequest(ctx, http.MethodPost, path, request, nil)
	if err != nil {
		return nil, err
	}

	var response KnowledgeResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// UpdateManualKnowledge updates a manual Markdown knowledge entry.
func (c *Client) UpdateManualKnowledge(ctx context.Context, knowledgeID string, request *UpdateManualKnowledgeRequest) (*Knowledge, error) {
	if request != nil && request.ProcessConfig != nil &&
		!strings.EqualFold(strings.TrimSpace(request.Status), "publish") {
		return nil, errors.New("manual document processing settings require status publish")
	}
	path := fmt.Sprintf("/api/v1/knowledge/manual/%s", knowledgeID)
	resp, err := c.doRequest(ctx, http.MethodPut, path, request, nil)
	if err != nil {
		return nil, err
	}

	var response KnowledgeResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// FilterKnowledgeResponse represents the response from filter knowledge API
type FilterKnowledgeResponse struct {
	Success bool        `json:"success"`
	Data    []Knowledge `json:"data"`
	HasMore bool        `json:"has_more"`
}

// FilterKnowledge searches/filters knowledge entries across knowledge bases
func (c *Client) FilterKnowledge(ctx context.Context, keyword string, offset, limit int, fileTypes []string, agentID string) ([]Knowledge, bool, error) {
	queryParams := url.Values{}
	if keyword != "" {
		queryParams.Set("keyword", keyword)
	}
	queryParams.Set("offset", strconv.Itoa(offset))
	queryParams.Set("limit", strconv.Itoa(limit))
	if len(fileTypes) > 0 {
		queryParams.Set("file_types", strings.Join(fileTypes, ","))
	}
	if agentID != "" {
		queryParams.Set("agent_id", agentID)
	}

	resp, err := c.doRequest(ctx, http.MethodGet, "/api/v1/knowledge/search", nil, queryParams)
	if err != nil {
		return nil, false, err
	}

	var response FilterKnowledgeResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, false, err
	}

	return response.Data, response.HasMore, nil
}

// MoveKnowledgeRequest contains the parameters for moving knowledge between KBs
type MoveKnowledgeRequest struct {
	KnowledgeIDs []string `json:"knowledge_ids"`
	SourceKBID   string   `json:"source_kb_id"`
	TargetKBID   string   `json:"target_kb_id"`
	Mode         string   `json:"mode"` // "reuse_vectors" or "reparse"
}

// MoveKnowledgeResponse represents the response from move knowledge API
type MoveKnowledgeResponse struct {
	TaskID         string `json:"task_id"`
	SourceKBID     string `json:"source_kb_id"`
	TargetKBID     string `json:"target_kb_id"`
	KnowledgeCount int    `json:"knowledge_count"`
	Message        string `json:"message"`
}

// MoveKnowledge moves knowledge items from one knowledge base to another (async task)
func (c *Client) MoveKnowledge(ctx context.Context, req *MoveKnowledgeRequest) (*MoveKnowledgeResponse, error) {
	resp, err := c.doRequest(ctx, http.MethodPost, "/api/v1/knowledge/move", req, nil)
	if err != nil {
		return nil, err
	}

	var result struct {
		Success bool                   `json:"success"`
		Data    *MoveKnowledgeResponse `json:"data"`
	}
	if err := parseResponse(resp, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

// KnowledgeMoveProgress represents the progress of a knowledge move task
type KnowledgeMoveProgress struct {
	SourceKBID string `json:"source_kb_id,omitempty"`
	TargetKBID string `json:"target_kb_id,omitempty"`
	Failed     int    `json:"failed"`
	CreatedAt  int64  `json:"created_at,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`

	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
	Total     int    `json:"total"`
	Processed int    `json:"processed"`
	Message   string `json:"message"`
	Error     string `json:"error,omitempty"`
}

// GetKnowledgeMoveProgress gets the progress of a knowledge move task
func (c *Client) GetKnowledgeMoveProgress(ctx context.Context, taskID string) (*KnowledgeMoveProgress, error) {
	path := fmt.Sprintf("/api/v1/knowledge/move/progress/%s", taskID)
	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}

	var result struct {
		Success bool                   `json:"success"`
		Data    *KnowledgeMoveProgress `json:"data"`
	}
	if err := parseResponse(resp, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

// PreviewKnowledgeFile returns the file content for inline preview.
// The caller is responsible for reading and closing the response body.
func (c *Client) PreviewKnowledgeFile(ctx context.Context, knowledgeID string) (*http.Response, error) {
	path := fmt.Sprintf("/api/v1/knowledge/%s/preview", knowledgeID)
	return c.doRequest(ctx, http.MethodGet, path, nil, nil)
}

// BatchUpdateKnowledgeTags batch updates knowledge tags.
// The updates map contains knowledge_id -> tag_id mappings. Set tag_id to nil to clear the tag.
func (c *Client) BatchUpdateKnowledgeTags(ctx context.Context, updates map[string]*string) error {
	request := &BatchUpdateKnowledgeTagsRequest{Updates: updates}
	resp, err := c.doRequest(ctx, http.MethodPut, "/api/v1/knowledge/tags", request, nil)
	if err != nil {
		return err
	}

	var batchResponse struct {
		Success bool   `json:"success"`
		Message string `json:"message,omitempty"`
	}

	return parseResponse(resp, &batchResponse)
}

// saveDownloadedFile replaces destPath only after a complete copy and close.
func saveDownloadedFile(body io.Reader, destPath string) error {
	destination, err := resolveDownloadPath(destPath)
	if err != nil {
		return fmt.Errorf("failed to resolve destination: %w", err)
	}
	out, err := os.CreateTemp(filepath.Dir(destination), "."+filepath.Base(destination)+"-*.part")
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	tempPath := out.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if info, statErr := os.Stat(destPath); statErr == nil {
		if err := out.Chmod(info.Mode().Perm()); err != nil {
			_ = out.Close()
			return fmt.Errorf("failed to preserve file permissions: %w", err)
		}
	}
	if _, err := io.Copy(out, body); err != nil {
		_ = out.Close()
		return fmt.Errorf("failed to copy response body: %w", err)
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, destination)
}

// resolveDownloadPath follows destination links, including links to a new file.
func resolveDownloadPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return filepath.Join(parent, filepath.Base(path)), nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return filepath.Join(parent, filepath.Base(path)), nil
	}
	target, err := os.Readlink(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(parent, target)
	}
	return resolveDownloadPath(target)
}
