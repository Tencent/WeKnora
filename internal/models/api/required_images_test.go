package api

import (
	"errors"
	"strings"
	"testing"
)

func TestHasImageInput(t *testing.T) {
	textOnly := []Message{{Role: "user", Content: "hi"}}
	if HasImageInput(textOnly) {
		t.Fatal("text-only message reported as carrying an image")
	}
	legacy := []Message{{Role: "user", Content: "hi", Images: []string{"data:image/png;base64,AAAA"}}}
	if !HasImageInput(legacy) {
		t.Fatal("legacy Images entry not detected")
	}
	part := []Message{{Role: "user", MultiContent: []MessageContentPart{
		{Type: "text", Text: "describe"},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,AAAA"}},
	}}}
	if !HasImageInput(part) {
		t.Fatal("image_url part not detected")
	}
}

func TestValidateRequiredImages(t *testing.T) {
	imageMessages := []Message{{Role: "user", MultiContent: []MessageContentPart{
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,AAAA"}},
	}}}
	if err := ValidateRequiredImages("m", imageMessages, nil); err != nil {
		t.Fatalf("nil opts: unexpected error %v", err)
	}
	if err := ValidateRequiredImages("m", imageMessages, &Options{RequireImages: true}); err != nil {
		t.Fatalf("image request: unexpected error %v", err)
	}
	err := ValidateRequiredImages("m", []Message{{Role: "user", Content: "hi"}}, &Options{RequireImages: true})
	if !errors.Is(err, ErrImagesRequired) {
		t.Fatalf("text-only request error = %v, want ErrImagesRequired", err)
	}
	if !strings.Contains(err.Error(), "no images") {
		t.Errorf("error %q should explain that no image was present", err)
	}
}
