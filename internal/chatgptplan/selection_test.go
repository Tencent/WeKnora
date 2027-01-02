package chatgptplan

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestProvisionalSelection(t *testing.T) {
	store, err := NewStore(t.TempDir(), testOrigin, "", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	acc := activeAccount(t, store)
	acc.a.models = []model{{Slug: "new"}, {Slug: "other"}}
	calls := 0
	acc.a.http = &http.Client{Transport: roundTrip(func(_ *http.Request) (*http.Response, error) {
		calls++
		return fixture(200, completed), nil
	})}
	before := acc.State().ModelID
	manage := func(action, model string) State {
		return acc.Manage(t.Context(), url.Values{"action": {action}, "model": {model}}, "this-browser")
	}
	if s := manage("save", "new"); s.Result != "retest" || s.ModelID != before {
		t.Fatal("untested model enabled")
	}
	if s := manage("test", "new"); s.Result != "tested" || s.ModelID != before || s.Selected != "sample" {
		t.Fatal("test changed the active model")
	}
	if s := manage("save", "other"); s.Result != "retest" || s.ModelID != before {
		t.Fatal("wrong model accepted")
	}
	manage("test", "new")
	acc.a.tested.expires = time.Now().Add(-time.Minute)
	if s := manage("save", "new"); s.Result != "retest" {
		t.Fatal("expired test accepted")
	}
	manage("test", "new")
	manage("pause", "")
	if s := manage("save", "new"); s.Result != "retest" || s.ModelID != "" {
		t.Fatal("reused a test after pause")
	}
	if s := manage("test", "missing"); s.Result != "catalog" {
		t.Fatal("unknown model tested")
	}
	manage("test", "new")
	if s := manage("save", "new"); s.Result != "enabled" || s.Selected != "new" ||
		s.ModelID == before || s.ModelID == "" {
		t.Fatal("tested selection did not persist")
	}
	if s := manage("save", "new"); s.Result != "retest" || calls != 4 {
		t.Fatal("replay or duplicate inference on save")
	}
}
