package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// ResolveImageURLForLLM converts stored image paths to a format that LLM APIs can consume.
// - data: URIs and http(s):// URLs are returned as-is.
// - resource:// references and provider:// paths are read through the
// application resolver and converted to base64 data URIs.
func ResolveImageURLForLLM(imageURL string) string {
	if strings.HasPrefix(imageURL, "data:") ||
		strings.HasPrefix(imageURL, "http://") ||
		strings.HasPrefix(imageURL, "https://") {
		return imageURL
	}
	if isApplicationStoredImage(imageURL) {
		data := readLocalStorageBytes(imageURL)
		if data != nil {
			mime := http.DetectContentType(data)
			return fmt.Sprintf("data:%s;base64,%s", mime, base64.StdEncoding.EncodeToString(data))
		}
	}
	return imageURL
}

// ResolveImageURLForOllama converts stored image paths to raw bytes for the Ollama API.
func ResolveImageURLForOllama(imageURL string) []byte {
	if strings.HasPrefix(imageURL, "data:") {
		idx := strings.Index(imageURL, ";base64,")
		if idx < 0 {
			return nil
		}
		decoded, err := base64.StdEncoding.DecodeString(imageURL[idx+8:])
		if err != nil {
			return nil
		}
		return decoded
	}
	if isApplicationStoredImage(imageURL) {
		return readLocalStorageBytes(imageURL)
	}
	return nil
}

// isApplicationStoredImage reports whether imageURL names an image the
// application's storage layer can read: a resource:// reference, or a
// provider:// URL in the scheme the storage backends write (local://,
// minio://, s3://, cos://, ...). The provider list is owned by
// types.ParseProviderScheme, so a backend added there is resolvable here too.
// Keeping a second, narrower list in this package left "minio://bucket/key"
// unrecognized and it reached the vendor verbatim.
func isApplicationStoredImage(imageURL string) bool {
	return strings.HasPrefix(imageURL, "resource://") || types.ParseProviderScheme(imageURL) != ""
}

// LocalImageResolver resolves a resource:// or provider storage URL to bytes
// using the owning tenant's storage config. The application layer sets it at
// startup.
// Stored local:// URLs are relative to the storage base dir and do NOT encode
// the tenant's configured PathPrefix, so a plain env-based join would miss the
// prefix. When nil (e.g. in tests), callers fall back to the env-based
// LOCAL_STORAGE_BASE_DIR resolution below.
var LocalImageResolver func(storageURL string) ([]byte, bool)

// readLocalStorageBytes resolves a local:// storage path to disk bytes.
func readLocalStorageBytes(storagePath string) []byte {
	if LocalImageResolver != nil {
		if data, ok := LocalImageResolver(storagePath); ok {
			return data
		}
	}
	relPath := strings.TrimPrefix(storagePath, "local://")
	baseDir := os.Getenv("LOCAL_STORAGE_BASE_DIR")
	if baseDir == "" {
		baseDir = "/data/files"
	}
	localPath := filepath.Join(baseDir, filepath.FromSlash(relPath))
	data, err := os.ReadFile(localPath)
	if err != nil {
		log.Printf("[image-resolve] failed to read local file %s: %v", localPath, err)
		return nil
	}
	return data
}

// IsMultimodalNotSupportedError checks if an error indicates the model does not
// support multimodal/image input.
//
// The status is read off the error, never matched as text: HTTPError.Error()
// prints "status 400" for every 400, and vendor bodies carry "400" inside
// unrelated numbers ("max 4000 px"), so a substring test turned any failure
// that merely mentions an image into a "model is not multimodal" verdict and
// silently retried it stripped.
func IsMultimodalNotSupportedError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	mentionsImages := strings.Contains(msg, "multimodal") ||
		strings.Contains(msg, "image") ||
		strings.Contains(msg, "vision")
	if !mentionsImages {
		return false
	}
	if strings.Contains(msg, "not support") || strings.Contains(msg, "unsupported") {
		return true
	}
	// No explicit wording: only a genuine 400 (the status vendors use to reject
	// an input their model cannot read) is worth a stripped retry.
	var httpErr *HTTPError
	return errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusBadRequest
}

// ErrImagesRequired is returned when a call marked Options.RequireImages
// would reach the model without its images (or with no image at all). The
// caller must treat it as a failed image task rather than index a text-only
// answer produced without seeing the image.
var ErrImagesRequired = errors.New("image input required")

// HasImageInput reports whether messages carry at least one image, either in
// the legacy Images list or as an image_url part of MultiContent.
func HasImageInput(messages []Message) bool {
	for _, msg := range messages {
		if len(msg.Images) > 0 {
			return true
		}
		for _, part := range msg.MultiContent {
			if part.Type == "image_url" || part.ImageURL != nil {
				return true
			}
		}
	}
	return false
}

// ValidateRequiredImages guards a request that declares Options.RequireImages:
// it must still carry an image at the protocol boundary. Protocol clients call
// it before building the wire request so a caller that lost its images cannot
// quietly turn an image task into a text prompt.
func ValidateRequiredImages(model string, messages []Message, opts *Options) error {
	if opts == nil || !opts.RequireImages {
		return nil
	}
	if !HasImageInput(messages) {
		return fmt.Errorf("%w: model %s received a request with no images", ErrImagesRequired, model)
	}
	return nil
}

// RejectedRequiredImage wraps a vendor error that rejected a request whose
// caller required image input. Protocol clients return it instead of retrying
// the request without images.
func RejectedRequiredImage(model string, err error) error {
	return fmt.Errorf("%w: model %s rejected the image request: %w", ErrImagesRequired, model, err)
}

// DroppedRequiredImage reports that a client configuration would have removed
// the images the caller required before sending.
func DroppedRequiredImage(model, detail string) error {
	return fmt.Errorf("%w: model %s %s", ErrImagesRequired, model, detail)
}

// StripImagesFromMessages returns a copy of messages with all image data removed.
//
// Images travel in two shapes: the Images list (chat history, Ollama) and
// image_url parts inside MultiContent, which is what the remote VLM path and
// every assembled multimodal turn actually send. Clearing only the first left
// the retry sending the identical request, so the "retry without images"
// fallback never recovered anything on those paths.
func StripImagesFromMessages(messages []Message) []Message {
	cleaned := make([]Message, len(messages))
	for i, msg := range messages {
		cleaned[i] = msg
		cleaned[i].Images = nil
		cleaned[i].MultiContent = stripImageParts(msg.MultiContent)
	}
	return cleaned
}

// stripImageParts drops image parts from one MultiContent list, copying it
// only when there is something to drop so the caller's slice is never mutated.
// A list that was nothing but images becomes nil: the protocol packages then
// fall back to the message's plain Content instead of sending an empty parts
// array, which some vendors reject.
func stripImageParts(parts []MessageContentPart) []MessageContentPart {
	if len(parts) == 0 {
		return parts
	}
	kept := make([]MessageContentPart, 0, len(parts))
	for _, part := range parts {
		if part.Type == "image_url" || part.ImageURL != nil {
			continue
		}
		kept = append(kept, part)
	}
	if len(kept) == len(parts) {
		return parts
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}
