package types

// OrdinarySinkReceipt is persisted as an ordinary_sink TaskPendingOp. It is
// created by the owning sync generation, never from a connector-provided flag.
type OrdinarySinkReceipt struct {
	TenantID        uint64 `json:"tenant_id"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
	DataSourceID    string `json:"datasource_id"`
	ExternalID      string `json:"external_id"`
	KnowledgeID     string `json:"knowledge_id"`
	PreviousID      string `json:"previous_id"`
}

// SourceSinkOwner supplies deletion ownership without claiming that its source
// revision was accepted. Connectors must still fetch/compare their own version.
type SourceSinkOwner struct {
	ExternalID string
	ResourceID string
}
