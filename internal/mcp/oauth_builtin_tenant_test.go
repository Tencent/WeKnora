package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// builtinService is a builtin OAuth service with no client fields (dynamic client registration):
// one row in the platform tenant, visible to every workspace.
func builtinService(server *assertionTestServer) *types.MCPService {
	service := server.service()
	service.ID = "builtin-dcr"
	service.TenantID = 0
	service.IsBuiltin = true
	return service
}

// One authorization of a builtin service works in every workspace: the token
// and the dynamically registered client live under the platform tenant, the
// status and the attempt check match from any workspace, and Revoke from any
// workspace removes the single row.
func TestBuiltinOAuthAuthorizationIsSharedAcrossWorkspaces(t *testing.T) {
	t.Setenv("APP_EXTERNAL_URL", "http://localhost")
	server := newAssertionTestServer(t)
	service := builtinService(server)
	repo := newFakeOAuthRepo()
	manager := NewOAuthManager(repo, fakeMCPServiceRepo{service: service}, nil)
	ctx := context.Background()
	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}
	bob := types.Principal{Type: types.PrincipalWebUser, ID: "bob"}

	_, aliceState, err := manager.StartAuthorization(
		ctx, service, 7, alice, "http://localhost"+oauthCallbackPath, "/", "proof",
	)
	require.NoError(t, err)
	require.Equal(t, 1, server.registrations)
	registered, err := repo.GetClient(ctx, 0, service.ID)
	require.NoError(t, err)
	require.NotNil(t, registered, "the registered client is kept under the platform tenant")
	local, err := repo.GetClient(ctx, 7, service.ID)
	require.NoError(t, err)
	require.Nil(t, local)

	result, err := manager.CompleteAuthorization(ctx, aliceState, "code", "proof", server.URL)
	require.NoError(t, err)
	require.Equal(t, uint64(0), result.TenantID)
	token, err := repo.GetTokenForPrincipal(ctx, 0, alice, service.ID)
	require.NoError(t, err)
	require.NotNil(t, token)

	// Another workspace sees the same authorization.
	authorized, err := manager.IsAuthorized(ctx, 9, alice, service.ID)
	require.NoError(t, err)
	require.True(t, authorized)

	// A second user in another workspace reuses the registration.
	_, bobState, err := manager.StartAuthorization(
		ctx, service, 9, bob, "http://localhost"+oauthCallbackPath, "/", "proof",
	)
	require.NoError(t, err)
	require.Equal(t, 1, server.registrations, "no second registration")
	done, err := manager.IsAuthorizationAttemptComplete(ctx, 9, bob, service.ID, bobState)
	require.NoError(t, err)
	require.False(t, done)
	_, err = manager.CompleteAuthorization(ctx, bobState, "code", "proof", server.URL)
	require.NoError(t, err)
	done, err = manager.IsAuthorizationAttemptComplete(ctx, 7, bob, service.ID, bobState)
	require.NoError(t, err, "the attempt matches from any workspace")
	require.True(t, done)

	require.NoError(t, manager.Revoke(ctx, 9, alice, service.ID))
	token, err = repo.GetTokenForPrincipal(ctx, 0, alice, service.ID)
	require.NoError(t, err)
	require.Nil(t, token, "revoke from any workspace removes the single token")
	authorized, err = manager.IsAuthorized(ctx, 7, alice, service.ID)
	require.NoError(t, err)
	require.False(t, authorized)
}

// A workspace-local OAuth service keeps today's per-workspace token scope.
func TestWorkspaceOAuthServiceKeepsCallerTenant(t *testing.T) {
	t.Setenv("APP_EXTERNAL_URL", "http://localhost")
	server := newAssertionTestServer(t)
	service := server.service()
	repo := newFakeOAuthRepo()
	manager := NewOAuthManager(repo, fakeMCPServiceRepo{service: service}, nil)
	ctx := context.Background()
	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}

	_, state, err := manager.StartAuthorization(
		ctx, service, 7, alice, "http://localhost"+oauthCallbackPath, "/", "proof",
	)
	require.NoError(t, err)
	result, err := manager.CompleteAuthorization(ctx, state, "code", "proof", server.URL)
	require.NoError(t, err)
	require.Equal(t, uint64(7), result.TenantID)
	token, err := repo.GetTokenForPrincipal(ctx, 7, alice, service.ID)
	require.NoError(t, err)
	require.NotNil(t, token)
	token, err = repo.GetTokenForPrincipal(ctx, 0, alice, service.ID)
	require.NoError(t, err)
	require.Nil(t, token)
}

