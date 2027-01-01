package types

import (
	"errors"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/utils"
)

// WebSearchConfigForResponse returns a copy safe for HTTP responses.
// When maskSecrets is true, api_key is omitted and a configured proxy_url
// is replaced with RedactedSecretPlaceholder.
func WebSearchConfigForResponse(cfg *WebSearchConfig, maskSecrets bool) *WebSearchConfig {
	if cfg == nil {
		return nil
	}
	out := *EffectiveWebSearchConfig(cfg)
	if !maskSecrets {
		return &out
	}
	out.APIKey = ""
	if strings.TrimSpace(out.ProxyURL) != "" {
		out.ProxyURL = RedactedSecretPlaceholder
	}
	return &out
}

// ParserEngineConfigForResponse returns a copy with secret fields redacted
// when maskSecrets is true.
func ParserEngineConfigForResponse(cfg *ParserEngineConfig, maskSecrets bool) *ParserEngineConfig {
	if cfg == nil {
		return nil
	}
	out := *cfg
	if !maskSecrets {
		return &out
	}
	if out.MinerUAPIKey != "" {
		out.MinerUAPIKey = RedactedSecretPlaceholder
	}
	if out.MinerUServerAPIKey != "" {
		out.MinerUServerAPIKey = RedactedSecretPlaceholder
	}
	if out.PaddleOCRVLCloudToken != "" {
		out.PaddleOCRVLCloudToken = RedactedSecretPlaceholder
	}
	return &out
}

// StorageEngineConfigForResponse returns a copy with provider secret fields
// redacted when maskSecrets is true.
func StorageEngineConfigForResponse(cfg *StorageEngineConfig, maskSecrets bool) *StorageEngineConfig {
	if cfg == nil {
		return nil
	}
	out := *cfg
	if !maskSecrets {
		return &out
	}
	if out.MinIO != nil {
		minio := *out.MinIO
		if minio.AccessKeyID != "" {
			minio.AccessKeyID = RedactedSecretPlaceholder
		}
		if minio.SecretAccessKey != "" {
			minio.SecretAccessKey = RedactedSecretPlaceholder
		}
		out.MinIO = &minio
	}
	if out.COS != nil {
		cos := *out.COS
		if cos.SecretID != "" {
			cos.SecretID = RedactedSecretPlaceholder
		}
		if cos.SecretKey != "" {
			cos.SecretKey = RedactedSecretPlaceholder
		}
		out.COS = &cos
	}
	if out.TOS != nil {
		tos := *out.TOS
		if tos.AccessKey != "" {
			tos.AccessKey = RedactedSecretPlaceholder
		}
		if tos.SecretKey != "" {
			tos.SecretKey = RedactedSecretPlaceholder
		}
		out.TOS = &tos
	}
	if out.S3 != nil {
		s3 := *out.S3
		if s3.AccessKey != "" {
			s3.AccessKey = RedactedSecretPlaceholder
		}
		if s3.SecretKey != "" {
			s3.SecretKey = RedactedSecretPlaceholder
		}
		out.S3 = &s3
	}
	if out.OSS != nil {
		oss := *out.OSS
		if oss.AccessKey != "" {
			oss.AccessKey = RedactedSecretPlaceholder
		}
		if oss.SecretKey != "" {
			oss.SecretKey = RedactedSecretPlaceholder
		}
		out.OSS = &oss
	}
	if out.KS3 != nil {
		ks3 := *out.KS3
		if ks3.AccessKey != "" {
			ks3.AccessKey = RedactedSecretPlaceholder
		}
		if ks3.SecretKey != "" {
			ks3.SecretKey = RedactedSecretPlaceholder
		}
		out.KS3 = &ks3
	}
	if out.OBS != nil {
		obs := *out.OBS
		if obs.AccessKey != "" {
			obs.AccessKey = RedactedSecretPlaceholder
		}
		if obs.SecretKey != "" {
			obs.SecretKey = RedactedSecretPlaceholder
		}
		out.OBS = &obs
	}
	if out.US3 != nil {
		us3 := *out.US3
		if us3.AccessKey != "" {
			us3.AccessKey = RedactedSecretPlaceholder
		}
		if us3.SecretKey != "" {
			us3.SecretKey = RedactedSecretPlaceholder
		}
		out.US3 = &us3
	}
	return &out
}

