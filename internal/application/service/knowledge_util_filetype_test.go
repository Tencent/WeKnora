package service

import (
	"slices"
	"strings"
	"testing"

	secutils "github.com/Tencent/WeKnora/internal/utils"
)

func TestIsValidFileTypeHTML(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		want     bool
	}{
		{name: "html", filename: "index.html", want: true},
		{name: "uppercase html", filename: "INDEX.HTML", want: true},
		{name: "htm", filename: "legacy.htm", want: true},
		{name: "xmind", filename: "architecture.xmind", want: true},
		{name: "uppercase xmind", filename: "ARCHITECTURE.XMIND", want: true},
		{name: "unsupported", filename: "payload.exe", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isValidFileType(tt.filename); got != tt.want {
				t.Fatalf("isValidFileType(%q) = %v, want %v", tt.filename, got, tt.want)
			}
		})
	}
}

func TestIsSupportedImportExtension(t *testing.T) {
	tests := []struct {
		name string
		ext  string
		want bool
	}{
		{name: "xlsx", ext: "xlsx", want: true},
		{name: "xls", ext: "xls", want: true},
		{name: "csv", ext: "csv", want: true},
		{name: "dot prefix", ext: ".xlsx", want: true},
		{name: "uppercase", ext: "XLSX", want: true},
		{name: "surrounding space", ext: " xlsx ", want: true},
		{name: "pdf", ext: "pdf", want: true},
		{name: "xmind", ext: "xmind", want: true},
		{name: "uppercase xmind", ext: "XMIND", want: true},
		{name: "svg", ext: "svg", want: true},
		{name: "unsupported", ext: "exe", want: false},
		{name: "video", ext: "mp4", want: false},
		{name: "empty", ext: "", want: false},
		{name: "unknown sentinel", ext: unknownFileType, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSupportedImportExtension(tt.ext); got != tt.want {
				t.Fatalf("isSupportedImportExtension(%q) = %v, want %v", tt.ext, got, tt.want)
			}
		})
	}
}

// Direct upload and URL import must agree on the accepted extension set,
// otherwise #2447 (xlsx accepted on upload, rejected on URL import) regresses.
// The set is pinned so moving it to internal/utils cannot silently change it.
func TestImportExtensionSetIsSharedAcrossPaths(t *testing.T) {
	want := []string{
		"bmp", "csv", "doc", "docm", "docx", "dps", "epub", "et", "flac", "gif", "htm", "html", "jpeg", "jpg",
		"json", "m4a", "markdown", "md", "mhtml", "mp3", "odp", "ods", "odt", "ogg", "pdf", "png", "ppt",
		"pptm", "pptx", "rtf", "svg", "tiff", "txt", "wav", "webp", "wps", "xls", "xlsm", "xlsx", "xmind",
	}
	exts := secutils.SupportedImportExtensions()
	if !slices.Equal(exts, want) {
		t.Fatalf("SupportedImportExtensions() = %v, want %v", exts, want)
	}
	for _, ext := range exts {
		t.Run(ext, func(t *testing.T) {
			for _, variant := range []string{ext, strings.ToUpper(ext)} {
				if !isValidFileType("file." + variant) {
					t.Errorf("isValidFileType rejects supported extension %q", variant)
				}
				if !isValidFileType("中文目录/季度总结." + variant) {
					t.Errorf("isValidFileType rejects non-ASCII filename for extension %q", variant)
				}
				for _, input := range []string{variant, " ." + variant + " "} {
					if err := validateImportFileType(input); err != nil {
						t.Errorf("validateImportFileType(%q) = %v, want nil", input, err)
					}
				}
			}
		})
	}
}

func TestIsDataTableFileType(t *testing.T) {
	for _, ext := range []string{"csv", "xlsx", "xls", ".XLSX"} {
		if !isDataTableFileType(ext) {
			t.Errorf("isDataTableFileType(%q) = false, want true", ext)
		}
	}
	for _, ext := range []string{"pdf", "png", "", unknownFileType} {
		if isDataTableFileType(ext) {
			t.Errorf("isDataTableFileType(%q) = true, want false", ext)
		}
	}
}

// TestFileTypePredicatesAreCaseInsensitive guards IsImageType/IsAudioType/
// IsVideoType against case-sensitive regressions. getFileType returns the raw
// extension (e.g. "JPG" for "photo.JPG") without lowercasing, so these
// predicates must normalize internally. Before this was fixed, IsImageType
// lacked strings.ToLower while its audio/video siblings had it, so an
// uppercase image extension silently failed the multi-modal image path in
// knowledge_process.go (which feeds knowledge.FileType straight into
// IsImageType).
func TestFileTypePredicatesAreCaseInsensitive(t *testing.T) {
	for _, tt := range []struct {
		name  string
		pred  func(string) bool
		cases map[string]bool
	}{
		{
			name: "IsImageType",
			pred: IsImageType,
			cases: map[string]bool{
				"jpg": true, "JPG": true, "Jpg": true,
				"jpeg": true, "JPEG": true,
				"png": true, "PNG": true,
				"gif": true, "GIF": true,
				"webp": true, "WEBP": true,
				"bmp": true, "BMP": true,
				"svg": true, "SVG": true,
				"tiff": true, "TIFF": true,
				"pdf": false, "mp3": false, "": false,
			},
		},
		{
			name: "IsAudioType",
			pred: IsAudioType,
			cases: map[string]bool{
				"mp3": true, "MP3": true,
				"wav": true, "WAV": true,
				"m4a": true, "M4A": true,
				"flac": true, "FLAC": true,
				"ogg": true, "OGG": true,
				"jpg": false, "mp4": false, "": false,
			},
		},
		{
			name: "IsVideoType",
			pred: IsVideoType,
			cases: map[string]bool{
				"mp4": true, "MP4": true,
				"mov": true, "MOV": true,
				"avi": true, "AVI": true,
				"mkv": true, "MKV": true,
				"webm": true, "WEBM": true,
				"wmv": true, "WMV": true,
				"flv": true, "FLV": true,
				"jpg": false, "mp3": false, "": false,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for in, want := range tt.cases {
				if got := tt.pred(in); got != want {
					t.Errorf("%s(%q) = %v, want %v", tt.name, in, got, want)
				}
			}
		})
	}
}

// TestGetFileTypeUppercaseImageDrivesFullChain drives the chain that regressed:
// an uppercase image extension must still be recognized as an image once it
// reaches the multi-modal gate, mirroring knowledge_process.go which feeds
// knowledge.FileType (a raw getFileType result) into IsImageType.
func TestGetFileTypeUppercaseImageDrivesFullChain(t *testing.T) {
	for _, filename := range []string{"photo.JPG", "photo.PNG", "scan.Jpeg", "x.GIF"} {
		ft := getFileType(filename)
		if !IsImageType(ft) {
			t.Errorf("IsImageType(getFileType(%q)) = IsImageType(%q) = false, want true", filename, ft)
		}
	}
}
