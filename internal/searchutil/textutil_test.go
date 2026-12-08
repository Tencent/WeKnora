package searchutil

import "testing"

func TestIsContentContainedKeepsWholeNumbers(t *testing.T) {
	tests := []struct {
		short, long string
		want        bool
	}{
		{"service uses port 80", "the service uses port 8080 by default", false},
		{"80 users", "180 users registered", false},
		{"service uses port 80", "the service uses port 80 by default", true},
		{"port 80", "ports include port 8080 and port 80", true},
	}
	for _, tt := range tests {
		if got := IsContentContained(tt.short, tt.long); got != tt.want {
			t.Errorf("IsContentContained(%q, %q) = %t, want %t", tt.short, tt.long, got, tt.want)
		}
	}
}
