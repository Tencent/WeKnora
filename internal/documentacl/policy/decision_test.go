package policy

import (
	"testing"
	"time"
)

func TestDecision(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	future, past := now.Add(time.Hour), now.Add(-time.Hour)
	user := Principal{TenantID: 1, Kind: User, ID: "alice"}
	machine := Principal{TenantID: 1, Kind: APIKey, ID: "key-1"}
	proxy := Principal{
		TenantID:  1,
		Kind:      ExternalUser,
		ID:        "external-alice",
		Namespace: "corp",
		Identities: []Identity{
			{Type: ExternalGroup, ID: "engineering", Namespace: "corp", Verified: true, ExpiresAt: &future},
		},
	}
	restricted := &Policy{Mode: Restricted, Status: Active, Grants: []Subject{{Type: User, ID: "alice"}}}
	external := &Policy{
		Mode:           External,
		Status:         Active,
		SourceID:       "source",
		SourceRevision: "1",
		ExpiresAt:      &future,
		Grants:         []Subject{{Type: ExternalGroup, ID: "engineering", Namespace: "corp"}},
	}
	cases := []struct {
		name      string
		native    bool
		tenant    int64
		protected bool
		policy    *Policy
		principal Principal
		want      bool
	}{
		{"native denied", false, 1, false, nil, user, false},
		{"ordinary inherits", true, 1, false, nil, user, true},
		{"missing protected policy", true, 1, true, nil, user, false},
		{"inherit protected inconsistency", true, 1, true, &Policy{Mode: Inherit, Status: Active}, user, false},
		{"explicit inherit", true, 1, false, &Policy{Mode: Inherit, Status: Active}, user, true},
		{"restricted match", true, 1, true, restricted, user, true},
		{"restricted marker missing", true, 1, false, restricted, user, false},
		{"restricted empty", true, 1, true, &Policy{Mode: Restricted, Status: Active}, user, false},
		{"shared resource with native permission", true, 2, true, restricted, user, true},
		{"shared resource without native permission", false, 2, true, restricted, user, false},
		{"different user", true, 1, true, restricted, Principal{TenantID: 1, Kind: User, ID: "bob"}, false},
		{
			"machine match",
			true,
			1,
			true,
			&Policy{Mode: Restricted, Status: Active, Grants: []Subject{{Type: APIKey, ID: "key-1"}}},
			machine,
			true,
		},
		{
			"proxy cannot use machine grant",
			true,
			1,
			true,
			&Policy{Mode: Restricted, Status: Active, Grants: []Subject{{Type: APIKey, ID: "key-1"}}},
			proxy,
			false,
		},
		{"external verified group", true, 1, true, external, proxy, true},
		{
			"external expired",
			true,
			1,
			true,
			&Policy{
				Mode:           External,
				Status:         Active,
				SourceID:       "source",
				SourceRevision: "1",
				ExpiresAt:      &past,
				Grants:         external.Grants,
			},
			proxy,
			false,
		},
		{
			"external no expiry",
			true,
			1,
			true,
			&Policy{Mode: External, Status: Active, SourceID: "source", SourceRevision: "1", Grants: external.Grants},
			proxy,
			false,
		},
		{
			"external pending",
			true,
			1,
			true,
			&Policy{
				Mode:           External,
				Status:         Pending,
				SourceID:       "source",
				SourceRevision: "1",
				ExpiresAt:      &future,
				Grants:         external.Grants,
			},
			proxy,
			false,
		},
		{"unknown mode", true, 1, true, &Policy{Mode: "other", Status: Active}, user, false},
		{"empty identity", true, 1, false, nil, Principal{TenantID: 1, Kind: User}, false},
		{
			"unverified identity",
			true,
			1,
			true,
			external,
			Principal{
				TenantID:   1,
				Kind:       User,
				ID:         "alice",
				Identities: []Identity{{Type: ExternalGroup, ID: "engineering", Namespace: "corp", ExpiresAt: &future}},
			},
			false,
		},
		{
			"expired identity",
			true,
			1,
			true,
			external,
			Principal{
				TenantID: 1,
				Kind:     User,
				ID:       "alice",
				Identities: []Identity{
					{Type: ExternalGroup, ID: "engineering", Namespace: "corp", Verified: true, ExpiresAt: &past},
				},
			},
			false,
		},
		{
			"wrong namespace",
			true,
			1,
			true,
			external,
			Principal{
				TenantID:  1,
				Kind:      ExternalUser,
				ID:        "x",
				Namespace: "corp2",
				Identities: []Identity{
					{Type: ExternalGroup, ID: "engineering", Namespace: "corp2", Verified: true, ExpiresAt: &future},
				},
			},
			false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Allowed(tc.native, tc.tenant, tc.protected, tc.policy, tc.principal, now); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
