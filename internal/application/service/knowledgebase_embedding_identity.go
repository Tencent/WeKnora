package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/types"
)

// embeddingIdentityKey is a request-local reuse key, not an index revision or
// permission grant. Use the factory's configuration mapping so gateway routing,
// credentials, protocol overrides and input truncation participate in isolation.
// Never return the serialized configuration: callers log the resulting key.
func embeddingIdentityKey(model *types.Model, ownerTenantID uint64) (string, error) {
	if model == nil {
		return "", errors.New("embedding identity model is unavailable")
	}
	cfg := embedding.ConfigFromModel(model, model.Parameters.AppID, model.Parameters.AppSecret)
	// Equivalent model rows can still reuse an embedding. These fields govern
	// admission/accounting, not the provider's vector space.
	cfg.ModelID = ""
	cfg.MaxConcurrency = 0
	if len(cfg.ExtraConfig) == 0 {
		cfg.ExtraConfig = nil
	}
	if len(cfg.CustomHeaders) == 0 {
		cfg.CustomHeaders = nil
	}
	var credentialTenant uint64
	if cfg.Provider == providers.WeKnoraCloudID {
		// Its factory can fill missing signed credentials from the owning
		// tenant. Do not resolve credentials or instantiate a provider here.
		// Conservatively isolate these models across tenants, including rows
		// whose encrypted credential representations happen to be identical.
		credentialTenant = ownerTenantID
	}
	data, err := json.Marshal(struct {
		Config           embedding.Config `json:"config"`
		CredentialTenant uint64           `json:"credential_tenant,omitempty"`
	}{cfg, credentialTenant})
	if err != nil {
		// JSON errors may include custom marshaler data from Spec.Compat.
		return "", errors.New("embedding identity configuration cannot be encoded")
	}
	sum := sha256.Sum256(data)
	return "embedding:v2:" + hex.EncodeToString(sum[:]), nil
}
