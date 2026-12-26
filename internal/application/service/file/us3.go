package file

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	// us3Scheme keeps US3 objects distinguishable from AWS S3 objects in the
	// same workspace, even though both are served by the same client.
	us3Scheme = "us3://"
	// us3EndpointSuffix is the public endpoint suffix UCloud documents for
	// every region: s3-<region>.ufileos.com. Internal endpoints use the same
	// shape with an "internal." prefix and must be set explicitly.
	us3EndpointSuffix = ".ufileos.com"
)

// us3RegionPattern restricts regions to the documented codes (cn-bj, cn-sh2,
// hk, ge-fra, ...) so a region value can never inject a different host into
// the derived endpoint.
var us3RegionPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`)

// ResolveUS3Endpoint normalizes the operator input into a base endpoint.
// An empty endpoint is derived from the region; a bare host gets https://.
// UCloud US3 implements signature V4 only, which aws-sdk-go-v2 already uses,
// so the shared S3 client is a faithful US3 client as well.
func ResolveUS3Endpoint(endpoint, region string) (resolvedEndpoint, resolvedRegion string, err error) {
	region = strings.ToLower(strings.TrimSpace(region))
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		if region == "" {
			return "", "", fmt.Errorf("US3 region is required when endpoint is empty")
		}
		if !us3RegionPattern.MatchString(region) {
			return "", "", fmt.Errorf("invalid US3 region %q", region)
		}
		return "https://s3-" + region + us3EndpointSuffix, region, nil
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	parsed, parseErr := url.Parse(endpoint)
	if parseErr != nil || parsed.Host == "" {
		return "", "", fmt.Errorf("invalid US3 endpoint %q", endpoint)
	}
	return strings.TrimRight(endpoint, "/"), region, nil
}

// NewUS3FileService creates a UCloud US3 file service and ensures the bucket
// exists. US3 supports both path-style and virtual-hosted-style addressing;
// path-style is the default because HTTPS is only available per-region in
// virtual-hosted style.
func NewUS3FileService(endpoint, region, accessKey, secretKey, bucketName, pathPrefix string, forcePathStyle bool) (interfaces.FileService, error) {
	resolvedEndpoint, resolvedRegion, err := ResolveUS3Endpoint(endpoint, region)
	if err != nil {
		return nil, err
	}
	svc, err := newS3ClientWithScheme(resolvedEndpoint, accessKey, secretKey, bucketName, resolvedRegion, pathPrefix, forcePathStyle, us3Scheme)
	if err != nil {
		return nil, err
	}
	if err := ensureS3Bucket(svc); err != nil {
		return nil, err
	}
	return svc, nil
}

// CheckUS3Connectivity tests US3 connectivity using the provided credentials.
// It is a read-only probe: the bucket is never created from here.
func CheckUS3Connectivity(ctx context.Context, endpoint, region, accessKey, secretKey, bucketName string, forcePathStyle bool) error {
	resolvedEndpoint, resolvedRegion, err := ResolveUS3Endpoint(endpoint, region)
	if err != nil {
		return err
	}
	svc, err := newS3ClientWithScheme(resolvedEndpoint, accessKey, secretKey, bucketName, resolvedRegion, "", forcePathStyle, us3Scheme)
	if err != nil {
		return err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return svc.CheckConnectivity(checkCtx)
}
