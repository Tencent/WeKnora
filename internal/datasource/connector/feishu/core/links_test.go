package core

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
)

func TestParseFeishuDocRef(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    DocRef
		wantErr bool
	}{
		{
			name: "wiki node link",
			raw:  "https://acme.feishu.cn/wiki/EpMmw5WZQi7tYRk73gBc7Dabcef",
			want: DocRef{Token: "EpMmw5WZQi7tYRk73gBc7Dabcef"},
		},
		{
			name: "wiki node link with query and fragment",
			raw:  "https://acme.feishu.cn/wiki/abc123?from=from_copylink#top",
			want: DocRef{Token: "abc123"},
		},
		{
			name: "lark wiki node link",
			raw:  "https://acme.larksuite.com/wiki/xyz789",
			want: DocRef{Token: "xyz789"},
		},
		{
			name: "wiki space link",
			raw:  "https://acme.feishu.cn/wiki/space/7180123456789",
			want: DocRef{Token: "7180123456789", IsSpace: true},
		},
		{
			name: "docx link",
			raw:  "https://acme.feishu.cn/docx/doccn123",
			want: DocRef{Token: "doccn123", ObjType: "docx"},
		},
		{
			name: "sheet link",
			raw:  "https://acme.feishu.cn/sheets/shtcn123",
			want: DocRef{Token: "shtcn123", ObjType: "sheet"},
		},
		{
			name: "bitable link",
			raw:  "https://acme.feishu.cn/base/bascn123",
			want: DocRef{Token: "bascn123", ObjType: "bitable"},
		},
		{
			name: "file link",
			raw:  "https://acme.feishu.cn/file/boxcn123",
			want: DocRef{Token: "boxcn123", ObjType: "file"},
		},
		{
			name: "old doc link",
			raw:  "https://acme.feishu.cn/docs/doccn123",
			want: DocRef{Token: "doccn123", ObjType: "doc"},
		},
		{
			name: "slides link",
			raw:  "https://acme.feishu.cn/slides/sldcn123",
			want: DocRef{Token: "sldcn123", ObjType: "slides"},
		},
		{
			name: "mindnote link",
			raw:  "https://acme.feishu.cn/mindnotes/bmncn123",
			want: DocRef{Token: "bmncn123", ObjType: "mindnote"},
		},
		{
			name: "bare token",
			raw:  "EpMmw5WZQi7tYRk73gBc7Dabcef",
			want: DocRef{Token: "EpMmw5WZQi7tYRk73gBc7Dabcef"},
		},
		{
			name: "scheme-less url",
			raw:  "acme.feishu.cn/wiki/abc123",
			want: DocRef{Token: "abc123"},
		},
		{
			name: "leading and trailing whitespace",
			raw:  "  https://acme.feishu.cn/wiki/abc123  ",
			want: DocRef{Token: "abc123"},
		},
		{name: "empty", raw: "   ", wantErr: true},
		{name: "unknown path shape", raw: "https://acme.feishu.cn/drive/folder/abc/tail", wantErr: true},
		{name: "unknown url kind", raw: "https://example.com/foo/bar", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseFeishuDocRef(tt.raw)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidDocRef) {
					t.Fatalf("ParseFeishuDocRef(%q) error = %v, want ErrInvalidDocRef", tt.raw, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseFeishuDocRef(%q) error: %v", tt.raw, err)
			}
			if got != tt.want {
				t.Errorf("ParseFeishuDocRef(%q) = %+v, want %+v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestIsFeishuPermissionDenied(t *testing.T) {
	if IsFeishuPermissionDenied(nil) {
		t.Fatal("nil must not be permission denied")
	}
	if !IsFeishuPermissionDenied(&feishuAPIError{statusCode: 400, code: 131006}) {
		t.Error("code 131006 must be permission denied")
	}
	if IsFeishuPermissionDenied(&feishuAPIError{statusCode: 400, code: 131005}) {
		t.Error("code 131005 (not found) must not be permission denied")
	}
	if !IsFeishuPermissionDenied(errors.New(`feishu api error: status=400 body={"code":131006,"msg":"permission denied"}`)) {
		t.Error("wrapped 131006 body must be permission denied")
	}
	if IsFeishuPermissionDenied(fmt.Errorf("get wiki node: %w", datasource.ErrResourceNotFound)) {
		t.Error("not-found sentinel must not be permission denied")
	}
}

func TestFeishuResolveFailure(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"invalid ref", fmt.Errorf("%w: x", ErrInvalidDocRef), "feishu_link_invalid"},
		{"doc not in wiki", errors.New(`feishu api error: status=400 body={"code":131005,"msg":"document is not in wiki"}`), "feishu_doc_not_in_wiki"},
		{"node not found", fmt.Errorf("get wiki node: %w", datasource.ErrResourceNotFound), "feishu_node_not_found"},
		{"permission denied", errors.New(`feishu api error: status=400 body={"code":131006,"msg":"node permission denied"}`), "feishu_node_forbidden"},
		{"rate limited", errors.New("feishu rate limited: status=429"), "feishu_rate_limited"},
		{"timeout", errors.New("context deadline exceeded"), "feishu_timeout"},
		{"server error", errors.New("feishu server error: status=502"), "feishu_server_unavailable"},
		{"auth error", errors.New("feishu auth error: code=10003 msg=invalid app_secret"), "feishu_auth_or_permission"},
		{"unknown", errors.New("something odd"), "feishu_resolve_failed"},
		{"nil", nil, "feishu_resolve_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, msg := FeishuResolveFailure(tt.err)
			if code != tt.want {
				t.Errorf("code = %q, want %q", code, tt.want)
			}
			if msg == "" {
				t.Error("message must not be empty")
			}
		})
	}
}
