package types

import (
	"context"
	"crypto/sha256"
)

type (
	wikiExactTableEditKey struct{}
	wikiExactTableEdit    struct {
		KB, Slug      string
		Version       int
		Before, After [32]byte
	}
)

// WithWikiExactTableEdit binds an authorized exact-text operation to one page,
// revision and resulting body. It is deliberately absent from detach keys.
// Generic shrink permission is insufficient for strict cell modifications.
func WithWikiExactTableEdit(
	ctx context.Context,
	kb, slug string,
	version int,
	before, after string,
) context.Context {
	return context.WithValue(ctx, wikiExactTableEditKey{}, wikiExactTableEdit{
		KB: kb, Slug: slug, Version: version, Before: sha256.Sum256([]byte(before)),
		After: sha256.Sum256([]byte(after)),
	})
}

// WikiExactTableEditMatches checks the complete write-local replacement identity.
func WikiExactTableEditMatches(ctx context.Context, kb, slug string, version int, before, after string) bool {
	grant, ok := ctx.Value(wikiExactTableEditKey{}).(wikiExactTableEdit)
	return ok && grant.KB == kb && grant.Slug == slug && grant.Version == version &&
		grant.Before == sha256.Sum256([]byte(before)) && grant.After == sha256.Sum256([]byte(after))
}

// ValidTableProtection rejects misspelled policies instead of silently downgrading them.
func (c *WikiConfig) ValidTableProtection() bool {
	return c == nil || c.TableProtection == "" || c.TableProtection == "row_identity" ||
		c.TableProtection == "strict_cells"
}
