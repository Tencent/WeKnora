package weaviate

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	sdk "github.com/weaviate/weaviate-go-client/v5/weaviate"
	wgrpc "github.com/weaviate/weaviate-go-client/v5/weaviate/grpc"
)

// NewEnvClient resolves endpoints from the deployment only. Use a private
// transport with no redirects, so its trust cannot transfer to another host.
func NewEnvClient() (*sdk.Client, error) {
	store := types.FindEnvVectorStore("weaviate", os.Getenv, "__env_weaviate__")
	config := store.ConnectionConfig
	host, grpcAddress := config.WeaviateEndpoints()
	for _, endpoint := range []string{host, grpcAddress} {
		name, _, err := net.SplitHostPort(endpoint)
		if err != nil {
			name = endpoint
		}
		if err := utils.CheckSSRFWhitelistOnly(name); err != nil {
			return nil, err
		}
	}
	scheme := config.Scheme
	if scheme == "" {
		scheme = "http"
	}
	cfg := sdk.Config{
		Host: host, Scheme: scheme,
		GrpcConfig: &wgrpc.Config{Host: grpcAddress},
		ConnectionClient: &http.Client{
			Transport:     &http.Transport{},
			Timeout:       utils.DefaultSSRFSafeHTTPClientConfig().Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	key := strings.TrimSpace(config.APIKey)
	if strings.EqualFold(strings.TrimSpace(os.Getenv("WEAVIATE_AUTH_ENABLED")), "true") && key != "" {
		cfg.Headers = map[string]string{"Authorization": "Bearer " + key}
	}
	return sdk.NewClient(cfg)
}

// NewClient builds the same client for connection probes and the live engine.
// Callers validate both effective endpoints against the vector store policy.
func NewClient(ctx context.Context, config types.ConnectionConfig) (*sdk.Client, error) {
	host, grpcAddress := config.WeaviateEndpoints()
	target, err := grpcTarget(ctx, grpcAddress)
	if err != nil {
		return nil, err
	}
	scheme := config.Scheme
	if scheme == "" {
		scheme = "http"
	}
	httpConfig := utils.DefaultSSRFSafeHTTPClientConfig()
	httpConfig.SameOriginRedirectsOnly = config.APIKey != ""
	cfg := sdk.Config{
		Host:             host,
		Scheme:           scheme,
		ConnectionClient: utils.NewSSRFSafeHTTPClient(httpConfig),
		GrpcConfig:       &wgrpc.Config{Host: target},
	}
	if config.APIKey != "" {
		// The SDK forbids AuthConfig together with a custom HTTP client.
		// Its API key auth supplies the same bearer header to both transports.
		cfg.Headers = map[string]string{"Authorization": "Bearer " + config.APIKey}
	}
	return sdk.NewClient(cfg)
}

// The SDK accepts a gRPC address but no custom dialer. Pin public names to
// a checked address, leaving explicitly trusted service names to the SDK.
func grpcTarget(ctx context.Context, addr string) (string, error) {
	if !strings.Contains(addr, ":") {
		addr = net.JoinHostPort(addr, "80") // SDK default for unsecured gRPC
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return "", fmt.Errorf("invalid Weaviate gRPC address")
	}
	if utils.IsSSRFWhitelistedByName(host) {
		return addr, nil
	}
	if err := utils.CheckDialWhitelistOnly(host); err != nil {
		return "", err
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return "", err
	}
	if err := utils.ValidateSSRFResolvedIPs(host, port, ips); err != nil {
		return "", fmt.Errorf("invalid Weaviate gRPC target: %w", err)
	}
	return net.JoinHostPort(ips[0].String(), port), nil
}
