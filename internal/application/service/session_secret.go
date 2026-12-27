package service

import (
	"context"
	"strings"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
)

// SessionSecretService stores write-only session secrets and resolves them
// for MCP dynamic headers. Callers check session ownership before writing.
type SessionSecretService struct {
	repo interfaces.SessionSecretRepository
	now  func() time.Time
}

// NewSessionSecretService builds the service over repo.
func NewSessionSecretService(repo interfaces.SessionSecretRepository) *SessionSecretService {
	return &SessionSecretService{repo: repo, now: time.Now}
}

// SessionSecretsAvailable reports whether secrets can be stored. Without a key
// they could only be kept in plaintext, so the feature is off instead.
func SessionSecretsAvailable() bool { return utils.GetAESKey() != nil }

// Set creates or replaces the named secret of a session.
func (s *SessionSecretService) Set(
	ctx context.Context, tenantID uint64, sessionID, name, value string, expiresAt *time.Time,
) error {
	if err := types.ValidateSessionSecretName(name); err != nil {
		return apperrors.NewBadRequestError(err.Error())
	}
	if err := types.ValidateSessionSecretValue(value); err != nil {
		return apperrors.NewBadRequestError(err.Error())
	}
	now := s.now()
	if expiresAt != nil && !expiresAt.After(now) {
		return apperrors.NewBadRequestError("expires_at must be in the future")
	}
	key := utils.GetAESKey()
	if key == nil {
		return apperrors.NewServiceUnavailableError("session secrets are not enabled on this server")
	}
	// Always encrypt: a caller-supplied value that already looks like
	// ciphertext must not be stored as-is and later decrypted for them.
	encrypted, err := utils.EncryptAESGCMAlways(value, key)
	if err != nil {
		return err
	}
	return s.repo.Upsert(ctx, &types.SessionSecret{
		TenantID: tenantID, SessionID: sessionID, Name: name, SecretEncrypted: encrypted,
		ExpiresAt: expiresAt, CreatedAt: now, UpdatedAt: now,
	})
}

// Delete removes the named secret; it reports whether one existed.
func (s *SessionSecretService) Delete(ctx context.Context, sessionID, name string) (bool, error) {
	if err := types.ValidateSessionSecretName(name); err != nil {
		return false, apperrors.NewBadRequestError(err.Error())
	}
	return s.repo.Delete(ctx, sessionID, name)
}

// This table has no legacy plaintext values. Treat unusable ciphertext the
// same way in the status API and in the tool path, including after key rotation.
func readSessionSecret(ctx context.Context, secret *types.SessionSecret) string {
	if strings.HasPrefix(secret.SecretEncrypted, utils.EncPrefix) {
		if plain, err := utils.DecryptStoredSecret(secret.SecretEncrypted); err == nil {
			return plain
		}
	}
	logger.Warnf(ctx, "[session-secrets] cannot decrypt secret %q of session %s", secret.Name, secret.SessionID)
	return ""
}

// List reports the session's usable secrets by name, without values.
func (s *SessionSecretService) List(
	ctx context.Context, tenantID uint64, sessionID string,
) (map[string]types.SessionSecretStatus, error) {
	secrets, err := s.repo.Find(ctx, tenantID, sessionID, nil, s.now())
	if err != nil {
		return nil, err
	}
	out := make(map[string]types.SessionSecretStatus, len(secrets))
	for _, secret := range secrets {
		if readSessionSecret(ctx, secret) == "" {
			continue
		}
		out[secret.Name] = types.SessionSecretStatus{
			Configured: true, UpdatedAt: secret.UpdatedAt, ExpiresAt: secret.ExpiresAt,
		}
	}
	return out, nil
}

// SessionSecrets returns the plaintext of the named live secrets of a session
// in workspace tenantID; a session of another workspace has none. A secret
// that cannot be decrypted (key missing or rotated) is left out and logged
// by name, so it reads as unset rather than leaking ciphertext.
func (s *SessionSecretService) SessionSecrets(
	ctx context.Context, tenantID uint64, sessionID string, names []string,
) (map[string]string, error) {
	secrets, err := s.repo.Find(ctx, tenantID, sessionID, names, s.now())
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(secrets))
	for _, secret := range secrets {
		if plain := readSessionSecret(ctx, secret); plain != "" {
			out[secret.Name] = plain
		}
	}
	return out, nil
}

// Purge deletes expired secrets and those of deleted sessions.
func (s *SessionSecretService) Purge(ctx context.Context) (int64, error) {
	return s.repo.Purge(ctx, s.now())
}
