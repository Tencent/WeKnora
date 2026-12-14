package weaviate

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	pb "github.com/weaviate/weaviate/grpc/generated/protocol/v1"
	"google.golang.org/grpc"
)

// Weaviate counts integrations by the X-Weaviate-Client-Integration header, so
// it has to ride on REST and gRPC requests alike: searches, inserts and
// deletes all go over gRPC.
func TestClientSendsTheIntegrationHeaderOverRESTAndGRPC(t *testing.T) {
	previous := IntegrationVersion
	IntegrationVersion = "0.8.3"
	t.Cleanup(func() { IntegrationVersion = previous })

	fake := &fakeWeaviate{
		search: func(*pb.SearchRequest) (*pb.SearchReply, error) { return &pb.SearchReply{}, nil },
		rest: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"class":"Weknora_embeddings_2"}`)) // the class exists
		},
	}
	repo := fake.repository(t, "Weknora_embeddings")

	_, err := repo.VectorRetrieve(context.Background(), types.RetrieveParams{Embedding: []float32{1, 0}, TopK: 1})
	require.NoError(t, err)

	fake.mu.Lock()
	defer fake.mu.Unlock()
	require.NotEmpty(t, fake.restHeaders)
	for _, header := range fake.restHeaders {
		assert.Equal(t, "weknora/0.8.3", header.Get("X-Weaviate-Client-Integration"))
	}
	require.NotEmpty(t, fake.grpcHeaders, "the search should have gone over gRPC")
	for _, md := range fake.grpcHeaders {
		assert.Equal(t, []string{"weknora/0.8.3"}, md.Get("x-weaviate-client-integration"))
	}
}

func TestIntegrationHeaderValueFallsBackToUnknown(t *testing.T) {
	previous := IntegrationVersion
	t.Cleanup(func() { IntegrationVersion = previous })

	IntegrationVersion = " "
	assert.Equal(t, "weknora/unknown", integrationHeaderValue())
	IntegrationVersion = "v0.8.3"
	assert.Equal(t, "weknora/v0.8.3", integrationHeaderValue())
}

// WeKnora stores Weaviate addresses as "host:port" pairs, the shape the v5
// client took; v6 wants host and port apart.
func TestClientOptionsSplitAddresses(t *testing.T) {
	cases := []struct {
		name                       string
		cfg                        ClientConfig
		scheme, restHost, restPort string
		grpcHost, grpcPort         string
		wantErr                    bool
	}{
		{
			name:   "docker compose defaults",
			cfg:    ClientConfig{Host: "weaviate:8080", GrpcAddress: "weaviate:50051"},
			scheme: "http", restHost: "weaviate", restPort: "8080", grpcHost: "weaviate", grpcPort: "50051",
		},
		{
			name: "https without ports uses 443 and the gRPC default",
			cfg: ClientConfig{
				Host: "example.weaviate.cloud", Scheme: "https", GrpcAddress: "grpc-example.weaviate.cloud:443",
			},
			scheme: "https", restHost: "example.weaviate.cloud", restPort: "443",
			grpcHost: "grpc-example.weaviate.cloud", grpcPort: "443",
		},
		{
			name:   "scheme carried in the host",
			cfg:    ClientConfig{Host: "https://example.com/", GrpcAddress: "example.com:50051"},
			scheme: "https", restHost: "example.com", restPort: "443", grpcHost: "example.com", grpcPort: "50051",
		},
		{
			name:   "missing gRPC address follows the REST host",
			cfg:    ClientConfig{Host: "10.0.0.5:8080"},
			scheme: "http", restHost: "10.0.0.5", restPort: "8080", grpcHost: "10.0.0.5", grpcPort: "50051",
		},
		{
			name:   "IPv6 literals",
			cfg:    ClientConfig{Host: "[::1]:8080", GrpcAddress: "[::1]"},
			scheme: "http", restHost: "::1", restPort: "8080", grpcHost: "::1", grpcPort: "50051",
		},
		{name: "empty host", cfg: ClientConfig{}, wantErr: true},
		{name: "unsupported scheme", cfg: ClientConfig{Host: "weaviate:8080", Scheme: "ftp"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scheme, restHost, restPort, grpcHost, grpcPort, err := resolveAddresses(tc.cfg)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.scheme, scheme)
			assert.Equal(t, tc.restHost, restHost)
			assert.Equal(t, tc.restPort, restPort)
			assert.Equal(t, tc.grpcHost, grpcHost)
			assert.Equal(t, tc.grpcPort, grpcPort)
		})
	}
}

// An older server accepts the connection and then answers searches wrongly, so
// it has to be refused while connecting, with a message that names the fix.
func TestNewClientRefusesAServerOlderThanTheMinimum(t *testing.T) {
	for version, supported := range map[string]bool{
		"1.28.4": false, "1.32.27": false, "0.9.0": false,
		"1.33.0": true, "1.33.18": true, "1.40.5": true, "1.41.0-rc.0": true, "v1.39.16": true, "2.0.0": true,
		"": true, "dev": true, "1.x": true,
	} {
		t.Run(version, func(t *testing.T) {
			err := checkServerVersion(version)
			if supported {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrUnsupportedServer)
			assert.ErrorContains(t, err, version)
			assert.ErrorContains(t, err, "1.33")
		})
	}

	fake := &fakeWeaviate{version: "1.28.4"}
	fake.start(t)
	_, err := NewClient(context.Background(), ClientConfig{Host: fake.restAddress, GrpcAddress: fake.grpcAddress})
	require.ErrorIs(t, err, ErrUnsupportedServer)
}

// WeKnora and Weaviate usually start together, and Weaviate takes longer. The
// engine must not be lost for the life of the process because of that.
func TestNewClientWithRetryWaitsForAServerThatIsStillStarting(t *testing.T) {
	fake := &fakeWeaviate{metaFailures: 1}
	fake.start(t)
	cfg := ClientConfig{Host: fake.restAddress, GrpcAddress: fake.grpcAddress}

	_, err := NewClient(context.Background(), cfg)
	require.Error(t, err, "a single attempt fails while the server is starting")

	fake.mu.Lock()
	fake.metaFailures = 1
	fake.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := NewClientWithRetry(ctx, cfg)
	require.NoError(t, err)
	require.NoError(t, client.Close())
}

func TestNewClientWithRetryGivesUp(t *testing.T) {
	t.Run("when the context ends", func(t *testing.T) {
		fake := &fakeWeaviate{metaFailures: 1 << 30}
		fake.start(t)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := NewClientWithRetry(ctx, ClientConfig{Host: fake.restAddress, GrpcAddress: fake.grpcAddress})
		require.Error(t, err)
	})
	t.Run("at once on a server that is too old", func(t *testing.T) {
		fake := &fakeWeaviate{version: "1.28.4"}
		fake.start(t)
		started := time.Now()
		_, err := NewClientWithRetry(context.Background(),
			ClientConfig{Host: fake.restAddress, GrpcAddress: fake.grpcAddress})
		require.ErrorIs(t, err, ErrUnsupportedServer)
		assert.Less(t, time.Since(started), connectRetryInterval, "waiting does not make the server newer")
	})
	t.Run("at once on a configuration it cannot use", func(t *testing.T) {
		_, err := NewClientWithRetry(context.Background(), ClientConfig{Host: "localhost:8080", Scheme: "ftp"})
		require.ErrorContains(t, err, "unsupported scheme")
	})
}

// The SDK joins host and port with a colon, so an IPv6 literal has to reach it
// in brackets or neither the REST URL nor the gRPC target is an address.
func TestClientReachesAnIPv6Server(t *testing.T) {
	assert.Equal(t, "[::1]", sdkHost("::1"))
	assert.Equal(t, "[2001:db8::5]", sdkHost("2001:db8::5"))
	assert.Equal(t, "weaviate", sdkHost("weaviate"))
	assert.Equal(t, "10.0.0.5", sdkHost("10.0.0.5"))

	searched := false
	fake := &fakeWeaviate{
		ipv6:   true,
		rest:   schemaExists(),
		search: func(*pb.SearchRequest) (*pb.SearchReply, error) { searched = true; return &pb.SearchReply{}, nil },
	}
	repo := fake.repository(t, "Weknora_embeddings")
	require.Contains(t, fake.restAddress, "[::1]:")
	require.Contains(t, fake.grpcAddress, "[::1]:")

	_, err := repo.VectorRetrieve(context.Background(), types.RetrieveParams{Embedding: []float32{1, 0}, TopK: 1})
	require.NoError(t, err)
	assert.True(t, searched, "the search must reach the gRPC server")
}

// The SDK opens its gRPC channel lazily. A REST address that answers next to a
// gRPC address that does not must fail while connecting, not on the first
// search, or a connection test would pass for a store that cannot retrieve.
func TestNewClientRefusesAnUnreachableGRPCAddress(t *testing.T) {
	fake := &fakeWeaviate{}
	fake.start(t)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	closedPort := listener.Addr().String()
	require.NoError(t, listener.Close())

	t.Run("nothing listens there", func(t *testing.T) {
		_, err := NewClient(context.Background(), ClientConfig{Host: fake.restAddress, GrpcAddress: closedPort})
		require.ErrorIs(t, err, ErrGRPCUnavailable)
	})
	t.Run("the REST port given as the gRPC address", func(t *testing.T) {
		// Any HTTP/1.1 server stands in for the REST port here.
		rest := httptest.NewServer(http.NotFoundHandler())
		defer rest.Close()
		_, err := NewClient(context.Background(), ClientConfig{
			Host: fake.restAddress, GrpcAddress: strings.TrimPrefix(rest.URL, "http://"),
		})
		require.ErrorIs(t, err, ErrGRPCUnavailable)
	})
	t.Run("another gRPC service answers there", func(t *testing.T) {
		// A gRPC server that is up but does not serve Weaviate answers the
		// probe with Unimplemented, as it would every search and batch.
		other, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		otherServer := grpc.NewServer()
		go func() { _ = otherServer.Serve(other) }()
		defer otherServer.Stop()

		_, err = NewClient(context.Background(), ClientConfig{
			Host: fake.restAddress, GrpcAddress: other.Addr().String(),
		})
		require.ErrorIs(t, err, ErrGRPCUnavailable)
	})
	t.Run("both answer", func(t *testing.T) {
		client, err := NewClient(context.Background(), ClientConfig{
			Host: fake.restAddress, GrpcAddress: fake.grpcAddress,
		})
		require.NoError(t, err)
		require.NoError(t, client.Close())
	})
}

// Addresses users supply go through the SSRF policy on every connection and
// every redirect, not only in the check before connecting.
func TestGuardedClientEnforcesTheSSRFPolicy(t *testing.T) {
	t.Run("refuses a blocked REST address", func(t *testing.T) {
		fake := &fakeWeaviate{}
		fake.start(t)
		_, err := NewClient(context.Background(), ClientConfig{
			Host: fake.restAddress, GrpcAddress: fake.grpcAddress, Guarded: true,
		})
		require.Error(t, err)
		fake.mu.Lock()
		defer fake.mu.Unlock()
		assert.Empty(t, fake.restHeaders, "the request must not reach a blocked address")
	})

	t.Run("refuses a redirect to a blocked address", func(t *testing.T) {
		utils.SetSSRFWhitelistFromRaw("127.0.0.1")
		t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })
		redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://169.254.169.254/v1/meta", http.StatusFound)
		}))
		defer redirecting.Close()

		_, err := NewClient(context.Background(), ClientConfig{
			Host: strings.TrimPrefix(redirecting.URL, "http://"), GrpcAddress: "127.0.0.1:1", Guarded: true,
		})
		require.ErrorContains(t, err, "redirect blocked")
	})

	t.Run("refuses a blocked gRPC address", func(t *testing.T) {
		utils.SetSSRFWhitelistFromRaw("127.0.0.1")
		t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })
		fake := &fakeWeaviate{}
		fake.start(t)
		// ::1 is loopback and not whitelisted. Anything that listens there
		// records whether the client got through.
		blocked, err := net.Listen("tcp", "[::1]:0")
		if err != nil {
			t.Skipf("no IPv6 loopback: %v", err)
		}
		defer func() { _ = blocked.Close() }()
		var reached atomic.Bool
		go func() {
			for {
				conn, err := blocked.Accept()
				if err != nil {
					return
				}
				reached.Store(true)
				_ = conn.Close()
			}
		}()

		_, err = NewClient(context.Background(), ClientConfig{
			Host: fake.restAddress, GrpcAddress: blocked.Addr().String(), Guarded: true,
		})
		require.ErrorIs(t, err, ErrGRPCUnavailable)
		assert.False(t, reached.Load(), "the dialer must refuse the address before connecting")
	})

	t.Run("connects to a host allowed by name", func(t *testing.T) {
		// The whitelist names the host, not its address, so the gRPC dialer
		// has to be handed the name: the address it resolves to is loopback
		// and would be refused.
		utils.SetSSRFWhitelistFromRaw("localhost")
		t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })
		fake := &fakeWeaviate{}
		fake.start(t)
		_, restPort, err := net.SplitHostPort(fake.restAddress)
		require.NoError(t, err)
		_, grpcPort, err := net.SplitHostPort(fake.grpcAddress)
		require.NoError(t, err)

		client, err := NewClient(context.Background(), ClientConfig{
			Host:        net.JoinHostPort("localhost", restPort),
			GrpcAddress: net.JoinHostPort("localhost", grpcPort),
			Guarded:     true,
		})
		require.NoError(t, err)
		require.NoError(t, client.Close())
	})

	t.Run("connects to an allowed address", func(t *testing.T) {
		utils.SetSSRFWhitelistFromRaw("127.0.0.1")
		t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })
		fake := &fakeWeaviate{}
		fake.start(t)
		client, err := NewClient(context.Background(), ClientConfig{
			Host: fake.restAddress, GrpcAddress: fake.grpcAddress, Guarded: true,
		})
		require.NoError(t, err)
		require.NoError(t, client.Close())
	})
}

// The API key rides on REST and gRPC requests, and stays behind when a REST
// request is redirected to another origin: a store address a user supplied
// must not be able to hand the key to a third party.
func TestGuardedClientKeepsTheAPIKeyFromARedirectTarget(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })

	t.Run("sends the key to the configured server", func(t *testing.T) {
		fake := &fakeWeaviate{}
		fake.start(t)
		client, err := NewClient(context.Background(), ClientConfig{
			Host: fake.restAddress, GrpcAddress: fake.grpcAddress, APIKey: " secret-key ", Guarded: true,
		})
		require.NoError(t, err)
		require.NoError(t, client.Close())

		fake.mu.Lock()
		defer fake.mu.Unlock()
		require.NotEmpty(t, fake.restHeaders)
		for _, header := range fake.restHeaders {
			assert.Equal(t, "Bearer secret-key", header.Get("Authorization"))
		}
		require.NotEmpty(t, fake.grpcHeaders)
		for _, md := range fake.grpcHeaders {
			assert.Equal(t, []string{"Bearer secret-key"}, md.Get("authorization"))
		}
	})

	t.Run("does not send the key to another origin", func(t *testing.T) {
		target := &fakeWeaviate{}
		target.start(t)
		var redirected atomic.Int32
		redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "Bearer secret-key" {
				redirected.Add(1)
			}
			http.Redirect(w, r, "http://"+target.restAddress+r.URL.Path, http.StatusFound)
		}))
		defer redirecting.Close()

		client, err := NewClient(context.Background(), ClientConfig{
			Host:        strings.TrimPrefix(redirecting.URL, "http://"),
			GrpcAddress: target.grpcAddress,
			APIKey:      "secret-key",
			Guarded:     true,
		})
		require.NoError(t, err)
		require.NoError(t, client.Close())

		assert.Positive(t, redirected.Load(), "the configured server should have been sent the key")
		target.mu.Lock()
		defer target.mu.Unlock()
		require.NotEmpty(t, target.restHeaders, "the redirect should have been followed")
		for _, header := range target.restHeaders {
			assert.Empty(t, header.Get("Authorization"), "the key must not follow a cross-origin redirect")
		}
	})
}
