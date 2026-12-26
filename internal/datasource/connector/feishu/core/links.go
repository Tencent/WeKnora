package core

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
)

// links.go parses user-supplied Feishu document references (a URL pasted from
// the browser or a raw token) into the inputs get_node needs, and classifies
// the errors resolution can fail with into stable codes the frontend
// localises.
//
// Feishu has no API to enumerate "every document this app was granted access
// to": the wiki space list only returns spaces the app can access and omits
// 「我的文档库」. So fine-grained node authorisation (adding the app as a
// collaborator on a wiki node, which grants every cloud document under it)
// can only be reached by the user naming the document. This is that entry.

// ErrInvalidDocRef marks a reference that is not a recognisable Feishu
// document link or token.
var ErrInvalidDocRef = errors.New("invalid feishu document reference")

// DocRef is one parsed user-supplied Feishu document reference.
type DocRef struct {
	// Token is the wiki node token, the cloud document token, or the space ID
	// when IsSpace is set.
	Token string
	// ObjType is the get_node obj_type parameter: empty for a wiki node token,
	// or docx/sheet/bitable/file/doc/mindnote/slides when the link came from a
	// cloud document URL.
	ObjType string
	// IsSpace marks a /wiki/space/<space_id> link.
	IsSpace bool
}

// feishuDocPathTypes maps cloud document URL path segments to the obj_type
// value the get_node API expects for that document kind.
var feishuDocPathTypes = map[string]string{
	"docx":      "docx",
	"sheets":    "sheet",
	"base":      "bitable",
	"file":      "file",
	"docs":      "doc",
	"mindnotes": "mindnote",
	"slides":    "slides",
}

// ParseFeishuDocRef parses a Feishu document URL or raw token.
//
// Accepted forms:
//   - https://<tenant>.feishu.cn/wiki/<node_token>   → wiki node token
//   - https://<tenant>.feishu.cn/wiki/space/<space>  → space
//   - /docx/, /sheets/, /base/, /file/, /docs/, /mindnotes/, /slides/ URLs
//     → cloud document token plus its obj_type
//   - a bare token → treated as a wiki node token
//
// The host is not validated: the actual API host comes from the data source's
// base_url, so private deployments work unchanged. A link from the other
// cloud (Lark pasted into a Feishu source) fails at the API call and is
// reported as such.
func ParseFeishuDocRef(raw string) (DocRef, error) {
	ref := strings.TrimSpace(raw)
	if ref == "" {
		return DocRef{}, fmt.Errorf("%w: empty reference", ErrInvalidDocRef)
	}

	path := ref
	if strings.Contains(ref, "://") {
		u, err := url.Parse(ref)
		if err != nil || u.Path == "" {
			return DocRef{}, fmt.Errorf("%w: %q", ErrInvalidDocRef, raw)
		}
		path = u.Path
	} else if strings.Contains(ref, "/") {
		// Scheme-less URL pasted from an address bar copy.
		u, err := url.Parse("https://" + ref)
		if err != nil || u.Path == "" {
			return DocRef{}, fmt.Errorf("%w: %q", ErrInvalidDocRef, raw)
		}
		path = u.Path
	}

	path = strings.Trim(strings.TrimSpace(path), "/")
	if path == "" {
		return DocRef{}, fmt.Errorf("%w: %q", ErrInvalidDocRef, raw)
	}
	parts := strings.Split(path, "/")

	if len(parts) == 3 && parts[0] == "wiki" && parts[1] == "space" && parts[2] != "" {
		return DocRef{Token: parts[2], IsSpace: true}, nil
	}
	if len(parts) == 2 && parts[0] == "wiki" && parts[1] != "" {
		return DocRef{Token: parts[1]}, nil
	}
	if len(parts) == 2 {
		if objType, ok := feishuDocPathTypes[parts[0]]; ok && parts[1] != "" {
			return DocRef{Token: parts[1], ObjType: objType}, nil
		}
	}
	if len(parts) == 1 && parts[0] != "" {
		return DocRef{Token: parts[0]}, nil
	}
	return DocRef{}, fmt.Errorf("%w: %q", ErrInvalidDocRef, raw)
}

// IsFeishuPermissionDenied reports whether err is Feishu refusing access to a
// specific document or node (131006 / HTTP 403 / "permission denied"), as
// opposed to a missing node (131005) or a transport failure.
func IsFeishuPermissionDenied(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *feishuAPIError
	if errors.As(err, &apiErr) && apiErr.code == feishuErrCodePermissionDenied {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "131006") ||
		strings.Contains(s, "permission denied") ||
		strings.Contains(s, "status=403") ||
		strings.Contains(s, "forbidden")
}

// FeishuResolveFailure maps an error from resolving a document reference to a
// stable code (localised by the frontend) and an English fallback message.
// Keep the codes in sync with the frontend's datasource i18n keys.
func FeishuResolveFailure(err error) (code, message string) {
	if err == nil {
		return "feishu_resolve_failed", "Could not resolve the document link"
	}
	if errors.Is(err, ErrInvalidDocRef) {
		return "feishu_link_invalid", "Not a recognised Feishu document link or token"
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "document is not in wiki"):
		// get_node reuses 131005 for this; the message is the only discriminant.
		return "feishu_doc_not_in_wiki",
			"The document is not in a knowledge base; standalone cloud documents are not supported yet"
	case errors.Is(err, datasource.ErrResourceNotFound) || strings.Contains(s, "131005"):
		return "feishu_node_not_found", "Document does not exist or has been deleted"
	case IsFeishuPermissionDenied(err):
		return "feishu_node_forbidden",
			"The app is not authorised to read this document; add it as a document collaborator in Feishu"
	case strings.Contains(s, "rate limited") || strings.Contains(s, "status=429"):
		return "feishu_rate_limited", "Feishu API rate limited; please retry later"
	case strings.Contains(s, "timeout") || strings.Contains(s, "timed out") || strings.Contains(s, "deadline exceeded"):
		return "feishu_timeout", "Feishu request timed out; please retry later"
	case strings.Contains(s, "server error"):
		return "feishu_server_unavailable", "Feishu service temporarily unavailable; please retry later"
	case strings.Contains(s, "auth error") || strings.Contains(s, "access token") ||
		strings.Contains(s, "missing scope") || strings.Contains(s, "999916"):
		return "feishu_auth_or_permission",
			"Authentication or app scope error; check credentials and authorised scopes"
	default:
		return "feishu_resolve_failed", "Could not resolve the document link"
	}
}
