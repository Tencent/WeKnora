package file

import (
	"context"
	"io"
	"mime/multipart"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type catalogStub struct {
	resource  *types.StoredResource
	ref       string
	grantTTLs []time.Duration
}

func (c *catalogStub) Register(
	_ context.Context,
	tenantID uint64,
	physicalPath string,
	meta interfaces.ResourceRegistration,
) (string, error) {
	c.resource = &types.StoredResource{
		ID:           "resource-1",
		Handle:       "AbCdEfGhIjKlMnOpQrStUv",
		TenantID:     tenantID,
		PhysicalPath: physicalPath,
		OriginalName: meta.OriginalName,
	}
	c.ref = types.BuildResourcePath(c.resource.Handle)
	return c.ref, nil
}

func (c *catalogStub) Resolve(_ context.Context, _ string) (*types.StoredResource, error) {
	return c.resource, nil
}

// ReuseByContentHash never hits in this stub: these tests exercise reference
// shape and resolution, not payload deduplication.
func (c *catalogStub) ReuseByContentHash(context.Context, uint64, string) (string, bool, error) {
	return "", false, nil
}

func (c *catalogStub) ResolvePath(_ context.Context, value string) (string, *types.StoredResource, error) {
	if value == c.ref {
		return c.resource.PhysicalPath, c.resource, nil
	}
	return value, nil, nil
}
func (c *catalogStub) Bind(context.Context, string, string, string, string) error { return nil }
func (c *catalogStub) MarkDeleted(context.Context, string) error                  { return nil }

func (c *catalogStub) Release(context.Context, string, string, string) (int64, error) {
	return 0, nil
}

func (c *catalogStub) ListReferencesByOwner(context.Context, string, ...string) ([]string, error) {
	return nil, nil
}

func (c *catalogStub) CreateAccessGrant(_ context.Context, _ string, ttl time.Duration) (string, error) {
	c.grantTTLs = append(c.grantTTLs, ttl)
	return "GrantTokenAbCdEfGhIjKl", nil
}

func (c *catalogStub) ResolveAccessGrant(context.Context, string) (*types.StoredResource, error) {
	return c.resource, nil
}

type physicalFileStub struct {
	savedPath string
	readPath  string
}

func (s *physicalFileStub) CheckConnectivity(context.Context) error { return nil }
func (s *physicalFileStub) SaveFile(context.Context, *multipart.FileHeader, uint64, string) (string, error) {
	return "", nil
}

func (s *physicalFileStub) SaveBytes(context.Context, []byte, uint64, string, bool) (string, error) {
	return s.savedPath, nil
}

func (s *physicalFileStub) GetFile(_ context.Context, path string) (io.ReadCloser, error) {
	s.readPath = path
	return io.NopCloser(strings.NewReader("body")), nil
}
func (s *physicalFileStub) GetFileURL(context.Context, string) (string, error) { return "", nil }
func (s *physicalFileStub) DeleteFile(context.Context, string) error           { return nil }
func (s *physicalFileStub) CopyFile(context.Context, string, uint64, string) (string, error) {
	return "", nil
}

func TestResourceCatalogFileServiceReturnsReferenceAndResolvesReads(t *testing.T) {
	inner := &physicalFileStub{savedPath: "local://7/exports/a.png"}
	catalog := &catalogStub{}
	svc := NewResourceCatalogFileService(inner, catalog)

	ref, err := svc.SaveBytes(context.Background(), []byte("image"), 7, "a.png", false)
	require.NoError(t, err)
	require.Equal(t, "resource://AbCdEfGhIjKlMnOpQrStUv", ref)
	reader, err := svc.GetFile(context.Background(), ref)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	require.Equal(t, inner.savedPath, inner.readPath)
}

func TestResourceCatalogFileServiceReturnsShortExternalGrantURL(t *testing.T) {
	t.Setenv("WEKNORA_RESOURCE_GRANT_TTL", "")
	t.Setenv("APP_EXTERNAL_URL", "https://weknora.example.com/")
	inner := &physicalFileStub{savedPath: "local://7/exports/a.png"}
	catalog := &catalogStub{}
	svc := NewResourceCatalogFileService(inner, catalog)

	ref, err := svc.SaveBytes(context.Background(), []byte("image"), 7, "a.png", false)
	require.NoError(t, err)
	externalURL, err := svc.GetFileURL(context.Background(), ref)
	require.NoError(t, err)
	require.Equal(t, "https://weknora.example.com/r/GrantTokenAbCdEfGhIjKl", externalURL)
}

func TestResourceCatalogFileServiceExternalGrantTTL(t *testing.T) {
	t.Setenv("APP_EXTERNAL_URL", "https://weknora.example.com/")
	ctx := context.Background()
	inner := &physicalFileStub{savedPath: "local://7/exports/a.png"}
	catalog := &catalogStub{}
	svc := NewResourceCatalogFileService(inner, catalog)
	ref, err := svc.SaveBytes(ctx, []byte("image"), 7, "a.png", false)
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		value string
		want  time.Duration
	}{
		{name: "default", want: 2 * time.Hour},
		{name: "seven_days", value: "168h", want: 168 * time.Hour},
		{name: "mixed_units", value: "1h30m", want: 90 * time.Minute},
		{name: "malformed", value: "7d"},
		{name: "zero", value: "0s"},
		{name: "negative", value: "-1h"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WEKNORA_RESOURCE_GRANT_TTL", tc.value)
			before := len(catalog.grantTTLs)
			url, err := svc.GetFileURL(ctx, ref)
			if tc.want == 0 {
				require.ErrorContains(t, err, "WEKNORA_RESOURCE_GRANT_TTL")
				require.Empty(t, url)
				require.Len(t, catalog.grantTTLs, before)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "https://weknora.example.com/r/GrantTokenAbCdEfGhIjKl", url)
			require.Equal(t, []time.Duration{tc.want}, catalog.grantTTLs[before:])
		})
	}
}
