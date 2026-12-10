package types

// Metadata access is not evidence of content export/download permission.
type DataSourceResourceAccessCheck struct {
	Index            int    `json:"index"`
	MetadataVerified bool   `json:"metadata_verified"`
	ContentAccess    string `json:"content_access"`
	Code             string `json:"code,omitempty"`
	Message          string `json:"message,omitempty"`
}

type DataSourceResourceAccessReport struct {
	Checks              []DataSourceResourceAccessCheck `json:"checks"`
	AllMetadataVerified bool                            `json:"all_metadata_verified"`
}