// CredentialsConfigForResponse returns a copy with app_secret redacted when
// maskSecrets is true.
func CredentialsConfigForResponse(cfg *CredentialsConfig, maskSecrets bool) *CredentialsConfig {
	if cfg == nil {
		return nil
	}
	out := *cfg
	if !maskSecrets {
		return &out
	}
	if out.WeKnoraCloud != nil {
		cloud := *out.WeKnoraCloud
		if cloud.AppSecret != "" {
			cloud.AppSecret = RedactedSecretPlaceholder
		}
		out.WeKnoraCloud = &cloud
	}
	return &out
}

// MergeWebSearchConfigForUpdate applies preserve semantics to secret fields on
// tenant KV PUT.
func MergeWebSearchConfigForUpdate(incoming, existing *WebSearchConfig) *WebSearchConfig {
	out := *EffectiveWebSearchConfig(incoming)
	var prev WebSearchConfig
	if existing != nil {
		prev = *EffectiveWebSearchConfig(existing)
	}
	out.APIKey = PreserveIfRedacted(out.APIKey, prev.APIKey)
	out.ProxyURL = PreserveIfRedacted(out.ProxyURL, prev.ProxyURL)
	return &out
}

// MergeParserEngineConfigForUpdate applies preserve semantics to secret fields
// on tenant KV PUT.
func MergeParserEngineConfigForUpdate(incoming, existing *ParserEngineConfig) *ParserEngineConfig {
	if incoming == nil {
		return nil
	}
	out := *incoming
	var prev ParserEngineConfig
	if existing != nil {
		prev = *existing
	}
	out.MinerUAPIKey = PreserveIfRedacted(out.MinerUAPIKey, prev.MinerUAPIKey)
	// Only the self-hosted key is sent to the configurable endpoint. A
	// destination change (origin or path) must not silently reuse it on either
	// check or save.
	out.MinerUServerAPIKey = utils.MergeOriginBoundSecret(
		utils.SameEndpoint(prev.MinerUEndpoint, out.MinerUEndpoint),
		out.MinerUServerAPIKey,
		prev.MinerUServerAPIKey,
		IsRedactedOrEmpty,
	)
	out.PaddleOCRVLCloudToken = PreserveIfRedacted(out.PaddleOCRVLCloudToken, prev.PaddleOCRVLCloudToken)
	// Chat attachment parser rules are configured per agent; preserve any legacy
	// tenant-level rules when the settings UI omits this field on engine updates.
	if incoming.ChatParserEngineRules == nil && existing != nil {
		out.ChatParserEngineRules = existing.ChatParserEngineRules
	}
	return &out
}

func storageEndpointUnchanged(prev, next string) bool {
	return utils.SameOrigin(prev, next)
}

