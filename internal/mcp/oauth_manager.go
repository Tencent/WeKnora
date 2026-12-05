package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/redis/go-redis/v9"
)

// clientRegistrationName is sent as client_name during dynamic client
// registration (RFC 7591).
const clientRegistrationName = "WeKnora"

// oauthCallbackTimeout bounds token exchange after the browser lands on the
// public callback route. The Gin request context is canceled once the client
// receives the redirect, so CompleteAuthorization must detach from it.
const oauthCallbackTimeout = 60 * time.Second

// ErrInvalidFrontendRedirect identifies rejected redirect input.
var ErrInvalidFrontendRedirect = errors.New("invalid frontend_redirect")

// OAuthManager orchestrates the MCP OAuth2 authorization-code flow:
// discovery, dynamic client registration, the authorize redirect, and the
// callback code exchange. Tokens are persisted per (tenant, principal, service);
// the registered client is persisted per (tenant, service) and reused.
type OAuthManager struct {
	repo        interfaces.MCPOAuthRepository
	serviceRepo interfaces.MCPServiceRepository
	states      *oauthStateStore
}

// NewOAuthManager constructs the OAuth manager. rdb may be nil (Lite mode),
// in which case in-flight authorization states are kept in memory.
func NewOAuthManager(
	repo interfaces.MCPOAuthRepository,
	serviceRepo interfaces.MCPServiceRepository,
	rdb *redis.Client,
) *OAuthManager {
	return &OAuthManager{
		repo:        repo,
		serviceRepo: serviceRepo,
		states:      newOAuthStateStore(rdb),
	}
}

// newHandler builds an OAuth handler bound to a service + per-principal token store.
func (m *OAuthManager) newHandler(
	ctx context.Context, service *types.MCPService, tenantID uint64, principal types.Principal, redirectURI string,
) (*transport.OAuthHandler, error) {
	if service.URL == nil || *service.URL == "" {
		return nil, fmt.Errorf("MCP service URL is required for OAuth")
	}
	if err := ValidateServiceOutboundURLs(service); err != nil {
		return nil, err
	}
	cfg := transport.OAuthConfig{
		RedirectURI:           redirectURI,
		Scopes:                service.AuthConfig.Scopes,
		TokenStore:            newDBTokenStore(m.repo, tenantID, principal, service.ID),
		PKCEEnabled:           true,
		AuthServerMetadataURL: service.AuthConfig.AuthServerMetadataURL,
		HTTPClient:            newOAuthHTTPClient(),
	}
	if clientID, clientSecret, ok := preRegisteredClient(service); ok {
		cfg.ClientID, cfg.ClientSecret = clientID, clientSecret
	} else if existing, err := m.repo.GetClient(ctx, tenantID, service.ID); err == nil && existing != nil {
		cfg.ClientID = existing.ClientID
		cfg.ClientSecret = existing.ClientSecret
	}
	h := transport.NewOAuthHandler(cfg)
	h.SetBaseURL(*service.URL)
	return h, nil
}

// newOAuthHTTPClient builds the client for every request sent to an
// authorization server: addresses are checked against SSRF rules when dialing
// and only same-origin redirects are followed.
func newOAuthHTTPClient() *http.Client {
	httpCfg := secutils.DefaultSSRFSafeHTTPClientConfig()
	httpCfg.SameOriginRedirectsOnly = true
	httpCfg.Timeout = 30 * time.Second
	return secutils.NewSSRFSafeHTTPClient(httpCfg)
}

// preRegisteredClient returns the OAuth client an administrator registered
// with the authorization server in advance and set on the service. It takes
// the place of dynamic client registration.
func preRegisteredClient(service *types.MCPService) (clientID, clientSecret string, ok bool) {
	if service == nil || service.AuthConfig == nil || service.AuthConfig.ClientID == "" {
		return "", "", false
	}
	return service.AuthConfig.ClientID, service.AuthConfig.ClientSecret, true
}

