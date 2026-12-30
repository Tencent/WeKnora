package types

import "time"

// SystemKnowledgeUsageQuery selects the platform-wide knowledge usage report
// for SystemAdmin. From/To are inclusive calendar days in Location.
type SystemKnowledgeUsageQuery struct {
	From     time.Time
	To       time.Time
	Location *time.Location
	TenantID uint64
	Search   string
	Sort     string
	Page     int
	PageSize int
}

// KnowledgeUsageKBOverview is the repository-level aggregate for one live
// knowledge base before the service computes derived fields and pagination.
type KnowledgeUsageKBOverview struct {
	TenantID          uint64
	TenantName        string
	KnowledgeBaseID   string
	KnowledgeBaseName string
	DocumentTotal     int
	ZeroUsageTotal    int
	RetrieveRequests  int
	RetrieveChunkHits int
	CitedAnswers      int
	CitedChunks       int
	LastUsedAt        *time.Time
}

// KnowledgeUsageWorkspaceOption is a workspace choice for the report filter.
type KnowledgeUsageWorkspaceOption struct {
	TenantID   uint64 `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
}

// SystemKnowledgeUsageSummary is the aggregate over every knowledge base that
// matches the active filters (before pagination).
type SystemKnowledgeUsageSummary struct {
	WorkspaceCount      int `json:"workspace_count"`
	KnowledgeBaseCount  int `json:"knowledge_base_count"`
	DocumentTotal       int `json:"document_total"`
	ActiveDocumentTotal int `json:"active_document_total"`
	ZeroUsageTotal      int `json:"zero_usage_total"`
	RetrieveRequests    int `json:"retrieve_requests"`
	RetrieveChunkHits   int `json:"retrieve_chunk_hits"`
	CitedAnswers        int `json:"cited_answers"`
	CitedChunks         int `json:"cited_chunks"`
}

// SystemKnowledgeUsageKBRow is one knowledge-base row in the admin report.
type SystemKnowledgeUsageKBRow struct {
	TenantID            uint64     `json:"tenant_id"`
	TenantName          string     `json:"tenant_name"`
	KnowledgeBaseID     string     `json:"knowledge_base_id"`
	KnowledgeBaseName   string     `json:"knowledge_base_name"`
	DocumentTotal       int        `json:"document_total"`
	ActiveDocumentTotal int        `json:"active_document_total"`
	ZeroUsageTotal      int        `json:"zero_usage_total"`
	RetrieveRequests    int        `json:"retrieve_requests"`
	RetrieveChunkHits   int        `json:"retrieve_chunk_hits"`
	CitedAnswers        int        `json:"cited_answers"`
	CitedChunks         int        `json:"cited_chunks"`
	LastUsedAt          *time.Time `json:"last_used_at,omitempty"`
}

// SystemKnowledgeUsageOverviewResponse is the body of GET
// /system/admin/knowledge-usage.
type SystemKnowledgeUsageOverviewResponse struct {
	Timezone   string                          `json:"timezone"`
	From       string                          `json:"from"`
	To         string                          `json:"to"`
	Summary    SystemKnowledgeUsageSummary     `json:"summary"`
	Workspaces []KnowledgeUsageWorkspaceOption `json:"workspaces"`
	Items      []SystemKnowledgeUsageKBRow     `json:"items"`
	Total      int                             `json:"total"`
	Page       int                             `json:"page"`
	PageSize   int                             `json:"page_size"`
}

// SystemKnowledgeUsageDetailResponse is the body of GET
// /system/admin/knowledge-usage/:kb_id. It flattens the ordinary KB stats and
// adds the owner workspace and KB names for the admin drilldown header.
type SystemKnowledgeUsageDetailResponse struct {
	KnowledgeUsageStatsResponse
	TenantID          uint64 `json:"tenant_id"`
	TenantName        string `json:"tenant_name,omitempty"`
	KnowledgeBaseName string `json:"knowledge_base_name,omitempty"`
}
