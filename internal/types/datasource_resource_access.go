package types

// DataSourceResourceAccessCheck records metadata access, which is not evidence
// of content export/download permission.
type DataSourceResourceAccessCheck struct {
	Index            int    `json:"index"`
	MetadataVerified bool   `json:"metadata_verified"`
	ContentAccess    string `json:"content_access"`
	Code             string `json:"code,omitempty"`
	Message          string `json:"message,omitempty"`
}

// DataSourceResourceAccessReport contains read-only checks for selected resources.
type DataSourceResourceAccessReport struct {
	Checks              []DataSourceResourceAccessCheck `json:"checks"`
	AllMetadataVerified bool                            `json:"all_metadata_verified"`
}
