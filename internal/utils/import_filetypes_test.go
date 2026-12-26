package utils

import (
	"sort"
	"testing"
)

func TestNormalizeImportExtension(t *testing.T) {
	tests := []struct {
		ext  string
		want string
	}{
		{"pdf", "pdf"},
		{".PDF", "pdf"},
		{" .XLSX ", "xlsx"},
		{".", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := NormalizeImportExtension(tt.ext); got != tt.want {
			t.Errorf("NormalizeImportExtension(%q) = %q, want %q", tt.ext, got, tt.want)
		}
	}
}

func TestIsSupportedImportExtension(t *testing.T) {
	tests := []struct {
		ext  string
		want bool
	}{
		{"pdf", true},
		{" .XLSX ", true},
		{"XMIND", true},
		{"xlsm", true},
		{"docm", true},
		{"pptm", true},
		{"odt", true},
		{"ods", true},
		{"odp", true},
		{"rtf", true},
		{"bmp", true},
		{"tiff", true},
		{"webp", true},
		{"exe", false},
		{"mp4", false},
		{"unknown", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := IsSupportedImportExtension(tt.ext); got != tt.want {
			t.Errorf("IsSupportedImportExtension(%q) = %v, want %v", tt.ext, got, tt.want)
		}
	}
}

func TestSupportedImportExtensionGroups(t *testing.T) {
	seen := map[string]string{}
	for _, group := range SupportedImportExtensionGroups() {
		if group.Key == "" {
			t.Fatalf("group for %v has an empty key", group.Extensions)
		}
		if len(group.Extensions) == 0 {
			t.Fatalf("group %q is empty", group.Key)
		}
		for _, ext := range group.Extensions {
			if !IsSupportedImportExtension(ext) {
				t.Errorf("group %q lists unsupported extension %q", group.Key, ext)
			}
			if ext != NormalizeImportExtension(ext) {
				t.Errorf("group %q lists non-normalized extension %q", group.Key, ext)
			}
			if previous, ok := seen[ext]; ok {
				t.Errorf("extension %q appears in both %q and %q", ext, previous, group.Key)
			}
			seen[ext] = group.Key
		}
	}
	for ext := range supportedImportFileExtensions {
		if _, ok := seen[ext]; !ok {
			t.Errorf("supported extension %q is missing from every group", ext)
		}
	}
	if len(seen) != len(supportedImportFileExtensions) {
		t.Errorf("groups cover %d extensions, want %d", len(seen), len(supportedImportFileExtensions))
	}
	// Callers own the returned slices.
	groups := SupportedImportExtensionGroups()
	groups[0].Extensions[0] = "tampered"
	if SupportedImportExtensionGroups()[0].Extensions[0] == "tampered" {
		t.Error("SupportedImportExtensionGroups returns shared slices")
	}
}

func TestSupportedImportExtensions(t *testing.T) {
	exts := SupportedImportExtensions()
	if len(exts) != len(supportedImportFileExtensions) {
		t.Fatalf("SupportedImportExtensions() has %d entries, want %d", len(exts), len(supportedImportFileExtensions))
	}
	if !sort.StringsAreSorted(exts) {
		t.Errorf("SupportedImportExtensions() is not sorted: %v", exts)
	}
	for _, ext := range exts {
		if !IsSupportedImportExtension(ext) {
			t.Errorf("SupportedImportExtensions() contains unsupported extension %q", ext)
		}
	}
}
