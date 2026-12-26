package runtime

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/Tencent/WeKnora/internal/models"
	"github.com/Tencent/WeKnora/internal/models/api/dashscopedecision"
	"github.com/Tencent/WeKnora/internal/models/internal/configcopy"
	"github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/types"
)

func resolveDecision(ref Ref, vendor *Provider) (*Resolved, error) {
	if vendor.ID != providers.AliyunID {
		return nil, fmt.Errorf("decision models require the aliyun provider")
	}
	if ref.Override != nil || strings.TrimSpace(ref.Extra[models.ExtraAPI]) != "" {
		return nil, fmt.Errorf("decision models use the System One protocol")
	}
	endpoint, err := url.Parse(strings.TrimSpace(ref.BaseURL))
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return nil, fmt.Errorf("decision models require an explicit System One workspace URL")
	}
	switch strings.TrimRight(endpoint.Path, "/") {
	case "", "/compatible-mode", "/compatible-mode/v1", dashscopedecision.Path:
		endpoint.Path = dashscopedecision.Path
		endpoint.RawPath = ""
	default:
		return nil, fmt.Errorf("invalid System One workspace URL path")
	}
	remoteModel := strings.TrimSpace(ref.Extra[models.ExtraRemoteModelName])
	if remoteModel == "" {
		remoteModel = strings.TrimSpace(ref.Model)
	}
	if remoteModel == "" {
		return nil, fmt.Errorf("decision model name is required")
	}
	return &Resolved{
		Vendor:      configcopy.Clone(vendor.Definition),
		Spec:        models.ModelSpec{ID: ref.Model, Type: types.ModelTypeDecision, Input: []string{"text"}},
		BaseURL:     endpoint.String(),
		RemoteModel: remoteModel,
	}, nil
}
