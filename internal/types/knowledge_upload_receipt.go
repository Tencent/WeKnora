package types

import (
	"context"
	"errors"
	"regexp"
)

const CaptureUploadIDKey = "capture_upload_id"

var captureUploadIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

var ErrCaptureUploadIDConflict = errors.New("upload ID already belongs to another document")

func ValidCaptureUploadID(id string) bool {
	return captureUploadIDPattern.MatchString(id)
}

type captureUploadIDContextKey struct{}

func WithCaptureUploadID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, captureUploadIDContextKey{}, id)
}

func CaptureUploadIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(captureUploadIDContextKey{}).(string)
	return id
}

// CaptureUploadUserID returns the real account behind a capture upload.
func CaptureUploadUserID(ctx context.Context) string {
	principal, ok := PrincipalFromContext(ctx)
	_, apiKey := TenantAPIKeyScopeFromContext(ctx)
	if !ok || principal.Type != PrincipalWebUser || apiKey {
		return ""
	}
	return principal.ID
}