// MergeStorageEngineConfigForUpdate applies preserve semantics to provider
// secret fields on tenant KV PUT. Stored credentials are never preserved across
// endpoint/origin changes to prevent credential redirection.
func MergeStorageEngineConfigForUpdate(incoming, existing *StorageEngineConfig) *StorageEngineConfig {
	if incoming == nil {
		return nil
	}
	out := *incoming
	if out.MinIO != nil {
		minio := *out.MinIO
		var prev MinIOEngineConfig
		if existing != nil && existing.MinIO != nil {
			prev = *existing.MinIO
		}
		if storageEndpointUnchanged(prev.Endpoint, minio.Endpoint) &&
			strings.EqualFold(strings.TrimSpace(prev.Mode), strings.TrimSpace(minio.Mode)) {
			minio.AccessKeyID = PreserveIfRedacted(minio.AccessKeyID, prev.AccessKeyID)
			minio.SecretAccessKey = PreserveIfRedacted(minio.SecretAccessKey, prev.SecretAccessKey)
		} else {
			if IsRedactedOrEmpty(minio.AccessKeyID) {
				minio.AccessKeyID = ""
			}
			if IsRedactedOrEmpty(minio.SecretAccessKey) {
				minio.SecretAccessKey = ""
			}
		}
		out.MinIO = &minio
	}
	if out.COS != nil {
		cos := *out.COS
		var prev COSEngineConfig
		if existing != nil && existing.COS != nil {
			prev = *existing.COS
		}
		if strings.EqualFold(strings.TrimSpace(prev.Region), strings.TrimSpace(cos.Region)) &&
			strings.TrimSpace(prev.AppID) == strings.TrimSpace(cos.AppID) {
			cos.SecretID = PreserveIfRedacted(cos.SecretID, prev.SecretID)
			cos.SecretKey = PreserveIfRedacted(cos.SecretKey, prev.SecretKey)
		} else {
			if IsRedactedOrEmpty(cos.SecretID) {
				cos.SecretID = ""
			}
			if IsRedactedOrEmpty(cos.SecretKey) {
				cos.SecretKey = ""
			}
		}
		out.COS = &cos
	}
	if out.TOS != nil {
		tos := *out.TOS
		var prev TOSEngineConfig
		if existing != nil && existing.TOS != nil {
			prev = *existing.TOS
		}
		if storageEndpointUnchanged(prev.Endpoint, tos.Endpoint) {
			tos.AccessKey = PreserveIfRedacted(tos.AccessKey, prev.AccessKey)
			tos.SecretKey = PreserveIfRedacted(tos.SecretKey, prev.SecretKey)
		} else {
			if IsRedactedOrEmpty(tos.AccessKey) {
				tos.AccessKey = ""
			}
			if IsRedactedOrEmpty(tos.SecretKey) {
				tos.SecretKey = ""
			}
		}
		out.TOS = &tos
	}
	if out.S3 != nil {
		s3 := *out.S3
		var prev S3EngineConfig
		if existing != nil && existing.S3 != nil {
			prev = *existing.S3
		}
		// Empty S3 credentials intentionally switch authentication to the AWS
		// default credential chain. Only the response placeholder means "keep
		// the stored value"; treating empty as preserve makes it impossible to
		// migrate an existing static AK/SK configuration to IAM roles.
		if storageEndpointUnchanged(prev.Endpoint, s3.Endpoint) {
			if s3.AccessKey == RedactedSecretPlaceholder {
				s3.AccessKey = prev.AccessKey
			}
			if s3.SecretKey == RedactedSecretPlaceholder {
				s3.SecretKey = prev.SecretKey
			}
		} else {
			if s3.AccessKey == RedactedSecretPlaceholder {
				s3.AccessKey = ""
			}
			if s3.SecretKey == RedactedSecretPlaceholder {
				s3.SecretKey = ""
			}
		}
		out.S3 = &s3
	}
	if out.OSS != nil {
		oss := *out.OSS
		var prev OSSEngineConfig
		if existing != nil && existing.OSS != nil {
			prev = *existing.OSS
		}
		if storageEndpointUnchanged(prev.Endpoint, oss.Endpoint) {
			oss.AccessKey = PreserveIfRedacted(oss.AccessKey, prev.AccessKey)
			oss.SecretKey = PreserveIfRedacted(oss.SecretKey, prev.SecretKey)
		} else {
			if IsRedactedOrEmpty(oss.AccessKey) {
				oss.AccessKey = ""
			}
			if IsRedactedOrEmpty(oss.SecretKey) {
				oss.SecretKey = ""
			}
		}
		out.OSS = &oss
	}
	if out.KS3 != nil {
		ks3 := *out.KS3
		var prev KS3EngineConfig
		if existing != nil && existing.KS3 != nil {
			prev = *existing.KS3
		}
		if storageEndpointUnchanged(prev.Endpoint, ks3.Endpoint) {
			ks3.AccessKey = PreserveIfRedacted(ks3.AccessKey, prev.AccessKey)
			ks3.SecretKey = PreserveIfRedacted(ks3.SecretKey, prev.SecretKey)
		} else {
			if IsRedactedOrEmpty(ks3.AccessKey) {
				ks3.AccessKey = ""
			}
			if IsRedactedOrEmpty(ks3.SecretKey) {
				ks3.SecretKey = ""
			}
		}
		out.KS3 = &ks3
	}
	if out.OBS != nil {
		obs := *out.OBS
		var prev OBSEngineConfig
		if existing != nil && existing.OBS != nil {
			prev = *existing.OBS
		}
		if storageEndpointUnchanged(prev.Endpoint, obs.Endpoint) {
			obs.AccessKey = PreserveIfRedacted(obs.AccessKey, prev.AccessKey)
			obs.SecretKey = PreserveIfRedacted(obs.SecretKey, prev.SecretKey)
		} else {
			if IsRedactedOrEmpty(obs.AccessKey) {
				obs.AccessKey = ""
			}
			if IsRedactedOrEmpty(obs.SecretKey) {
				obs.SecretKey = ""
			}
		}
		out.OBS = &obs
	}
	if out.US3 != nil {
		us3 := *out.US3
		var prev US3EngineConfig
		if existing != nil && existing.US3 != nil {
			prev = *existing.US3
		}
		us3.AccessKey = PreserveIfRedacted(us3.AccessKey, prev.AccessKey)
		us3.SecretKey = PreserveIfRedacted(us3.SecretKey, prev.SecretKey)
		out.US3 = &us3
	}
	return &out
}

