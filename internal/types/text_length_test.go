package types

import (
	"strings"
	"testing"
)

func TestNameTooLong(t *testing.T) {
	cases := []struct {
		name     string
		value    string
		wantLen  int
		wantLong bool
	}{
		{"empty", "", 0, false},
		{"ascii at the bound", strings.Repeat("a", MaxNameRunes), MaxNameRunes, false},
		{"ascii over the bound", strings.Repeat("a", MaxNameRunes+1), MaxNameRunes + 1, true},
		// The column counts characters, not bytes: 255 Chinese characters fit
		// even though they are 765 bytes.
		{"chinese at the bound", strings.Repeat("文", MaxNameRunes), MaxNameRunes, false},
		{"chinese over the bound", strings.Repeat("文", MaxNameRunes+1), MaxNameRunes + 1, true},
		{"emoji counted as runes", strings.Repeat("🙂", MaxNameRunes+2), MaxNameRunes + 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotLen, gotLong := NameTooLong(tc.value)
			if gotLen != tc.wantLen || gotLong != tc.wantLong {
				t.Fatalf("NameTooLong(%d chars) = (%d, %v), want (%d, %v)",
					len(tc.value), gotLen, gotLong, tc.wantLen, tc.wantLong)
			}
			if got := NameRuneCount(tc.value); got != tc.wantLen {
				t.Fatalf("NameRuneCount = %d, want %d", got, tc.wantLen)
			}
		})
	}
}