// StartAuthorization performs discovery + (one-time) dynamic client
// registration, then returns the authorization URL and an opaque attempt ID.
// redirectURI is the backend callback URL registered with the auth server;
// frontendRedirect is where the callback bounces the browser when finished.
func (m *OAuthManager) StartAuthorization(
	ctx context.Context,
	service *types.MCPService,
	tenantID uint64,
	principal types.Principal,
	redirectURI, frontendRedirect string,
) (authorizationURL, attemptID string, err error) {
	if !service.AuthConfig.IsOAuth() {
		return "", "", fmt.Errorf("MCP service %s does not use OAuth", service.ID)
	}
	principal = principal.Normalize()
	if !principal.Valid() {
		return "", "", fmt.Errorf("principal context is required to authorize OAuth MCP service %s", service.ID)
	}
	// Builtin services keep web users' tokens and the registered client under
	// the platform tenant; the attempt state carries that tenant too, so the
	// callback stores the token where every workspace reads it.
	tenantID = OAuthTokenTenant(service, tenantID, principal)

	frontendRedirect, err = validateFrontendRedirect(frontendRedirect)
	if err != nil {
		return "", "", err
	}
	// Defense in depth: every caller reaches the registration through here, so
	// the redirect is re-checked against this deployment before it can be
	// persisted. Callers still validate first so they can answer with a 400.
	redirectURI, err = ValidateRedirectURI(redirectURI, RedirectContext{Validated: true})
	if err != nil {
		return "", "", err
	}

	h, err := m.newHandler(ctx, service, tenantID, principal, redirectURI)
	if err != nil {
		return "", "", err
	}

	// Register a client dynamically if the service has no pre-registered client
	// and we don't have one yet. A stored registration is shared by every user
	// of the service, so its redirect_uri must describe a callback this server
	// still owns. When it does not — a registration made before redirect_uri
	// validation existed, or one poisoned by another caller — it is replaced
	// instead of reused, or the next authorization would send other users'
	// codes to that address.
	existing, _ := m.repo.GetClient(ctx, tenantID, service.ID)
	if existing != nil && !registrationRedirectOwned(existing.RedirectURI) {
		logger.GetLogger(ctx).Warnf(
			"MCP OAuth client registration replaced: service=%s stored_redirect_uri=%q request_redirect_uri=%q",
			service.ID, secutils.SanitizeForLog(existing.RedirectURI),
			secutils.SanitizeForLog(redirectURI),
		)
		if err := m.repo.DeleteClient(ctx, tenantID, service.ID); err != nil {
			return "", "", fmt.Errorf("failed to replace stale OAuth client registration: %w", err)
		}
		existing = nil
	}
	if _, _, preRegistered := preRegisteredClient(service); !preRegistered && existing == nil {
		if err := h.RegisterClient(ctx, clientRegistrationName); err != nil {
			return "", "", fmt.Errorf("dynamic client registration failed: %w", err)
		}
		clientID := h.GetClientID()
		if clientID == "" {
			return "", "", fmt.Errorf("dynamic client registration returned an empty client_id")
		}
		// The code exchange and later refreshes run with a handler rebuilt
		// from this row, so a secret issued with the client has to be kept.
		// Insert only if absent: when another first authorization stored its
		// registration meanwhile, that one wins and this flow switches to it,
		// because the callback exchanges the code with the stored client.
		stored, inserted, err := m.repo.SaveClientIfAbsent(ctx, &types.MCPOAuthClient{
			TenantID:     tenantID,
			ServiceID:    service.ID,
			ClientID:     clientID,
			ClientSecret: h.GetClientSecret(),
			RedirectURI:  redirectURI,
		})
		if err != nil {
			logger.GetLogger(ctx).Warnf("failed to persist MCP oauth client: %v", err)
		} else if !inserted && stored != nil && stored.ClientID != clientID {
			// RegisterClient put the losing client into h; rebuild it from the
			// stored winner so the authorization URL carries that client.
			if h, err = m.newHandler(ctx, service, tenantID, principal, redirectURI); err != nil {
				return "", "", err
			}
		}
	}

	verifier, err := transport.GenerateCodeVerifier()
	if err != nil {
		return "", "", fmt.Errorf("failed to generate PKCE verifier: %w", err)
	}
	challenge := transport.GenerateCodeChallenge(verifier)
	state, err := transport.GenerateState()
	if err != nil {
		return "", "", fmt.Errorf("failed to generate state: %w", err)
	}

	authURL, err := h.GetAuthorizationURL(ctx, state, challenge)
	if err != nil {
		return "", "", fmt.Errorf("failed to build authorization URL: %w", err)
	}

	if err := m.states.Put(ctx, state, OAuthState{
		TenantID:         tenantID,
		UserID:           principal.StorageID(),
		Principal:        principal,
		ServiceID:        service.ID,
		CodeVerifier:     verifier,
		ClientID:         h.GetClientID(),
		RedirectURI:      redirectURI,
		FrontendRedirect: frontendRedirect,
	}); err != nil {
		return "", "", fmt.Errorf("failed to persist authorization state: %w", err)
	}

	return authURL, state, nil
}

