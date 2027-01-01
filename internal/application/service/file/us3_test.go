package file

import (
	"strings"
	"testing"
)

func TestResolveUS3Endpoint(t *testing.T) {
	tests := []struct {
		name         string
		endpoint     string
		region       string
		wantEndpoint string
		wantRegion   string
		wantErr      bool
	}{
		{
			name:         "endpoint derived from region",
			region:       "cn-bj",
			wantEndpoint: "https://s3-cn-bj.ufileos.com",
			wantRegion:   "cn-bj",
		},
		{
			name:         "region is lowercased",
			region:       "CN-SH2",
			wantEndpoint: "https://s3-cn-sh2.ufileos.com",
			wantRegion:   "cn-sh2",
		},
		{
			name:         "bare host gets a scheme",
			endpoint:     "s3-hk.ufileos.com",
			region:       "hk",
			wantEndpoint: "https://s3-hk.ufileos.com",
			wantRegion:   "hk",
		},
		{
			name:         "explicit internal endpoint is kept",
			endpoint:     "http://internal.s3-cn-bj.ufileos.com/",
			region:       "cn-bj",
			wantEndpoint: "http://internal.s3-cn-bj.ufileos.com",
			wantRegion:   "cn-bj",
		},
		{
			name:    "empty endpoint and region",
			wantErr: true,
		},
		{
			name:    "region with dot cannot smuggle a host",
			region:  "cn-bj.evil.example/x",
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			endpoint, region, err := ResolveUS3Endpoint(tc.endpoint, tc.region)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ResolveUS3Endpoint(%q, %q) = %q, want error", tc.endpoint, tc.region, endpoint)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveUS3Endpoint(%q, %q) error = %v", tc.endpoint, tc.region, err)
			}
			if endpoint != tc.wantEndpoint || region != tc.wantRegion {
				t.Fatalf("ResolveUS3Endpoint(%q, %q) = (%q, %q), want (%q, %q)",
					tc.endpoint, tc.region, endpoint, region, tc.wantEndpoint, tc.wantRegion)
			}
		})
	}
}

func TestUS3PathsUseTheirOwnScheme(t *testing.T) {
	// Endpoint left empty on purpose: endpoint SSRF validation resolves DNS,
	// which unit tests must not depend on. Scheme handling is endpoint-agnostic.
	svc, err := newS3ClientWithScheme(
		"", "ak", "sk", "sandclaw", "cn-bj", "weknora/", true, us3Scheme,
	)
	if err != nil {
		t.Fatalf("newS3ClientWithScheme() error = %v", err)
	}

	path := svc.path("weknora/1/k/x.pdf")
	if want := "us3://sandclaw/weknora/1/k/x.pdf"; path != want {
		t.Fatalf("path() = %q, want %q", path, want)
	}
	if key, err := svc.parseS3FilePath(path); err != nil || key != "weknora/1/k/x.pdf" {
		t.Fatalf("parseS3FilePath(%q) = (%q, %v)", path, key, err)
	}
	if _, err := svc.parseS3FilePath("s3://sandclaw/weknora/1/k/x.pdf"); err == nil {
		t.Fatal("a plain s3:// path must not be accepted by the US3 service")
	}

	// The wrapper written by the resource catalog must still resolve.
	wrapped := "storage://backend-id/" + path
	if key, err := svc.parseS3FilePath(wrapped); err != nil || key != "weknora/1/k/x.pdf" {
		t.Fatalf("parseS3FilePath(%q) = (%q, %v)", wrapped, key, err)
	}
}

func TestS3ServiceKeepsS3Scheme(t *testing.T) {
	svc, err := newS3Client("", "ak", "sk", "bucket", "us-east-1", "", true)
	if err != nil {
		t.Fatalf("newS3Client() error = %v", err)
	}
	if path := svc.path("k/x.pdf"); !strings.HasPrefix(path, "s3://bucket/") {
		t.Fatalf("path() = %q, want s3:// prefix", path)
	}
}
