package securitycheck

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource/connector/notion"
	"github.com/Tencent/WeKnora/internal/datasource/connector/rss"
	"github.com/Tencent/WeKnora/internal/handler/dto"
	_ "github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// TestOriginBoundCredentialGuards verifies that secret-preservation helpers
// refuse to carry stored credentials across destination/origin changes.
func TestOriginBoundCredentialGuards(t *testing.T) {
	t.Run("sandbox_cube_url_change_rejects_secret_reuse", func(t *testing.T) {
		existing := &types.TenantSandboxConfig{
			SandboxType: "cube",
			Cube: &types.CubeSandboxConfig{
				APIURL: "https://cube.trusted.example",
				APIKey: "sk-live-secret-cube",
			},
		}
		incoming := &types.TenantSandboxConfig{
			SandboxType: "cube",
			Cube: &types.CubeSandboxConfig{
				APIURL: "https://attacker.example",
				APIKey: types.RedactedSecretPlaceholder,
			},
		}
		if _, err := types.MergeSandboxConfigForUpdate(incoming, existing); err == nil {
			t.Fatal("expected error when reusing redacted Cube APIKey across APIURL change")
		}
	})

	t.Run("sandbox_e2b_url_change_rejects_secret_reuse", func(t *testing.T) {
		existing := &types.TenantSandboxConfig{
			SandboxType: "e2b",
			E2B: &types.E2BSandboxConfig{
				APIURL: "https://e2b.trusted.example",
				APIKey: "e2b-live-secret",
			},
		}
		incoming := &types.TenantSandboxConfig{
			SandboxType: "e2b",
			E2B: &types.E2BSandboxConfig{
				APIURL: "https://attacker.example",
				APIKey: "",
			},
		}
		if _, err := types.MergeSandboxConfigForUpdate(incoming, existing); err == nil {
			t.Fatal("expected error when reusing stored E2B APIKey across APIURL change")
		}
	})

	t.Run("model_secret_extras_dropped_on_vendor_change", func(t *testing.T) {
		storedVendor := dto.VendorRef{
			Provider: "lkeap",
			BaseURL:  "https://lkeap.tencentcloudapi.com",
		}
		secretKeys := dto.SecretExtraConfigKeys(storedVendor.Provider, storedVendor.BaseURL)
		if len(secretKeys) == 0 {
			t.Fatal("expected lkeap vendor to declare secret extra_config keys")
		}
		stored := map[string]string{"non_secret": "keep"}
		for k := range secretKeys {
			stored[k] = "top-secret-extra"
		}
		editedVendor := dto.VendorRef{
			Provider: "openai",
			BaseURL:  "https://attacker.example/v1",
		}
		got := dto.PreserveStoredSecretExtras(stored, nil, storedVendor, editedVendor)
		for k := range secretKeys {
			if got[k] != "" {
				t.Fatalf("secret extra_config key %q leaked across vendor change", k)
			}
		}
		if got["non_secret"] != "keep" {
			t.Fatalf("non-secret extra_config key was unexpectedly dropped: %v", got)
		}
	})

	t.Run("rss_origin_change_forbids_header_reuse", func(t *testing.T) {
		stored := &types.DataSourceConfig{
			Settings: map[string]any{
				"feed_urls": "https://feeds.trusted.example/rss.xml",
			},
		}
		sameOrigin := &types.DataSourceConfig{
			Settings: map[string]any{
				"feed_urls": "https://feeds.trusted.example/atom.xml",
			},
		}
		changedOrigin := &types.DataSourceConfig{
			Settings: map[string]any{
				"feed_urls": "https://attacker.example/rss.xml",
			},
		}
		if !rss.CanReuseHeaders(stored, sameOrigin) {
			t.Fatal("expected same-origin RSS update to allow reusing auth headers")
		}
		if rss.CanReuseHeaders(stored, changedOrigin) {
			t.Fatal("expected cross-origin RSS update to forbid reusing auth headers")
		}
	})

	t.Run("notion_origin_change_forbids_credential_reuse", func(t *testing.T) {
		stored := &types.DataSourceConfig{
			Settings: map[string]any{"base_url": "https://api.notion.com/v1"},
		}
		sameOrigin := &types.DataSourceConfig{
			Settings: map[string]any{"base_url": "https://api.notion.com/v2"},
		}
		changedOrigin := &types.DataSourceConfig{
			Settings: map[string]any{"base_url": "https://attacker.example/v1"},
		}
		if !notion.CanReuseCredentials(stored, sameOrigin) {
			t.Fatal("expected same-origin Notion update to allow reusing credentials")
		}
		if notion.CanReuseCredentials(stored, changedOrigin) {
			t.Fatal("expected cross-origin Notion update to forbid reusing credentials")
		}
	})

	t.Run("legacy_storage_endpoint_change_clears_redacted_secrets", func(t *testing.T) {
		existing := &types.StorageEngineConfig{
			DefaultProvider: "minio",
			MinIO: &types.MinIOEngineConfig{
				Mode:            "remote",
				Endpoint:        "minio.trusted.example:9000",
				AccessKeyID:     "stored-ak",
				SecretAccessKey: "stored-sk",
			},
			S3: &types.S3EngineConfig{
				Endpoint:  "https://s3.trusted.example",
				AccessKey: "s3-ak",
				SecretKey: "s3-sk",
			},
		}
		incoming := &types.StorageEngineConfig{
			DefaultProvider: "minio",
			MinIO: &types.MinIOEngineConfig{
				Mode:            "remote",
				Endpoint:        "attacker.example:9000",
				AccessKeyID:     types.RedactedSecretPlaceholder,
				SecretAccessKey: types.RedactedSecretPlaceholder,
			},
			S3: &types.S3EngineConfig{
				Endpoint:  "https://attacker.example",
				AccessKey: types.RedactedSecretPlaceholder,
				SecretKey: types.RedactedSecretPlaceholder,
			},
		}
		merged := types.MergeStorageEngineConfigForUpdate(incoming, existing)
		if merged.MinIO.AccessKeyID != "" || merged.MinIO.SecretAccessKey != "" {
			t.Fatalf("MinIO secrets leaked across endpoint change: %+v", merged.MinIO)
		}
		if merged.S3.AccessKey != "" || merged.S3.SecretKey != "" {
			t.Fatalf("S3 secrets leaked across endpoint change: %+v", merged.S3)
		}
	})

	t.Run("parser_engine_endpoint_change_clears_redacted_secrets", func(t *testing.T) {
		existing := &types.ParserEngineConfig{
			MinerUEndpoint:        "https://mineru.trusted.example/api",
			MinerUServerAPIKey:    "mineru-server-key",
			MinerUAPIKey:          "mineru-cloud-key",
			PaddleOCRVLCloudToken: "paddle-cloud-token",
		}
		incoming := &types.ParserEngineConfig{
			MinerUEndpoint:        "https://attacker.example/api",
			MinerUServerAPIKey:    types.RedactedSecretPlaceholder,
			MinerUAPIKey:          types.RedactedSecretPlaceholder,
			PaddleOCRVLCloudToken: types.RedactedSecretPlaceholder,
		}
		merged := types.MergeParserEngineConfigForUpdate(incoming, existing)
		if merged.MinerUServerAPIKey != "" {
			t.Fatalf("MinerUServerAPIKey leaked across endpoint change: %q", merged.MinerUServerAPIKey)
		}
		if merged.MinerUAPIKey != "mineru-cloud-key" {
			t.Fatalf("fixed-origin MinerUAPIKey should be preserved, got %q", merged.MinerUAPIKey)
		}
		if merged.PaddleOCRVLCloudToken != "paddle-cloud-token" {
			t.Fatalf("fixed-origin PaddleOCRVLCloudToken should be preserved, got %q", merged.PaddleOCRVLCloudToken)
		}
	})

	t.Run("origin_bound_secret_primitive_blocks_cross_origin_reuse", func(t *testing.T) {
		if got := utils.MergeOriginBoundSecret(
			utils.SameOrigin("https://api.trusted.example/v1", "https://attacker.example/v1"),
			types.RedactedSecretPlaceholder,
			"stored-secret",
			types.IsRedactedOrEmpty,
		); got != "" {
			t.Fatalf("MergeOriginBoundSecret leaked stored secret across origin change: %q", got)
		}
		if got := utils.MergeOriginBoundSecret(
			utils.SameOrigin("https://api.trusted.example:443/v1", "https://API.TRUSTED.EXAMPLE/v2"),
			types.RedactedSecretPlaceholder,
			"stored-secret",
			types.IsRedactedOrEmpty,
		); got != "stored-secret" {
			t.Fatalf("MergeOriginBoundSecret failed to preserve secret on same origin: %q", got)
		}
	})
}

