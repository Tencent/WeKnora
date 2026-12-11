package common

import (
	"fmt"
	"testing"
)

func TestDeduplicateRemovesDuplicatesKeepingFirst(t *testing.T) {
	items := []string{"a", "b", "a", "c", "b", "d"}
	got := Deduplicate(func(s string) string { return s }, items...)
	want := []string{"a", "b", "c", "d"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDeduplicatePreservesFirstAppearanceOrder(t *testing.T) {
	// All keys are distinct, so the result must follow first-appearance
	// order. Before the fix the items were collected through a map and the
	// order came out random from run to run.
	items := make([]string, 30)
	want := make([]string, 30)
	for i := range items {
		items[i] = fmt.Sprintf("k%02d", i)
		want[i] = items[i]
	}
	for trial := 0; trial < 50; trial++ {
		got := Deduplicate(func(s string) string { return s }, items...)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("trial %d: got order %v, want first-appearance order %v", trial, got, want)
		}
	}
}
