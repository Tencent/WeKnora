package yuque

import (
	"context"
	"net/http"
	"testing"
)

func TestGroupDiscoveryErrorsAreNotEmptyMembership(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized, http.StatusBadRequest} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newFakeYuque()
			defer f.Close()
			f.handleJSON("/api/v2/users/me/repos", 200, v2RepoListResponse{Data: []v2Repo{{ID: 1, Name: "Personal"}}})
			f.handleJSON("/api/v2/users/1/groups", status, map[string]string{"message": "unavailable"})
			resources, err := NewConnector().ListResources(context.Background(), makeDSConfig(f, nil), "")
			if status == http.StatusNotFound {
				if err != nil || len(resources) != 1 {
					t.Fatalf("no groups should retain personal repositories: %v %v", resources, err)
				}
			} else if err == nil {
				t.Fatal("group discovery failure must not appear as a complete personal-only listing")
			}
		})
	}
}