// SandboxConfigForResponse returns a copy of cfg safe to serialize into an API
// response. When maskSecrets is true every secret-bearing field is replaced
// with RedactedSecretPlaceholder. Unset secrets stay empty so the UI can tell
// "configured" apart from "not configured".
func SandboxConfigForResponse(cfg *TenantSandboxConfig, maskSecrets bool) *TenantSandboxConfig {
	if cfg == nil {
		return nil
	}
	out := *cfg
	if !maskSecrets {
		return &out
	}
	if out.Cube != nil {
		cube := *out.Cube
		if cube.APIKey != "" {
			cube.APIKey = RedactedSecretPlaceholder
		}
		out.Cube = &cube
	}
	if out.E2B != nil {
		e2b := *out.E2B
		if e2b.APIKey != "" {
			e2b.APIKey = RedactedSecretPlaceholder
		}
		out.E2B = &e2b
	}
	// EnvVars values are encrypted at rest and may hold credentials, so they
	// are masked as a class rather than by name.
	if len(out.EnvVars) > 0 {
		envVars := make(map[string]string, len(out.EnvVars))
		for name, value := range out.EnvVars {
			if value != "" {
				value = RedactedSecretPlaceholder
			}
			envVars[name] = value
		}
		out.EnvVars = envVars
	}
	// Injected headers carry credentials, so they are masked as a class the
	// same way EnvVars values are.
	if out.Network != nil {
		out.Network = out.Network.CloneWithSecrets(func(value string) string {
			if value == "" {
				return ""
			}
			return RedactedSecretPlaceholder
		})
	}
	return &out
}

// Include inactive providers too. Switching one on later must never revive
// a key copied to a different destination while that provider was inactive.
type sandboxDestinations struct {
	backend                        string
	cubeAPI, cubeProxy, cubeDomain string
	e2bAPI, e2bProxy, e2bDomain    string
	dockerHost, dockerTLS          string
	private                        bool
}

func destinationsOf(c *TenantSandboxConfig) sandboxDestinations {
	d := sandboxDestinations{backend: c.SandboxType, private: c.AllowPrivateEndpoints}
	if v := c.Cube; v != nil {
		d.cubeAPI, d.cubeProxy, d.cubeDomain = v.APIURL, v.ProxyURL, v.SandboxDomain
	}
	if v := c.E2B; v != nil {
		d.e2bAPI, d.e2bProxy, d.e2bDomain = v.APIURL, v.ProxyURL, v.SandboxDomain
	}
	if v := c.Docker; v != nil {
		d.dockerHost, d.dockerTLS = v.Host, v.TLSCertPath
	}
	return d
}

