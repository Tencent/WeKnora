package core

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Wiki target kinds returned by ParseWikiTarget and ResolveWikiTarget.
// "auto" means the input was a bare token or a plain /wiki/{token} link, whose
// kind is only known after the provider answers the lookup.
const (
	WikiTargetSpace = "space"
	WikiTargetNode  = "node"
	WikiTargetAuto  = "auto"
)

// Clouds recognised in wiki links. A link from the other cloud can never be
// resolved by this app, and naming it as such is more useful than reporting the
// target as missing.
const (
	WikiCloudFeishu = "feishu"
	WikiCloudLark   = "lark"
)

// WikiTarget is one explicitly named wiki space or node.
//
// It deliberately carries no listing capability: resolving a target performs at
// most one space-detail and one node-detail read. The platform-managed Feishu
// app is a tenant-wide identity, so enumerating its reachable spaces would leak
// other teams' space names; callers must always name what they want.
type WikiTarget struct {
	// Kind is WikiTargetSpace, WikiTargetNode or WikiTargetAuto.
	Kind string
	// Token is the space_id or node_token exactly as supplied.
	Token string
	// Cloud is WikiCloudFeishu, WikiCloudLark, or "" for a bare token (which is
	// interpreted in the connector's own region).
	Cloud string
}

// ParseWikiTarget recognises the link and token forms users paste into the
// target picker:
//
//   - https://<tenant>.feishu.cn/wiki/settings/<space_id> → space
//   - https://<tenant>.feishu.cn/wiki/space/<space_id>    → space
//   - https://<tenant>.feishu.cn/wiki/<node_token>        → auto (node, then space)
//   - <space_id> or <node_token>                          → auto
//
// Query strings and fragments are ignored, because copied links routinely carry
// tracking parameters. Any other host, scheme or path shape is rejected without
// contacting the provider.
func ParseWikiTarget(raw string) (WikiTarget, error) {
	input := strings.TrimSpace(raw)
	if input == "" {
		return WikiTarget{}, fmt.Errorf("%w: empty input", errWikiTargetInvalid)
	}
	if !strings.Contains(input, "://") {
		if !resourceTokenPattern.MatchString(input) {
			return WikiTarget{}, fmt.Errorf("%w: not a token", errWikiTargetInvalid)
		}
		return WikiTarget{Kind: WikiTargetAuto, Token: input}, nil
	}

	u, err := url.Parse(input)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Hostname() == "" {
		return WikiTarget{}, fmt.Errorf("%w: not an https link", errWikiTargetInvalid)
	}
	cloud := ""
	switch host := strings.ToLower(u.Hostname()); {
	case host == "feishu.cn" || strings.HasSuffix(host, ".feishu.cn"):
		cloud = WikiCloudFeishu
	case host == "larksuite.com" || strings.HasSuffix(host, ".larksuite.com"):
		cloud = WikiCloudLark
	default:
		return WikiTarget{}, fmt.Errorf("%w: not a Feishu or Lark host", errWikiTargetInvalid)
	}

	// u.Path excludes query and fragment already; splitting the escaped-free path
	// keeps tokens intact because wiki tokens never contain "/".
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] != "wiki" {
		return WikiTarget{}, fmt.Errorf("%w: not a wiki link", errWikiTargetInvalid)
	}
	for _, part := range parts[1:] {
		if !resourceTokenPattern.MatchString(part) {
			return WikiTarget{}, fmt.Errorf("%w: invalid token in link", errWikiTargetInvalid)
		}
	}
	switch {
	case len(parts) == 3 && (parts[1] == "settings" || parts[1] == "space"):
		return WikiTarget{Kind: WikiTargetSpace, Token: parts[2], Cloud: cloud}, nil
	case len(parts) == 2 && parts[1] != "settings" && parts[1] != "space":
		return WikiTarget{Kind: WikiTargetAuto, Token: parts[1], Cloud: cloud}, nil
	default:
		return WikiTarget{}, fmt.Errorf("%w: not a wiki space or node link", errWikiTargetInvalid)
	}
}

