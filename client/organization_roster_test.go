package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOrganizationRosterKeepsWorkspaceIdentity(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/organizations/org", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"success":true,"data":{"owner_id":"creator","owner_tenant_id":42}}`)
	})
	mux.HandleFunc("GET /api/v1/organizations/org/members", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"success":true,"data":{"members":[
            {"tenant_id":42,"tenant_name":"Design","user_id":"","representative_user_id":""},
            {"tenant_id":73,"tenant_name":"Support","user_id":"rep","representative_user_id":"rep"}
        ]}}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewClient(srv.URL)
	ctx := context.Background()
	org, err := c.GetOrganization(ctx, "org")
	if err != nil {
		t.Fatal(err)
	}
	members, err := c.ListOrgMembers(ctx, "org")
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 {
		t.Fatalf("got %d members, want 2", len(members))
	}
	// The owning workspace may have no representative user.
	if org == nil || org.OwnerTenantID != 42 {
		t.Fatalf("unexpected owner: %+v", org)
	}
	if members[0].TenantID != org.OwnerTenantID || members[0].TenantName != "Design" || members[0].UserID != "" {
		t.Errorf("unexpected owner workspace: %+v", members[0])
	}
	if members[1].RepresentativeUserID != "rep" || members[1].UserID != "rep" || members[1].TenantName != "Support" {
		t.Errorf("unexpected member: %+v", members[1])
	}
}
