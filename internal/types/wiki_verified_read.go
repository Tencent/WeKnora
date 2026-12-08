package types

import (
	"context"

	"gorm.io/gorm"
)

type (
	wikiVerifiedReadKey struct{}
	wikiVerifiedRead    struct {
		KB              string
		Guard           WikiVerifiedReadGuard
		PageIDs         []string
		PageRestricted  bool
		GenerationPages func() []string
	}
)

// WithWikiGenerationPageReadGuard filters reads through a server-owned live
// page set. Newly committed, verified generation outputs may join this set.
func WithWikiGenerationPageReadGuard(
	ctx context.Context, kb string, pages func() []string, guard WikiVerifiedReadGuard,
) context.Context {
	return context.WithValue(ctx, wikiVerifiedReadKey{}, wikiVerifiedRead{
		KB: kb, Guard: guard, GenerationPages: pages, PageRestricted: true,
	})
}

// WithWikiVerifiedPageSubset narrows a server-issued page scope without
// replacing its proof guard or granting any additional page authority.
func WithWikiVerifiedPageSubset(ctx context.Context, kb string, ids []string) context.Context {
	scope, ok := ctx.Value(wikiVerifiedReadKey{}).(wikiVerifiedRead)
	if !ok || scope.Guard == nil || !scope.PageRestricted || scope.KB != kb {
		return ctx
	}
	live := scope.PageIDs
	if scope.GenerationPages != nil {
		live = scope.GenerationPages()
	}
	allowed := make(map[string]bool, len(live))
	for _, id := range live {
		allowed[id] = true
	}
	scope.PageIDs = nil
	for _, id := range ids {
		if allowed[id] {
			scope.PageIDs = append(scope.PageIDs, id)
		}
	}
	scope.GenerationPages = nil
	return context.WithValue(ctx, wikiVerifiedReadKey{}, scope)
}

// WithWikiVerifiedPageReadGuard attaches a page-specific verified-read guard.
func WithWikiVerifiedPageReadGuard(
	ctx context.Context,
	kb string,
	pages []string,
	guard WikiVerifiedReadGuard,
) context.Context {
	return context.WithValue(
		ctx,
		wikiVerifiedReadKey{},
		wikiVerifiedRead{KB: kb, Guard: guard, PageIDs: append([]string(nil), pages...), PageRestricted: true},
	)
}

// CheckWikiVerifiedPageRead checks the current page-specific verified-read guard.
func CheckWikiVerifiedPageRead(db *gorm.DB, page *WikiPage) error {
	scope, ok := db.Statement.Context.Value(wikiVerifiedReadKey{}).(wikiVerifiedRead)
	if !ok || !scope.PageRestricted {
		return nil
	}
	if scope.Guard == nil {
		return ErrLegacySourceRestricted
	}
	return scope.Guard(db, "", page.KnowledgeBaseID, page)
}

// WikiVerifiedReadGuard is issued only after the worker has captured and
// isolated a complete input closure. It is never serialized or accepted from
// request headers. Private KB checks still run before it is consumed.
type WikiVerifiedReadGuard func(*gorm.DB, string, string, *WikiPage) error

// WikiVerifiedReadActive reports a server-issued current-provenance read scope.
// Presentation overlays must not substitute historical rows into that scope.
func WikiVerifiedReadActive(ctx context.Context) bool {
	scope, ok := ctx.Value(wikiVerifiedReadKey{}).(wikiVerifiedRead)
	return ok && scope.Guard != nil
}

// WithWikiVerifiedReadGuard attaches a knowledge-base verified-read guard.
func WithWikiVerifiedReadGuard(ctx context.Context, kb string, guard WikiVerifiedReadGuard) context.Context {
	return context.WithValue(ctx, wikiVerifiedReadKey{}, wikiVerifiedRead{KB: kb, Guard: guard})
}

// CheckWikiVerifiedRead checks the current knowledge-base verified-read guard.
func CheckWikiVerifiedRead(db *gorm.DB, knowledge, kb string, page *WikiPage) (bool, error) {
	scope, ok := db.Statement.Context.Value(wikiVerifiedReadKey{}).(wikiVerifiedRead)
	if !ok || scope.Guard == nil {
		return false, nil
	}
	return true, scope.Guard(db, knowledge, kb, page)
}