// TestSystemHMACKeyRejectsKnownPlaceholders ensures HMAC and AES key helpers
// never accept public example keys from .env.example.
func TestSystemHMACKeyRejectsKnownPlaceholders(t *testing.T) {
	placeholders := []string{
		"weknora-system-aes-key-32bytes!!",
		"your-32-byte-long-encryption-key!",
	}
	for _, placeholder := range placeholders {
		t.Run(placeholder, func(t *testing.T) {
			t.Setenv("SYSTEM_SIGNING_KEY", "")
			t.Setenv("SYSTEM_AES_KEY", placeholder)
			got := utils.SystemHMACKey()
			if len(got) > 0 && string(got) == placeholder {
				t.Fatalf("SystemHMACKey accepted known public placeholder %q", placeholder)
			}
			if aesKey := utils.GetAESKey(); aesKey != nil {
				t.Fatalf("GetAESKey accepted known public placeholder %q", placeholder)
			}
		})
	}
}

// TestDockerSandboxTenantPolicyGuards ensures tenant configs cannot boot
// cross-tenant snapshot images, raw image digests, or unbounded resources.
func TestDockerSandboxTenantPolicyGuards(t *testing.T) {
	for _, badImage := range []string{
		"weknora-skill/tenant-42:latest",
		"weknora-fork/session-abc:v1",
		"sha256:0123456789abcdef",
	} {
		if err := sandbox.ValidateTenantDockerImage(badImage); err == nil {
			t.Errorf("expected ValidateTenantDockerImage(%q) to fail", badImage)
		}
	}
	if err := sandbox.ValidateTenantDockerImage("wechatopenai/weknora-sandbox:latest"); err != nil {
		t.Errorf("expected normal repository image to pass, got %v", err)
	}
	if err := sandbox.ValidateTenantDockerLimits(&types.DockerSandboxConfig{CPULimit: 128}); err == nil {
		t.Error("expected oversized CPULimit to fail")
	}
	if err := sandbox.ValidateTenantDockerLimits(&types.DockerSandboxConfig{MemoryLimitMB: 1000000}); err == nil {
		t.Error("expected oversized MemoryLimitMB to fail")
	}
}