// StartAuthorizationForService loads the MCP service by ID and starts the
// authorization-code flow, returning the URL the user must open. It is a
// convenience for callers (e.g. IM channels) that only hold a service ID and
// cannot reach the MCP service lookup directly.
func (m *OAuthManager) StartAuthorizationForService(
	ctx context.Context,
	tenantID uint64,
	principal types.Principal,
	serviceID, redirectURI, frontendRedirect string,
) (string, error) {
	service, err := m.serviceRepo.GetByID(ctx, tenantID, serviceID)
	if err != nil {
		return "", fmt.Errorf("failed to load MCP service: %w", err)
	}
	if service == nil {
		return "", fmt.Errorf("MCP service not found")
	}
	authURL, _, err := m.StartAuthorization(ctx, service, tenantID, principal, redirectURI, frontendRedirect)
	return authURL, err
}

// OAuthAuthorizationResult describes the authorization attempt a provider
// callback belonged to.
type OAuthAuthorizationResult struct {
	// FrontendRedirect is where the browser is sent next. It is set even when
	// the callback fails, as soon as the attempt's state has been read.
	FrontendRedirect string
	// TenantID and ServiceID identify the service the attempt authorized.
	TenantID  uint64
	ServiceID string
	// Principal is the identity the token was issued for.
	Principal types.Principal
}

// CompleteAuthorization handles the provider callback: it validates state,
// exchanges the code for tokens (PKCE), and persists the per-user token.
// The result identifies the authorized service and principal so the caller can
// recycle the cached connections the new authorization leaves outdated.
func (m *OAuthManager) CompleteAuthorization(
	ctx context.Context, state, code string,
) (OAuthAuthorizationResult, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oauthCallbackTimeout)
	defer cancel()

	st, err := m.states.Take(ctx, state)
	if err != nil {
		return OAuthAuthorizationResult{}, err
	}
	frontendRedirect, err := validateFrontendRedirect(st.FrontendRedirect)
	if err != nil {
		return OAuthAuthorizationResult{FrontendRedirect: "/"}, err
	}
	result := OAuthAuthorizationResult{
		FrontendRedirect: frontendRedirect,
		TenantID:         st.TenantID,
		ServiceID:        st.ServiceID,
	}
	principal := st.Principal.Normalize()
	if !principal.Valid() && st.UserID != "" {
		principal = types.Principal{Type: types.PrincipalWebUser, ID: st.UserID}.Normalize()
	}
	if !principal.Valid() {
		return result, fmt.Errorf("principal context is missing from OAuth state")
	}
	result.Principal = principal

	service, err := m.serviceRepo.GetByID(ctx, st.TenantID, st.ServiceID)
	if err != nil {
		return result, fmt.Errorf("failed to load MCP service: %w", err)
	}
	if service == nil {
		return result, fmt.Errorf("MCP service not found")
	}

	h, err := m.newHandler(ctx, service, st.TenantID, principal, st.RedirectURI)
	if err != nil {
		return result, err
	}
	// Re-prime the expected state so the library's CSRF check passes after
	// reconstructing the handler in this separate request.
	h.SetExpectedState(state)

	if err := h.ProcessAuthorizationResponse(ctx, code, state, st.CodeVerifier); err != nil {
		return result, fmt.Errorf("token exchange failed: %w", err)
	}
	if err := m.states.CompleteAttempt(ctx, state); err != nil {
		return result, fmt.Errorf("failed to record authorization completion: %w", err)
	}
	// ProcessAuthorizationResponse persists the token via the TokenStore.
	logger.GetLogger(ctx).Infof(
		"MCP OAuth authorized: service=%s principal=%s", st.ServiceID, principal.StorageID(),
	)
	return result, nil
}

