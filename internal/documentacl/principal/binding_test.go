package principal

import "testing"

func TestAPIKeyNamespaceBindings(t *testing.T) {
	binding, err := ParseAPIKeyBindings(`{"12":"corp:directory","13":"corp:partners"}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := binding(7, 12)
	if err != nil || got != "corp:directory" {
		t.Fatalf("key 12: namespace=%q, err=%v", got, err)
	}
	if got, err := binding(7, 14); err == nil || got != "" {
		t.Fatalf("unbound key: namespace=%q, err=%v", got, err)
	}
	for _, invalid := range []string{`null`, `{"0":"corp"}`, `{"12":""}`, `{"12":" corp"}`} {
		if _, err := ParseAPIKeyBindings(invalid); err == nil {
			t.Errorf("invalid bindings accepted: %s", invalid)
		}
	}
}
