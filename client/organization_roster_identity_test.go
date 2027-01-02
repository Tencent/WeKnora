package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrganizationRosterRetainsWorkspaceIdentity(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/organizations/org", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"org","owner_id":"creator","owner_tenant_id":42}}`)
	})
	mux.HandleFunc("GET /api/v1/organizations/org/members", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"success":true,"data":{"members":[
			{"id":"m-owner","tenant_id":42,"tenant_name":"Design","user_id":"","representative_user_id":""},
			{"id":"m-support","tenant_id":73,"tenant_name":"Support","user_id":"rep","representative_user_id":"rep"}
		]}}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewClient(srv.URL)
	ctx := context.Background()
	org, err := c.GetOrganization(ctx, "org")
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	if org == nil || org.OwnerTenantID != 42 {
		t.Fatalf("GetOrganization did not retain owner_tenant_id: %+v", org)
	}

	members, err := c.ListOrgMembers(ctx, "org")
	if err != nil {
		t.Fatalf("ListOrgMembers: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("ListOrgMembers returned %d members, want 2", len(members))
	}
	ownerWorkspace := members[0]
	if ownerWorkspace.TenantID != org.OwnerTenantID ||
		ownerWorkspace.TenantName != "Design" ||
		ownerWorkspace.UserID != "" ||
		ownerWorkspace.RepresentativeUserID != "" {
		t.Fatalf("owner workspace identity was not retained: %+v", ownerWorkspace)
	}
	supportWorkspace := members[1]
	if supportWorkspace.TenantName != "Support" ||
		supportWorkspace.UserID != "rep" ||
		supportWorkspace.RepresentativeUserID != "rep" {
		t.Fatalf("representative workspace identity was not retained: %+v", supportWorkspace)
	}

	orgJSON, err := json.Marshal(org)
	if err != nil {
		t.Fatalf("marshal organization: %v", err)
	}
	if !strings.Contains(string(orgJSON), `"owner_tenant_id":42`) {
		t.Fatalf("marshaled organization dropped owner_tenant_id: %s", orgJSON)
	}
	memberJSON, err := json.Marshal(supportWorkspace)
	if err != nil {
		t.Fatalf("marshal member: %v", err)
	}
	if !strings.Contains(string(memberJSON), `"representative_user_id":"rep"`) ||
		!strings.Contains(string(memberJSON), `"tenant_name":"Support"`) {
		t.Fatalf("marshaled member dropped workspace identity: %s", memberJSON)
	}
}