// errWikiTargetInvalid is the low-level parse sentinel. The wiki connector maps
// it onto datasource.ErrResourceTargetInvalid, keeping this package independent
// of the datasource error vocabulary.
var errWikiTargetInvalid = errors.New("invalid wiki target")

// IsInvalidWikiTarget reports whether err came from ParseWikiTarget.
func IsInvalidWikiTarget(err error) bool { return errors.Is(err, errWikiTargetInvalid) }

// IsWikiResourceToken reports whether token has the shape of a Feishu wiki
// space_id or node_token. It is the same check ParseWikiTarget applies, exposed
// so callers validating persisted resource IDs reject malformed input before
// building a provider request.
func IsWikiResourceToken(token string) bool { return resourceTokenPattern.MatchString(token) }

// ResolvedWikiTarget is a target confirmed against the provider. Exactly one of
// Space or Node is populated, matching Kind.
type ResolvedWikiTarget struct {
	Kind  string
	Space WikiSpace
	Node  WikiNode
}

// ResolveWikiTarget validates an explicitly named target with the minimum read
// the provider offers: one space-detail or one node-detail request. It never
// calls ListWikiSpaces, so it cannot reveal targets the caller did not name.
//
// An "auto" target (bare token or plain /wiki/{token} link) is resolved as a
// node first and as a space second; both lookups are per-target reads.
func (c *Client) ResolveWikiTarget(ctx context.Context, target WikiTarget) (ResolvedWikiTarget, error) {
	if !resourceTokenPattern.MatchString(target.Token) {
		return ResolvedWikiTarget{}, fmt.Errorf("%w: invalid token", errWikiTargetInvalid)
	}
	switch target.Kind {
	case WikiTargetSpace:
		space, err := c.GetWikiSpace(ctx, target.Token)
		if err != nil {
			return ResolvedWikiTarget{}, err
		}
		return ResolvedWikiTarget{Kind: WikiTargetSpace, Space: space}, nil
	case WikiTargetNode:
		node, err := c.resolveWikiNodeTarget(ctx, target.Token)
		if err != nil {
			return ResolvedWikiTarget{}, err
		}
		return ResolvedWikiTarget{Kind: WikiTargetNode, Node: node}, nil
	case WikiTargetAuto:
		node, nodeErr := c.resolveWikiNodeTarget(ctx, target.Token)
		if nodeErr == nil {
			return ResolvedWikiTarget{Kind: WikiTargetNode, Node: node}, nil
		}
		// A provider answering with an unconfirmed identity is an upstream fault,
		// not evidence the token is not a node: falling through to the space
		// lookup would hide it and could resolve to the wrong target.
		if errors.Is(nodeErr, ErrWikiIdentityUnconfirmed) {
			return ResolvedWikiTarget{}, nodeErr
		}
		space, spaceErr := c.GetWikiSpace(ctx, target.Token)
		if spaceErr == nil {
			return ResolvedWikiTarget{Kind: WikiTargetSpace, Space: space}, nil
		}
		return ResolvedWikiTarget{}, errors.Join(nodeErr, spaceErr)
	default:
		return ResolvedWikiTarget{}, fmt.Errorf("%w: unknown kind", errWikiTargetInvalid)
	}
}

func (c *Client) resolveWikiNodeTarget(ctx context.Context, nodeToken string) (WikiNode, error) {
	node, err := c.GetWikiNode(ctx, "", nodeToken)
	if err != nil {
		return WikiNode{}, err
	}
	if node.NodeToken != nodeToken {
		return WikiNode{}, fmt.Errorf("wiki node identity unconfirmed: %w", ErrWikiIdentityUnconfirmed)
	}
	if !resourceTokenPattern.MatchString(node.SpaceID) {
		return WikiNode{}, fmt.Errorf("wiki node space identity unconfirmed: %w", ErrWikiIdentityUnconfirmed)
	}
	return node, nil
}
