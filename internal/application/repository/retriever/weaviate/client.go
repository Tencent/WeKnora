package weaviate

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	sdk "github.com/weaviate/weaviate-go-client/v5/weaviate"
	wgrpc "github.com/weaviate/weaviate-go-client/v5/weaviate/grpc"
)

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
	if utils.IsSSRFWhitelisted(host) {
		return addr, nil
	}
	if err := utils.CheckDialWhitelistOnly(host); err != nil {
		return "", err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return "", err
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("no addresses for Weaviate gRPC host")
	}
	for _, ip := range ips {
		if !utils.IsPublicIP(ip.IP) {
			return "", fmt.Errorf("restricted Weaviate gRPC address")
		}
	}
	return net.JoinHostPort(ips[0].IP.String(), port), nil
}
