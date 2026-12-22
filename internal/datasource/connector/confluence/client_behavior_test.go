package confluence

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestPaginateRejectsLoop(t *testing.T) {
	client := &client{cfg: config{baseURL: "https://confluence.test"}}
	err := client.paginate(context.Background(), "/rest/api/space?limit=100", func(string) (string, error) {
		return "/rest/api/space?limit=100", nil
	})
	if err == nil || !strings.Contains(err.Error(), "looped") {
		t.Fatalf("paginate() error = %v", err)
	}
}

func TestGetIncludesClientErrorBody(t *testing.T) {
	client := &client{
		cfg: config{baseURL: "https://confluence.test", username: "reader", secret: "secret"},
		http: &http.Client{Transport: roundTripper(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     make(http.Header),
				Body:       io.NopCloser(bytes.NewBufferString("invalid CQL expression")),
			}, nil
		})},
	}

	err := client.get(context.Background(), "/rest/api/content/search", nil)
	if err == nil || !strings.Contains(err.Error(), "invalid CQL expression") {
		t.Fatalf("get() error = %v", err)
	}
}

func TestPingUsesEditionEndpoint(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  config
		want string
	}{
		{name: "server", cfg: config{baseURL: "https://confluence.test"}, want: "/rest/api/space"},
		{
			name: "cloud",
			cfg:  config{baseURL: "https://team.atlassian.net/wiki", edition: editionCloud},
			want: "/wiki/api/v2/spaces",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			transport := roundTripper(func(req *http.Request) (*http.Response, error) {
				path = req.URL.Path
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
				}, nil
			})
			client := &client{cfg: tc.cfg, http: &http.Client{Transport: transport}}

			if err := client.ping(context.Background()); err != nil {
				t.Fatal(err)
			}
			if path != tc.want {
				t.Fatalf("ping path = %q, want %q", path, tc.want)
			}
		})
	}
}

func TestValidateSpaceListResponse(t *testing.T) {
	for _, edition := range []struct {
		name        string
		credentials map[string]interface{}
		path        string
		auth        string
		spaceIDJSON string
	}{
		{
			name: editionServer, path: "/rest/api/space", auth: "Bearer pat",
			credentials: map[string]interface{}{
				"edition": "server", "base_url": "https://confluence.test/", "username": "", "token": "pat",
			},
			spaceIDJSON: "42",
		},
		{
			name: editionCloud, path: "/wiki/api/v2/spaces", auth: "Basic cmVhZGVyOnRva2Vu",
			credentials: map[string]interface{}{
				"edition": "cloud", "base_url": "https://team.atlassian.net",
				"username": "reader", "api_token": "token",
			},
			spaceIDJSON: `"42"`,
		},
	} {
		for _, tc := range []struct {
			name, body, contentType, wantError string
			wantSpace                          bool
		}{
			{name: "empty_body", contentType: "application/json", wantError: "unexpected end of JSON input"},
			{
				name: "truncated_json", body: `{"results":[`,
				contentType: "application/json", wantError: "unexpected end of JSON input",
			},
			{
				name: "html_login", body: "<html>Sign in</html>",
				contentType: "text/html", wantError: "invalid character '<'",
			},
			{name: "valid_empty_list", body: `{"results":[]}`, contentType: "application/json"},
			{
				name: "valid_space", contentType: "application/json", wantSpace: true,
				body: `{"results":[{"id":` + edition.spaceIDJSON + `,"key":"ENG","name":"Engineering"}]}`,
			},
		} {
			t.Run(edition.name+"/"+tc.name, func(t *testing.T) {
				var limits []string
				transport := roundTripper(func(req *http.Request) (*http.Response, error) {
					if req.Method != http.MethodGet || req.URL.Path != edition.path {
						t.Errorf("request = %s %s, want GET %s", req.Method, req.URL.Path, edition.path)
					}
					if req.Header.Get("Authorization") != edition.auth {
						t.Error("request did not use the expected authentication")
					}
					limits = append(limits, req.URL.Query().Get("limit"))
					return imageResp(http.StatusOK, tc.contentType, []byte(tc.body)), nil
				})
				connector := &Connector{newClient: func(cfg config) (*client, error) {
					return &client{cfg: cfg, http: &http.Client{Transport: transport}}, nil
				}}
				ctx := context.Background()
				cfg := &types.DataSourceConfig{Type: connector.Type(), Credentials: edition.credentials}
				validateErr := datasource.ValidateCredentials(ctx, connector, cfg)
				if len(limits) != 1 || limits[0] != "1" {
					t.Errorf("validation request limits = %v, want [1]", limits)
				}

				blob, err := cfg.ToJSON()
				if err != nil {
					t.Fatal(err)
				}
				saved := types.DataSource{Config: blob}
				pickerConfig, err := saved.ParseConfig()
				if err != nil {
					t.Fatal(err)
				}
				resources, listErr := connector.ListResources(ctx, pickerConfig, "")
				if tc.wantError != "" {
					if listErr == nil || !strings.Contains(listErr.Error(), tc.wantError) {
						t.Errorf("ListResources() error = %v, want %q", listErr, tc.wantError)
					}
					if validateErr == nil || !strings.Contains(validateErr.Error(), tc.wantError) {
						t.Errorf("ValidateCredentials() error = %v, want %q as in the space picker",
							validateErr, tc.wantError)
					}
					return
				}
				if validateErr != nil || listErr != nil {
					t.Fatalf("ValidateCredentials() error = %v, ListResources() error = %v", validateErr, listErr)
				}
				if tc.wantSpace {
					if len(resources) != 1 || resources[0].ExternalID != "42" || resources[0].Name != "Engineering" {
						t.Errorf("ListResources() = %#v, want one Engineering space with ID 42", resources)
					}
				} else if len(resources) != 0 {
					t.Errorf("ListResources() = %#v, want no spaces", resources)
				}
			})
		}
	}
}
