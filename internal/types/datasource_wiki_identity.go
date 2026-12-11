package types

// WikiPublishedIdentity remembers an existing source-owned document identity.
// It is not a revision checkpoint or permission to read the document.
type WikiPublishedIdentity struct {
	ExternalID string
	ResourceID string
	ObjType    string
	ObjToken   string
}