// IsAuthorizationAttemptComplete reports whether this exact authorization
// attempt completed for the requested principal and service. A pre-existing
// token must never satisfy a newly opened OAuth popup.
func (m *OAuthManager) IsAuthorizationAttemptComplete(
	ctx context.Context,
	tenantID uint64,
	principal types.Principal,
	serviceID, attemptID string,
) (bool, error) {
	attempt, err := m.states.Attempt(ctx, attemptID)
	if err != nil {
		return false, err
	}
	principal = principal.Normalize()
	tenantID = m.tokenTenant(ctx, tenantID, principal, serviceID)
	attemptPrincipal := attempt.Principal.Normalize()
	if attempt.TenantID != tenantID || attempt.ServiceID != serviceID ||
		attemptPrincipal.Type != principal.Type || attemptPrincipal.ID != principal.ID {
		return false, fmt.Errorf("oauth authorization attempt does not match the current principal or service")
	}
	return attempt.Completed, nil
}

// AuthorizationStatus reports whether the stored access token is usable now,
// or is expired but still has a refresh token that runtime use can rotate.
func (m *OAuthManager) AuthorizationStatus(
	ctx context.Context, tenantID uint64, principal types.Principal, serviceID string,
) (OAuthAuthorizationStatus, error) {
	tenantID = m.tokenTenant(ctx, tenantID, principal, serviceID)
	tok, err := m.repo.GetTokenForPrincipal(ctx, tenantID, principal, serviceID)
	if err != nil {
		return OAuthAuthorizationStatus{}, err
	}
	return tokenStatus(tok, time.Now()), nil
}

// IsAuthorized reports whether the given principal has an access token that is
// usable now. An expired row is not authorization success merely because its
// encrypted token columns remain non-empty.
func (m *OAuthManager) IsAuthorized(
	ctx context.Context, tenantID uint64, principal types.Principal, serviceID string,
) (bool, error) {
	status, err := m.AuthorizationStatus(ctx, tenantID, principal, serviceID)
	if err != nil {
		return false, err
	}
	return status.Authorized, nil
}

// Revoke removes the principal's stored token for the service. For a builtin
// service a web user's token is shared by every workspace, so it is revoked
// everywhere.
func (m *OAuthManager) Revoke(
	ctx context.Context, tenantID uint64, principal types.Principal, serviceID string,
) error {
	tenantID = m.tokenTenant(ctx, tenantID, principal, serviceID)
	return m.repo.DeleteTokenForPrincipal(ctx, tenantID, principal, serviceID)
}

// tokenTenant maps the caller's tenant to the tenant the service's OAuth
// tokens are stored under for principal (OAuthTokenTenant). Methods
// that only receive a service ID load the service for it; the repository
// returns builtin rows for any tenant. When the service cannot be loaded the
// caller's tenant is kept, which is today's behaviour.
func (m *OAuthManager) tokenTenant(
	ctx context.Context, tenantID uint64, principal types.Principal, serviceID string,
) uint64 {
	if m.serviceRepo == nil {
		return tenantID
	}
	service, err := m.serviceRepo.GetByID(ctx, tenantID, serviceID)
	if err != nil || service == nil {
		return tenantID
	}
	return OAuthTokenTenant(service, tenantID, principal)
}

// validateFrontendRedirect accepts application-relative paths or the explicitly
// configured frontend origin. Request Host/Origin headers are not trusted.
func validateFrontendRedirect(raw string) (string, error) {
	if raw == "" {
		return "/", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" ||
		strings.ContainsAny(raw, "\\\r\n\t") || strings.ContainsAny(u.Path, "\\\r\n\t") {
		return "", ErrInvalidFrontendRedirect
	}
	if u.IsAbs() || u.Host != "" {
		trusted, err := url.Parse(strings.TrimSpace(os.Getenv("APP_EXTERNAL_URL")))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || trusted.Host == "" ||
			!strings.EqualFold(u.Scheme, trusted.Scheme) || !strings.EqualFold(u.Host, trusted.Host) {
			return "", fmt.Errorf("%w: origin is not configured", ErrInvalidFrontendRedirect)
		}
	} else if !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "", fmt.Errorf("%w: expected an application-relative path", ErrInvalidFrontendRedirect)
	}
	return u.String(), nil
}
