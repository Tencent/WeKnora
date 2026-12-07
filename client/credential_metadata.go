package client

// CredentialFieldMetadata reports whether a credential is configured without
// exposing its value. The server may omit metadata based on caller visibility.
type CredentialFieldMetadata struct {
	Configured bool `json:"configured"`
}