// MergeSandboxConfigForUpdate resolves redacted placeholders in incoming
// against the currently stored config, so a client that never received the
// real secret can submit the rest of the form without wiping it. Pointers
// the editor does not own (SkillImage, VolumeMount) are kept from existing.
func MergeSandboxConfigForUpdate(incoming, existing *TenantSandboxConfig) (*TenantSandboxConfig, error) {
	if incoming == nil {
		return nil, nil
	}
	out := *incoming
	changed := existing != nil && destinationsOf(incoming) != destinationsOf(existing)
	var mergeErr error
	resolve := func(value, prev string) string {
		if !IsRedactedOrEmpty(value) {
			return value
		}
		if (changed && prev != "") || (value == RedactedSecretPlaceholder && prev == "") {
			mergeErr = errors.New(
				"re-enter sandbox secrets after changing their destination or when no matching secret exists",
			)
			return ""
		}
		return prev
	}

	if out.Cube != nil {
		cube := *out.Cube
		var prev CubeSandboxConfig
		if existing != nil && existing.Cube != nil {
			prev = *existing.Cube
		}
		cube.APIKey = resolve(cube.APIKey, prev.APIKey)
		out.Cube = &cube
	}
	if out.E2B != nil {
		e2b := *out.E2B
		var prev E2BSandboxConfig
		if existing != nil && existing.E2B != nil {
			prev = *existing.E2B
		}
		e2b.APIKey = resolve(e2b.APIKey, prev.APIKey)
		out.E2B = &e2b
	}
	// Only keys present in incoming survive: deleting a row in the UI must
	// actually remove the variable rather than silently restore it.
	if len(out.EnvVars) > 0 {
		envVars := make(map[string]string, len(out.EnvVars))
		for name, value := range out.EnvVars {
			prev := ""
			if existing != nil {
				prev = existing.EnvVars[name]
			}
			envVars[name] = resolve(value, prev)
		}
		out.EnvVars = envVars
	}

	// Network is an editor-owned field, so incoming decides its shape; only
	// the credential values fall back to what is stored. Unlike SkillImage,
	// omitting it clears it — the admin deleting every rule must stick.
	if out.Network != nil {
		var prev *SandboxNetworkPolicy
		if existing != nil {
			prev = existing.Network
		}
		out.Network = mergeNetworkPolicyForUpdate(out.Network, prev, resolve)
	}

	if mergeErr != nil {
		return nil, mergeErr
	}

	// SkillImage and VolumeMount are owned by the install / volume paths, not
	// by the sandbox settings form. The editor rebuilds the payload without
	// either field, so copying incoming as-is would wipe a live snapshot on
	// every runtime save and leave sessions booting the base template while the
	// skill rows still claim ready. Reading them from the stored row instead —
	// and clearing when there is no stored row — also means a crafted PUT can
	// neither plant nor wipe a pointer.
	out.SkillImage = nil
	out.VolumeMount = nil
	if existing != nil {
		if existing.SkillImage != nil {
			image := *existing.SkillImage
			out.SkillImage = &image
		}
		if existing.VolumeMount != nil {
			mount := *existing.VolumeMount
			out.VolumeMount = &mount
		}
		// The runtime form omits skill_rollout. An empty incoming value must
		// not reset a saved "new_session" choice; the skills panel sends the
		// explicit next_turn token when the admin switches back.
		if strings.TrimSpace(out.SkillRollout) == "" {
			out.SkillRollout = existing.SkillRollout
		}
		// The runtime form may omit the allocation policy. Only an explicit
		// "session" switches a user config back.
		if strings.TrimSpace(out.AllocationMode) == "" {
			out.AllocationMode = existing.AllocationMode
		}
		// 0 is indistinguishable from an omitted field here, so it keeps the
		// stored value. Returning to the default means sending 7 explicitly.
		if out.UserSandboxEmptyRetentionDays == 0 {
			out.UserSandboxEmptyRetentionDays = existing.UserSandboxEmptyRetentionDays
		}
	}

	return &out, nil
}

// Only carry injected secrets across identical request scopes. In particular,
// a rule name can be kept while changing its host or broadening its path.
func mergeNetworkPolicyForUpdate(
	incoming, existing *SandboxNetworkPolicy,
	resolve func(string, string) string,
) *SandboxNetworkPolicy {
	out := incoming.CloneWithSecrets(func(value string) string { return value })
	out.AllowPublicInbound = false
	if existing == nil {
		existing = &SandboxNetworkPolicy{}
	}
	for i, rule := range out.CubeRules {
		for j, inject := range rule.Inject {
			prev := ""
			for _, old := range existing.CubeRules {
				if old.Host != rule.Host || old.SNI != rule.SNI || old.Path != rule.Path ||
					old.Scheme != rule.Scheme || old.Deny != rule.Deny || old.Audit != rule.Audit ||
					!slices.Equal(old.Methods, rule.Methods) {
					continue
				}
				for _, h := range old.Inject {
					if h.Format == inject.Format &&
						networkSecretKey(old.Name, h.Header) == networkSecretKey(rule.Name, inject.Header) {
						prev = h.Secret
					}
				}
			}
			out.CubeRules[i].Inject[j].Secret = resolve(inject.Secret, prev)
		}
	}
	storedE2B := make(map[string]string)
	for _, rule := range existing.E2BHostRules {
		for name, value := range rule.Headers {
			storedE2B[networkSecretKey(rule.Host, name)] = value
		}
	}
	for i, rule := range out.E2BHostRules {
		for name, value := range rule.Headers {
			prev := storedE2B[networkSecretKey(rule.Host, name)]
			out.E2BHostRules[i].Headers[name] = resolve(value, prev)
		}
	}
	return out
}

// networkSecretKey is the identity the merge uses for one injected header.
// Parent (rule name / host) and child (header name) are trimmed and folded so
// a whitespace or HTTP-header case change is not treated as a rename that
// drops the stored secret.
func networkSecretKey(parent, child string) string {
	return strings.ToLower(strings.TrimSpace(parent)) + "\x00" + strings.ToLower(strings.TrimSpace(child))
}
