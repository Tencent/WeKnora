package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/redis/go-redis/v9"
)

const (
	embedSessionTokenPrefix = "ems_"
	embedSessionRedisPrefix = "embed:session:"
	embedSessionTTL         = 30 * time.Minute
)

var (
	// ErrEmbedSessionUnavailable is returned when Redis-backed embed session tokens cannot be issued or resolved.
	ErrEmbedSessionUnavailable = errors.New("embed session tokens unavailable")
	// ErrEmbedVisitorInvalid is returned when a host-supplied visitor_id fails validation.
	ErrEmbedVisitorInvalid = errors.New("invalid embed visitor id")
)

func generateEmbedSessionToken() (string, error) {
	buf := make([]byte, embedTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return embedSessionTokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// IssueSessionToken mints a short-lived session token bound to channelID and,
// when non-empty, to a host-authenticated visitorID.
func (s *embedChannelService) IssueSessionToken(
	ctx context.Context, channelID, visitorID string,
) (string, int, error) {
	if s.redis == nil {
		return "", 0, ErrEmbedSessionUnavailable
	}
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return "", 0, ErrEmbedTokenInvalid
	}
	visitorID = strings.TrimSpace(visitorID)
	if visitorID != "" {
		if err := types.ValidateEmbedVisitorID(visitorID); err != nil {
			return "", 0, fmt.Errorf("%w: %v", ErrEmbedVisitorInvalid, err)
		}
	}
	token, err := generateEmbedSessionToken()
	if err != nil {
		return "", 0, err
	}
	payload := channelID
	if visitorID != "" {
		encoded, err := json.Marshal(types.EmbedSessionGrant{
			ChannelID: channelID,
			VisitorID: visitorID,
		})
		if err != nil {
			return "", 0, err
		}
		payload = string(encoded)
	}
	key := embedSessionRedisPrefix + token
	if err := s.redis.Set(ctx, key, payload, embedSessionTTL).Err(); err != nil {
		return "", 0, err
	}
	return token, int(embedSessionTTL.Seconds()), nil
}

// ResolveSessionToken returns the channel and optional host-bound visitor
// stored for a session token. Supports both legacy plain channel-id values and
// JSON-encoded EmbedSessionGrant payloads for zero-downtime upgrades.
func (s *embedChannelService) ResolveSessionToken(
	ctx context.Context, token string,
) (*types.EmbedSessionGrant, error) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, embedSessionTokenPrefix) {
		return nil, ErrEmbedTokenInvalid
	}
	if s.redis == nil {
		return nil, ErrEmbedSessionUnavailable
	}
	raw, err := s.redis.Get(ctx, embedSessionRedisPrefix+token).Result()
	if err == redis.Nil {
		return nil, ErrEmbedTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ErrEmbedTokenInvalid
	}
	if strings.HasPrefix(raw, "{") {
		var grant types.EmbedSessionGrant
		if err := json.Unmarshal([]byte(raw), &grant); err != nil {
			return nil, ErrEmbedTokenInvalid
		}
		grant.ChannelID = strings.TrimSpace(grant.ChannelID)
		grant.VisitorID = strings.TrimSpace(grant.VisitorID)
		if grant.ChannelID == "" {
			return nil, ErrEmbedTokenInvalid
		}
		if grant.VisitorID != "" {
			if err := types.ValidateEmbedVisitorID(grant.VisitorID); err != nil {
				return nil, ErrEmbedTokenInvalid
			}
		}
		return &grant, nil
	}
	return &types.EmbedSessionGrant{ChannelID: raw}, nil
}

// LookupEnabledChannel loads an embed channel and verifies it is enabled.
func (s *embedChannelService) LookupEnabledChannel(ctx context.Context, channelID string) (*types.EmbedChannel, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return nil, ErrEmbedTokenInvalid
	}
	ch, err := s.repo.GetByID(ctx, channelID)
	if err != nil {
		return nil, err
	}
	if ch == nil {
		return nil, ErrEmbedTokenInvalid
	}
	if !ch.Enabled {
		return nil, ErrEmbedChannelDisabled
	}
	return ch, nil
}

// IsEmbedSessionToken reports whether token is a session token (ems_ prefix).
func IsEmbedSessionToken(token string) bool {
	return strings.HasPrefix(strings.TrimSpace(token), embedSessionTokenPrefix)
}

// SignEmbedSessionHandle binds a chat session id to its embed channel with an
// HMAC keyed by a server-only deployment secret. The handle is handed
// to the widget at session-creation time and must be presented on every history
// load / chat call. Because the session id travels in the request path (and can
// land in access logs), this signature — sent in a header, never logged — is the
// real authorization secret: a leaked session id is useless without it. Rotating
// the channel token invalidates outstanding handles, which is acceptable.
func SignEmbedSessionHandle(ch *types.EmbedChannel, sessionID string) string {
	if ch == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	key := utils.SystemHMACKey()
	if len(key) == 0 {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("embed-session:v2|" + ch.PublishToken + "|" + ch.ID + "|" + sessionID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyEmbedSessionHandle reports whether sig is a valid handle for sessionID
// on channel ch, using a constant-time comparison.
func VerifyEmbedSessionHandle(ch *types.EmbedChannel, sessionID, sig string) bool {
	sig = strings.TrimSpace(sig)
	if sig == "" {
		return false
	}
	expected := SignEmbedSessionHandle(ch, sessionID)
	if expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(sig)) == 1
}

// SignEmbedSessionHandleForVisitor binds a chat session handle to its embed
// channel and, when non-empty, to a host-authenticated visitor ID. Passing an
// empty visitorID delegates to SignEmbedSessionHandle (v2 anonymous format).
func SignEmbedSessionHandleForVisitor(ch *types.EmbedChannel, sessionID, visitorID string) string {
	visitorID = strings.TrimSpace(visitorID)
	if visitorID == "" {
		return SignEmbedSessionHandle(ch, sessionID)
	}
	if ch == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	key := utils.SystemHMACKey()
	if len(key) == 0 {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	// Control characters are rejected by ValidateEmbedVisitorID, so NUL bytes
	// form an unambiguous separator across arbitrary visitor IDs.
	mac.Write([]byte("embed-session:v3\x00" + ch.PublishToken + "\x00" +
		ch.ID + "\x00" + visitorID + "\x00" + sessionID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyEmbedSessionHandleForVisitor verifies a visitor-bound session handle
// (or an anonymous v2 handle when visitorID is empty) in constant time.
func VerifyEmbedSessionHandleForVisitor(ch *types.EmbedChannel, sessionID, visitorID, sig string) bool {
	visitorID = strings.TrimSpace(visitorID)
	if visitorID == "" {
		return VerifyEmbedSessionHandle(ch, sessionID, sig)
	}
	sig = strings.TrimSpace(sig)
	if sig == "" {
		return false
	}
	expected := SignEmbedSessionHandleForVisitor(ch, sessionID, visitorID)
	if expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(sig)) == 1
}

// IssuePreviewSession mints a short-lived session token for management UI preview.
func (s *embedChannelService) IssuePreviewSession(
	ctx context.Context, tenantID uint64, channelID string,
) (string, int, error) {
	ch, err := s.getOwned(ctx, tenantID, channelID)
	if err != nil {
		return "", 0, err
	}
	if !ch.Enabled {
		return "", 0, ErrEmbedChannelDisabled
	}
	return s.IssueSessionToken(ctx, ch.ID, "")
}