// racingOAuthRepo stores a competing registration just before this flow
// saves its own, as a concurrent first authorization would.
type racingOAuthRepo struct {
	*fakeOAuthRepo
	winner *types.MCPOAuthClient
}

func (r *racingOAuthRepo) SaveClientIfAbsent(
	ctx context.Context, client *types.MCPOAuthClient,
) (*types.MCPOAuthClient, bool, error) {
	if r.winner != nil {
		r.clients[fmt.Sprintf("%d|%s", r.winner.TenantID, r.winner.ServiceID)] = r.winner
		r.winner = nil
	}
	return r.fakeOAuthRepo.SaveClientIfAbsent(ctx, client)
}

// The loser of two simultaneous first authorizations switches to the stored
// winner before building its authorization URL, so the URL and the code
// exchange use the same client and the flow succeeds.
func TestDynamicRegistrationRaceLoserUsesTheStoredClient(t *testing.T) {
	t.Setenv("APP_EXTERNAL_URL", "http://localhost")
	server := newAssertionTestServer(t)
	service := builtinService(server)
	repo := &racingOAuthRepo{
		fakeOAuthRepo: newFakeOAuthRepo(),
		winner: &types.MCPOAuthClient{
			TenantID: 0, ServiceID: service.ID, ClientID: "winner-client",
			RedirectURI: "http://localhost" + oauthCallbackPath,
		},
	}
	manager := NewOAuthManager(repo, fakeMCPServiceRepo{service: service}, nil)
	ctx := context.Background()
	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}

	authURL, state, err := manager.StartAuthorization(
		ctx, service, 7, alice, "http://localhost"+oauthCallbackPath, "/", "proof",
	)
	require.NoError(t, err)
	parsed, err := url.Parse(authURL)
	require.NoError(t, err)
	require.Equal(t, "winner-client", parsed.Query().Get("client_id"))
	stored, err := repo.GetClient(ctx, 0, service.ID)
	require.NoError(t, err)
	require.Equal(t, "winner-client", stored.ClientID, "the winner is not overwritten")

	_, err = manager.CompleteAuthorization(ctx, state, "code", "proof", server.URL)
	require.NoError(t, err)
	require.Equal(t, "winner-client", server.lastTokenForm(t).Get("client_id"))
}

// A refresh rejected with invalid_client drops the user's token and resets
// the registration only while it is still the client the runtime used.
func TestInvalidClientResetDeletesOnlyTheObservedRegistration(t *testing.T) {
	for _, tc := range []struct {
		name       string
		stored     string // registration stored for (7, svc-1); "" = none
		wantStored string // expected afterwards; "" = none
	}{
		{name: "runtime holds the current client", stored: "client-1", wantStored: ""},
		{name: "a newer registration replaced it", stored: "client-2", wantStored: "client-2"},
		// Pre-registered client: the runtime's client is set on the service
		// and no registration is stored, so nothing is deleted.
		{name: "pre-registered client", stored: "", wantStored: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, repo, _, closeServer := newOAuthLifecycleFixture(t, http.StatusUnauthorized, map[string]any{
				"error": "invalid_client",
			})
			defer closeServer()
			delete(repo.clients, "7|svc-1")
			if tc.stored != "" {
				repo.clients["7|svc-1"] = &types.MCPOAuthClient{TenantID: 7, ServiceID: "svc-1", ClientID: tc.stored}
			}

			if tc.name == "pre-registered client" {
				runtime.clientID = "pre-registered"
			}
			err := runtime.ensureFresh(context.Background(), false, nil)
			var reauth *OAuthReauthorizationRequiredError
			require.ErrorAs(t, err, &reauth)
			token, getErr := repo.GetTokenForPrincipal(context.Background(), 7, runtime.principal, "svc-1")
			require.NoError(t, getErr)
			require.Nil(t, token, "the user's token is dropped")

			current := repo.clients["7|svc-1"]
			if tc.wantStored == "" {
				require.Nil(t, current)
			} else {
				require.NotNil(t, current)
				require.Equal(t, tc.wantStored, current.ClientID)
			}
		})
	}
}
